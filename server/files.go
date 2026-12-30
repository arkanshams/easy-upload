package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

const maxText = 5 << 20

var errBadPath = errors.New("bad path")

// cleanPath checks a slash-separated path relative to the managed folder.
// os.Root is the real barrier against escaping; this keeps names sane and hides sysDir.
func cleanPath(p string) (string, error) {
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return ".", nil
	}
	if !fs.ValidPath(p) || strings.ContainsAny(p, "\\\x00") || !utf8.ValidString(p) {
		return "", errBadPath
	}
	for i, part := range strings.Split(p, "/") {
		if len(part) > 255 || (i == 0 && strings.EqualFold(strings.TrimRight(part, ". "), sysDir)) {
			return "", errBadPath
		}
	}
	return p, nil
}

// cleanItem is cleanPath for things that can be moved or deleted: not the root itself.
func cleanItem(p string) (string, error) {
	c, err := cleanPath(p)
	if err == nil && c == "." {
		err = errBadPath
	}
	return c, err
}

func cleanName(n string) (string, error) {
	if strings.Contains(n, "/") {
		return "", errBadPath
	}
	return cleanItem(n)
}

func cleanAll(ps []string) ([]string, error) {
	if len(ps) == 0 {
		return nil, errBadPath
	}
	out := make([]string, len(ps))
	for i, p := range ps {
		c, err := cleanItem(p)
		if err != nil {
			return nil, err
		}
		out[i] = c
	}
	return out, nil
}

func inside(child, parent string) bool {
	return parent == "." || child == parent || strings.HasPrefix(child, parent+"/")
}

type entry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	Link  bool   `json:"link,omitempty"`
}

func (a *app) entryFor(p string, info fs.FileInfo) entry {
	e := entry{Name: path.Base(p), Path: p, Dir: info.IsDir(), Size: info.Size(), MTime: info.ModTime().UnixMilli()}
	if info.Mode()&fs.ModeSymlink != 0 {
		e.Link = true
		if st, err := a.root.Stat(p); err == nil {
			e.Dir, e.Size = st.IsDir(), st.Size()
		}
	}
	if e.Dir {
		e.Size = 0
	}
	return e
}

func (a *app) readDir(p string) ([]fs.DirEntry, error) {
	d, err := a.root.Open(p)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.ReadDir(-1)
}

func (a *app) list(w http.ResponseWriter, r *http.Request) {
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		serverError(w, err)
		return
	}
	des, err := a.readDir(p)
	if err != nil {
		serverError(w, err)
		return
	}
	out := make([]entry, 0, len(des))
	for _, de := range des {
		if p == "." && de.Name() == sysDir {
			continue
		}
		if info, err := de.Info(); err == nil {
			out = append(out, a.entryFor(path.Join(p, de.Name()), info))
		}
	}
	writeJSON(w, map[string]any{"entries": out})
}

func (a *app) search(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	out := []entry{}
	if q != "" {
		deadline := time.Now().Add(5 * time.Second)
		_ = fs.WalkDir(a.root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
			if p == sysDir {
				return fs.SkipDir
			}
			if r.Context().Err() != nil || len(out) >= 100 || time.Now().After(deadline) {
				return fs.SkipAll
			}
			if err != nil || p == "." {
				return nil
			}
			if strings.Contains(strings.ToLower(d.Name()), q) {
				if info, err := d.Info(); err == nil {
					out = append(out, a.entryFor(p, info))
				}
			}
			return nil
		})
	}
	writeJSON(w, map[string]any{"entries": out})
}

func disposition(kind, name string) string {
	return kind + "; filename*=UTF-8''" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

// inlineTypes are the only types a browser may render; everything else is text or a download.
var inlineTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon", ".svg": "image/svg+xml",
	".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/mp4", ".m4v": "video/mp4",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".m4a": "audio/mp4", ".flac": "audio/flac",
	".pdf": "application/pdf",
}

func (a *app) sendFile(w http.ResponseWriter, r *http.Request, p string, download bool) error {
	f, err := a.root.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errBadPath
	}
	h := w.Header()
	ext := strings.ToLower(path.Ext(p))
	ctype, inline := inlineTypes[ext]
	if inline && !download {
		h.Set("Content-Disposition", disposition("inline", path.Base(p)))
	} else {
		if ctype = mime.TypeByExtension(ext); ctype == "" {
			ctype = "application/octet-stream"
		}
		h.Set("Content-Disposition", disposition("attachment", path.Base(p)))
	}
	h.Set("Content-Type", ctype)
	if ctype == "application/pdf" { // Chrome's PDF viewer does not start inside a sandbox
		h.Set("Content-Security-Policy", "default-src 'none'; object-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'")
	} else {
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:; media-src 'self'; frame-ancestors 'self'")
	}
	h.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, path.Base(p), st.ModTime(), f)
	return nil
}

