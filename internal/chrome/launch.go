package chrome

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Settings are how the machine's office browser runs, kept in <data>/custom/browser.json.
type Settings struct {
	// On gives the machine owner's new workers the browser tools.
	On bool `json:"on"`
	// App is which browser: chrome, edge, brave, chromium, or a path to its program. "" is the first
	// of those that's installed.
	App string `json:"app,omitempty"`
	// Window shows the browser in a window of its own; otherwise it runs out of sight, seen in the
	// harness's Browser pane.
	Window bool `json:"window,omitempty"`
}

const settingsFile = "browser.json"

// Load reads the machine's settings; the zero Settings (off) when there are none.
func Load(dataDir string) Settings {
	var s Settings
	if b, err := os.ReadFile(filepath.Join(dataDir, "custom", settingsFile)); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// Save writes them.
func Save(dataDir string, s Settings) error {
	dir := filepath.Join(dataDir, "custom")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(filepath.Join(dir, settingsFile), append(b, '\n'), 0o600)
}

// Profile is the browser's own profile folder: its sign-ins, cookies and history.
func Profile(dataDir string) string { return filepath.Join(dataDir, "browser", "profile") }

// Apps are the browsers it can drive, by name.
var Apps = []string{"chrome", "edge", "brave", "chromium"}

// places are where each browser's program is.
func places(app string) []string {
	home, _ := os.UserHomeDir()
	mac := func(bundle, exe string) []string {
		p := filepath.Join(bundle+".app", "Contents", "MacOS", exe)
		return []string{filepath.Join("/Applications", p), filepath.Join(home, "Applications", p)}
	}
	if runtime.GOOS == "darwin" {
		switch app {
		case "chrome":
			return mac("Google Chrome", "Google Chrome")
		case "edge":
			return mac("Microsoft Edge", "Microsoft Edge")
		case "brave":
			return mac("Brave Browser", "Brave Browser")
		case "chromium":
			return mac("Chromium", "Chromium")
		}
		return nil
	}
	names := map[string][]string{
		"chrome":   {"google-chrome", "google-chrome-stable"},
		"edge":     {"microsoft-edge", "microsoft-edge-stable"},
		"brave":    {"brave-browser", "brave"},
		"chromium": {"chromium", "chromium-browser"},
	}[app]
	var out []string
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// Find is the program of the browser app names: one of Apps, a path, or "" for the first installed.
// AGENT_OFFICE_CHROME, when set, is used whatever app says.
func Find(app string) (string, error) {
	if p := os.Getenv("AGENT_OFFICE_CHROME"); p != "" {
		return p, nil
	}
	if strings.ContainsRune(app, os.PathSeparator) {
		if _, err := os.Stat(app); err != nil {
			return "", fmt.Errorf("no browser at %s", app)
		}
		return app, nil
	}
	apps := Apps
	if app != "" {
		apps = []string{strings.ToLower(app)}
	}
	for _, a := range apps {
		for _, p := range places(a) {
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p, nil
			}
		}
	}
	if app != "" {
		return "", fmt.Errorf("%s isn't installed on this computer", app)
	}
	return "", errors.New("no Chrome, Edge, Brave or Chromium is installed on this computer: install Google Chrome, or pick a browser's program in Settings → Browser")
}

// Endpoint is the DevTools WebSocket of the office's browser when it's running.
func Endpoint(ctx context.Context, dataDir string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(Profile(dataDir), "DevToolsActivePort"))
	if err != nil {
		return "", false
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) < 2 {
		return "", false
	}
	port := strings.TrimSpace(lines[0])
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/json/version", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", false
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", false
	}
	return "ws://127.0.0.1:" + port + strings.TrimSpace(lines[1]), true
}

// Ensure starts the office's browser if it isn't running and returns its DevTools WebSocket. The
// browser outlives whoever started it, so every worker and the harness share one.
func Ensure(ctx context.Context, dataDir string, s Settings) (string, error) {
	if ws, ok := Endpoint(ctx, dataDir); ok {
		return ws, nil
	}
	exe, err := Find(s.App)
	if err != nil {
		return "", err
	}
	profile := Profile(dataDir)
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return "", err
	}
	os.Remove(filepath.Join(profile, "DevToolsActivePort"))
	args := []string{"--remote-debugging-port=0", "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--hide-crash-restore-bubble", "--disable-features=Translate,MediaRouter", "--window-size=1280,900", "--lang=en-US,th"}
	if !s.Window {
		args = append(args, "--headless=new")
	}
	if os.Getuid() == 0 {
		args = append(args, "--no-sandbox") // a container's root can't use the sandbox
	}
	cmd := exec.Command(exe, append(args, "about:blank")...)
	if log, err := os.OpenFile(filepath.Join(filepath.Dir(profile), "browser.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		cmd.Stdout, cmd.Stderr = log, log
		defer log.Close()
	}
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("couldn't start %s: %w", filepath.Base(exe), err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	deadline := time.After(20 * time.Second)
	for {
		if ws, ok := Endpoint(ctx, dataDir); ok {
			return ws, nil
		}
		select {
		case <-exited:
			// Another start won the profile and this one handed over to it, or it failed.
			if ws, ok := Endpoint(ctx, dataDir); ok {
				return ws, nil
			}
			select {
			case <-deadline:
				return "", fmt.Errorf("%s stopped as it started: see %s", filepath.Base(exe), filepath.Join(filepath.Dir(profile), "browser.log"))
			case <-time.After(300 * time.Millisecond):
			}
		case <-deadline:
			return "", fmt.Errorf("%s didn't open its DevTools port in 20s", filepath.Base(exe))
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// Quit closes the office's browser if it's running.
func Quit(ctx context.Context, dataDir string) error {
	ws, ok := Endpoint(ctx, dataDir)
	if !ok {
		return nil
	}
	// The lock names the browser's process ("host-pid"), to wait for it to be gone.
	lock := filepath.Join(Profile(dataDir), "SingletonLock")
	pid := 0
	if l, err := os.Readlink(lock); err == nil {
		if i := strings.LastIndexByte(l, '-'); i >= 0 {
			pid, _ = strconv.Atoi(l[i+1:])
		}
	}
	c, err := Dial(ctx, ws)
	if err != nil {
		return err
	}
	defer c.Close()
	err = c.Call(ctx, "", "Browser.close", nil, nil)
	if err != nil && !errors.Is(err, ErrClosed) {
		return err
	}
	// It has gone once it lets go of its profile: starting it again before then, or removing the
	// profile, would trip over the one still closing.
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Lstat(lock); errors.Is(err, os.ErrNotExist) && (pid == 0 || !alive(pid)) {
			break
		}
	}
	return nil
}
