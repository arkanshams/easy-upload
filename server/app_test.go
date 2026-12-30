package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type client struct {
	t      *testing.T
	h      http.Handler
	app    *app
	dir    string
	cookie string
	ip     string
}

const testPass = "a-test-only-passphrase"

var testHash = hashPassword(testPass)

func setupTest(t *testing.T, totp string) *client {
	t.Helper()
	dir, data := t.TempDir(), t.TempDir()
	if err := saveJSON(data, accountFile, account{Username: "dev", PasswordHash: testHash, TOTPSecret: totp, Epoch: "1"}); err != nil {
		t.Fatal(err)
	}
	a, err := newApp(dir, "", data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.root.Close() })
	return &client{t: t, h: a.handler(), app: a, dir: dir, ip: "198.51.100.1"}
}

func signedIn(t *testing.T) *client {
	c := setupTest(t, "")
	c.want(200, "POST", "/api/login", map[string]string{"username": "dev", "password": testPass})
	return c
}

func (c *client) do(method, target string, body any, hdr ...string) *httptest.ResponseRecorder {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	r := httptest.NewRequest(method, target, rd)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Real-IP", c.ip)
	if c.cookie != "" {
		r.Header.Set("Cookie", c.cookie)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	for _, k := range w.Result().Cookies() {
		c.cookie = k.Name + "=" + k.Value
	}
	return w
}

func (c *client) want(code int, method, target string, body any, hdr ...string) map[string]any {
	c.t.Helper()
	w := c.do(method, target, body, hdr...)
	if w.Code != code {
		c.t.Fatalf("%s %s: got %d, want %d: %s", method, target, w.Code, code, w.Body)
	}
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return m
}

func (c *client) put(name, content string) {
	c.t.Helper()
	p := filepath.Join(c.dir, filepath.FromSlash(name))
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) read(name string) string {
	b, err := os.ReadFile(filepath.Join(c.dir, filepath.FromSlash(name)))
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

func (c *client) eq(name, want string) {
	c.t.Helper()
	if got := c.read(name); got != want {
		c.t.Fatalf("%s: got %q, want %q", name, got, want)
	}
}

func q(p string) string { return "?path=" + url.QueryEscape(p) }

func TestAuth(t *testing.T) {
	t.Parallel()
	secret := newTOTPSecret()
	c := setupTest(t, secret)
	for _, p := range []string{"/api/me", "/api/list", "/api/raw?path=x", "/api/trash", "/api/nope"} {
		c.want(401, "GET", p, nil)
	}
	now := uint64(time.Now().Unix() / 30)
	good := map[string]string{"username": "dev", "password": testPass, "code": totpCode(secret, now)}
	if m := c.want(401, "POST", "/api/login", map[string]string{"username": "dev", "password": testPass}); m["code"] != "code_needed" || c.cookie != "" {
		t.Fatal("a password alone must not sign in when a code is required", m)
	}
	c.want(401, "POST", "/api/login", map[string]string{"username": "dev", "password": "wrong", "code": good["code"]})
	c.want(200, "POST", "/api/login", good)
	c.want(200, "GET", "/api/me", nil)
	c.want(401, "POST", "/api/login", good) // a code works once
	old := c.cookie
	c.want(200, "POST", "/api/logout", nil)
	c.cookie = old
	c.want(401, "GET", "/api/me", nil)
}

func TestSetupEndsSessions(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	c.want(200, "GET", "/api/me", nil)
	_ = saveJSON(c.app.data, accountFile, account{Username: "dev", PasswordHash: testHash, Epoch: "2"})
	c.want(401, "GET", "/api/me", nil)
}

func TestLoginLimit(t *testing.T) {
	t.Parallel()
	c := setupTest(t, "")
	bad := map[string]string{"username": "dev", "password": "nope"}
	for range failLimit {
		c.want(401, "POST", "/api/login", bad)
	}
	c.want(429, "POST", "/api/login", map[string]string{"username": "dev", "password": testPass})
	c.ip = "198.51.100.2" // another address is not locked out
	c.want(200, "POST", "/api/login", map[string]string{"username": "dev", "password": testPass})
}

func TestTOTPVector(t *testing.T) {
	// RFC 6238 appendix B, last six digits.
	s := b32.EncodeToString([]byte("12345678901234567890"))
	if got := totpCode(s, 1111111109/30); got != "081804" {
		t.Fatal(got)
	}
}

func TestClientIPNotSpoofable(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.9:1"
	r.Header.Set("X-Real-IP", "10.0.0.1")
	if clientIP(r) != "203.0.113.9" {
		t.Fatal("header trusted from a remote peer")
	}
}

func TestCrossOriginRefused(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	c.put("a.txt", "x")
	body := map[string]any{"items": []string{"a.txt"}}
	c.want(403, "POST", "/api/delete", body, "Sec-Fetch-Site", "same-site")
	c.want(403, "POST", "/api/delete", body, "Origin", "https://evil.example")
	c.eq("a.txt", "x")
	c.want(200, "POST", "/api/delete", body, "Sec-Fetch-Site", "same-origin")
}

func TestBadPaths(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	c.put("a.txt", "x")
	for _, p := range []string{"../x", "a/../../x", "a//b", "./a", ".barandaz", ".barandaz/trash", ".BARANDAZ/x", `..\x`, "a\x00b", strings.Repeat("n", 256)} {
		c.want(400, "GET", "/api/raw"+q(p), nil)
		c.want(400, "GET", "/api/text"+q(p), nil)
		c.want(400, "GET", "/api/zip"+q(p), nil)
		c.want(400, "PUT", "/api/text", map[string]any{"path": p, "create": true})
		c.want(400, "POST", "/api/mkdir", map[string]any{"path": p})
		c.want(400, "POST", "/api/rename", map[string]any{"path": "a.txt", "name": p})
		c.want(400, "POST", "/api/move", map[string]any{"items": []string{p}, "dest": ""})
		c.want(400, "POST", "/api/move", map[string]any{"items": []string{"a.txt"}, "dest": p})
		c.want(400, "POST", "/api/delete", map[string]any{"items": []string{p}})
		c.want(400, "POST", "/api/uploads", map[string]any{"path": p, "size": 1})
		c.want(400, "POST", "/api/shares", map[string]any{"path": p})
		c.want(400, "POST", "/api/extract", map[string]any{"path": p})
	}
	c.want(400, "POST", "/api/delete", map[string]any{"items": []string{""}}) // never the root
	c.want(400, "POST", "/api/trash/restore", map[string]any{"ids": []string{"../../a"}})
	c.want(400, "POST", "/api/trash/purge", map[string]any{"ids": []string{"../../a"}})
	c.want(400, "DELETE", "/api/uploads/not-an-id", nil)
	c.eq("a.txt", "x")
}

func TestSymlinkEscape(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	out := t.TempDir()
	_ = os.WriteFile(filepath.Join(out, "secret"), []byte("s3cret"), 0o644)
	if err := os.Symlink(out, filepath.Join(c.dir, "link")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks need extra rights on Windows")
		}
		t.Fatal(err)
	}
	if w := c.do("GET", "/api/raw"+q("link/secret"), nil); w.Code == 200 || strings.Contains(w.Body.String(), "s3cret") {
		t.Fatal("escaped through a link")
	}
	if w := c.do("PUT", "/api/text", map[string]any{"path": "link/new", "content": "x", "create": true}); w.Code == 200 {
		t.Fatal("wrote through a link")
	}
	if w := c.do("GET", "/api/zip"+q("link"), nil); strings.Contains(w.Body.String(), "secret") {
		t.Fatal("zipped through a link")
	}
}

func TestListHidesSystemFolder(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	c.put("گزارش.txt", "سلام")
	c.put("sub/x", "1")
	m := c.want(200, "GET", "/api/list", nil)
	if s := fmt.Sprint(m); strings.Contains(s, sysDir) || !strings.Contains(s, "گزارش.txt") || len(m["entries"].([]any)) != 2 {
		t.Fatal(s)
	}
	m = c.want(200, "GET", "/api/search?q="+url.QueryEscape("گزارش"), nil)
	if len(m["entries"].([]any)) != 1 {
		t.Fatal(m)
	}
}

func TestTextEditing(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	m := c.want(200, "PUT", "/api/text", map[string]any{"path": "n.txt", "content": "one", "create": true})
	c.want(409, "PUT", "/api/text", map[string]any{"path": "n.txt", "content": "zap", "create": true})
	v := m["version"]
	m = c.want(200, "PUT", "/api/text", map[string]any{"path": "n.txt", "content": "two!", "version": v})
	c.want(409, "PUT", "/api/text", map[string]any{"path": "n.txt", "content": "stale", "version": v})
	c.eq("n.txt", "two!")
	c.put("bin", "a\x00b")
	c.want(415, "GET", "/api/text"+q("bin"), nil)
	if runtime.GOOS != "windows" {
		_ = os.Chmod(filepath.Join(c.dir, "n.txt"), 0o755)
		c.want(200, "PUT", "/api/text", map[string]any{"path": "n.txt", "content": "three"})
		if st, _ := os.Stat(filepath.Join(c.dir, "n.txt")); st.Mode().Perm() != 0o755 {
			t.Fatal("mode lost:", st.Mode())
		}
	}
}

func TestMoveCopyRenameTrash(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	c.put("a.txt", "A")
	c.put("b.txt", "B")
	c.put("d/a.txt", "old")
	c.put("d/sub/deep.txt", "deep")
	c.want(409, "POST", "/api/rename", map[string]string{"path": "a.txt", "name": "b.txt"})
	c.want(400, "POST", "/api/move", map[string]any{"items": []string{"d"}, "dest": "d/sub"})
	c.want(400, "POST", "/api/copy", map[string]any{"items": []string{"d"}, "dest": "d"})
	// A conflict without a choice moves nothing at all.
	c.want(409, "POST", "/api/move", map[string]any{"items": []string{"b.txt", "a.txt"}, "dest": "d"})
	c.eq("b.txt", "B")
	c.want(200, "POST", "/api/move", map[string]any{"items": []string{"a.txt"}, "dest": "d", "conflict": "replace"})
	c.eq("d/a.txt", "A")
	items := c.want(200, "GET", "/api/trash", nil)["items"].([]any)
	if len(items) != 1 {
		t.Fatal("the replaced file should be in the trash", items)
	}
	id := items[0].(map[string]any)["id"].(string)
	c.want(200, "POST", "/api/trash/restore", map[string]any{"ids": []string{id}})
	c.eq("d/a (2).txt", "old")

	c.want(200, "POST", "/api/copy", map[string]any{"items": []string{"d"}, "dest": ""})
	c.eq("d (2)/sub/deep.txt", "deep")
	m := c.want(200, "POST", "/api/delete", map[string]any{"items": []string{"d (2)", "b.txt"}})
	c.eq("b.txt", "<missing>")
	c.want(200, "POST", "/api/trash/restore", map[string]any{"ids": m["ids"]})
	c.eq("b.txt", "B")
	c.eq("d (2)/sub/deep.txt", "deep")
	c.want(200, "POST", "/api/delete", map[string]any{"items": []string{"d (2)"}})
	c.want(200, "POST", "/api/trash/purge", map[string]any{"all": true})
	if n := len(c.want(200, "GET", "/api/trash", nil)["items"].([]any)); n != 0 {
		t.Fatal(n)
	}
}

func TestUploadResumeAndConflicts(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	body := bytes.Repeat([]byte("0123456789"), 5000)
	start := map[string]any{"path": "new/folder/f.bin", "size": len(body), "mtime": 1700000000000}
	m := c.want(200, "POST", "/api/uploads", start)
	id := m["id"].(string)
	c.want(200, "PATCH", "/api/uploads/"+id+"?offset=0", body[:20000])
	m = c.want(409, "PATCH", "/api/uploads/"+id+"?offset=0", body[:20000]) // a repeated chunk is not written twice
	if m["offset"].(float64) != 20000 {
		t.Fatal(m)
	}
	c.eq("new/folder/f.bin", "<missing>") // nothing half-done is visible
	m = c.want(200, "POST", "/api/uploads", start)
	if m["offset"].(float64) != 20000 || m["id"] != id {
		t.Fatal("did not resume", m)
	}
	m = c.want(200, "PATCH", "/api/uploads/"+id+"?offset=20000", body[20000:])
	if m["done"] != true {
		t.Fatal(m)
	}
	c.eq("new/folder/f.bin", string(body))
	c.want(404, "PATCH", "/api/uploads/"+id+"?offset=0", body)

	c.want(409, "POST", "/api/uploads", start)
	small := map[string]any{"path": "new/folder/f.bin", "size": 0, "conflict": "keep"}
	if m = c.want(200, "POST", "/api/uploads", small); m["path"] != "new/folder/f (2).bin" {
		t.Fatal(m)
	}
	small["conflict"] = "skip"
	if m = c.want(200, "POST", "/api/uploads", small); m["skipped"] != true {
		t.Fatal(m)
	}
	small["conflict"] = "replace"
	c.want(200, "POST", "/api/uploads", small)
	c.eq("new/folder/f.bin", "")

	// More bytes than announced are never stored.
	m = c.want(200, "POST", "/api/uploads", map[string]any{"path": "s", "size": 3})
	c.want(200, "PATCH", "/api/uploads/"+m["id"].(string)+"?offset=0", []byte("abcdef"))
	c.eq("s", "abc")

	m = c.want(200, "POST", "/api/uploads", map[string]any{"path": "gone", "size": 3})
	c.want(200, "DELETE", "/api/uploads/"+m["id"].(string), nil)
	if des, _ := os.ReadDir(filepath.Join(c.dir, sysDir, "uploads")); len(des) != 0 {
		t.Fatal("leftovers", des)
	}
}

func makeZip(files map[string]string) string {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range files {
		w, _ := z.Create(n)
		_, _ = io.WriteString(w, s)
	}
	_ = z.Close()
	return b.String()
}

func TestArchives(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	c.put("p/a.txt", "A")
	c.put("p/s/b.txt", "B")
	c.want(200, "POST", "/api/compress", map[string]any{"items": []string{"p"}, "dest": ""})
	c.want(200, "POST", "/api/rename", map[string]string{"path": "p.zip", "name": "q.zip"})
	c.want(200, "POST", "/api/extract", map[string]string{"path": "q.zip"})
	c.eq("q/p/s/b.txt", "B")
	for i, evil := range []string{"../../evil.txt", "/abs.txt", `..\evil.txt`, "a/../../evil.txt"} {
		n := fmt.Sprintf("evil%d.zip", i)
		c.put(n, makeZip(map[string]string{"ok.txt": "ok", evil: "bad"}))
		c.want(422, "POST", "/api/extract", map[string]string{"path": n})
		c.eq(fmt.Sprintf("evil%d/ok.txt", i), "<missing>")
	}
	c.put("broken.zip", "not a zip")
	c.want(422, "POST", "/api/extract", map[string]string{"path": "broken.zip"})
	w := c.do("GET", "/api/zip"+q("p"), nil)
	if z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len())); err != nil || len(z.File) != 4 {
		t.Fatal(err)
	}
}

