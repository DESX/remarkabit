package main

// Pictures in agent replies, for pen chat.
//
// A reply's pictures are the image files the agent wrote or edited during the
// turn, plus image files its text names (a Markdown image or a bare path).
// Each is converted on this PC to an e-ink friendly greyscale PNG and given an
// id; the tablet asks for a picture by id only (app.chat.image), never by
// path, so it cannot read anything the agent did not point at.
//
// Which files qualify: an image extension, a regular file of at most 25 MB
// after symlinks are resolved, under the home directory or /tmp, and not in a
// hidden directory (~/.ssh, ~/.config, ...) except ~/.cache/remarkabit.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type picture struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var imageExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true}

const maxPictureBytes = 25 << 20

var (
	mdImageRe = regexp.MustCompile(`!\[[^\]]*\]\(\s*<?([^)>\s]+)>?\s*\)`)
	pathRe    = regexp.MustCompile("(?:^|[\\s`'\"(\\[])((?:~|\\.{0,2})?/?[\\w.@%+-]+(?:/[\\w.@%+ -]*?)*\\.(?i:png|jpe?g|gif|webp|svg))(?:$|[\\s`'\")\\],.:;!?])")
)

// pictureFiles lists the reply's pictures: written files first, then names in
// the text, absolute, cleaned, each once.
func pictureFiles(text string, written []string, cwd string) []string {
	var cands []string
	cands = append(cands, written...)
	for _, m := range mdImageRe.FindAllStringSubmatch(text, -1) {
		cands = append(cands, m[1])
	}
	for _, m := range pathRe.FindAllStringSubmatch(text, -1) {
		cands = append(cands, m[1])
	}
	home, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var out []string
	for _, c := range cands {
		c = strings.TrimPrefix(c, "file://")
		if !imageExt[strings.ToLower(filepath.Ext(c))] {
			continue
		}
		switch {
		case strings.HasPrefix(c, "~/"):
			c = filepath.Join(home, c[2:])
		case !filepath.IsAbs(c):
			if cwd == "" {
				continue
			}
			c = filepath.Join(cwd, c)
		}
		c = filepath.Clean(c)
		if seen[c] {
			continue
		}
		seen[c] = true
		if allowedPicture(c, home) == nil {
			out = append(out, c)
		}
	}
	return out
}

func allowedPicture(path, home string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	st, err := os.Stat(real)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > maxPictureBytes {
		return errors.New("not a regular file of at most 25 MB")
	}
	if !imageExt[strings.ToLower(filepath.Ext(real))] {
		return errors.New("not an image")
	}
	var rel string
	switch {
	case home != "" && strings.HasPrefix(real, home+"/"):
		rel = strings.TrimPrefix(real, home+"/")
		if strings.HasPrefix(rel, ".cache/remarkabit/") {
			return nil
		}
	case strings.HasPrefix(real, "/tmp/"):
		rel = strings.TrimPrefix(real, "/tmp/")
	default:
		return errors.New("outside the home directory and /tmp")
	}
	for _, part := range strings.Split(filepath.Dir(rel), "/") {
		if strings.HasPrefix(part, ".") && part != "." {
			return errors.New("in a hidden directory")
		}
	}
	return nil
}

// pictureStore converts pictures once and remembers which ids it handed out.
type pictureStore struct {
	mu  sync.Mutex
	ids map[string]string // id -> converted PNG
}

var pictures = &pictureStore{ids: map[string]string{}}

// add converts path (if not done already) and returns its picture. The file
// is opened once, by its resolved path, re-checked, read into memory and
// checked by content (not by name); the conversion reads that copy only.
func (ps *pictureStore) add(path string) (picture, error) {
	home, _ := os.UserHomeDir()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return picture{}, err
	}
	if err := allowedPicture(real, home); err != nil {
		return picture{}, err
	}
	b, err := readLimited(real, maxPictureBytes)
	if err != nil {
		return picture{}, err
	}
	kind, err := pictureKind(b, filepath.Ext(real))
	if err != nil {
		return picture{}, fmt.Errorf("%s: %w", filepath.Base(real), err)
	}
	h := sha256.Sum256(b)
	id := hex.EncodeToString(h[:12])
	pic := picture{ID: id, Name: filepath.Base(path)}
	ps.mu.Lock()
	_, done := ps.ids[id]
	ps.mu.Unlock()
	if done {
		return pic, nil
	}
	dir := filepath.Join(chatDir, "pictures")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return picture{}, err
	}
	out := filepath.Join(dir, id+".png")
	if _, err := os.Stat(out); err != nil {
		src := filepath.Join(dir, id+".src")
		if err := os.WriteFile(src, b, 0o600); err != nil {
			return picture{}, err
		}
		err := convertPicture(kind, src, out)
		os.Remove(src)
		if err != nil {
			return picture{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
	}
	ps.mu.Lock()
	ps.ids[id] = out
	ps.mu.Unlock()
	return pic, nil
}

func readLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > max {
		return nil, errors.New("not a regular file of at most 25 MB")
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err == nil && int64(len(b)) > max {
		err = errors.New("larger than 25 MB")
	}
	return b, err
}

// pictureKind is the ImageMagick coder for b, from its content, which must
// agree with the file's extension. An SVG must be self-contained (svgSafe).
func pictureKind(b []byte, ext string) (string, error) {
	ext = strings.ToLower(ext)
	var kind string
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		kind = "png"
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		kind = "jpeg"
	case bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a")):
		kind = "gif"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		kind = "webp"
	case ext == ".svg":
		if err := svgSafe(b); err != nil {
			return "", err
		}
		return "msvg", nil
	default:
		return "", errors.New("not a PNG, JPEG, GIF, WebP or SVG image")
	}
	want := map[string]string{".png": "png", ".jpg": "jpeg", ".jpeg": "jpeg", ".gif": "gif", ".webp": "webp"}[ext]
	if want != kind {
		return "", fmt.Errorf("a %s image named %s", kind, ext)
	}
	return kind, nil
}

