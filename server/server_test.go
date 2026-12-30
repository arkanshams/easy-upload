package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// wholeServer imitates / inside a temporary folder, with the home folder where the installer puts it.
func wholeServer(t *testing.T) *client {
	t.Helper()
	c := signedIn(t)
	c.app.root.Close()
	c.put("var/www/uploads/keep.txt", "k")
	c.put("var/www/shop/.env", "SECRET=1")
	c.put("etc/nginx/sites-available/shop", "server {}")
	c.put("proc/kcore", "endless")
	a, err := newApp(c.dir, filepath.Join(c.dir, "var", "www", "uploads"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.whole = true
	a.auth = c.app.auth
	t.Cleanup(func() { a.root.Close() })
	c.app, c.h = a, a.handler()
	return c
}

func names(m map[string]any) string {
	var s []string
	for _, e := range m["entries"].([]any) {
		s = append(s, e.(map[string]any)["path"].(string))
	}
	return strings.Join(s, " ")
}

func TestWholeServer(t *testing.T) {
	t.Parallel()
	c := wholeServer(t)
	if s := names(c.want(200, "GET", "/api/list", nil)); s != "etc var" {
		t.Fatal("kernel folders should be hidden:", s)
	}
	if s := names(c.want(200, "GET", "/api/list"+q("var/www/uploads"), nil)); s != "var/www/uploads/keep.txt" {
		t.Fatal(s)
	}
	for _, p := range []string{"proc", "proc/kcore", "dev/sda", "sys", "run/x", "var/www/uploads/.barandaz/trash", "var/www/uploads/.barandaz"} {
		c.want(400, "GET", "/api/list"+q(p), nil)
		c.want(400, "GET", "/api/raw"+q(p), nil)
		c.want(400, "POST", "/api/delete", map[string]any{"items": []string{p}})
		c.want(400, "PUT", "/api/text", map[string]any{"path": p + "/n", "create": true})
	}
	for _, p := range []string{"etc", "var", "var/www", "var/www/uploads"} {
		c.want(403, "POST", "/api/delete", map[string]any{"items": []string{p}})
		c.want(403, "POST", "/api/rename", map[string]string{"path": p, "name": "zz"})
	}
	c.want(403, "POST", "/api/move", map[string]any{"items": []string{"etc"}, "dest": "var/www/uploads"})
	c.eq("etc/nginx/sites-available/shop", "server {}")

	c.want(200, "PUT", "/api/text", map[string]any{"path": "etc/nginx/sites-available/shop", "content": "server { }"})
	c.eq("etc/nginx/sites-available/shop", "server { }")
	id := c.want(200, "POST", "/api/delete", map[string]any{"items": []string{"var/www/shop"}})["ids"]
	c.eq("var/www/shop/.env", "<missing>")
	c.want(200, "POST", "/api/trash/restore", map[string]any{"ids": id})
	c.eq("var/www/shop/.env", "SECRET=1")
	c.want(200, "POST", "/api/uploads", map[string]any{"path": "var/www/new/deep/empty", "size": 0})
	c.eq("var/www/new/deep/empty", "")

	// Copying a folder that holds the trash must not copy the trash, or the copy itself, forever.
	c.want(200, "POST", "/api/compress", map[string]any{"items": []string{"var"}, "dest": "etc"})
	c.want(200, "POST", "/api/extract", map[string]string{"path": "etc/var.zip"})
	c.eq("etc/var/var/www/uploads/keep.txt", "k")
	if _, err := os.Stat(filepath.Join(c.dir, "etc/var/var/www/uploads", sysDir)); err == nil {
		t.Fatal("the trash was copied")
	}
	if s := names(c.want(200, "GET", "/api/search?q=shop&path=etc", nil)); !strings.HasPrefix(s, "etc/") || !strings.Contains(s, "var/www/shop") {
		t.Fatal("nearest results should come first:", s)
	}
	if s := names(c.want(200, "GET", "/api/search?q=kcore", nil)); s != "" {
		t.Fatal(s)
	}
}

func TestDefaultFolder(t *testing.T) {
	t.Parallel()
	c := wholeServer(t)
	if m := c.want(200, "GET", "/api/me", nil); m["start"] != "var/www/uploads" || m["whole"] != true {
		t.Fatal(m)
	}
	c.want(200, "PUT", "/api/start", map[string]string{"path": "var/www/shop"})
	for _, bad := range []string{"var/www/nothing", "var/www/shop/.env", "proc", "../x"} {
		if w := c.do("PUT", "/api/start", map[string]string{"path": bad}); w.Code < 400 || w.Code >= 500 {
			t.Fatal(bad, w.Code)
		}
	}
	again, err := newApp(c.dir, filepath.Join(c.dir, "var", "www", "uploads"), c.app.data)
	if err != nil {
		t.Fatal(err)
	}
	defer again.root.Close()
	if s := again.startFolder(); s != "var/www/shop" {
		t.Fatal("not remembered:", s)
	}
}

// The first version managed only the upload folder. Its links and trash must survive the update.
func TestUpgradeFromOneFolder(t *testing.T) {
	t.Parallel()
	server, data := t.TempDir(), t.TempDir()
	home := filepath.Join(server, "var", "www", "uploads")
	bin := filepath.Join(home, sysDir, "trash")
	id := "0123456789ab-0123456789abcdef"
	for p, s := range map[string]string{
		filepath.Join(home, "docs", "shared.txt"): "shared",
		filepath.Join(bin, id):                    "old",
		filepath.Join(bin, id+".json"):            `{"id":"` + id + `","path":"docs/gone.txt","name":"gone.txt"}`,
		filepath.Join(data, shareFile):            `{"tok":{"token":"tok","path":"docs/shared.txt"}}`,
	} {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = saveJSON(data, accountFile, account{Username: "dev", PasswordHash: testHash, Epoch: "1"})
	for range 2 { // starting again must not move the paths a second time
		a, err := newApp(server, home, data)
		if err != nil {
			t.Fatal(err)
		}
		if p := a.shares["tok"].Path; p != "var/www/uploads/docs/shared.txt" {
			t.Fatal(p)
		}
		items, _ := a.trashItems()
		if len(items) != 1 || items[0].Path != "var/www/uploads/docs/gone.txt" {
			t.Fatal(items)
		}
		a.root.Close()
	}
	a, _ := newApp(server, home, data)
	defer a.root.Close()
	c := &client{t: t, h: a.handler(), app: a, dir: server, ip: "198.51.100.9"}
	if w := c.do("GET", "/s/tok/download", nil); w.Body.String() != "shared" {
		t.Fatal(w.Code, w.Body)
	}
	c.want(200, "POST", "/api/login", map[string]string{"username": "dev", "password": testPass})
	c.want(200, "POST", "/api/trash/restore", map[string]any{"ids": []string{id}})
	c.eq("var/www/uploads/docs/gone.txt", "old")
}

func needLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need extra rights on Windows")
	}
}

func TestAbsoluteLinks(t *testing.T) {
	t.Parallel()
	needLinks(t)
	c := wholeServer(t)
	link := func(to, at string) {
		at = filepath.Join(c.dir, at)
		_ = os.MkdirAll(filepath.Dir(at), 0o755)
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	link(filepath.Join(c.app.rootDir, "etc/nginx/sites-available/shop"), "etc/nginx/sites-enabled/shop")
	link(filepath.Join(c.app.rootDir, "var/www/shop"), "home/site")
	link(filepath.Join(c.app.rootDir, "proc"), "home/kernel")
	link(filepath.Join(c.app.rootDir, "var/www/uploads/.barandaz"), "home/bin")

	c.want(200, "PUT", "/api/text", map[string]any{"path": "etc/nginx/sites-enabled/shop", "content": "edited"})
	c.eq("etc/nginx/sites-available/shop", "edited")
	if st, _ := os.Lstat(filepath.Join(c.dir, "etc/nginx/sites-enabled/shop")); st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("editing replaced the link")
	}
	if s := names(c.want(200, "GET", "/api/list"+q("home/site"), nil)); s != "home/site/.env" {
		t.Fatal(s)
	}
	c.want(200, "GET", "/api/text"+q("home/site/.env"), nil)
	c.want(400, "GET", "/api/text"+q("home/kernel/kcore"), nil)
	c.want(400, "GET", "/api/list"+q("home/bin"), nil)
	c.want(200, "POST", "/api/delete", map[string]any{"items": []string{"home/site"}}) // the link, not the site
	c.eq("var/www/shop/.env", "SECRET=1")
}

func TestMoveBetweenDisks(t *testing.T) {
	t.Parallel()
	c := wholeServer(t)
	c.put("var/www/shop/a/b.txt", "deep")
	if err := c.app.moveAcross("var/www/shop", "etc/shop"); err != nil {
		t.Fatal(err)
	}
	c.eq("etc/shop/a/b.txt", "deep")
	c.eq("etc/shop/.env", "SECRET=1")
	c.eq("var/www/shop/.env", "<missing>")
}

// Run as root by the installer: these are the parts that only matter for root.
func TestOwnerIsKept(t *testing.T) {
	if !isRoot() {
		t.Skip("needs root")
	}
	c := wholeServer(t)
	const site, other = 12345, 23456
	own := func(p string, uid int, mode os.FileMode) {
		t.Helper()
		full := filepath.Join(c.dir, p)
		if err := os.Chown(full, uid, uid); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(full, mode); err != nil {
			t.Fatal(err)
		}
	}
	check := func(p string, uid int, mode os.FileMode) {
		t.Helper()
		st, err := os.Lstat(filepath.Join(c.dir, p))
		if err != nil {
			t.Fatal(err)
		}
		u, g, _ := ownerOf(st)
		if u != uid || g != uid || (mode != 0 && st.Mode().Perm() != mode) {
			t.Fatal(p, fmt.Sprint("owner ", u, ":", g, " mode ", st.Mode()))
		}
	}
	own("var/www/shop", site, 0o750)
	own("var/www/shop/.env", other, 0o640)
	c.want(200, "PUT", "/api/text", map[string]any{"path": "var/www/shop/.env", "content": "SECRET=2"})
	check("var/www/shop/.env", other, 0o640)
	c.want(200, "PUT", "/api/text", map[string]any{"path": "var/www/shop/new.txt", "content": "", "create": true})
	check("var/www/shop/new.txt", site, 0o644)
	c.want(200, "POST", "/api/uploads", map[string]any{"path": "var/www/shop/up/load/f", "size": 0})
	check("var/www/shop/up", site, 0o755)
	check("var/www/shop/up/load/f", site, 0o644)
	c.want(200, "POST", "/api/mkdir", map[string]string{"path": "var/www/shop/dir"})
	check("var/www/shop/dir", site, 0o755)
	c.want(200, "POST", "/api/copy", map[string]any{"items": []string{"etc/nginx"}, "dest": "var/www/shop"})
	check("var/www/shop/nginx/sites-available/shop", site, 0)
	c.want(200, "POST", "/api/compress", map[string]any{"items": []string{"var/www/shop/nginx"}, "dest": "var/www/shop"})
	c.want(200, "POST", "/api/extract", map[string]string{"path": "var/www/shop/nginx.zip"})
	check("var/www/shop/nginx (2)/nginx/sites-available/shop", site, 0)

	id := c.want(200, "POST", "/api/delete", map[string]any{"items": []string{"var/www/shop/.env"}})["ids"]
	c.want(200, "POST", "/api/trash/restore", map[string]any{"ids": id})
	check("var/www/shop/.env", other, 0o640)
	if err := c.app.moveAcross("var/www/shop", "etc/shop"); err != nil {
		t.Fatal(err)
	}
	check("etc/shop", site, 0o750)
	check("etc/shop/.env", other, 0o640)
}
