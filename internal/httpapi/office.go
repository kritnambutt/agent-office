// Package httpapi is the office's web server: its HTTP routes, the client bundle and signing in.
package httpapi

import (
	"context"
	"github.com/kritnambutt/hive-deck/internal/agentlogin"
	"github.com/kritnambutt/hive-deck/internal/phone"
	"github.com/kritnambutt/hive-deck/internal/push"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kritnambutt/hive-deck/internal/accounts"
	"github.com/kritnambutt/hive-deck/internal/agyswarm"
	"github.com/kritnambutt/hive-deck/internal/artifacts"
	"github.com/kritnambutt/hive-deck/internal/auth"
	"github.com/kritnambutt/hive-deck/internal/board"
	"github.com/kritnambutt/hive-deck/internal/config"
	"github.com/kritnambutt/hive-deck/internal/deps"
	"github.com/kritnambutt/hive-deck/internal/providers"
	"github.com/kritnambutt/hive-deck/internal/relay"
	"github.com/kritnambutt/hive-deck/internal/voice"
)

// Office is what the routes share. It grows a part at a time as the server is ported.
type Office struct {
	Cfg      *config.Config
	Accounts *accounts.Accounts
	Auth     *auth.Auth
	// Public is the client bundle.
	Public fs.FS
	// OfficeName is what the office is called where it has no project of its own to go by.
	OfficeName string
	// Models are the models each provider's own CLI lists, for the ones that list them.
	Models map[string]*providers.Catalogue
	// Ready is each provider's CLI: installed, signed in, and by which route.
	Ready *providers.Checker
	// Journals are the open floors' event logs, for replaying; the live office sets it.
	Journals func() []Journal
	// Ledger is the office's ledger of spend, for the spend route; the live office sets it.
	Ledger func() LedgerView
	// GitHub answers the issue and PR windows (/api/gh/*); the live office sets it.
	GitHub http.HandlerFunc
	// Changes serves a changed picture to the Changes window (/api/changes/file); the live office sets it.
	Changes http.HandlerFunc
	// Conversation is a worker's conversation as a chat (/api/conversation), and WorkFiles the folder
	// it works in (/api/workfiles), for the phone; the live office sets them.
	Conversation http.HandlerFunc
	WorkFiles    http.HandlerFunc
	// Search answers the 🔎 search (/api/search), and TermDrop takes files dropped into a terminal
	// (/api/term/drop); the live office sets them.
	Search   http.HandlerFunc
	TermDrop http.HandlerFunc
	// WhiteboardFile serves and keeps the pictures on a floor's whiteboard (/api/whiteboard/file).
	WhiteboardFile http.HandlerFunc
	// Docs is the bookshelf (/api/docs, /api/docs/file, /api/docs/picture).
	Docs http.HandlerFunc
	// Swarms reads the swarms Antigravity runs on this machine (~/.gemini).
	Swarms *agyswarm.Reader
	// Services is the workers' web servers by port, for service tunnels, and Forwards their list
	// for `agent-office tunnel`; the live office sets them.
	Services relay.Lookup
	Forwards func() any
	// AccountsChanged tells the office someone joined with an invite; the live office sets it.
	AccountsChanged func()
	// Push sends web push notifications to the browsers that turned them on in /lite.
	Push *push.Push
	// Phone puts the office on this computer's Tailscale network for a phone (internal/phone).
	Phone *phone.Phone
	// APIToken is the Office API's bearer token, from AGENT_OFFICE_API_TOKEN: "" turns the API
	// (/api/v1/*) off. OfficeAPI answers it once the token checks out; the live office sets it.
	APIToken  string
	OfficeAPI http.HandlerFunc
	// Artifacts are the pages agents made (internal/artifacts), and ArtifactsFunnel the Tailscale
	// Funnel that takes their public links to the internet; the live office starts that one.
	Artifacts       *artifacts.Store
	ArtifactsFunnel *artifacts.Funnel
	// Voice is the ears: dictation as text on this computer, with whisper.cpp (internal/voice).
	Voice *voice.Ears
	// Deps is Settings › Setup: what the features need on this computer, and installing it (internal/deps).
	Deps *deps.Manager
	// Logins is Settings › Sign-ins: signing this computer's agent CLIs in (internal/agentlogin).
	Logins *agentlogin.Manager

	done context.Context
	stop context.CancelFunc
}