// svgSafe: b is an SVG document that refers to nothing outside itself: no
// DOCTYPE or entities, no processing instructions but the XML declaration, no
// href but to "#fragment", no url() but url(#fragment), no CSS @import, no
// script, foreignObject or XInclude.
func svgSafe(b []byte) error {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = true
	d.Entity = map[string]string{}
	root := ""
	inStyle := 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("not a well-formed SVG: %v", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return errors.New("SVG with a DOCTYPE or entity")
		case xml.ProcInst:
			if t.Target != "xml" {
				return errors.New("SVG with a processing instruction")
			}
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if root == "" {
				if name != "svg" {
					return errors.New("not an SVG")
				}
				root = name
			}
			switch name {
			case "script", "foreignobject", "include", "iframe", "object", "embed", "audio", "video", "feimage":
				return fmt.Errorf("SVG with <%s>", t.Name.Local)
			case "style":
				inStyle++
			}
			if strings.Contains(strings.ToLower(t.Name.Space), "xinclude") {
				return errors.New("SVG with XInclude")
			}
			for _, a := range t.Attr {
				an := strings.ToLower(a.Name.Local)
				v := strings.TrimSpace(a.Value)
				if an == "href" || an == "src" {
					if !strings.HasPrefix(v, "#") {
						return fmt.Errorf("SVG refers to %q", short(v))
					}
				}
				if err := cssSafe(v); err != nil {
					return err
				}
			}
		case xml.EndElement:
			if strings.EqualFold(t.Name.Local, "style") && inStyle > 0 {
				inStyle--
			}
		case xml.CharData:
			if inStyle > 0 {
				if err := cssSafe(string(t)); err != nil {
					return err
				}
			}
		}
	}
	if root == "" {
		return errors.New("not an SVG")
	}
	return nil
}

var urlRe = regexp.MustCompile(`(?i)url\(\s*['"]?([^'")\s]*)`)

func cssSafe(v string) error {
	if strings.Contains(strings.ToLower(v), "@import") {
		return errors.New("SVG style imports a file")
	}
	for _, m := range urlRe.FindAllStringSubmatch(v, -1) {
		if !strings.HasPrefix(m[1], "#") {
			return fmt.Errorf("SVG refers to %q", short(m[1]))
		}
	}
	return nil
}

func short(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// convertPicture writes the image in path (of ImageMagick coder kind, checked
// by pictureKind) as a greyscale 8-bit PNG on white that fits the tablet's
// screen (app coordinates, 1540 x 1900 at most). The coder is named
// explicitly, so ImageMagick never guesses from the name or content.
func convertPicture(kind, path, out string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	in := kind + ":" + path + "[0]" // first frame of a GIF or WebP animation
	args := []string{"-limit", "width", "16000", "-limit", "height", "16000", "-limit", "area", "128MP"}
	if kind == "msvg" {
		args = append(args, "-density", "144")
		in = "msvg:" + path // ImageMagick's own SVG reader: no external programs
	}
	args = append(args, in, "-background", "white", "-alpha", "remove", "-flatten",
		"-colorspace", "Gray", "-resize", "1540x1900>", "-depth", "8", "png:"+out+".part")
	cmd := exec.CommandContext(ctx, "convert", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		os.Remove(out + ".part")
		return fmt.Errorf("converting: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return os.Rename(out+".part", out)
}

// get returns a picture the store handed out, as base64 PNG with its size.
func (ps *pictureStore) get(id string) (map[string]any, error) {
	ps.mu.Lock()
	path, ok := ps.ids[id]
	ps.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("no picture %q", id)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return map[string]any{"png": base64.StdEncoding.EncodeToString(b), "w": cfg.Width, "h": cfg.Height}, nil
}

// picturesFor converts the reply's pictures; ones that fail are left out.
func picturesFor(text string, written []string, cwd string) []picture {
	out := []picture{}
	for _, f := range pictureFiles(text, written, cwd) {
		if p, err := pictures.add(f); err == nil {
			out = append(out, p)
		} else {
			log.Printf("chat: picture %s: %v", f, err)
		}
		if len(out) == 8 {
			break
		}
	}
	return out
}
