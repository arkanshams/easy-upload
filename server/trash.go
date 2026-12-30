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
	if err := a.movable(p); err != nil {
		return "", err
	}
	info, err := a.root.Lstat(p)
	if err != nil {
		return "", err
	}
	e := a.entryFor(p, info)
	it := trashItem{ID: fmt.Sprintf("%012x-%s", time.Now().UnixMilli(), shortID()), Path: p, Name: e.Name, Dir: e.Dir, Size: e.Size, Deleted: time.Now().UnixMilli()}
	if err := a.writeTrashMeta(it); err != nil {
		return "", err
	}
	if err := a.moveTo(p, a.bin+"/"+it.ID); err != nil {
		_ = a.root.Remove(a.bin + "/" + it.ID + ".json")
		return "", err
	}
	return it.ID, nil
}

func (a *app) writeTrashMeta(it trashItem) error {
	b, err := json.Marshal(it)
	if err != nil {
		return err
	}
	return a.root.WriteFile(a.bin+"/"+it.ID+".json", b, 0o600)
}

func (a *app) trash(w http.ResponseWriter, r *http.Request) {
	var in struct{ Items []string }
	if !readJSON(w, r, &in) {
		return
	}
	items, err := a.cleanAll(in.Items)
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
	des, err := a.readDir(a.bin)
	if err != nil {
		return nil, err
	}
	out := []trashItem{}
	for _, de := range des {
		if path.Ext(de.Name()) != ".json" {
			continue
		}
		b, err := a.root.ReadFile(a.bin + "/" + de.Name())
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
		b, err := a.root.ReadFile(a.bin + "/" + id + ".json")
		var it trashItem
		if err == nil {
			err = json.Unmarshal(b, &it)
		}
		var dst string
		if err == nil {
			dst, err = a.cleanItem(it.Path)
		}
		if err == nil {
			err = a.makeDirs(path.Dir(dst))
		}
		if err == nil {
			err = a.moveTo(a.bin+"/"+id, a.freeName(dst))
		}
		if err != nil {
			serverError(w, err)
			return
		}
		_ = a.root.Remove(a.bin + "/" + id + ".json")
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *app) purge(id string) error {
	if err := a.root.RemoveAll(a.bin + "/" + id); err != nil {
		return err
	}
	return a.root.RemoveAll(a.bin + "/" + id + ".json")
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
	des, err := a.readDir(a.uploads)
	if err != nil {
		return
	}
	for _, de := range des {
		var info fs.FileInfo
		if info, err = de.Info(); err == nil && now.Sub(info.ModTime()) > partLife {
			_ = a.root.RemoveAll(a.uploads + "/" + de.Name())
		}
	}
}
