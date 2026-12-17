package office

// Your own Claude and GitHub sign-ins (internal/signins, src/server/ws/handlers/signins.ts), and
// what has to be true before something happens for someone (src/server/office/gates.ts). Accounts
// only: the shared password runs on the office's own.

import (
	"slices"
	"strconv"
	"strings"

	"github.com/kritnambutt/agent-office/internal/github"
	"github.com/kritnambutt/agent-office/internal/protocol"
	"github.com/kritnambutt/agent-office/internal/providers"
	"github.com/kritnambutt/agent-office/internal/serial"
	"github.com/kritnambutt/agent-office/internal/signins"
	"github.com/kritnambutt/agent-office/internal/workers"
)

func init() {
	handle(map[string]handler{
		"signins.get":     signinsGet,
		"signins.start":   signinsStart,
		"signins.code":    signinsCode,
		"signins.cancel":  signinsCancel,
		"signins.token":   signinsToken,
		"signins.office":  signinsOffice,
		"signins.signout": signinsSignout,
	})
}

// officeEnv is the office's own environment, which everyone's is built on.
func officeEnv() map[string]string {
	env := map[string]string{}
	for _, kv := range workers.ChildEnv() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

// openSignins starts everyone's own sign-ins: an account's state goes to its own browsers as it changes.
func (o *Office) openSignins() {
	o.signinsOut = serial.New()
	claude := "claude"
	if providers.Configured(o.cfg.AgentCmd) == "claude" {
		claude = o.cfg.AgentCmd
	}
	o.signins = signins.New(signins.Options{
		DataDir: o.cfg.DataDir,
		Claude:  workers.Resolve(claude),
		Gh:      workers.Resolve("gh"),
		Base:    officeEnv,
		MayUseOffice: func(id string) bool {
			a := o.http.Accounts.Get(id)
			return a != nil && a.Role == "admin"
		},
		OnChange: func(id string) {
			o.signinsOut.Push(func() {
				o.mu.Lock()
				defer o.mu.Unlock()
				o.sendSignins(id)
			})
		},
	})
	// Accounts revoked from the terminal while the office was closed leave their sign-ins behind.
	if o.http.Accounts.UnreadableFile() == "" {
		ids := map[string]bool{}
		for _, a := range o.http.Accounts.State(nil).Accounts {
			ids[a.ID] = true
		}
		o.signins.Prune(ids)
	}
}

func (o *Office) closeSignins() {
	o.signins.Shutdown()
	o.signinsOut.Close()
}

// sendSignins tells id's browsers what their sign-ins are now; o.mu is held.
func (o *Office) sendSignins(id string) {
	var state *protocol.SignInsState
	for _, c := range o.clients {
		if c.accountID == id && !c.out {
			if state == nil {
				s := o.signins.State(id)
				state = &s
			}
			o.sendTo(c, protocol.SigninsMsg{T: "signins", State: *state})
		}
	}
}

// lookSignins looks again at who id is signed in as, and tells them.
func (o *Office) lookSignins(id string) { go o.signins.Look(id, true) }

// accountOf is the account c is signed in with; on the shared password there's none, and they're told why.
func (o *Office) accountOf(c *Client) string {
	if c.accountID == "" {
		o.warn(c, "On the shared office password, workers run on the office's own sign-ins")
	}
	return c.accountID
}

func whichOf(msg Msg) string {
	if msg["which"] == signins.GitHub {
		return signins.GitHub
	}
	return signins.Claude
}

func signinsGet(o *Office, c *Client, _ Msg) {
	id := o.accountOf(c)
	if id == "" {
		return
	}
	o.sendTo(c, protocol.SigninsMsg{T: "signins", State: o.signins.State(id)})
	o.lookSignins(id)
}

// later runs what may take a while (a sign-in's command) off the office's lock, and warns c with
// what it says went wrong.
func (o *Office) later(c *Client, do func() string) {
	go func() {
		if err := do(); err != "" {
			o.mu.Lock()
			defer o.mu.Unlock()
			o.warn(c, err)
		}
	}()
}

func signinsStart(o *Office, c *Client, msg Msg) {
	if id := o.accountOf(c); id != "" {
		which := whichOf(msg)
		o.later(c, func() string { return o.signins.Start(id, which) })
	}
}

func signinsCode(o *Office, c *Client, msg Msg) {
	if id := o.accountOf(c); id != "" {
		o.warn(c, o.signins.Code(id, str(msg["code"], 4096)))
	}
}

func signinsCancel(o *Office, c *Client, msg Msg) {
	if id := o.accountOf(c); id != "" {
		which := whichOf(msg)
		go o.signins.Cancel(id, which)
	}
}

func signinsToken(o *Office, c *Client, msg Msg) {
	if id := o.accountOf(c); id != "" {
		which, token := whichOf(msg), str(msg["token"], 4096)
		o.later(c, func() string { return o.signins.Token(id, which, token) })
	}
}

func signinsOffice(o *Office, c *Client, msg Msg) {
	if id := o.accountOf(c); id != "" {
		o.warn(c, o.signins.UseOffice(id, whichOf(msg)))
	}
}

func signinsSignout(o *Office, c *Client, msg Msg) {
	if id := o.accountOf(c); id != "" {
		which := whichOf(msg)
		go o.signins.SignOut(id, which)
	}
}

// withSignIn runs do once c has a sign-in of their own to which (only accounts need one: on the
// shared password it's the office's own; "" needs none). Without one it looks again, since they may
// have just signed in from a shell, and otherwise tells them why (refused, else a toast) and opens
// their sign-ins. o.mu is held, and is again when do runs.
func (o *Office) withSignIn(c *Client, which string, do func(), refused func(why string)) {
	id := c.accountID
	if which == "" || id == "" || o.signins.Ready(id, which) {
		do()
		return
	}
	go func() {
		o.signins.Look(id, true)
		o.mu.Lock()
		defer o.mu.Unlock()
		if c.out || !slices.Contains(o.clients, c) {
			return
		}
		if o.signins.Ready(id, which) {
			do()
			return
		}
		why := signins.Why(which)
		if refused != nil {
			refused(why)
		} else {
			o.warn(c, why)
		}
		o.sendTo(c, protocol.SigninsNeededMsg{T: "signins.needed", Which: protocol.SignInKind(which), Why: why})
	}()
}

// withGitHub runs do with how the office acts on GitHub for c: as them, or as itself (nil: no
// account, or an admin's choice). o.mu is held, and is again when do runs.
func (o *Office) withGitHub(c *Client, do func(as *github.As), refused func(why string)) {
	o.withSignIn(c, signins.GitHub, func() {
		as, why := o.ghAs(c.accountID)
		if why == "" {
			do(as)
		} else if refused != nil {
			refused(why)
		} else {
			o.warn(c, why)
		}
	}, refused)
}

// ghAs is how the office runs gh for an account owner ("" for none): as them, as itself (nil), or
// why it can't.
func (o *Office) ghAs(owner string) (*github.As, string) {
	if owner == "" {
		return nil, ""
	}
	env, why := o.signins.GhAs(owner)
	if why != "" || env == nil {
		return nil, why
	}
	return &github.As{Env: env}, ""
}

// gitEnv is the environment git and gh run with for c: their own GitHub sign-in's, or nil for the office's.
func (o *Office) gitEnv(c *Client) []string {
	if c.accountID == "" {
		return nil
	}
	return signins.Environ(o.signins.Apply(c.accountID, officeEnv(), nil, signins.GitHub))
}

// claudeFor is the sign-in a worker of provider's needs on its account: Claude's, for Claude.
func claudeFor(provider string) string {
	if provider == "claude" {
		return signins.Claude
	}
	return ""
}

// claimIssue is a worker taking issue n: it comes off the queue, moves to In progress on the board
// and is assigned on GitHub, as owner ("" for the office). What went wrong goes to warn. o.mu is held.
func (o *Office) claimIssue(f *Floor, n int, owner string, warn func(string)) {
	f.queue.DropIssue(n)
	couldnt := "Couldn't assign issue #" + strconv.Itoa(n) + " on GitHub: "
	as, why := o.ghAs(owner)
	if why != "" {
		warn(couldnt + why)
		return
	}
	go func() {
		if err := f.github.Claim(n, as); err != "" {
			o.mu.Lock()
			defer o.mu.Unlock()
			warn(couldnt + err)
		}
	}()
}
