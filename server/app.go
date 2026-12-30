package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed all:dist
var distFS embed.FS

// sysDir holds the trash and unfinished uploads. It lives in the home folder so that most
// moves are plain renames on one disk. The API never exposes it.
const (
	sysDir    = ".barandaz"
	trashLife = 30 * 24 * time.Hour
	partLife  = 7 * 24 * time.Hour
)

type app struct {
	root    *os.Root
	rootDir string
	homeDir string
	whole   bool // the managed folder is / (or a local test pretends it is); only ever adds limits
	sys     string
	bin     string // trash
	uploads string
	data    string
	auth    *authStore

	place  sync.Mutex // held while choosing a free name and moving something into it
	upMu   sync.Mutex
	upLock map[string]*sync.Mutex

	shareMu sync.Mutex
	shares  map[string]share

	setMu    sync.Mutex
	settings settings
}

func newApp(rootDir, homeDir, data string) (*app, error) {
	if err := os.MkdirAll(data, 0o700); err != nil {
		return nil, err
	}
	if homeDir == "" {
		homeDir = rootDir
	}
	var err error
	for _, d := range []*string{&rootDir, &homeDir} { // links are compared by their real place
		if *d, err = filepath.Abs(*d); err == nil {
			*d, err = filepath.EvalSymlinks(*d)
		}
		if err != nil {
			return nil, err
		}
	}
	home, err := filepath.Rel(rootDir, homeDir)
	if err != nil || !filepath.IsLocal(home) {
		return nil, fmt.Errorf("%s is not inside %s", homeDir, rootDir)
	}
	home = filepath.ToSlash(home)
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, err
	}
	sys := path.Join(home, sysDir)
	for _, d := range []string{sys + "/trash", sys + "/uploads"} {
		if err := root.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	auth, err := newAuthStore(data)
	if err != nil {
		return nil, err
	}
	a := &app{root: root, rootDir: rootDir, homeDir: homeDir, whole: rootDir == "/" || os.Getenv("BARANDAZ_AS_SERVER") != "", sys: sys, bin: sys + "/trash", uploads: sys + "/uploads", data: data, auth: auth, upLock: map[string]*sync.Mutex{}, shares: map[string]share{}}
	if err := loadJSON(data, shareFile, &a.shares); err != nil {
		return nil, err
	}
	return a, a.loadSettings(home)
}

func (a *app) handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/me", a.me)
	api.HandleFunc("PUT /api/start", a.saveStart)
	api.HandleFunc("GET /api/list", a.list)
	api.HandleFunc("GET /api/search", a.search)
	api.HandleFunc("GET /api/raw", a.raw)
	api.HandleFunc("GET /api/zip", a.zipDownload)
	api.HandleFunc("GET /api/text", a.readText)
	api.HandleFunc("PUT /api/text", a.writeText)
	api.HandleFunc("POST /api/mkdir", a.mkdir)
	api.HandleFunc("POST /api/rename", a.rename)
	api.HandleFunc("POST /api/move", a.move)
	api.HandleFunc("POST /api/copy", a.copy)
	api.HandleFunc("POST /api/delete", a.trash)
	api.HandleFunc("POST /api/compress", a.compress)
	api.HandleFunc("POST /api/extract", a.extract)
	api.HandleFunc("GET /api/trash", a.trashList)
	api.HandleFunc("POST /api/trash/restore", a.trashRestore)
	api.HandleFunc("POST /api/trash/purge", a.trashPurge)
	api.HandleFunc("POST /api/uploads", a.uploadStart)
	api.HandleFunc("PATCH /api/uploads/{id}", a.uploadChunk)
	api.HandleFunc("DELETE /api/uploads/{id}", a.uploadCancel)
	api.HandleFunc("GET /api/shares", a.shareList)
	api.HandleFunc("POST /api/shares", a.shareCreate)
	api.HandleFunc("DELETE /api/shares/{token}", a.shareDelete)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", a.auth.login)
	mux.HandleFunc("POST /api/logout", a.auth.logout)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.auth.valid(r); !ok {
			fail(w, http.StatusUnauthorized, "signed_out", "You are signed out. Sign in to continue.")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		api.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /s/{token}", a.sharePage)
	mux.HandleFunc("GET /s/{token}/{name}", a.shareDownload)
	mux.HandleFunc("/", serveUI)

	// Refuses state-changing requests from any other origin, sibling subdomains included.
	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; media-src 'self'; frame-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'self'")
		guarded.ServeHTTP(w, r)
	})
}

func serveUI(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name != "" {
		if st, err := fs.Stat(distFS, "dist/"+name); err == nil && !st.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.ServeFileFS(w, r, distFS, "dist/"+name)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
	}
	b, err := distFS.ReadFile("dist/index.html")
	if err != nil {
		http.Error(w, "The interface was not built. Run the web build first.", 500)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
}

func (a *app) me(w http.ResponseWriter, r *http.Request) {
	acc, _ := a.auth.valid(r)
	free, total := diskSpace(a.homeDir)
	writeJSON(w, map[string]any{"username": acc.Username, "free": free, "total": total, "whole": a.whole, "start": a.startFolder()})
}

func (a *app) janitor(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		now := time.Now()
		a.auth.prune(now)
		a.pruneShares(now)
		a.pruneTrash(now)
		a.pruneUploads(now)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ---- small helpers ----

type apiError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(apiError{msg, code})
}

func serverError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fail(w, 404, "missing", "That file or folder is no longer there. Refresh the list.")
	case errors.Is(err, fs.ErrExist):
		fail(w, 409, "exists", "Something with that name is already there.")
	case errors.Is(err, fs.ErrPermission):
		fail(w, 403, "permission", "The server is not allowed to change this. Check the folder's owner.")
	case errors.Is(err, errProtected):
		fail(w, 403, "protected", "The server needs this folder where it is, so it cannot be moved, renamed or deleted.")
	case errors.Is(err, errSpecial):
		fail(w, 422, "special", "This is, or contains, a system pipe, socket or device. It was left as it is.")
	case errors.Is(err, errBadPath):
		fail(w, 400, "bad_path", "That name or path cannot be used.")
	default:
		log.Printf("error: %v", err)
		fail(w, 500, "server", "The server could not finish this. Details are in its log.")
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(v)
	if err != nil {
		fail(w, 400, "bad_request", "The request could not be read.")
	}
	return err == nil
}

func loadJSON(dir, name string, v any) error {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func saveJSON(dir, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, name+".*") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, name))
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

func closeWith(c io.Closer, err *error) {
	if e := c.Close(); *err == nil {
		*err = e
	}
}
