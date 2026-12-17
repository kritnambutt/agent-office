// agent-office is the office as one Go binary, with the client built in (docs/go-port.md has how
// it was ported from the Node server). `make start` builds and runs it.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/kritnambutt/hive-deck/internal/artifacts"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/kritnambutt/hive-deck/internal/accounts"
	"github.com/kritnambutt/hive-deck/internal/board"
	"github.com/kritnambutt/hive-deck/internal/browser"
	"github.com/kritnambutt/hive-deck/internal/code"
	"github.com/kritnambutt/hive-deck/internal/config"
	"github.com/kritnambutt/hive-deck/internal/deps"
	"github.com/kritnambutt/hive-deck/internal/desktop"
	"github.com/kritnambutt/hive-deck/internal/hands"
	"github.com/kritnambutt/hive-deck/internal/httpapi"
	liveoffice "github.com/kritnambutt/hive-deck/internal/office"
	"github.com/kritnambutt/hive-deck/internal/officequeue"
	"github.com/kritnambutt/hive-deck/internal/officeworkers"
	"github.com/kritnambutt/hive-deck/internal/project"
	"github.com/kritnambutt/hive-deck/internal/providers"
	"github.com/kritnambutt/hive-deck/internal/prune"
	"github.com/kritnambutt/hive-deck/internal/pty"
	"github.com/kritnambutt/hive-deck/internal/squeeze"
	"github.com/kritnambutt/hive-deck/internal/tunnel"
	"github.com/kritnambutt/hive-deck/internal/version"
	"github.com/kritnambutt/hive-deck/internal/videogen"
	"github.com/kritnambutt/hive-deck/internal/web"
	"github.com/kritnambutt/hive-deck/internal/webtools"
)

func main() {
	log.SetFlags(0)
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version":
			fmt.Println("agent-office", version.Version)
			return
		case "tunnel":
			// On your own computer: every worker's web server opens here (internal/tunnel).
			os.Exit(tunnel.Main(args[1:]))
		case "ptyhost":
			// The workers' terminal host, which the office starts (internal/pty): not for people.
			os.Exit(pty.RunHost(args[1:]))
		case "hook":
			// What an agent's hooks run to report to the office (internal/providers): not for people.
			providers.RunHook(args[1:], os.Stdin, os.Stdout, os.Getenv)
			return
		case "squeeze":
			// A command with its output cut down for an agent (internal/squeeze): workers' hooks use it.
			os.Exit(squeeze.Main(args[1:], squeeze.IO{}))
		case "run":
			// `agent-office run -- command…`: squeeze by its plan name, for a person or a script.
			os.Exit(squeeze.Main(args[1:], squeeze.IO{}))
		case "recall":
			// `agent-office recall [--store dir] <id>`: all of what squeeze cut from one command's
			// output (a worker's terminal knows its floor's store).
			if len(args) < 2 {
				fmt.Fprintln(os.Stderr, "usage: agent-office recall [--store dir] <id>")
				os.Exit(2)
			}
			os.Exit(squeeze.Main(append(slices.Clone(args[1:len(args)-1]), "--full", args[len(args)-1]), squeeze.IO{}))
		case "office-code":
			// The office's code tools, as an MCP server or from a worker's shell (internal/code).
			os.Exit(code.Main(args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv))
		case "office-hands":
			// Computer use: the screen, mouse and keyboard as an MCP server, and on/off/check for the
			// machine (internal/hands).
			os.Exit(hands.Main(args[1:], filepath.Join(config.OfficeHome(config.OSEnv), ".agent-office"), os.Stdin, os.Stdout, os.Stderr, os.Getenv))
		case "office-web":
			// Web search, reading pages and downloading pictures and videos, as an MCP server, and
			// on/off/cookies for the machine (internal/webtools).
			os.Exit(webtools.Main(args[1:], filepath.Join(config.OfficeHome(config.OSEnv), ".agent-office"), os.Stdin, os.Stdout, os.Stderr, os.Getenv))
		case "office-video":
			// A video clip from words or a picture, with Wan 2.2 on the Mac or another generator
			// plugged in (internal/videogen).
			os.Exit(videogen.Main(args[1:], filepath.Join(config.OfficeHome(config.OSEnv), ".agent-office"), os.Stdout, os.Stderr))
		case "deps":
			// What the office's features need on this computer, and installing it (internal/deps):
			// the same list as Settings › Setup.
			os.Exit(deps.Main(args[1:], filepath.Join(config.OfficeHome(config.OSEnv), ".agent-office"), os.Stdout, os.Stderr))
		case "office-workers":
			// The office's workers, from a worker's terminal or as an MCP server (internal/officeworkers).
			os.Exit(officeworkers.Main(args[1:], officeworkers.IO{}))
		case "office-queue":
			// The task queue, from the terminal of an agent standing by a board (internal/officequeue).
			os.Exit(officequeue.Main(args[1:], officequeue.IO{}))
		case "office-artifact":
			// A page made for people (a plan, a report, a demo), from a worker's terminal (internal/artifacts).
			os.Exit(artifacts.Main(artifacts.Command{Args: args[1:], Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv}))
		case "office-board":
			// A /team or /swarm worker's board: read, post, wait for a mention (internal/board).
			os.Exit(board.RunCommand(args[1:]))
		case "accounts":
			// Who can sign in to the office: list, invite, revoke, change roles (internal/accounts).
			os.Exit(accounts.Command(args[1:], config.OfficeHome(config.OSEnv), os.Stdout, os.Stderr))
		case "prune":
			// Worktrees and branches no worker uses any more (internal/prune).
			cwd, _ := os.Getwd()
			os.Exit(prune.Run(args[1:], cwd, config.OfficeHome(config.OSEnv), os.Stdout, os.Stderr))
		case "setup":
			// Picks where projects are cloned and which become floors, before the office starts.
			cwd, _ := os.Getwd()
			os.Exit(liveoffice.SetupCommand(args[1:], cwd, config.OSEnv, os.Stdout, os.Stderr))
		case "office-project":
			// A /solo, /team or /swarm worker's plan or report, piped to the office (internal/project).
			os.Exit(project.RunCommand())
		}
	}
	os.Exit(run(args))
}

