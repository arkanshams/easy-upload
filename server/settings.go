package main

import (
	"log"
	"net/http"
	"path"
	"path/filepath"
)

const settingsFile = "settings.json"

type settings struct {
	Root  string `json:"root"`  // what saved paths are relative to
	Start string `json:"start"` // default upload folder, relative to Root
}

// loadSettings also carries share links and trash over when the managed folder changed,
// because both store paths relative to it.
func (a *app) loadSettings(home string) error {
	if err := loadJSON(a.data, settingsFile, &a.settings); err != nil {
		return err
	}
	old := a.settings.Root
	if old == "" { // before this file existed, the managed folder was the upload folder
		old = filepath.Join(a.rootDir, filepath.FromSlash(home))
		a.settings.Start = home
	}
	if old == a.rootDir {
		if a.settings.Root == "" {
			a.settings.Root = a.rootDir
			return saveJSON(a.data, settingsFile, a.settings)
		}
		return nil
	}
	remap := func(p string) (string, bool) {
		rel, err := filepath.Rel(a.rootDir, filepath.Join(old, filepath.FromSlash(p)))
		return filepath.ToSlash(rel), err == nil && filepath.IsLocal(rel)
	}
	for k, s := range a.shares {
		if p, ok := remap(s.Path); ok {
			s.Path = p
			a.shares[k] = s
		} else {
			delete(a.shares, k)
		}
	}
	items, err := a.trashItems()
	if err != nil {
		return err
	}
	for _, it := range items {
		if p, ok := remap(it.Path); ok {
			it.Path = p
			if err := a.writeTrashMeta(it); err != nil {
				return err
			}
		}
	}
	des, err := a.readDir(a.uploads) // half-done uploads point at old paths: they start again
	if err != nil {
		return err
	}
	for _, de := range des {
		_ = a.root.RemoveAll(a.uploads + "/" + de.Name())
	}
	if a.settings.Root != "" {
		if p, ok := remap(a.settings.Start); ok {
			a.settings.Start = p
		} else {
			a.settings.Start = home
		}
	}
	if err := saveJSON(a.data, shareFile, a.shares); err != nil {
		return err
	}
	a.settings.Root = a.rootDir
	log.Printf("managed folder is now %s (was %s); links and trash were carried over", a.rootDir, old)
	return saveJSON(a.data, settingsFile, a.settings)
}

func (a *app) startFolder() string {
	a.setMu.Lock()
	defer a.setMu.Unlock()
	if a.settings.Start == "." {
		return ""
	}
	return a.settings.Start
}

func (a *app) saveStart(w http.ResponseWriter, r *http.Request) {
	var in struct{ Path string }
	if !readJSON(w, r, &in) {
		return
	}
	p, err := a.cleanTarget(in.Path)
	if err == nil {
		var des bool
		if st, e := a.root.Stat(p); e != nil {
			err = e
		} else if des = st.IsDir(); !des {
			err = errBadPath
		}
	}
	if err != nil {
		serverError(w, err)
		return
	}
	a.setMu.Lock()
	defer a.setMu.Unlock()
	next := a.settings
	next.Start = path.Clean(p)
	if err := saveJSON(a.data, settingsFile, next); err != nil {
		serverError(w, err)
		return
	}
	a.settings = next
	writeJSON(w, map[string]string{"path": p})
}
