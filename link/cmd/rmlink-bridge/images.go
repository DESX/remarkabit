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
	"errors"
	"fmt"
	"image/png"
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

// add converts path (if not done already) and returns its picture.
func (ps *pictureStore) add(path string) (picture, error) {
	st, err := os.Stat(path)
	if err != nil {
		return picture{}, err
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d", path, st.Size(), st.ModTime().UnixNano())))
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
		if err := convertPicture(path, out); err != nil {
			return picture{}, err
		}
	}
	ps.mu.Lock()
	ps.ids[id] = out
	ps.mu.Unlock()
	return pic, nil
}

// convertPicture writes path as a greyscale 8-bit PNG on white that fits the
// tablet's screen (app coordinates, 1540 x 1900 at most).
func convertPicture(path, out string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	in := path + "[0]" // first frame of a GIF or WebP animation
	args := []string{}
	if strings.EqualFold(filepath.Ext(path), ".svg") {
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
		return fmt.Errorf("converting %s: %v: %s", filepath.Base(path), err, strings.TrimSpace(stderr.String()))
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