func run(args []string) int {
	cwd, _ := os.Getwd()
	cfg, err := config.Load(args, config.OSEnv, cwd)
	var exit *config.Exit
	if errors.As(err, &exit) {
		if exit.Code == 0 {
			fmt.Print(exit.Out)
		} else {
			fmt.Fprint(os.Stderr, exit.Out)
		}
		return exit.Code
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent-office:", err)
		return 1
	}
	if err := cfg.EnsureSelfSigned(); err != nil {
		fmt.Fprintln(os.Stderr, "agent-office: --self-signed:", err)
		return 1
	}

	public := web.Public()
	if public == nil {
		public, _ = httpapi.FindPublic(cwd)
	}
	if public == nil {
		fmt.Fprintln(os.Stderr, "agent-office: client bundle not found (dist/public). Run `pnpm run build`, or build with `make build-go`.")
		return 1
	}
	if os.Getenv(desktop.Env) != "1" {
		public, err = web.OfficeView(public, os.Getenv("HIVE_DECK_OFFICE_WEB_DIR"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "Hive Deck:", err)
			return 1
		}
	}
	office := httpapi.New(cfg, public)
	live := liveoffice.New(office)
	pages := office.Handler()
	// WebSocket upgrades go to the live office (which refuses any but its own /ws); the rest is HTTP.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			// A worker's server's own (hot reload), through a service tunnel, is relayed to it.
			if office.Tunnel(w, r) {
				return
			}
			// The harness's Browser pane is an HTTP route of its own (httpapi.browserLiveRoute).
			if r.URL.Path == "/api/browser/live" {
				pages.ServeHTTP(w, r)
				return
			}
			live.ServeWS(w, r)
			return
		}
		pages.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 30 * time.Second}
	addr := net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			fmt.Fprintf(os.Stderr, "agent-office: port %d is already in use (try --port)\n", cfg.Port)
		} else {
			fmt.Fprintln(os.Stderr, "agent-office:", err)
		}
		return 1
	}
	if cfg.TLS != nil {
		pair, err := tls.X509KeyPair([]byte(cfg.TLS.Cert), []byte(cfg.TLS.Key))
		if err != nil {
			fmt.Fprintln(os.Stderr, "agent-office: TLS:", err)
			return 1
		}
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("agent-office: %v", err)
		}
	}()
	banner(cfg, office)
	// Back on Tailscale for phones if it was before, at this start's port (internal/phone).
	go office.Phone.Resume(context.Background())

	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	// SIGTERM is a restart (a plain `kill`, systemd): workers keep running in their terminal host and
	// the next office picks them back up. Ctrl+C closes the office and stops them.
	keep := <-sig == syscall.SIGTERM
	if keep {
		fmt.Println("\n  closing the office — workers keep running for the next one…")
	} else {
		fmt.Println("\n  closing the office…")
	}
	go func() {
		<-sig
		os.Exit(1)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	live.Close(keep)
	office.Close()
	srv.Shutdown(ctx)
	return 0
}

