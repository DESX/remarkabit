package main

// Pen chat: the tablet's chat app sends handwriting (strokes); the bridge turns
// it into text with Claude (claude -p, using this PC's Claude Code login),
// types it into the chosen tmux tab, and reads that session's reply.
//
//	app.chat.tabs  {}                                        -> {tabs: [Tab]}
//	app.chat.send  {target, strokes: [[x,y,x,y,...]], mode}  -> {text, shown, since}
//	               with refusals: true, a send that was not typed also answers
//	               {notSent: code, error, tab, text, shown} (see sendCode)
//	app.chat.reply {target, sent, since, wait, have}         -> {state, text, pictures, question?, diagram?}
//	app.chat.image {id}                                      -> {png (base64), w, h}
//	app.chat.answer {target, n, question}                    -> {}
//
// The shared diagram's calls (shared.go, docs/diagram-format.md):
//
//	app.diagram.get  {rev, wait}               -> {rev, doc, error}
//	app.diagram.edit {ops}                     -> {rev, doc}
//	app.diagram.new  {}                        -> {rev, doc}
//	app.diagram.ask  {target, strokes | text}  -> {text, shown, since}
//	app.diagram.undo {}                        -> {rev, doc}
//
// The review sheet's calls (review.go, docs/review-sheet.md):
//
//	app.review.list {}                      -> {reviews, skipped}
//	app.review.get  {id}                    -> the sheet: its numbered findings
//	app.review.read {strokes}               -> {mark, note, by}
//	app.review.send {id, rid, decisions}    -> {saved, file}
//
// The reply to diagram.ask is followed with app.chat.reply like any other.
// Its text never shows the agent's diagram block (shared_agent.go); once the
// turn is done the block is applied, once, and the reply also carries
// diagram {applied, error} (error says why nothing was changed).
//
// State "asking": the tab shows a numbered menu (a permission prompt); reply
// carries it as question {text, options: [{n, label}]}, and app.chat.answer
// picks option n, only if the tab still asks exactly that question.
//
// mode "write" (default): the strokes are handwriting, transcribed to text.
// mode "draw": the strokes are a drawing; it is saved as SVG, JSON and PNG
// (see diagram.go) and the agent is told where, so it can read the vectors.
// A reply's pictures (images.go) come once the turn is done.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"remarkabit/link/internal/tabs"
	"remarkabit/link/internal/wire"
)

var chatDir = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "remarkabit", "chat")
}()

func (b *bridge) handleApp(c *wire.Conn, m wire.Msg) {
	reply := wire.Msg{Type: m.Type, ID: m.ID, OK: true}
	data, err := b.safeAppCall(m.Type, m.Data)
	if err != nil {
		reply.OK, reply.Error = false, err.Error()
		log.Printf("%s: %v", m.Type, err)
	} else {
		reply.Data, _ = json.Marshal(data)
	}
	if err := c.Send(reply); err != nil {
		log.Printf("%s: reply: %v", m.Type, err)
	}
}