func (a *app) raw(w http.ResponseWriter, r *http.Request) {
	p, err := cleanItem(r.URL.Query().Get("path"))
	if err == nil {
		err = a.sendFile(w, r, p, r.URL.Query().Get("download") != "")
	}
	if err != nil {
		serverError(w, err)
	}
}

func version(st fs.FileInfo) string { return fmt.Sprintf("%x-%x", st.ModTime().UnixNano(), st.Size()) }

func (a *app) readText(w http.ResponseWriter, r *http.Request) {
	p, err := cleanItem(r.URL.Query().Get("path"))
	if err != nil {
		serverError(w, err)
		return
	}
	f, err := a.root.Open(p)
	if err != nil {
		serverError(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		serverError(w, errors.Join(err, errBadPath))
		return
	}
	if st.Size() > maxText {
		fail(w, 415, "too_big", "This file is over 5 MB. Download it to edit it.")
		return
	}
	b, err := io.ReadAll(io.LimitReader(f, maxText+1))
	if err != nil {
		serverError(w, err)
		return
	}
	if !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
		fail(w, 415, "binary", "This is not a text file, so there is no preview.")
		return
	}
	writeJSON(w, map[string]any{"content": string(b), "version": version(st)})
}

func (a *app) writeText(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path, Content, Version string
		Create                 bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	p, err := cleanItem(in.Path)
	if err != nil {
		serverError(w, err)
		return
	}
	a.place.Lock()
	defer a.place.Unlock()
	mode := fs.FileMode(0o644)
	target := p
	if in.Create {
		if _, err := a.root.Lstat(p); err == nil {
			serverError(w, fs.ErrExist)
			return
		}
	} else {
		st, err := a.root.Stat(p)
		if err != nil {
			serverError(w, err)
			return
		}
		if in.Version != "" && version(st) != in.Version {
			fail(w, 409, "changed", "This file changed on the server after you opened it.")
			return
		}
		mode = st.Mode().Perm()
	}
	li, lerr := a.root.Lstat(p)
	if lerr == nil && li.Mode()&fs.ModeSymlink != 0 { // write through a link rather than replacing it
		err = a.root.WriteFile(p, []byte(in.Content), mode)
	} else {
		tmp := uploadDir + "/edit-" + shortID()
		if err = a.root.WriteFile(tmp, []byte(in.Content), 0o600); err == nil {
			if err = a.root.Chmod(tmp, mode); err == nil {
				err = a.root.Rename(tmp, target)
			}
		}
		if err != nil {
			_ = a.root.Remove(tmp)
		}
	}
	if err != nil {
		serverError(w, err)
		return
	}
	st, err := a.root.Stat(p)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"version": version(st), "path": p})
}

func shortID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *app) mkdir(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path    string
		Parents bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	p, err := cleanItem(in.Path)
	if err == nil {
		if in.Parents {
			err = a.root.MkdirAll(p, 0o755)
		} else {
			err = a.root.Mkdir(p, 0o755)
		}
	}
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]string{"path": p})
}

func (a *app) rename(w http.ResponseWriter, r *http.Request) {
	var in struct{ Path, Name string }
	if !readJSON(w, r, &in) {
		return
	}
	p, err := cleanItem(in.Path)
	if err != nil {
		serverError(w, err)
		return
	}
	n, err := cleanName(in.Name)
	if err != nil {
		serverError(w, err)
		return
	}
	dst, err := cleanItem(path.Join(path.Dir(p), n))
	if err != nil {
		serverError(w, err)
		return
	}
	a.place.Lock()
	defer a.place.Unlock()
	src, err := a.root.Lstat(p)
	if err != nil {
		serverError(w, err)
		return
	}
	// SameFile allows a change of letter case on case-insensitive disks.
	if st, e := a.root.Lstat(dst); e == nil && !os.SameFile(st, src) {
		serverError(w, fs.ErrExist)
		return
	}
	if err := a.root.Rename(p, dst); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]string{"path": dst})
}

