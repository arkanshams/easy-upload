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
		if real, err := a.follow(p); err == nil {
			if st, err := a.root.Stat(real); err == nil {
				e.Dir, e.Size = st.IsDir(), st.Size()
			}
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
	p, err := checkPath(r.URL.Query().Get("path"))
	if err != nil {
		serverError(w, err)
		return
	}
	real, err := a.cleanTarget(p)
	if err != nil {
		serverError(w, err)
		return
	}
	des, err := a.readDir(real)
	if err != nil {
		serverError(w, err)
		return
	}
	out := make([]entry, 0, len(des))
	for _, de := range des {
		if de.Name() == sysDir || (a.whole && real == "." && kernelDirs[de.Name()]) {
			continue
		}
		if info, err := de.Info(); err == nil {
			e := a.entryFor(path.Join(real, de.Name()), info)
			e.Path = path.Join(p, de.Name()) // the way the person came, links included
			out = append(out, e)
		}
	}
	writeJSON(w, map[string]any{"entries": out})
}

// search looks in the current folder first, then everywhere else, and says when it ran out of time.
func (a *app) search(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	near, err := a.cleanTarget(r.URL.Query().Get("path"))
	if err != nil {
		near = "."
	}
	out, partial := []entry{}, false
	deadline := time.Now().Add(5 * time.Second)
	visit := func(from, skip string) {
		_ = fs.WalkDir(a.root.FS(), from, func(p string, d fs.DirEntry, err error) error {
			if r.Context().Err() != nil || len(out) >= 100 || time.Now().After(deadline) {
				partial = true
				return fs.SkipAll
			}
			if d != nil && d.IsDir() && (p == skip || p == a.sys || (a.whole && kernelDirs[p])) {
				return fs.SkipDir
			}
			if err != nil || p == from {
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
	if q != "" {
		visit(near, "")
		if near != "." {
			visit(".", near)
		}
	}
	writeJSON(w, map[string]any{"entries": out, "partial": partial})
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
	f, st, err := a.openRegular(p)
	if err != nil {
		return err
	}
	defer f.Close()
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
	p, err := a.cleanTarget(r.URL.Query().Get("path"))
	if err == nil {
		err = a.sendFile(w, r, p, r.URL.Query().Get("download") != "")
	}
	if err != nil {
		serverError(w, err)
	}
}

func version(st fs.FileInfo) string { return fmt.Sprintf("%x-%x", st.ModTime().UnixNano(), st.Size()) }

func (a *app) readText(w http.ResponseWriter, r *http.Request) {
	p, err := a.cleanTarget(r.URL.Query().Get("path"))
	if err != nil {
		serverError(w, err)
		return
	}
	f, st, err := a.openRegular(p)
	if err != nil {
		serverError(w, err)
		return
	}
	defer f.Close()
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
	p, err := a.cleanItem(in.Path)
	if err != nil {
		serverError(w, err)
		return
	}
	a.place.Lock()
	defer a.place.Unlock()
	if in.Create {
		if _, err := a.root.Lstat(p); err == nil {
			serverError(w, fs.ErrExist)
			return
		}
		err = a.replaceFile(p, []byte(in.Content), nil)
	} else {
		var st fs.FileInfo
		if p, err = a.follow(p); err == nil { // an edited link stays a link
			st, err = a.root.Stat(p)
		}
		if err == nil && !st.Mode().IsRegular() {
			err = errSpecial
		}
		if err != nil {
			serverError(w, err)
			return
		}
		if in.Version != "" && version(st) != in.Version {
			fail(w, 409, "changed", "This file changed on the server after you opened it.")
			return
		}
		err = a.replaceFile(p, []byte(in.Content), st)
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

// replaceFile swaps in the new content in one step, so nothing ever reads half a file. The owner
// and permissions stay as they were; a new file (old is nil) gets the owner of its folder.
func (a *app) replaceFile(p string, content []byte, old fs.FileInfo) error {
	if old != nil && (hardLinks(old) > 1 || old.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0) {
		return a.root.WriteFile(p, content, 0o644) // a swap would break these apart
	}
	tmp := path.Join(path.Dir(p), ".tmp-"+shortID()) // same folder, so always the same disk
	err := a.root.WriteFile(tmp, content, 0o600)
	mode := fs.FileMode(0o644)
	if err == nil {
		if old != nil {
			mode = old.Mode().Perm()
			err = a.keepOwner(tmp, old)
		} else {
			err = a.adopt(tmp, path.Dir(p))
		}
	}
	if err == nil {
		err = a.root.Chmod(tmp, mode)
	}
	if err == nil {
		err = a.root.Rename(tmp, p)
	}
	if err != nil {
		_ = a.root.Remove(tmp)
	}
	return err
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
	p, err := a.cleanItem(in.Path)
	if err == nil {
		if in.Parents {
			err = a.makeDirs(p)
		} else {
			if err = a.root.Mkdir(p, 0o755); err == nil {
				err = a.adopt(p, path.Dir(p))
			}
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
	p, err := a.cleanItem(in.Path)
	if err != nil {
		serverError(w, err)
		return
	}
	n, err := cleanName(in.Name)
	if err != nil {
		serverError(w, err)
		return
	}
	if err := a.movable(p); err != nil {
		serverError(w, err)
		return
	}
	dst := path.Join(path.Dir(p), n)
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
		_, err = a.toTrash(dst) // refuses protected folders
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
	if t.Items, err = a.cleanAll(t.Items); err == nil {
		t.Dest, err = a.cleanTarget(t.Dest)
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
		if err := a.movable(it); err != nil {
			serverError(w, err)
			return
		}
		dst, skip, err := a.resolve(dst, t.Conflict)
		if skip {
			continue
		}
		if err == nil {
			err = a.moveTo(it, dst)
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
		tmp := a.uploads + "/copy-" + shortID()
		src, err := a.follow(it) // copying a link copies what it points to
		if err == nil {
			err = a.copyTree(src, tmp)
		}
		if err == nil {
			err = a.adopt(tmp, t.Dest)
		}
		if err == nil {
			a.place.Lock()
			err = a.moveTo(tmp, a.freeName(path.Join(t.Dest, path.Base(it))))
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
		if p == a.sys { // its own trash, and the very file being written
			return fs.SkipDir
		}
		if a.whole && kernelDirs[p] {
			return fs.SkipDir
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
