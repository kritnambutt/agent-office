// Package auth is signing in: the shared office password, people's own accounts, one-time sign-in
// links and session cookies, as src/server/auth.ts does it. Cookies are made and checked exactly as
// the Node office does, from the same secret, so a browser signed in to one is signed in to the other.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/accounts"
	"github.com/kritnambutt/agent-office/internal/config"
)

const (
	CookieName  = "ao_session"
	sessionTTL  = 14 * 24 * time.Hour
	maxAttempts = 10
	window      = 5 * time.Minute
	// maxLinks is how many sign-in links can wait to be used; making one more forgets the oldest.
	maxLinks = 8
)

// Session is a signed-in browser: with its own account, or (Account nil) with the shared office password.
type Session struct {
	Account *accounts.Account
}

type attempt struct {
	count   int
	resetAt time.Time
}

// Auth checks passwords and issues and reads session cookies.
type Auth struct {
	verifier, salt []byte
	// key signs shared-password sessions. It's made from the password too, so changing it signs those out.
	key []byte
	// accountKey signs account sessions, which outlive a change of the shared password.
	accountKey []byte
	accounts   *accounts.Accounts

	mu       sync.Mutex
	attempts map[string]*attempt
	links    []string // hashes of the sign-in links' keys not used yet, oldest first
}

// New makes the sign-in of an office with this password verifier, salt and session secret.
func New(verifier, salt []byte, secret string, acc *accounts.Accounts) *Auth {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("session:"))
	m.Write(verifier)
	key := m.Sum(nil)
	m = hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("account-session:"))
	return &Auth{verifier: verifier, salt: salt, key: key, accountKey: m.Sum(nil), accounts: acc, attempts: map[string]*attempt{}}
}

// CheckPassword says whether candidate is the shared office password.
func (a *Auth) CheckPassword(candidate string) bool {
	return subtle.ConstantTimeCompare(config.HashPassword(candidate, a.salt), a.verifier) == 1
}

// CheckToken compares a token with the expected one in constant time.
func (a *Auth) CheckToken(candidate, expected string) bool {
	h := func(s string) []byte {
		m := hmac.New(sha256.New, a.key)
		m.Write([]byte(s))
		return m.Sum(nil)
	}
	return subtle.ConstantTimeCompare(h(candidate), h(expected)) == 1
}

// AllowAttempt counts a sign-in attempt from ip; false once it has used up its window.
func (a *Auth) AllowAttempt(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if len(a.attempts) > 10_000 {
		for k, v := range a.attempts {
			if v.resetAt.Before(now) {
				delete(a.attempts, k)
			}
		}
	}
	rec := a.attempts[ip]
	if rec == nil || rec.resetAt.Before(now) {
		a.attempts[ip] = &attempt{count: 1, resetAt: now.Add(window)}
		return true
	}
	rec.count++
	return rec.count <= maxAttempts
}

// RecordSuccess forgets ip's failed attempts.
func (a *Auth) RecordSuccess(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.attempts, ip)
}

func linkHash(key string) string {
	d := sha256.Sum256([]byte(key))
	return hex.EncodeToString(d[:])
}

// LinkKey is the key of a sign-in link that works once, for whoever started the office in a
// terminal: it signs in like the shared password. Only its hash is kept, in memory.
func (a *Auth) LinkKey() string {
	b := make([]byte, 24)
	rand.Read(b)
	key := base64.RawURLEncoding.EncodeToString(b)
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.links) >= maxLinks {
		a.links = a.links[1:]
	}
	a.links = append(a.links, linkHash(key))
	return key
}

// UseLinkKey uses up a sign-in link: true the first time its key is given, never again.
func (a *Auth) UseLinkKey(key string) bool {
	if key == "" {
		return false
	}
	h := linkHash(key)
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, l := range a.links {
		if l == h {
			a.links = append(a.links[:i], a.links[i+1:]...)
			return true
		}
	}
	return false
}

type body struct {
	Exp int64  `json:"exp"`
	N   string `json:"n"`
	U   string `json:"u,omitempty"`
}

