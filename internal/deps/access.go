package deps

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/hands"
)

// macOS's permissions for computer use (internal/hands): whether they're allowed, asked of a new
// process each time, and Allow, which asks for them and, pressed again, clears a switch that's on
// for an older copy of the app.

// appID is the desktop app's bundle identifier (scripts/desktop-release.sh): what macOS files the
// office's permissions under when the app runs it.
const appID = "com.github.kritnambutt.hive-deck"

// inApp is the variable the desktop app starts the office with (internal/desktop).
const inApp = "AGENT_OFFICE_DESKTOP"

// permission is one of macOS's permissions.
type permission struct {
	pane    string // its anchor in System Settings › Privacy & Security
	service string // its name for tccutil
	allowed func(hands.Access) bool
	// later is what to tell the person after asking, besides turning the switch on.
	later string
}

var (
	accessibility = permission{
		pane: "Privacy_Accessibility", service: "Accessibility",
		allowed: func(a hands.Access) bool { return a.Accessibility },
	}
	screenRecording = permission{
		pane: "Privacy_ScreenCapture", service: "ScreenCapture",
		allowed: func(a hands.Access) bool { return a.ScreenRecording },
		later:   " If macOS offers to Quit & Reopen, Later is fine: this sees the change without a restart.",
	}
)

// asking is what Setup remembers between checks: what it has asked for, and the last answer.
type asking struct {
	mu     sync.Mutex
	driver hands.Driver
	asked  map[string]bool
	got    hands.Access
	at     time.Time
}

func (e *Env) hands() hands.Driver {
	if e.Hands != nil {
		return e.Hands
	}
	e.ask.mu.Lock()
	defer e.ask.mu.Unlock()
	if e.ask.driver == nil {
		e.ask.driver = hands.NewDriver()
	}
	return e.ask.driver
}

// access is what macOS allows now. A process keeps the screen recording answer it got first, so on
// a Mac a new one is asked (`agent-office office-hands status --json`): a switch turned on in System
// Settings then shows up without quitting the app. Two checks a second apart share one answer.
func (e *Env) access() hands.Access {
	e.ask.mu.Lock()
	if time.Since(e.ask.at) < time.Second {
		defer e.ask.mu.Unlock()
		return e.ask.got
	}
	e.ask.mu.Unlock()
	got, ok := e.freshAccess()
	if !ok {
		got = e.hands().Access()
	}
	e.ask.mu.Lock()
	e.ask.got, e.ask.at = got, time.Now()
	e.ask.mu.Unlock()
	return got
}

func (e *Env) freshAccess() (hands.Access, bool) {
	exe, err := os.Executable()
	// Only the office's own binary has office-hands (not a test's).
	if e.Hands != nil || runtime.GOOS != "darwin" || err != nil || !strings.HasPrefix(filepath.Base(exe), "agent-office") {
		return hands.Access{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "office-hands", "status", "--json").Output()
	var got hands.Access
	if err != nil || json.Unmarshal(out, &got) != nil {
		return hands.Access{}, false
	}
	return got, true
}

func (e *Env) wasAsked(p permission) bool {
	e.ask.mu.Lock()
	defer e.ask.mu.Unlock()
	return e.ask.asked[p.service]
}

func (e *Env) setAsked(p permission, v bool) {
	e.ask.mu.Lock()
	defer e.ask.mu.Unlock()
	if e.ask.asked == nil {
		e.ask.asked = map[string]bool{}
	}
	e.ask.asked[p.service] = v
	e.ask.at = time.Time{} // ask again at the next check
}

// who is the app macOS asks on behalf of.
func (e *Env) who() string {
	if os.Getenv(inApp) == "1" {
		return "Hive Deck"
	}
	return "the terminal that started the office"
}

// checkAccess says whether macOS allows p, and once Setup has asked, what's left to do.
func checkAccess(p permission) func(*Env) Found {
	return func(e *Env) Found {
		if p.allowed(e.access()) {
			e.setAsked(p, false)
			return Found{OK: true, Where: "Allowed"}
		}
		if !e.wasAsked(p) {
			return Found{Note: "Not allowed yet"}
		}
		f := Found{OpenLabel: "Ask again", Note: "Turn on " + e.who() + " in the list System Settings opened; this changes by itself." + p.later}
		if os.Getenv(inApp) == "1" {
			f.Note += " If its switch is already on, it's for an older copy of the app, which macOS no longer counts: press Ask again to clear it, then turn it on once more."
		} else {
			f.Note += " If its switch is already on, select it, remove it with −, and add it again with +."
		}
		return f
	}
}

// askAccess shows macOS's request for p and the pane in System Settings where its switch is. Pressed
// again while it's still not allowed, it first clears the app's entry (tccutil reset): a switch that
// was turned on for an earlier build stays on in the list but no longer counts, since each build is
// signed anew, and macOS won't ask again while it's there.
func askAccess(p permission) func(*Env) error {
	return func(e *Env) error {
		again := e.wasAsked(p)
		e.setAsked(p, true) // also drops the last answer, so this looks afresh
		if p.allowed(e.access()) {
			return nil
		}
		if again && os.Getenv(inApp) == "1" && runtime.GOOS == "darwin" {
			_ = exec.Command("/usr/bin/tccutil", "reset", p.service, appID).Run()
		}
		e.hands().Ask(hands.Access{Accessibility: p.service == accessibility.service, ScreenRecording: p.service == screenRecording.service})
		return e.open("x-apple.systempreferences:com.apple.preference.security?" + p.pane)
	}
}
