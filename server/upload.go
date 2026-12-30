package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strconv"
	"sync"
	"time"
)

const (
	maxChunk    = 16 << 20
	diskReserve = 512 << 20
)

type uploadMeta struct {
	Path     string `json:"path"` // full target path
	Size     int64  `json:"size"`
	MTime    int64  `json:"mtime"`
	Conflict string `json:"conflict"`
}

// uploadID is the same for the same file going to the same place, so an
// interrupted upload continues after a reload, or from another browser.
func uploadID(m uploadMeta) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d", m.Path, m.Size, m.MTime))
	return hex.EncodeToString(h[:16])
}

func (a *app) lockUpload(id string) func() {
	a.upMu.Lock()
	l := a.upLock[id]
	if l == nil {
		l = &sync.Mutex{}
		a.upLock[id] = l
	}
	a.upMu.Unlock()
	l.Lock()
	return l.Unlock
}

func (a *app) uploadStart(w http.ResponseWriter, r *http.Request) {
	var m uploadMeta
	if !readJSON(w, r, &m) {
		return
	}
	p, err := a.cleanItem(m.Path)
	if err != nil || m.Size < 0 {
		serverError(w, errBadPath)
		return
	}
	m.Path = p
	if st, err := a.root.Lstat(p); err == nil {
		switch m.Conflict {
		case "skip":
			writeJSON(w, map[string]any{"done": true, "skipped": true})
			return
		case "keep":
		case "replace":
			if st.IsDir() {
				fail(w, 409, "is_folder", "A folder with this name is already there.")
				return
			}
		default:
			fail(w, 409, "exists", "A file with this name is already there.")
			return
		}
	}
	id := uploadID(m)
	defer a.lockUpload(id)()
	part := a.uploads + "/" + id
	var offset int64
	if st, err := a.root.Stat(part); err == nil && st.Size() <= m.Size {
		offset = st.Size()
	}
	if free, total := diskSpace(a.homeDir); total > 0 && m.Size-offset > int64(free)-diskReserve {
		fail(w, http.StatusInsufficientStorage, "disk_full", "The server does not have enough free space for this file.")
		return
	}
	b, _ := json.Marshal(m)
	if err := a.root.WriteFile(part+".json", b, 0o600); err != nil {
		serverError(w, err)
		return
	}
	flags := os.O_CREATE | os.O_WRONLY
	if offset == 0 {
		flags |= os.O_TRUNC
	}
	f, err := a.root.OpenFile(part, flags, 0o644)
	if err != nil {
		serverError(w, err)
		return
	}
	_ = f.Close()
	a.finishOrReport(w, id, m, offset)
}

func (a *app) finishOrReport(w http.ResponseWriter, id string, m uploadMeta, offset int64) {
	if offset < m.Size {
		writeJSON(w, map[string]any{"id": id, "offset": offset})
		return
	}
	target, skipped, err := a.finishUpload(id, m)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"id": id, "offset": offset, "done": true, "skipped": skipped, "path": target})
}

func (a *app) finishUpload(id string, m uploadMeta) (string, bool, error) {
	part := a.uploads + "/" + id
	if err := a.makeDirs(path.Dir(m.Path)); err != nil {
		return "", false, err
	}
	a.place.Lock()
	defer a.place.Unlock()
	target, skip, err := a.resolve(m.Path, m.Conflict)
	if err != nil {
		return "", false, err
	}
	if !skip {
		if m.MTime > 0 {
			t := time.UnixMilli(m.MTime)
			_ = a.root.Chtimes(part, t, t)
		}
		if err := a.adopt(part, path.Dir(target)); err != nil {
			return "", false, err
		}
		if err := a.moveTo(part, target); err != nil {
			return "", false, err
		}
	}
	a.dropUpload(id)
	return target, skip, nil
}

func (a *app) dropUpload(id string) {
	_ = a.root.Remove(a.uploads + "/" + id)
	_ = a.root.Remove(a.uploads + "/" + id + ".json")
	a.upMu.Lock()
	delete(a.upLock, id)
	a.upMu.Unlock()
}

func (a *app) uploadChunk(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	at, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if !idPattern.MatchString(id) || err != nil {
		serverError(w, errBadPath)
		return
	}
	defer a.lockUpload(id)()
	part := a.uploads + "/" + id
	var m uploadMeta
	b, err := a.root.ReadFile(part + ".json")
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			fail(w, 404, "upload_gone", "This upload has expired. Start it again.")
			return
		}
		serverError(w, err)
		return
	}
	f, err := a.root.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		serverError(w, err)
		return
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		serverError(w, err)
		return
	}
	if st.Size() != at { // tell the client where to continue
		_ = f.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(409)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "offset", "error": "The upload continues from another point.", "offset": st.Size()})
		return
	}
	// Bytes that arrive before a dropped connection are kept: they are in order.
	limit := min(int64(maxChunk), m.Size-at)
	n, err := io.Copy(f, io.LimitReader(r.Body, limit))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		serverError(w, err)
		return
	}
	a.finishOrReport(w, id, m, at+n)
}

func (a *app) uploadCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		serverError(w, errBadPath)
		return
	}
	unlock := a.lockUpload(id)
	defer unlock()
	a.dropUpload(id)
	writeJSON(w, map[string]bool{"ok": true})
}
