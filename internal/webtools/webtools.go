// Package webtools gives agents the web as tools: search it, read a page, and download pictures,
// videos and sound into the project. It is an MCP server a worker's CLI starts
// (`agent-office office-web mcp`), so Claude Code, Codex and OpenCode get the same tools whatever
// search of their own they have or lack.
//
// None of it needs an API key or a paid plan. Search reads DuckDuckGo's plain-HTML results page,
// a video page is read by its captions and downloaded by yt-dlp, and a picture gallery
// (Instagram, Pinterest, X, Reddit…) by gallery-dl, each when it's installed on the machine.
// The cookies yt-dlp and gallery-dl use can come from one of the person's own browsers, for sites
// that need them signed in.
//
// The tools are off until the machine turns them on (`agent-office office-web on`).
package webtools

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// MCPName is the server's name, as agents put it before its tools (mcp__office-web__search).
const MCPName = "office-web"

// EnvVar, "on" in a worker's environment, makes the server list its tools.
const EnvVar = "AGENT_OFFICE_WEB"

// CookiesEnv names the browser whose cookies downloads use; only the machine owner's workers get it.
const CookiesEnv = "AGENT_OFFICE_WEB_COOKIES"

const (
	settingFile = "web-tools"
	cookiesFile = "web-cookies"
)

// Browsers are the ones yt-dlp and gallery-dl can both take cookies from.
var Browsers = []string{"chrome", "chromium", "brave", "edge", "firefox", "safari", "opera", "vivaldi"}

// userAgent is what the tools tell websites they are: a desktop browser, as many sites send
// anything else a stripped page or a bot check.
const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Tools runs the tools for one agent.
type Tools struct {
	// Client fetches pages and files; a client with a 60s timeout when nil.
	Client *http.Client
	// SearchURL is DuckDuckGo's HTML endpoint when empty.
	SearchURL string
	// Dir is where a relative download folder is: the worker's own folder.
	Dir string
	// Cookies is the browser whose cookies yt-dlp and gallery-dl use, or "".
	Cookies string
	// LookPath finds a command; exec.LookPath, then Homebrew's folders, when nil.
	LookPath func(string) (string, error)
	// Wait is how long a download call waits before answering that it's still going.
	Wait time.Duration

	// Browser is the agent's tab in the office's browser, for the browser_* tools; nil leaves them out.
	Browser *Browser

	mu   sync.Mutex
	jobs []*job
}

func (t *Tools) client() *http.Client {
	if t.Client != nil {
		return t.Client
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// look finds a command on PATH, or in the folders Homebrew and pipx put them in: an app started from
// the Dock has a PATH without them.
func (t *Tools) look(name string) (string, error) {
	if t.LookPath != nil {
		return t.LookPath(name)
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", filepath.Join(home, ".local", "bin")} {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", errors.New(name + " isn't installed")
}

// LookFor finds one of the downloaders the tools use, the way the tools do.
func (t *Tools) LookFor(name string) (string, error) { return t.look(name) }

// Enabled is whether new sessions on this machine get the tools.
func Enabled(dataDir string) bool { return readSetting(dataDir, settingFile) == "on" }

// SetEnabled turns them on or off for the machine.
func SetEnabled(dataDir string, on bool) error {
	v := "off"
	if on {
		v = "on"
	}
	return writeSetting(dataDir, settingFile, v)
}

// Cookies is the browser downloads take cookies from, or "" for none.
func Cookies(dataDir string) string {
	if b := readSetting(dataDir, cookiesFile); slices.Contains(Browsers, b) {
		return b
	}
	return ""
}

// SetCookies picks the browser, or "" (or "off") for none.
func SetCookies(dataDir, browser string) error {
	browser = strings.ToLower(strings.TrimSpace(browser))
	if browser == "off" || browser == "none" {
		browser = ""
	}
	if browser != "" && !slices.Contains(Browsers, browser) {
		return errors.New("cookies come from one of: " + strings.Join(Browsers, ", ") + " (or off)")
	}
	if browser == "" {
		err := os.Remove(filepath.Join(dataDir, "custom", cookiesFile))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return writeSetting(dataDir, cookiesFile, browser)
}

func readSetting(dataDir, name string) string {
	b, err := os.ReadFile(filepath.Join(dataDir, "custom", name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeSetting(dataDir, name, value string) error {
	dir := filepath.Join(dataDir, "custom")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), []byte(value+"\n"), 0o600)
}