func TestShares(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	c.put("f.txt", "shared")
	c.put("private.txt", "no")
	tok := c.want(200, "POST", "/api/shares", map[string]any{"path": "f.txt", "hours": 1})["token"].(string)
	mine := c.cookie
	c.cookie = "" // a visitor
	if w := c.do("GET", "/s/"+tok, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "f.txt") {
		t.Fatal(w.Code)
	}
	w := c.do("GET", "/s/"+tok+"/download", nil)
	if w.Body.String() != "shared" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(w.Body, w.Header())
	}
	c.want(401, "GET", "/api/shares", nil)
	c.want(404, "GET", "/s/wrong", nil)
	c.app.shareMu.Lock()
	s := c.app.shares[tok]
	s.Expires = time.Now().Add(-time.Minute).UnixMilli()
	c.app.shares[tok] = s
	c.app.shareMu.Unlock()
	c.want(404, "GET", "/s/"+tok, nil)
	c.want(303, "GET", "/s/"+tok+"/download", nil)
	c.cookie = mine
	tok = c.want(200, "POST", "/api/shares", map[string]any{"path": "f.txt"})["token"].(string)
	c.want(200, "DELETE", "/api/shares/"+tok, nil)
	c.want(404, "GET", "/s/"+tok, nil)
}

func TestUploadedHTMLNeverRuns(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	c.put("x.html", "<script>alert(1)</script>")
	c.put("x.svg", "<svg/>")
	h := c.do("GET", "/api/raw"+q("x.html"), nil).Header()
	if !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal(h)
	}
	if h = c.do("GET", "/api/raw"+q("x.svg"), nil).Header(); !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal(h)
	}
}

func TestCleanupKeepsFreshItems(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	c.put("a", "1")
	c.want(200, "POST", "/api/delete", map[string]any{"items": []string{"a"}})
	c.app.pruneTrash(time.Now())
	if len(c.want(200, "GET", "/api/trash", nil)["items"].([]any)) != 1 {
		t.Fatal("removed too early")
	}
	c.app.pruneTrash(time.Now().Add(trashLife + time.Hour))
	if len(c.want(200, "GET", "/api/trash", nil)["items"].([]any)) != 0 {
		t.Fatal("not removed")
	}
}