// New is an office for cfg, serving the client bundle public.
func New(cfg *config.Config, public fs.FS) *Office {
	acc := accounts.New(cfg.DataDir)
	name := "the office"
	if cfg.Project != "" {
		name = filepath.Base(cfg.Project)
	}
	// The model lists come from the provider's own CLI: the office's --agent when it's that one.
	cli := func(provider string) string {
		command := providers.Command(provider, cfg.AgentCmd)
		if strings.Contains(command, "/") {
			if abs, err := filepath.Abs(command); err == nil {
				return abs
			}
		}
		return command
	}
	done, stop := context.WithCancel(context.Background())
	var swarms *agyswarm.Reader
	if home, err := os.UserHomeDir(); err == nil {
		swarms = agyswarm.New(home)
	}
	if cfg.DataDir != "" {
		if swarms == nil {
			swarms = &agyswarm.Reader{Roots: map[string]string{}}
		}
		// The office's own /team and /swarm boards (internal/board), laid out as Antigravity's.
		swarms.Roots[board.App] = board.Root(cfg.DataDir)
	}
	home, _ := os.UserHomeDir()
	var arts *artifacts.Store
	var ears *voice.Ears
	if cfg.DataDir != "" {
		arts = artifacts.Open(filepath.Join(cfg.DataDir, "artifacts"))
		ears = voice.New(cfg.DataDir)
	}
	setup := deps.New(deps.NewEnv(cfg.DataDir, ears))
	setup.CatalogURL = deps.CatalogSource(os.Getenv)
	ready := providers.NewChecker(cli, cfg.Dir, os.Getenv, home, nil)
	logins := agentlogin.New(agentlogin.Options{Command: cli, Dir: cfg.Dir, Changed: ready.Forget})
	return &Office{Artifacts: arts, Voice: ears, Deps: setup, Logins: logins, Phone: phone.New(cfg.DataDir, cfg.Host, cfg.Port, cfg.Tailnet), Ready: ready, Swarms: swarms, Cfg: cfg, Accounts: acc, Auth: auth.New(cfg.Verifier, cfg.Salt, cfg.Secret, acc), Public: public, OfficeName: name, Models: providers.Catalogues(cli, cfg.Dir), APIToken: strings.TrimSpace(os.Getenv(APITokenEnv)), done: done, stop: stop}
}

// Close ends what the routes keep open (the replay streams), as the office closes.
func (o *Office) Close() {
	o.stop()
	if o.Logins != nil {
		o.Logins.Close()
	}
	if o.Voice != nil {
		o.Voice.Close()
	}
}

func (o *Office) closing() context.Context { return o.done }

// Handler answers every HTTP request the office takes.
func (o *Office) Handler() http.Handler { return o.handler(Routes) }

// SignInLink is a link (path and fragment) that signs one browser in, once.
func (o *Office) SignInLink() string { return "/login#key=" + o.Auth.LinkKey() }

// Me is who a browser is signed in as, for the client.
type Me struct {
	Account *MeAccount `json:"account,omitempty"`
	Admin   bool       `json:"admin"`
}

// MeAccount is the account part of Me.
type MeAccount struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// MeOf is who an account (or, with "", the shared password) is to the client.
func (o *Office) MeOf(accountID string) Me {
	if a := o.Accounts.Get(accountID); a != nil {
		return Me{Account: &MeAccount{Name: a.Name, Role: a.Role}, Admin: a.Role == accounts.RoleAdmin}
	}
	return Me{Admin: accountID == ""}
}
