package office

import (
	"os"
	"strings"
)

// LoginCheckEnv turns the sign-in check before a hire off when it's "off".
const LoginCheckEnv = "AGENT_OFFICE_LOGIN_CHECK"

// openReadiness asks every agent CLI whether it's signed in, in the background, so the first hire
// has an answer to go by.
func (o *Office) openReadiness() {
	if o.http.Ready != nil && !loginCheckOff() {
		o.http.Ready.Warm()
	}
}

func loginCheckOff() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv(LoginCheckEnv)), "off")
}

// signedOut is why a worker hired on the office's own sign-in can't start with provider: the CLI
// said it's signed out when last asked. A hire never waits for the CLI.
func (o *Office) signedOut(provider string) string {
	if o.http.Ready == nil || loginCheckOff() {
		return ""
	}
	return o.http.Ready.Known(provider)
}
