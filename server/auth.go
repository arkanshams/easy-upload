package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	accountFile   = "account.json"
	sessionFile   = "sessions.json"
	cookieName    = "__Host-barandaz"
	sessionLife   = 30 * 24 * time.Hour
	failWindow    = 15 * time.Minute
	failLimit     = 6
	argonMemoryKB = 64 * 1024
)

type account struct {
	Username     string `json:"username"`
	PasswordHash string `json:"passwordHash"`
	TOTPSecret   string `json:"totpSecret,omitempty"`
	Epoch        string `json:"epoch"` // changes on every setup, which ends old sessions
}

type session struct {
	Expires time.Time `json:"expires"`
	Epoch   string    `json:"epoch"`
}

type authStore struct {
	dir      string
	mu       sync.Mutex
	sessions map[string]session // keyed by the hash of the cookie value
	fails    map[string][]time.Time
	lastStep uint64
	hashing  chan struct{} // argon2 is memory hungry: two at a time
}

func newAuthStore(dir string) (*authStore, error) {
	a := &authStore{dir: dir, sessions: map[string]session{}, fails: map[string][]time.Time{}, hashing: make(chan struct{}, 2)}
	if err := loadJSON(dir, sessionFile, &a.sessions); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *authStore) account() (account, error) {
	var acc account
	b, err := os.ReadFile(filepath.Join(a.dir, accountFile))
	if err != nil {
		return acc, err
	}
	return acc, json.Unmarshal(b, &acc)
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenKey(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func hashPassword(p string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key := argon2.IDKey([]byte(p), salt, 3, argonMemoryKB, 2, 32)
	return base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key)
}

func checkPassword(stored, p string) bool {
	s, k, ok := strings.Cut(stored, "$")
	if !ok {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(s)
	want, err2 := base64.RawStdEncoding.DecodeString(k)
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(p), salt, 3, argonMemoryKB, 2, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func newTOTPSecret() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return b32.EncodeToString(b)
}

func otpauthURI(user, secret string) string {
	return "otpauth://totp/" + url.PathEscape("Barandaz:"+user) + "?secret=" + secret + "&issuer=Barandaz"
}

func totpCode(secret string, step uint64) string {
	key, err := b32.DecodeString(secret)
	if err != nil {
		return ""
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], step)
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	o := sum[19] & 0xf
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[o:o+4])&0x7fffffff)%1_000_000)
}

// checkTOTP accepts the current step and one either side, never one already used.
func checkTOTP(secret, code string, now time.Time, after uint64) (uint64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	cur := uint64(now.Unix() / 30)
	for step := cur - 1; step <= cur+1; step++ {
		want := totpCode(secret, step)
		if step > after && want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// clientIP trusts nginx's header only when the connection comes from this machine.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if real := net.ParseIP(r.Header.Get("X-Real-IP")); real != nil {
			host = real.String()
		}
	}
	// One IPv6 customer owns a whole /64.
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String()
	}
	return host
}

// reserveAttempt counts the attempt before the slow check, so parallel guesses cannot slip by.
func (a *authStore) reserveAttempt(ip string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	keep := a.fails[ip][:0]
	for _, t := range a.fails[ip] {
		if now.Sub(t) < failWindow {
			keep = append(keep, t)
		}
	}
	if len(keep) >= failLimit {
		a.fails[ip] = keep
		return false
	}
	a.fails[ip] = append(keep, now)
	return true
}

func (a *authStore) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password, Code string }
	if !readJSON(w, r, &in) {
		return
	}
	ip := clientIP(r)
	if !a.reserveAttempt(ip, time.Now()) {
		w.Header().Set("Retry-After", "900")
		fail(w, http.StatusTooManyRequests, "locked", "Too many attempts. Try again in 15 minutes.")
		return
	}
	acc, err := a.account()
	if err != nil {
		fail(w, 500, "no_account", "No account is set up on the server.")
		return
	}
	a.hashing <- struct{}{}
	okPass := checkPassword(acc.PasswordHash, in.Password)
	<-a.hashing
	ok := okPass && subtle.ConstantTimeCompare([]byte(acc.Username), []byte(in.Username)) == 1

	a.mu.Lock()
	defer a.mu.Unlock()
	if ok && acc.TOTPSecret != "" {
		if strings.TrimSpace(in.Code) == "" {
			fail(w, http.StatusUnauthorized, "code_needed", "Enter the 6-digit code from your authenticator app.")
			return
		}
		var step uint64
		if step, ok = checkTOTP(acc.TOTPSecret, in.Code, time.Now(), a.lastStep); ok {
			a.lastStep = step
		}
	}
	if !ok {
		fail(w, http.StatusUnauthorized, "bad_login", "Those details do not match. Check the username and password.")
		return
	}
	delete(a.fails, ip)
	tok := randomToken()
	a.sessions[tokenKey(tok)] = session{Expires: time.Now().Add(sessionLife), Epoch: acc.Epoch}
	if err := saveJSON(a.dir, sessionFile, a.sessions); err != nil {
		serverError(w, err)
		return
	}
	setCookie(w, tok, int(sessionLife.Seconds()))
	writeJSON(w, map[string]any{"username": acc.Username})
}

func setCookie(w http.ResponseWriter, v string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: v, Path: "/", MaxAge: age, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

func (a *authStore) valid(r *http.Request) (account, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return account{}, false
	}
	a.mu.Lock()
	s, ok := a.sessions[tokenKey(c.Value)]
	a.mu.Unlock()
	if !ok || time.Now().After(s.Expires) {
		return account{}, false
	}
	acc, err := a.account()
	return acc, err == nil && acc.Epoch == s.Epoch
}

func (a *authStore) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		a.mu.Lock()
		delete(a.sessions, tokenKey(c.Value))
		err := saveJSON(a.dir, sessionFile, a.sessions)
		a.mu.Unlock()
		if err != nil {
			serverError(w, err)
			return
		}
	}
	setCookie(w, "", -1)
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *authStore) prune(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, s := range a.sessions {
		if now.After(s.Expires) {
			delete(a.sessions, k)
		}
	}
	for ip, f := range a.fails {
		if len(f) == 0 || now.Sub(f[len(f)-1]) > failWindow {
			delete(a.fails, ip)
		}
	}
	_ = saveJSON(a.dir, sessionFile, a.sessions)
}
