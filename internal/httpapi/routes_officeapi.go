package httpapi

import (
	"crypto/subtle"
	"strings"
)

// APITokenEnv is the environment variable the Office API's token comes from.
const APITokenEnv = "AGENT_OFFICE_API_TOKEN"

// APIPrefix is where the Office API lives: HTTP and JSON for scripts and other tools, signed in
// with `Authorization: Bearer <token>` rather than a browser's cookie.
const APIPrefix = "/api/v1/"

// officeAPIRoute checks the token, then hands the request to the office.
var officeAPIRoute = Route{Prefix: APIPrefix, Public: true, Handle: func(o *Office, r *Request) {
	if o.APIToken == "" {
		Send(r.W, 404, map[string]string{"error": "The Office API is off: start the office with " + APITokenEnv + " set"})
		return
	}
	if !TokenMatches(r.R.Header.Get("Authorization"), o.APIToken) {
		Send(r.W, 401, map[string]string{"error": "Send the office's API token: Authorization: Bearer <token>"}, [2]string{"WWW-Authenticate", `Bearer realm="agent-office"`})
		return
	}
	if o.OfficeAPI == nil {
		Send(r.W, 503, map[string]string{"error": "The office is still opening"})
		return
	}
	o.OfficeAPI(r.W, r.R)
}}

// TokenMatches says whether an Authorization header carries token, compared in constant time.
func TokenMatches(header, token string) bool {
	got, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(token)) == 1
}