// Issue is a session cookie's value: for that account, or for the shared password when accountID is "".
func (a *Auth) Issue(accountID string) string {
	n := make([]byte, 8)
	rand.Read(n)
	b, _ := json.Marshal(body{Exp: time.Now().Add(sessionTTL).UnixMilli(), N: hex.EncodeToString(n), U: accountID})
	payload := base64.RawURLEncoding.EncodeToString(b)
	return payload + "." + a.sign(payload, accountID != "")
}

// Verify is who a cookie signs in, if anyone. A revoked account, or the shared password once it's
// switched off, stops working at once, whatever the cookie's expiry says.
func (a *Auth) Verify(token string) *Session {
	dot := strings.IndexByte(token, '.')
	if dot < 1 {
		return nil
	}
	payload := token[:dot]
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(payload, "="))
	if err != nil {
		return nil
	}
	var b map[string]any
	if json.Unmarshal(raw, &b) != nil || b == nil {
		return nil
	}
	accountID, _ := b["u"].(string)
	if !hmac.Equal([]byte(token[dot+1:]), []byte(a.sign(payload, accountID != ""))) {
		return nil
	}
	exp, ok := b["exp"].(float64)
	if !ok || exp <= float64(time.Now().UnixMilli()) {
		return nil
	}
	if accountID == "" {
		if a.accounts.SharedPassword() {
			return &Session{}
		}
		return nil
	}
	if acc := a.accounts.Get(accountID); acc != nil {
		return &Session{Account: acc}
	}
	return nil
}

// FromRequest is who the request's session cookie (for this port) signs in.
func (a *Auth) FromRequest(r *http.Request) *Session {
	return a.Verify(ParseCookies(r.Header.Get("Cookie"))[cookieName(r)])
}

// FromAnyCookie says whether any office session cookie on this host is good, whatever port it's for.
func (a *Auth) FromAnyCookie(r *http.Request) bool {
	for name, value := range ParseCookies(r.Header.Get("Cookie")) {
		if officeCookie.MatchString(name) && a.Verify(value) != nil {
			return true
		}
	}
	return false
}

// Cookie is the Set-Cookie header that signs a browser in with token.
func (a *Auth) Cookie(r *http.Request, token string, secure bool) string {
	s := fmt.Sprintf("%s=%s; Path=/; HttpOnly; SameSite=Lax; Max-Age=%d", cookieName(r), token, int(sessionTTL.Seconds()))
	if secure {
		s += "; Secure"
	}
	return s
}

// ClearCookie is the Set-Cookie header that signs a browser out.
func (a *Auth) ClearCookie(r *http.Request) string {
	return cookieName(r) + "=; Path=/; HttpOnly; SameSite=Lax; Max-Age=0"
}

func (a *Auth) sign(payload string, account bool) string {
	k := a.key
	if account {
		k = a.accountKey
	}
	m := hmac.New(sha256.New, k)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

var portRe = regexp.MustCompile(`:(\d+)$`)

// cookieName gives each port its own cookie: cookies ignore ports, and offices can share a host.
func cookieName(r *http.Request) string {
	if m := portRe.FindStringSubmatch(r.Host); m != nil {
		return CookieName + "_" + m[1]
	}
	return CookieName
}

var officeCookie = regexp.MustCompile(`^` + CookieName + `(?:_\d+)?$`)

// ParseCookies reads a Cookie header. A malformed value is kept as it is.
func ParseCookies(header string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(header, ";") {
		i := strings.IndexByte(part, '=')
		if i < 0 {
			continue
		}
		raw := strings.TrimSpace(part[i+1:])
		v, err := url.PathUnescape(raw)
		if err != nil {
			v = raw
		}
		out[strings.TrimSpace(part[:i])] = v
	}
	return out
}

// WithoutOfficeCookies is the Cookie header without the office's session cookies.
func WithoutOfficeCookies(header string) string {
	var kept []string
	for _, part := range strings.Split(header, ";") {
		name, _, _ := strings.Cut(part, "=")
		if !officeCookie.MatchString(strings.TrimSpace(name)) {
			kept = append(kept, part)
		}
	}
	return strings.TrimSpace(strings.Join(kept, ";"))
}
