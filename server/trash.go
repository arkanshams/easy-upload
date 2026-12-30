package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"path"
	"regexp"
	"sort"
	"time"
)

// Each trashed item is <id>.json (where it came from) next to <id> (the item).
type trashItem struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	Dir     bool   `json:"dir"`
	Size    int64  `json:"size"`
	Deleted int64  `json:"deleted"`
}

var idPattern = regexp.MustCompile(`^[0-9a-f-]{16,64}$`)

func (a *app) toTrash(p string) (string, error) {
	info, err := a.root.Lstat(p)
	if err != nil {
		return "", err
	}
	e := a.entryFor(p, info)
	it := trashItem{ID: fmt.Sprintf("%012x-%s", time.Now().UnixMilli(), shortID()), Path: p, Name: e.Name, Dir: e.Dir, Size: e.Size, Deleted: time.Now().UnixMilli()}
	b, err := json.Marshal(it)
	if err != nil {
		return "", err
	}
	meta := trashDir + "/" + it.ID + ".json"
	if err := a.root.WriteFile(meta, b, 0o600); err != nil {
		return "", err
	}
	if err := a.root.Rename(p, trashDir+"/"+it.ID); err != nil {
		_ = a.root.Remove(meta)
		return "", err
	}
	return it.ID, nil
}

func (a *app) trash(w http.ResponseWriter, r *http.Request) {
	var in struct{ Items []string }
	if !readJSON(w, r, &in) {
		return
	}
	items, err := cleanAll(in.Items)
	if err != nil {
		serverError(w, err)
		return
	}
	a.place.Lock()
	defer a.place.Unlock()
	ids := []string{}
	for _, p := range items {
		id, err := a.toTrash(p)
		if err != nil {
			serverError(w, err)
			return
		}
		ids = append(ids, id)
	}
	writeJSON(w, map[string]any{"ids": ids})
}

func (a *app) trashItems() ([]trashItem, error) {
	des, err := a.readDir(trashDir)
	if err != nil {
		return nil, err
	}
	out := []trashItem{}
	for _, de := range des {
		if path.Ext(de.Name()) != ".json" {
			continue
		}
		b, err := a.root.ReadFile(trashDir + "/" + de.Name())
		if err != nil {
			continue
		}
		var it trashItem
		if json.Unmarshal(b, &it) == nil && idPattern.MatchString(it.ID) {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Deleted > out[j].Deleted })
	return out, nil
}

func (a *app) trashList(w http.ResponseWriter, r *http.Request) {
	items, err := a.trashItems()
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"items": items})
}

func (a *app) trashRestore(w http.ResponseWriter, r *http.Request) {
	var in struct{ IDs []string }
	if !readJSON(w, r, &in) {
		return
	}
	a.place.Lock()
	defer a.place.Unlock()
	for _, id := range in.IDs {
		if !idPattern.MatchString(id) {
			serverError(w, errBadPath)
			return
		}
		b, err := a.root.ReadFile(trashDir + "/" + id + ".json")
		var it trashItem
		if err == nil {
			err = json.Unmarshal(b, &it)
		}
		var dst string
		if err == nil {
			dst, err = cleanItem(it.Path)
		}
		if err == nil {
			err = a.root.MkdirAll(path.Dir(dst), 0o755)
		}
		if err == nil {
			err = a.root.Rename(trashDir+"/"+id, a.freeName(dst))
		}
		if err != nil {
			serverError(w, err)
			return
		}
		_ = a.root.Remove(trashDir + "/" + id + ".json")
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) purge(id string) error {
	if err := a.root.RemoveAll(trashDir + "/" + id); err != nil {
		return err
	}
	return a.root.RemoveAll(trashDir + "/" + id + ".json")
}

func (a *app) trashPurge(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string
		All bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.All {
		items, err := a.trashItems()
		if err != nil {
			serverError(w, err)
			return
		}
		in.IDs = nil
		for _, it := range items {
			in.IDs = append(in.IDs, it.ID)
		}
	}
	for _, id := range in.IDs {
		if !idPattern.MatchString(id) {
			serverError(w, errBadPath)
			return
		}
		if err := a.purge(id); err != nil {
			serverError(w, err)
			return
		}
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) pruneTrash(now time.Time) {
	items, err := a.trashItems()
	if err != nil {
		log.Printf("trash cleanup: %v", err)
		return
	}
	for _, it := range items {
		if now.Sub(time.UnixMilli(it.Deleted)) > trashLife {
			if err := a.purge(it.ID); err != nil {
				log.Printf("trash cleanup: %v", err)
			}
		}
	}
}

func (a *app) pruneUploads(now time.Time) {
	des, err := a.readDir(uploadDir)
	if err != nil {
		return
	}
	for _, de := range des {
		var info fs.FileInfo
		if info, err = de.Info(); err == nil && now.Sub(info.ModTime()) > partLife {
			_ = a.root.RemoveAll(uploadDir + "/" + de.Name())
		}
	}
}
