package main

import (
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"time"
)

const shareFile = "shares.json"

type share struct {
	Token   string `json:"token"`
	Path    string `json:"path"`
	Dir     bool   `json:"dir"`
	Expires int64  `json:"expires"` // Unix ms, 0 = until removed
	Created int64  `json:"created"`
}

func (s share) live(now time.Time) bool { return s.Expires == 0 || now.UnixMilli() < s.Expires }

func (a *app) shareCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path  string
		Hours int
	}
	if !readJSON(w, r, &in) {
		return
	}
	p, err := a.cleanTarget(in.Path)
	if p == "." {
		err = errBadPath
	}
	var st fs.FileInfo
	if err == nil {
		st, err = a.root.Stat(p)
	}
	if err != nil || in.Hours < 0 || in.Hours > 24*365 {
		if err == nil {
			err = errBadPath
		}
		serverError(w, err)
		return
	}
	now := time.Now()
	s := share{Token: randomToken()[:32], Path: p, Dir: st.IsDir(), Created: now.UnixMilli()}
	if in.Hours > 0 {
		s.Expires = now.Add(time.Duration(in.Hours) * time.Hour).UnixMilli()
	}
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	a.shares[s.Token] = s
	if err := saveJSON(a.data, shareFile, a.shares); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, s)
}

func (a *app) shareList(w http.ResponseWriter, r *http.Request) {
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	out := []share{}
	for _, s := range a.shares {
		if s.live(time.Now()) {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	writeJSON(w, map[string]any{"shares": out})
}

func (a *app) shareDelete(w http.ResponseWriter, r *http.Request) {
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	delete(a.shares, r.PathValue("token"))
	if err := saveJSON(a.data, shareFile, a.shares); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) pruneShares(now time.Time) {
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	for k, s := range a.shares {
		if !s.live(now) {
			delete(a.shares, k)
		}
	}
	_ = saveJSON(a.data, shareFile, a.shares)
}

func (a *app) openShare(r *http.Request) (share, fs.FileInfo, bool) {
	a.shareMu.Lock()
	s, ok := a.shares[r.PathValue("token")]
	a.shareMu.Unlock()
	if !ok || !s.live(time.Now()) {
		return s, nil, false
	}
	st, err := a.root.Stat(s.Path)
	// A file link must not start handing out a folder that later took its name.
	return s, st, err == nil && st.IsDir() == s.Dir
}

func humanSize(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	v, u := float64(n), 0
	for v >= 1000 && u < 4 {
		v /= 1000
		u++
	}
	return fmt.Sprintf("%.1f %s", v, []string{"B", "KB", "MB", "GB", "TB"}[u])
}

var sharePageT = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{if .Name}}{{.Name}}{{else}}Link not available{{end}}</title>
<style>
:root{color-scheme:light dark;--bg:#e9eff3;--ink:#15232f;--soft:#526678;--line:#c5d1da;--go:#f0b429}
@media(prefers-color-scheme:dark){:root{--bg:#15212c;--ink:#e6edf2;--soft:#93a7b7;--line:#314355}}
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:var(--bg);color:var(--ink);font:16px/1.5 "IBM Plex Sans",system-ui,"Segoe UI",Tahoma,sans-serif}
main{width:min(460px,100%)}h1{font-size:24px;line-height:1.3;font-weight:600;margin:0 0 6px;overflow-wrap:anywhere}
p{margin:0 0 24px;color:var(--soft)}a{display:block;padding:13px 18px;border-radius:6px;background:var(--go);color:#15232f;font-weight:600;text-align:center;text-decoration:none}
a:focus-visible{outline:3px solid var(--ink);outline-offset:3px}
</style></head><body><main>
{{if .Name}}<h1 dir="auto">{{.Name}}</h1><p>{{.Detail}}</p><a href="{{.URL}}">Download</a>
{{else}}<h1>This link is not available</h1><p>It has expired, or the file was moved or removed. Ask the sender for a new link.</p>{{end}}
</main></body></html>`))

func (a *app) sharePage(w http.ResponseWriter, r *http.Request) {
	s, st, ok := a.openShare(r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if !ok {
		w.WriteHeader(404)
		_ = sharePageT.Execute(w, struct{ Name, Detail, URL string }{})
		return
	}
	name, detail := path.Base(s.Path), humanSize(st.Size())
	if s.Dir {
		detail = "Folder, downloads as a zip"
	}
	if s.Expires > 0 {
		detail += ". Link works until " + time.UnixMilli(s.Expires).UTC().Format("2 Jan 2006, 15:04") + " UTC."
	}
	_ = sharePageT.Execute(w, struct{ Name, Detail, URL string }{name, detail, "/s/" + s.Token + "/download"})
}

func (a *app) shareDownload(w http.ResponseWriter, r *http.Request) {
	s, _, ok := a.openShare(r)
	if !ok {
		http.Redirect(w, r, "/s/"+r.PathValue("token"), http.StatusSeeOther)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if s.Dir {
		a.sendZip(w, []string{s.Path}, zipName([]string{s.Path}))
		return
	}
	if err := a.sendFile(w, r, s.Path, true); err != nil {
		serverError(w, err)
	}
}
