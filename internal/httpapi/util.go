package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/config"
)

// ClientIP is who's asking: the request's peer, or with --trust-proxy the hop our proxy added.
func ClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		// The rightmost hop is the one our proxy appended; anything left of it is client-controlled.
		if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
			parts := strings.Split(fwd, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// IsSecure says whether the browser reached the office over https.
func IsSecure(r *http.Request, cfg *config.Config) bool {
	return cfg.TLS != nil || (cfg.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https")
}

// SameOrigin says whether the page asking is the office itself, so another site can't use a visitor's cookie.
func SameOrigin(r *http.Request, cfg *config.Config) bool {
	origin := r.Header.Get("Origin")
	host := r.Host
	if cfg.TrustProxy && r.Header.Get("X-Forwarded-Host") != "" {
		host = r.Header.Get("X-Forwarded-Host")
	}
	u, err := url.Parse(origin)
	return origin != "" && err == nil && u.Host == host
}

// ErrTooLarge is what ReadBody says of a body over its limit.
var ErrTooLarge = errors.New("too large")

// ReadBody reads at most limit bytes of the request's body.
func ReadBody(r *http.Request, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}

// Send answers with JSON, never cached.
func Send(w http.ResponseWriter, status int, body any, headers ...[2]string) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	for _, kv := range headers {
		h.Add(kv[0], kv[1])
	}
	w.WriteHeader(status)
	// As JSON.stringify writes it: no HTML escaping and no newline at the end.
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(body)
	w.Write(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
}

// Str is a request field as a string of at most max UTF-16 units (JavaScript's slice), or "" when it isn't one.
func Str(v any, max int) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	units := 0
	for i, r := range s {
		w := len(utf16.Encode([]rune{r}))
		if units+w > max {
			return s[:i]
		}
		units += w
	}
	return s
}
