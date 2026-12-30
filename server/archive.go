package main

import (
	"archive/zip"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"unicode/utf8"
)

const maxZipEntries = 100_000

var errArchive = errors.New("archive refused")

func (a *app) writeZip(out io.Writer, items []string) error {
	z := zip.NewWriter(out)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	for _, it := range items {
		src, err := a.follow(it)
		if err != nil {
			return err
		}
		err = a.walk(src, func(p, rel string, info fs.FileInfo) error {
			h, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			h.Name = path.Join(path.Base(it), rel)
			if info.IsDir() {
				h.Name += "/"
				_, err = z.CreateHeader(h)
				return err
			}
			h.Method = zip.Deflate
			dst, err := z.CreateHeader(h)
			if err != nil {
				return err
			}
			f, err := a.root.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(dst, f)
			return err
		})
		if err != nil {
			return err
		}
	}
	return z.Close()
}

func (a *app) sendZip(w http.ResponseWriter, items []string, name string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", disposition("attachment", name))
	if err := a.writeZip(w, items); err != nil {
		panic(http.ErrAbortHandler) // break the download: never pass off half a zip as whole
	}
}

func zipName(items []string) string {
	if len(items) == 1 {
		return path.Base(items[0]) + ".zip"
	}
	return "files.zip"
}

func (a *app) zipDownload(w http.ResponseWriter, r *http.Request) {
	items, err := a.cleanAll(r.URL.Query()["path"])
	for _, it := range items {
		if err == nil {
			_, err = a.follow(it)
		}
	}
	if err != nil {
		serverError(w, err)
		return
	}
	a.sendZip(w, items, zipName(items))
}

func (a *app) compress(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Items []string
		Dest  string
	}
	if !readJSON(w, r, &in) {
		return
	}
	items, err := a.cleanAll(in.Items)
	var dest string
	if err == nil {
		dest, err = a.cleanTarget(in.Dest)
	}
	if err != nil {
		serverError(w, err)
		return
	}
	tmp := a.uploads + "/zip-" + shortID()
	f, err := a.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		serverError(w, err)
		return
	}
	err = a.writeZip(f, items)
	if e := f.Close(); err == nil {
		err = e
	}
	a.placeResult(w, tmp, path.Join(dest, zipName(items)), err)
}

func (a *app) placeResult(w http.ResponseWriter, tmp, want string, err error) {
	var target string
	if err == nil {
		err = a.adopt(tmp, path.Dir(want))
	}
	if err == nil {
		a.place.Lock()
		target = a.freeName(want)
		err = a.moveTo(tmp, target)
		a.place.Unlock()
	}
	if err != nil {
		_ = a.root.RemoveAll(tmp)
		if errors.Is(err, errArchive) || errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrAlgorithm) || errors.Is(err, zip.ErrChecksum) {
			fail(w, 422, "bad_archive", "This zip is damaged, encrypted, too large, or holds unsafe paths. Nothing was extracted.")
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]string{"path": target})
}

func (a *app) extract(w http.ResponseWriter, r *http.Request) {
	var in struct{ Path string }
	if !readJSON(w, r, &in) {
		return
	}
	p, err := a.cleanTarget(in.Path)
	if err != nil {
		serverError(w, err)
		return
	}
	tmp := a.uploads + "/unzip-" + shortID()
	err = a.unzip(p, tmp)
	want := strings.TrimSuffix(p, path.Ext(p))
	if want == "" || strings.HasSuffix(want, "/") {
		want = p + "-files"
	}
	a.placeResult(w, tmp, want, err)
}

// unzip refuses the whole archive on an unsafe name, and stops when the real
// output (not the size the archive claims) would eat the disk reserve.
func (a *app) unzip(src, dst string) error {
	f, st, err := a.openRegular(src)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return err
	}
	if len(z.File) > maxZipEntries {
		return errArchive
	}
	budget := int64(20 << 30)
	if free, total := diskSpace(a.homeDir); total > 0 {
		budget = min(budget, int64(free)-diskReserve)
	}
	if err := a.root.Mkdir(dst, 0o755); err != nil {
		return err
	}
	for _, zf := range z.File {
		name := strings.TrimSuffix(strings.ReplaceAll(zf.Name, "\\", "/"), "/")
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "\x00") || !utf8.ValidString(name) || zf.Flags&1 != 0 {
			return fmt.Errorf("%w: %q", errArchive, zf.Name)
		}
		target := path.Join(dst, name)
		if zf.FileInfo().IsDir() {
			if err := a.root.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if !zf.Mode().IsRegular() {
			continue // links could point anywhere
		}
		if err := a.root.MkdirAll(path.Dir(target), 0o755); err != nil {
			return err
		}
		n, err := a.unzipOne(zf, target, budget)
		if err != nil {
			return err
		}
		budget -= n
	}
	return nil
}

func (a *app) unzipOne(zf *zip.File, target string, budget int64) (n int64, err error) {
	in, err := zf.Open()
	if err != nil {
		return 0, err
	}
	defer in.Close()
	mode := fs.FileMode(0o644)
	if zf.Mode()&0o100 != 0 {
		mode = 0o755
	}
	out, err := a.root.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return 0, err
	}
	defer closeWith(out, &err)
	n, err = io.Copy(out, io.LimitReader(in, max(budget, 0)+1))
	if err == nil && n > budget {
		err = errArchive
	}
	return n, err
}