// freeName returns p, or "name (2).ext" and so on when p is taken. Call with a.place held.
func (a *app) freeName(p string) string {
	if _, err := a.root.Lstat(p); err != nil {
		return p
	}
	dir, base := path.Split(p)
	ext := path.Ext(base)
	if ext == base {
		ext = ""
	}
	stem := strings.TrimSuffix(base, ext)
	if strings.HasSuffix(stem, ".tar") {
		stem, ext = strings.TrimSuffix(stem, ".tar"), ".tar"+ext
	}
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s%s (%d)%s", dir, stem, i, ext)
		if _, err := a.root.Lstat(c); err != nil {
			return c
		}
	}
}

// resolve applies a conflict choice to dst. Call with a.place held.
// Replacing puts the old item in the trash, so it can be brought back.
func (a *app) resolve(dst, conflict string) (target string, skip bool, err error) {
	if _, e := a.root.Lstat(dst); e != nil {
		return dst, false, nil
	}
	switch conflict {
	case "skip":
		return dst, true, nil
	case "keep":
		return a.freeName(dst), false, nil
	case "replace":
		_, err = a.toTrash(dst)
		return dst, false, err
	}
	return dst, false, fs.ErrExist
}

type transfer struct {
	Items    []string
	Dest     string
	Conflict string
}

func (a *app) readTransfer(w http.ResponseWriter, r *http.Request) (t transfer, ok bool) {
	if !readJSON(w, r, &t) {
		return t, false
	}
	var err error
	if t.Items, err = cleanAll(t.Items); err == nil {
		t.Dest, err = cleanPath(t.Dest)
	}
	if err != nil {
		serverError(w, err)
		return t, false
	}
	for _, it := range t.Items {
		if inside(t.Dest, it) {
			fail(w, 400, "into_itself", "A folder cannot go inside itself.")
			return t, false
		}
	}
	if st, err := a.root.Stat(t.Dest); err != nil || !st.IsDir() {
		serverError(w, errors.Join(err, errBadPath))
		return t, false
	}
	return t, true
}

func (a *app) move(w http.ResponseWriter, r *http.Request) {
	t, ok := a.readTransfer(w, r)
	if !ok {
		return
	}
	a.place.Lock()
	defer a.place.Unlock()
	if t.Conflict == "" { // check everything first so an "ask" never leaves a half-done move
		for _, it := range t.Items {
			dst := path.Join(t.Dest, path.Base(it))
			if _, err := a.root.Lstat(dst); err == nil && dst != it {
				serverError(w, fs.ErrExist)
				return
			}
		}
	}
	for _, it := range t.Items {
		dst := path.Join(t.Dest, path.Base(it))
		if dst == it {
			continue
		}
		if _, err := a.root.Lstat(it); err != nil {
			serverError(w, err)
			return
		}
		dst, skip, err := a.resolve(dst, t.Conflict)
		if skip {
			continue
		}
		if err == nil {
			err = a.root.Rename(it, dst)
		}
		if err != nil {
			serverError(w, err)
			return
		}
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) copy(w http.ResponseWriter, r *http.Request) {
	t, ok := a.readTransfer(w, r)
	if !ok {
		return
	}
	for _, it := range t.Items {
		// Copy aside first, then place it in one rename.
		tmp := uploadDir + "/copy-" + shortID()
		err := a.copyTree(it, tmp)
		if err == nil {
			a.place.Lock()
			err = a.root.Rename(tmp, a.freeName(path.Join(t.Dest, path.Base(it))))
			a.place.Unlock()
		}
		if err != nil {
			_ = a.root.RemoveAll(tmp)
			serverError(w, err)
			return
		}
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) copyTree(src, dst string) error {
	return a.walk(src, func(p, rel string, info fs.FileInfo) error {
		target := path.Join(dst, rel)
		if info.IsDir() {
			return a.root.Mkdir(target, info.Mode().Perm()|0o700)
		}
		return a.copyFile(p, target, info.Mode().Perm())
	})
}

func (a *app) copyFile(src, dst string, mode fs.FileMode) (err error) {
	in, err := a.root.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := a.root.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer closeWith(out, &err)
	_, err = io.Copy(out, in)
	return err
}

// walk visits folders and regular files under src. Links and devices are left out.
func (a *app) walk(src string, fn func(p, rel string, info fs.FileInfo) error) error {
	return fs.WalkDir(a.root.FS(), src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return fn(p, strings.TrimPrefix(strings.TrimPrefix(p, src), "/"), info)
	})
}