func (b *bridge) appCall(kind string, raw json.RawMessage) (any, error) {
	if strings.HasPrefix(kind, "app.diagram.") {
		return b.diagramCall(kind, raw)
	}
	if strings.HasPrefix(kind, "app.review.") {
		return reviewCall(kind, raw)
	}
	switch kind {
	case "app.chat.tabs":
		all, err := tabs.List()
		if err != nil {
			return nil, err
		}
		out := []tabs.Tab{}
		for _, t := range all {
			if t.Claude {
				out = append(out, t)
			}
		}
		return map[string]any{"tabs": out}, nil

	case "app.chat.send":
		var req chatSendReq
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		v, err := once("chat.send", req.Rid, func() (any, error) { return chatSend(req) })
		var ns *notSent
		if req.Refusals && errors.As(err, &ns) {
			if req.Tab == "" { // not for every try of a waiting message
				log.Printf("chat: not sent to %s (%s): %v", req.Target, ns.Code, ns.err)
			}
			return ns, nil
		}
		return v, err

	case "app.chat.reply":
		var req struct {
			Target string `json:"target"`
			Sent   string `json:"sent"`
			Since  int64  `json:"since"` // unix ms, from chat.send
			Wait   int    `json:"wait"`  // seconds to wait for news (long poll)
			Have   string `json:"have"`  // reply text the app already shows
			Asked  string `json:"asked"` // the question the app already shows, if any
			Whole  bool   `json:"whole"` // the app shows a question in full however long, and answers by id
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if err := checkTarget(req.Target); err != nil {
			return nil, err
		}
		wait := time.Duration(min(max(req.Wait, 0), 40)) * time.Second
		end := time.Now().Add(wait)
		for {
			r, err := tabs.LatestReply(req.Target, req.Sent, time.UnixMilli(req.Since))
			if err != nil {
				return nil, err
			}
			q := shownQuestion(req.Target, r.Question, req.Whole)
			asked := ""
			if q != nil {
				asked = q.Text
			}
			text, diag := diagramReply(req.Target, req.Sent, req.Since, r.State, r.Text)
			// News: done, new text (empty text is never news: an app keeps
			// showing the text it has, and answering at once would loop),
			// a different question, or the wait is over.
			if r.State == "done" || text != "" && text != req.Have || asked != req.Asked || !time.Now().Before(end) {
				out := map[string]any{"state": r.State, "text": text, "pictures": []picture{}}
				if q != nil {
					out["question"] = q
				}
				if diag != nil {
					out["diagram"] = diag
				}
				if r.State == "done" {
					out["pictures"] = picturesFor(text, r.Files, r.Cwd)
				}
				return out, nil
			}
			time.Sleep(700 * time.Millisecond)
		}

	case "app.chat.answer":
		var req struct {
			Target   string `json:"target"`
			N        int    `json:"n"`
			Question string `json:"question"` // its text (apps that do not send id)
			ID       string `json:"id"`       // the question's id, as chat.reply gave it
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if err := checkTarget(req.Target); err != nil {
			return nil, err
		}
		id := req.ID
		if id == "" {
			// An app that answers by text: only a question it was shown in
			// full (shownQuestion), matched by that text, and still the same
			// question (id) when Answer looks again.
			sq, ok := servedQuestion(req.Target)
			if !ok || sq.Text != req.Question {
				return nil, errors.New("the tab is asking something else now; look again")
			}
			id = sq.ID
		}
		if err := tabs.Answer(req.Target, req.N, id); err != nil {
			return nil, err
		}
		log.Printf("chat: answered %d to question %s in %s", req.N, id, req.Target)
		return map[string]any{}, nil

	case "app.chat.image":
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return pictures.get(req.ID)
	}
	return nil, fmt.Errorf("unknown app call %q", kind)
}

// errNoTab: the target is not a Claude Code tab that exists right now.
var errNoTab = errors.New("no Claude tab")

// Only Claude Code tabs that exist right now can be written to.
func checkTarget(target string) error {
	_, err := findTab(target)
	return err
}

func findTab(target string) (tabs.Tab, error) {
	all, err := tabs.List()
	if err != nil {
		return tabs.Tab{}, err
	}
	for _, t := range all {
		if t.Target == target && t.Claude {
			return t, nil
		}
	}
	return tabs.Tab{}, fmt.Errorf("%w %q", errNoTab, target)
}

// checkStrokes: at least one point, every number finite and on (or near) the
// tablet's screen, at most 20000 points. render needs this.
func checkStrokes(strokes [][]float64) error {
	n := 0
	for _, s := range strokes {
		if len(s)%2 != 0 {
			return errors.New("a stroke has an odd number of coordinates")
		}
		for _, v := range s {
			if math.IsNaN(v) || v < -5000 || v > 10000 {
				return errors.New("a stroke is off the screen")
			}
		}
		n += len(s) / 2
	}
	if n == 0 {
		return errors.New("nothing written")
	}
	if n > 20000 {
		return errors.New("too many points")
	}
	return nil
}

// render draws the strokes as black lines on white, cropped to the writing
// with a margin and scaled to at most 1600 px wide and 4000 px high. Strokes
// must pass checkStrokes.
func render(strokes [][]float64) image.Image {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, s := range strokes {
		for i := 0; i+1 < len(s); i += 2 {
			minX, maxX = math.Min(minX, s[i]), math.Max(maxX, s[i])
			minY, maxY = math.Min(minY, s[i+1]), math.Max(maxY, s[i+1])
		}
	}
	const margin = 40.0
	scale := 1.0
	if w := maxX - minX + 2*margin; w > 1600 {
		scale = 1600 / w
	}
	if h := maxY - minY + 2*margin; h*scale > 4000 {
		scale = 4000 / h
	}
	W := int((maxX-minX+2*margin)*scale) + 1
	H := int((maxY-minY+2*margin)*scale) + 1
	img := image.NewGray(image.Rect(0, 0, W, H))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	r := math.Max(2, 3.5*scale)
	dot := func(cx, cy float64) {
		for y := int(cy - r); y <= int(cy+r); y++ {
			for x := int(cx - r); x <= int(cx+r); x++ {
				if (float64(x)-cx)*(float64(x)-cx)+(float64(y)-cy)*(float64(y)-cy) <= r*r {
					img.SetGray(x, y, color.Gray{0})
				}
			}
		}
	}
	tr := func(x, y float64) (float64, float64) { return (x - minX + margin) * scale, (y - minY + margin) * scale }
	for _, s := range strokes {
		for i := 0; i+1 < len(s); i += 2 {
			x1, y1 := tr(s[i], s[i+1])
			x0, y0 := x1, y1
			if i >= 2 {
				x0, y0 = tr(s[i-2], s[i-1])
			}
			n := int(math.Hypot(x1-x0, y1-y0)/(r/2)) + 1
			for k := 0; k <= n; k++ {
				f := float64(k) / float64(n)
				dot(x0+(x1-x0)*f, y0+(y1-y0)*f)
			}
		}
	}
	return img
}

// The bridge runs as a systemd user service, whose PATH may not include ~/.local/bin.
func claudeBin() string {
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin", "claude")
}

const transcribePrompt = `The image file %s shows handwriting written with a pen on a tablet: a short message meant for a coding assistant. Transcribe it exactly. Keep the writer's words, spelling of names and punctuation; join the lines into normal sentences. If a word is unclear, give your best reading. Reply with only the transcribed text, nothing else.`

// transcribeArgs runs the Claude that reads the handwriting with the least
// it needs: the Read tool only (--tools, not --allowedTools, which only
// pre-approves and leaves the user's own allow rules, such as python3 or ssh,
// in force), no user, project or local settings, file tools confined to the
// working directory (the chat folder, where the image is), no MCP servers, and
// no CLAUDE.md, hooks, plugins or skills.
// Every Claude that reads ink (pen chat, the review sheet's marks) uses it.
func inkArgs(prompt, path string) []string {
	return []string{"-p", "--model", "sonnet",
		"--tools", "Read", "--restricted", "--strict-mcp-config", "--safe-mode",
		"--", fmt.Sprintf(prompt, path)}
}

func transcribeArgs(path string) []string { return inkArgs(transcribePrompt, path) }

func transcribe(strokes [][]float64) (string, error) {
	return askAboutInk(strokes, transcribePrompt)
}

// askAboutInk saves the strokes as a picture in chatDir and asks Claude about
// it. prompt has one %s, for the picture's path.
func askAboutInk(strokes [][]float64, prompt string) (string, error) {
	if err := checkStrokes(strokes); err != nil {
		return "", err
	}
	if err := os.MkdirAll(chatDir, 0o700); err != nil {
		return "", err
	}
	// newID: several marks may be read at the same moment.
	path := filepath.Join(chatDir, time.Now().Format("20060102-150405.000")+"-"+newID()+".png")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	if err := png.Encode(f, render(strokes)); err != nil {
		f.Close()
		return "", err
	}
	f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, claudeBin(), inkArgs(prompt, path)...)
	cmd.Dir = chatDir
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("reading the ink failed: %v: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("reading the ink failed: %v", err)
	}
	text := strings.TrimSpace(string(out))
	log.Printf("chat: %s -> %q", filepath.Base(path), text)
	return text, nil
}

// The question each tab was last shown with, for apps that answer by text.
var (
	servedMu sync.Mutex
	served   = map[string]tabs.Question{}
)

const tooLong = "The tab is asking a question that is too long to show here in full. Answer it on the PC."

// shownQuestion is what the app may show of q. An app that does not show
// questions in full (whole false) gets q only if its question card shows all
// of it (q.Fits); otherwise a notice with no choices. What was shown is
// remembered for chat.answer.
func shownQuestion(target string, q *tabs.Question, whole bool) *tabs.Question {
	servedMu.Lock()
	defer servedMu.Unlock()
	if q == nil {
		delete(served, target)
		return nil
	}
	if whole && q.Whole || !whole && q.Fits() {
		served[target] = *q
		return q
	}
	delete(served, target)
	return &tabs.Question{Text: tooLong, Options: []tabs.Option{}}
}

func servedQuestion(target string) (tabs.Question, bool) {
	servedMu.Lock()
	defer servedMu.Unlock()
	q, ok := served[target]
	return q, ok
}

type chatSendReq struct {
	Target  string      `json:"target"`
	Strokes [][]float64 `json:"strokes"`
	Text    string      `json:"text"` // already text (a retry of a send that was read but not typed, or tests)
	Mode    string      `json:"mode"` // "write" (default) or "draw"
	Size    []float64   `json:"size"` // the drawing area, w and h (draw mode)
	Rid     string      `json:"rid"`  // the app's id for this send: a retry gets the first result
	// Tab, if given, must still be the tab's name: a message that waited must
	// not land in another tab that got the same window id (tmux reuses them).
	Tab string `json:"tab"`
	// Refusals: the app understands notSent answers. Older apps take any ok
	// answer as sent, so they keep getting an error.
	Refusals bool `json:"refusals"`
}

// notSent is a send that failed before Enter was pressed, as the app gets it:
// why (Code, for the app's own plain words), and what was read, so that a
// retry need not read the handwriting again.
type notSent struct {
	Code  string `json:"notSent"`
	Why   string `json:"error"`
	Tab   string `json:"tab"` // the tab's name now
	Text  string `json:"text"`
	Shown string `json:"shown"`
	err   error
}

func (n *notSent) Error() string { return n.Why }
func (n *notSent) Unwrap() error { return n.err }

// sendCode names the reasons a send was refused; "" for any other error (the
// app cannot tell then whether it was sent).
func sendCode(err error) string {
	for _, c := range []struct {
		err  error
		code string
	}{
		{tabs.ErrBusy, "busy"},         // the agent is working
		{tabs.ErrDraft, "draft"},       // unsent text in the tab's input box
		{tabs.ErrPrompt, "prompt"},     // the tab shows a menu or question
		{tabs.ErrNotReady, "notready"}, // no empty input box on the screen
		{tabs.ErrChanged, "changed"},   // the screen changed while typing
		{tabs.ErrCommand, "command"},   // starts with / ! #
		{tabs.ErrNotClaude, "gone"},
		{errNoTab, "gone"},
		{errUnread, "unread"}, // the handwriting could not be read
	} {
		if errors.Is(err, c.err) {
			return c.code
		}
	}
	return ""
}

var errUnread = errors.New("could not read the writing")

// chatSend is chat.send: handwriting (read on this PC), a drawing, or text,
// typed into the tab. An error with a sendCode comes as a *notSent.
func chatSend(req chatSendReq) (any, error) {
	var tab tabs.Tab
	text, shown := "", ""
	refused := func(err error) error {
		code := sendCode(err)
		if code == "" {
			return err
		}
		return &notSent{Code: code, Why: err.Error(), Tab: tab.Name, Text: text, Shown: shown, err: err}
	}
	tab, err := findTab(req.Target)
	if err != nil {
		return nil, refused(err)
	}
	if req.Tab != "" && req.Tab != tab.Name {
		return nil, refused(fmt.Errorf("%w %q named %q any more", errNoTab, req.Target, req.Tab))
	}
	if text, shown, err = chatText(req); err != nil {
		return nil, refused(err)
	}
	since, err := tabs.Send(req.Target, text)
	if err != nil {
		return nil, refused(err)
	}
	log.Printf("chat: sent %d characters to %s", len(text), req.Target)
	return map[string]any{"text": text, "shown": shown, "since": since.UnixMilli()}, nil
}

// chatText is what to type for a send, and how the app shows it.
func chatText(req chatSendReq) (text, shown string, err error) {
	text = strings.TrimSpace(req.Text)
	if req.Mode == "draw" {
		if len(req.Strokes) == 0 {
			return "", "", errors.New("nothing drawn")
		}
		d, err := saveDrawing(req.Strokes, req.Size)
		if err != nil {
			return "", "", err
		}
		shown = fmt.Sprintf("(a drawing, %d strokes)", len(req.Strokes))
		if text != "" { // a note with the drawing
			return text + "\n\n" + d.prompt(), text + " " + shown, nil
		}
		return d.prompt(), shown, nil
	}
	if text == "" {
		if len(req.Strokes) == 0 {
			return "", "", errors.New("nothing written")
		}
		if text, err = transcribe(req.Strokes); err != nil {
			return "", "", fmt.Errorf("%w: %v", errUnread, err)
		}
		if text == "" {
			return "", "", errUnread
		}
	}
	return text, text, nil
}

// safeAppCall is appCall, with a panic turned into an error for that call
// instead of taking the bridge down.
func (b *bridge) safeAppCall(kind string, raw json.RawMessage) (data any, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("%s: panic: %v", kind, p)
			data, err = nil, fmt.Errorf("the PC failed on this call (%v)", p)
		}
	}()
	return b.appCall(kind, raw)
}
