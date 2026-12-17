// Package upgrade lets an office installed by deploy/provision.sh (or deploy/aws.sh) upgrade itself
// from its UI. The new version is built next to the running one (the office keeps working
// meanwhile, and a failed build changes nothing), swapped in, and then the office restarts so
// systemd starts the new version. Workers keep running through it in their terminal host, which the
// new version picks back up.
package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/hive-deck/internal/protocol"
)

const (
	checkEvery  = 15 * time.Minute
	showChanges = 15
	format      = "--format=%h%x00%s%x00%cI"
)

// FindAppDir is the install the office runs from: the checkout its binary was built in.
func FindAppDir(exe string) string {
	dir := filepath.Dir(exe)
	for range 5 {
		var pkg struct{ Name string }
		if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil && json.Unmarshal(b, &pkg) == nil && (pkg.Name == "hive-deck" || pkg.Name == "agent-office") {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	return ""
}

// Upgrader looks upstream for new commits on the installed branch every quarter of an hour, and
// builds and swaps in the newest when someone asks.
type Upgrader struct {
	dir   string
	stage string
	// emit tells everyone the state changed; restart hands over to the new version. Both are called
	// with nothing of the upgrader's locked.
	emit    func(protocol.UpgradeState)
	restart func()

	mu       sync.Mutex
	state    protocol.UpgradeState
	branch   string
	latest   string
	checking chan struct{}
	stop     chan struct{}
	// build is how the next version is built in a folder, swapped out in tests.
	build func(dir string) error
}

// New is the upgrader of the install at dir ("" for none). It only upgrades when enabled (the
// systemd unit sets AGENT_OFFICE_SELF_UPDATE=1, and restarts the office whenever it exits) and the
// install is a checkout on a branch.
func New(dir string, enabled bool, emit func(protocol.UpgradeState), restart func()) *Upgrader {
	u := &Upgrader{dir: dir, stage: filepath.Join(dir, ".upgrade"), emit: emit, restart: restart, stop: make(chan struct{}), build: buildIn}
	u.state.Phase = "idle"
	if dir == "" {
		return u
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		u.state.Current = parseVersion(u.gitSync("log", "-1", format, "HEAD"))
	}
	branch := ""
	if u.state.Current != nil {
		branch = u.gitSync("rev-parse", "--abbrev-ref", "HEAD")
	}
	// A checkout on a tag (detached HEAD) has no branch to follow.
	if !enabled || branch == "" || branch == "HEAD" {
		return u
	}
	u.branch = branch
	u.state.Available = true
	_ = os.RemoveAll(u.stage) // what's left of the previous version
	go func() {
		first := time.NewTimer(10 * time.Second)
		tick := time.NewTicker(checkEvery)
		defer first.Stop()
		defer tick.Stop()
		for {
			select {
			case <-u.stop:
				return
			case <-first.C:
			case <-tick.C:
			}
			u.Check()
		}
	}()
	return u
}

// Stop stops looking upstream.
func (u *Upgrader) Stop() {
	select {
	case <-u.stop:
	default:
		close(u.stop)
	}
}

// State is where the upgrade stands.
func (u *Upgrader) State() protocol.UpgradeState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

func (u *Upgrader) busy() bool { return u.state.Phase == "building" || u.state.Phase == "restarting" }

// set changes the state under the lock, then tells everyone.
func (u *Upgrader) set(change func(s *protocol.UpgradeState)) {
	u.mu.Lock()
	change(&u.state)
	s := u.state
	u.mu.Unlock()
	u.emit(s)
}

func (u *Upgrader) gitSync(args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", u.dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func parseVersion(line string) *protocol.VersionInfo {
	parts := strings.Split(line, "\x00")
	if len(parts) != 3 {
		return nil
	}
	return &protocol.VersionInfo{Sha: parts[0], Subject: parts[1], Date: parts[2]}
}

func tail(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(lines[max(0, len(lines)-25):], "\n")
}

// run runs a command in dir, and says its output, or its last lines as the error.
func run(dir string, timeout time.Duration, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if t := tail(out.String() + "\n" + errOut.String()); t != "" {
			return "", errors.New(t)
		}
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func (u *Upgrader) git(args ...string) (string, error) {
	return run(u.dir, time.Minute, nil, "git", args...)
}

func now() float64 { return float64(time.Now().UnixMilli()) }

func ptr[T any](v T) *T { return &v }

// Check looks upstream for new commits on the installed branch.
func (u *Upgrader) Check() {
	u.mu.Lock()
	if u.branch == "" || u.busy() {
		u.mu.Unlock()
		return
	}
	if u.checking != nil {
		wait := u.checking
		u.mu.Unlock()
		<-wait
		return
	}
	done := make(chan struct{})
	u.checking = done
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.checking = nil
		u.mu.Unlock()
		close(done)
	}()
	u.fetchLatest()
}

func (u *Upgrader) fetchLatest() {
	u.set(func(s *protocol.UpgradeState) {
		s.Checking = ptr(true)
		if s.Phase == "failed" {
			s.Phase, s.Error = "idle", nil
		}
	})
	failed := func(err error) {
		u.set(func(s *protocol.UpgradeState) {
			s.Checking, s.CheckedAt = ptr(false), ptr(now())
			s.Error = ptr("Couldn't check for updates: " + err.Error())
		})
	}
	// Deep enough to list what changed; the install stays a shallow clone.
	if _, err := u.git("fetch", "--quiet", "--depth", "50", "origin", u.branch); err != nil {
		failed(err)
		return
	}
	head, err := u.git("rev-parse", "HEAD")
	fetched, err2 := u.git("rev-parse", "FETCH_HEAD")
	if err = errors.Join(err, err2); err != nil {
		failed(err)
		return
	}
	if head == fetched {
		u.mu.Lock()
		u.latest = ""
		u.mu.Unlock()
		u.set(func(s *protocol.UpgradeState) {
			s.Checking, s.CheckedAt = ptr(false), ptr(now())
			s.Latest, s.Changes, s.Behind, s.Error = nil, nil, nil, nil
		})
		return
	}
	latest, err := u.git("log", "-1", format, fetched)
	behind, err2 := u.git("rev-list", "--count", head+".."+fetched)
	logged, err3 := u.git("log", "-n", strconv.Itoa(showChanges), "--format=%h%x00%s", head+".."+fetched)
	if err = errors.Join(err, err2, err3); err != nil {
		failed(err)
		return
	}
	var changes []protocol.UpgradeStateChangesItem
	for l := range strings.SplitSeq(logged, "\n") {
		if sha, subject, ok := strings.Cut(l, "\x00"); ok {
			changes = append(changes, protocol.UpgradeStateChangesItem{Sha: sha, Subject: subject})
		}
	}
	u.mu.Lock()
	u.latest = fetched
	u.mu.Unlock()
	u.set(func(s *protocol.UpgradeState) {
		s.Checking, s.CheckedAt = ptr(false), ptr(now())
		s.Latest, s.Changes, s.Error = parseVersion(latest), changes, nil
		s.Behind = nil
		if n, err := strconv.Atoi(behind); err == nil && n > 0 {
			s.Behind = ptr(float64(n))
		}
	})
}

// Start starts building the newest version, for by. It says why it can't, if it can't.
func (u *Upgrader) Start(by string) string {
	u.mu.Lock()
	enabled, busy := u.branch != "", u.busy()
	u.mu.Unlock()
	if !enabled {
		return "This office can't upgrade itself (it wasn't installed by deploy/provision.sh or deploy/aws.sh)"
	}
	if busy {
		return "An upgrade is already running"
	}
	u.Check()
	u.mu.Lock()
	if u.busy() {
		u.mu.Unlock()
		return "An upgrade is already running"
	}
	sha := u.latest
	if sha == "" {
		why := "The office is already up to date"
		if u.state.Error != nil {
			why = *u.state.Error
		}
		u.mu.Unlock()
		return why
	}
	u.mu.Unlock()
	u.set(func(s *protocol.UpgradeState) { s.Phase, s.By, s.Error = "building", ptr(by), nil })
	go u.upgrade(sha)
	return ""
}

// buildIn builds the office in dir: its client with pnpm (which comes through Node's corepack, at
// the version package.json names), then the Go office with the client built in.
func buildIn(dir string) error {
	env := append(os.Environ(), "COREPACK_ENABLE_DOWNLOAD_PROMPT=0")
	if _, err := run(dir, 15*time.Minute, env, "corepack", "pnpm", "install", "--frozen-lockfile"); err != nil {
		return err
	}
	_, err := run(dir, 15*time.Minute, env, "make", "build-go")
	return err
}

func (u *Upgrader) upgrade(sha string) {
	next, old := filepath.Join(u.stage, "next"), filepath.Join(u.stage, "old")
	err := func() error {
		_ = os.RemoveAll(u.stage)
		if err := os.MkdirAll(next, 0o755); err != nil {
			return err
		}
		if _, err := run(u.dir, time.Minute, nil, "sh", "-c", `git archive "$1" | tar -x -C "$2"`, "sh", sha, next); err != nil {
			return err
		}
		if err := u.build(next); err != nil {
			return err
		}
		for _, f := range []string{"dist/go/agent-office", "dist/public/index.html"} {
			if _, err := os.Stat(filepath.Join(next, f)); err != nil {
				return fmt.Errorf("the build didn't produce %s", f)
			}
		}
		// Swap it in. The running office already has everything it needs loaded.
		if _, err := u.git("reset", "--quiet", "--hard", sha); err != nil {
			return err
		}
		if err := os.MkdirAll(old, 0o755); err != nil {
			return err
		}
		for _, d := range []string{"dist", "node_modules"} {
			if _, err := os.Stat(filepath.Join(u.dir, d)); err == nil {
				if err := os.Rename(filepath.Join(u.dir, d), filepath.Join(old, d)); err != nil {
					return err
				}
			}
			if _, err := os.Stat(filepath.Join(next, d)); err == nil {
				if err := os.Rename(filepath.Join(next, d), filepath.Join(u.dir, d)); err != nil {
					return err
				}
			}
		}
		return nil
	}()
	if err != nil {
		_ = os.RemoveAll(u.stage)
		u.set(func(s *protocol.UpgradeState) {
			cur := ""
			if s.Current != nil {
				cur = s.Current.Sha
			}
			s.Phase, s.Error = "failed", ptr(fmt.Sprintf("The upgrade failed, so the office stays on %s.\n\n%v", cur, err))
		})
		return
	}
	u.set(func(s *protocol.UpgradeState) { s.Phase = "restarting" })
	if err := keepWorkersThroughRestart(); err != nil {
		log.Printf("agent-office: workers will be resumed after the restart, not kept running: %v", err)
	}
	// Give every browser a moment to hear about it, then hand over to the new version.
	time.Sleep(1500 * time.Millisecond)
	u.restart()
}

var unitRe = regexp.MustCompile(`(?m):/system\.slice/([^/\n]+\.service)$`)

// keepWorkersThroughRestart: systemd's default KillMode stops everything in the service once the
// office exits, the workers' terminal host too, so every worker would be cut off mid-turn by an
// upgrade. Offices provisioned before deploy/provision.sh set KillMode=process get it from a
// drop-in here; the install's user has passwordless sudo. Best effort: without it, workers are
// resumed and carry on.
func keepWorkersThroughRestart() error {
	if runtime.GOOS != "linux" {
		return nil
	}
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil
	}
	m := unitRe.FindStringSubmatch(string(b))
	if m == nil {
		return nil
	}
	if mode, err := run("/", time.Minute, nil, "systemctl", "show", "--property=KillMode", "--value", m[1]); err != nil || mode == "process" {
		return err
	}
	_, err = run("/", time.Minute, nil, "sudo", "-n", "sh", "-c", `mkdir -p "$1" && printf "[Service]\nKillMode=process\n" > "$1/keep-workers.conf" && systemctl daemon-reload`, "sh", "/etc/systemd/system/"+m[1]+".d")
	return err
}
