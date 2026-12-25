package main

// Local API for apps on the tablet: an AppLoad app's QML calls
// http://127.0.0.1:8896/<call> with XMLHttpRequest, and the agent forwards it
// over the encrypted link to the PC's bridge as message type "app.<call>".
// Only loopback, only POST, only calls named in appCalls.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"remarkabit/link/internal/wire"
)

var appCalls = map[string]time.Duration{
	"chat.tabs":    20 * time.Second,
	"chat.send":    150 * time.Second, // handwriting -> text can take a while
	"chat.reply":   90 * time.Second,  // long poll, and converting the reply's pictures
	"chat.image":   30 * time.Second,
	"chat.answer":  20 * time.Second,
	"diagram.get":  60 * time.Second, // long poll, up to 40 s
	"diagram.edit": 20 * time.Second,
	"diagram.new":  20 * time.Second,
	"diagram.undo": 20 * time.Second,
	"diagram.ask":  150 * time.Second, // handwriting -> text, then the picture
	"review.list":  20 * time.Second,
	"review.get":   20 * time.Second,
	"review.read":  150 * time.Second, // one finding's ink; a note is read by Claude
	"review.send":  20 * time.Second,
}

var (
	linkMu sync.Mutex
	link   *wire.Conn
	calls  wire.Calls
)

func setLink(c *wire.Conn) { linkMu.Lock(); link = c; linkMu.Unlock() }

func currentLink() *wire.Conn { linkMu.Lock(); defer linkMu.Unlock(); return link }

func serveApps(addr string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/pen", servePen)       // the pen straight from the digitizer (penstream.go)
	mux.HandleFunc("/inklog", serveInkLog) // raw pen and touch events, for evidence
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		answer := func(code int, v any) { w.WriteHeader(code); json.NewEncoder(w).Encode(v) }
		name := strings.TrimPrefix(r.URL.Path, "/")
		timeout, ok := appCalls[name]
		if r.Method == http.MethodGet && name == "health" {
			answer(200, map[string]any{"ok": true, "linked": currentLink() != nil})
			return
		}
		if !ok || r.Method != http.MethodPost {
			answer(404, map[string]any{"ok": false, "error": "no such call"})
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil || (len(body) > 0 && !json.Valid(body)) {
			answer(400, map[string]any{"ok": false, "error": "body must be JSON"})
			return
		}
		c := currentLink()
		if c == nil {
			answer(503, map[string]any{"ok": false, "error": "not connected to the PC"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		if len(body) == 0 {
			body = []byte("{}")
		}
		rep, err := calls.Call(ctx, c, wire.Msg{Type: "app." + name, Data: body})
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				err = errors.New("the PC took too long to answer")
			}
			answer(504, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if !rep.OK {
			answer(200, map[string]any{"ok": false, "error": rep.Error})
			return
		}
		answer(200, map[string]any{"ok": true, "data": rep.Data})
	})
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("app API on http://%s", addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Printf("app API: %v", err)
	}
}