// interactive: started by someone at a terminal (and not in CI).
func interactive() bool {
	return term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stdin.Fd())) && os.Getenv("CI") == ""
}

func banner(cfg *config.Config, office *httpapi.Office) {
	scheme := "http"
	if cfg.TLS != nil {
		scheme = "https"
	}
	everywhere := cfg.Host == "0.0.0.0" || cfg.Host == "::"
	loopback := cfg.Host == "localhost" || cfg.Host == "::1" || strings.HasPrefix(cfg.Host, "127.")
	hostname := cfg.Host
	if everywhere || loopback {
		hostname = "localhost"
	}
	here := fmt.Sprintf("%s://%s:%d", scheme, hostname, cfg.Port)
	urls := []string{here}
	if everywhere {
		if addrs, err := net.InterfaceAddrs(); err == nil {
			for _, a := range addrs {
				if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() {
					urls = append(urls, fmt.Sprintf("%s://%s:%d", scheme, ip.IP, cfg.Port))
				}
			}
		}
	}
	password := cfg.Password
	switch {
	case !office.Accounts.SharedPassword():
		password = "off — everyone signs in with their own account (agent-office accounts)"
	case !cfg.PasswordGenerated:
		password = "(from --password / AGENT_OFFICE_PASSWORD)"
	case cfg.ClaimToken != "" && !cfg.Claimed:
		password = "shown exactly once to whoever opens the claim link (/claim?t=…)"
	case cfg.Claimed || cfg.Password == "":
		password = "(already claimed — never shown again; reset with --reset-password)"
	}
	signIn, opened := "", false
	if interactive() && office.Accounts.SharedPassword() && cfg.ClaimToken == "" {
		signIn = here + office.SignInLink()
		if cfg.Open {
			opened = browser.Open(signIn)
		}
	}
	// Started by the desktop app (internal/desktop): the one line it waits for, with where to open
	// the harness, signed in once when there's a shared password.
	if os.Getenv(desktop.Env) == "1" {
		open := here + "/harness"
		if office.Accounts.SharedPassword() && cfg.ClaimToken == "" {
			open = here + "/login?next=%2Fharness#key=" + office.Auth.LinkKey()
		}
		fmt.Println(desktop.ReadyPrefix + open)
	}
	agent := resolveCommand(cfg.AgentCmd)
	if agent == "" {
		agent = cfg.AgentCmd + " (via login shell)"
	}
	var b strings.Builder
	project := ""
	if cfg.Project != "" {
		project = " for " + cfg.Project
	}
	fmt.Fprintf(&b, "\n  🏢  Hive Deck %s is open%s\n\n", version.Version, project)
	fmt.Fprintf(&b, "  %s", strings.Join(urls, "\n  "))
	if loopback {
		b.WriteString("\n  (only this computer can open it: --host 0.0.0.0 lets your network in)")
	}
	b.WriteString("\n")
	if signIn != "" {
		note := ""
		if opened {
			note = "opened in your browser; "
		}
		fmt.Fprintf(&b, "\n  sign in: %s\n           %sthe link works once\n", signIn, note)
	}
	fmt.Fprintf(&b, "\n  password: %s\n", password)
	fmt.Fprintf(&b, "  default agent: %s\n", strings.Join(append([]string{agent}, cfg.AgentArgs...), " "))
	if web.Public() == nil {
		b.WriteString("  client: dist/public from disk (make build-go builds it in)\n")
	}
	if cfg.TLS == nil && !loopback {
		b.WriteString("\n  tip: voice & screen share need https off localhost — use a reverse proxy or --self-signed\n")
	}
	fmt.Println(b.String())
}

// resolveCommand finds an agent CLI: on PATH, or failing that as a login shell finds it.
func resolveCommand(cmd string) string {
	if p, err := exec.LookPath(cmd); err == nil {
		abs, _ := filepath.Abs(p)
		return abs
	}
	if strings.ContainsAny(cmd, `/\`) || runtime.GOOS == "windows" {
		return ""
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, shell, "-l", "-i", "-c", "command -v '"+strings.ReplaceAll(cmd, "'", `'\''`)+"'").Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if found := lines[len(lines)-1]; strings.HasPrefix(found, "/") {
		return found
	}
	return ""
}
