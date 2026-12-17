// Package clone runs one `gh repo clone` so the office can see how it's getting on
// (src/server/clone.ts). git's progress goes to a log file, which the office reads every second: that
// says how far along it is, and a log that stops growing is a clone that's stuck. The clone runs in
// its own session with no terminal, so an ssh host-key question or a password prompt fails it
// straight away instead of waiting, unseen, on the terminal the office was started in. Writing to a
// file (not a pipe) and being its own process group lets it outlive an office restart, for the next
// office to pick up (see Adopt).
package clone

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// StallAfter is how long git can go without a word before the clone is given up on as stuck.
const StallAfter = 3 * time.Minute

const tailBytes = 16 * 1024

// steps is what git says it's doing, in words for the elevator.
var steps = map[string]string{
	"Enumerating objects":   "GitHub is packing it up",
	"Counting objects":      "GitHub is packing it up",
	"Compressing objects":   "GitHub is packing it up",
	"Receiving objects":     "Downloading",
	"Resolving deltas":      "Unpacking",
	"Checking connectivity": "Checking it over",
	"Updating files":        "Checking out files",
	"Filtering content":     "Downloading LFS files",
}

var (
	progressLine = regexp.MustCompile(`^(?:remote: )?([A-Z][a-z]+ [a-z]+):\s+(?:(\d{1,3})%(?: \(\d+/\d+\))?|\d+)(?:, ([\d.]+ [KMGT]?i?B)(?: \| ([\d.]+ [KMGT]?i?B/s))?)?`)
	cloningInto  = regexp.MustCompile(`^Cloning into `)
	lineBreaks   = regexp.MustCompile(`[\r\n]+`)
	hostKey      = regexp.MustCompile(`(?i)Host key verification failed`)
	passphrase   = regexp.MustCompile(`(?i)passphrase`)
	publicKey    = regexp.MustCompile(`(?i)Permission denied \(publickey`)
	password     = regexp.MustCompile(`(?i)terminal prompts disabled|could not read (Username|Password)|Authentication failed`)
	repoClone    = regexp.MustCompile(`\brepo clone\b`)
)

// ParseProgress is how far a clone has got, from the latest progress line in git's output (lines end
// in \r or \n), or nil.
func ParseProgress(output string) *protocol.CloneProgress {
	lines := lineBreaks.Split(output, -1)
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if m := progressLine.FindStringSubmatch(line); m != nil && steps[m[1]] != "" {
			p := &protocol.CloneProgress{Step: steps[m[1]]}
			if m[2] != "" {
				n, _ := strconv.Atoi(m[2])
				pct := math.Min(100, float64(n))
				p.Percent = &pct
			}
			var detail []string
			for _, d := range m[3:5] {
				if d != "" {
					detail = append(detail, d)
				}
			}
			if len(detail) > 0 {
				s := strings.Join(detail, " · ")
				p.Detail = &s
			}
			return p
		}
		if cloningInto.MatchString(line) {
			return &protocol.CloneProgress{Step: "Connecting to GitHub"}
		}
	}
	return nil
}

// WhyFailed is why a clone failed, from what gh and git said, in terms of what to do about it on the
// office's machine.
func WhyFailed(output string) string {
	var said []string
	for _, l := range lineBreaks.Split(output, -1) {
		l = strings.TrimSpace(l)
		if l != "" && !progressLine.MatchString(l) && !cloningInto.MatchString(l) {
			said = append(said, l)
		}
	}
	all := strings.Join(said, "\n")
	switch {
	case hostKey.MatchString(all):
		return "ssh on the office's machine hasn't accepted github.com's host key yet. Run `ssh -T git@github.com` there once, or clone over https with `gh config set git_protocol https`"
	case passphrase.MatchString(all):
		return "the office's ssh key needs its passphrase. Add it to the ssh agent (`ssh-add`), or clone over https with `gh config set git_protocol https`"
	case publicKey.MatchString(all):
		return "GitHub didn't take the office's ssh key. Add it with `gh ssh-key add`, or clone over https with `gh config set git_protocol https`"
	case password.MatchString(all):
		return "git wanted a GitHub password. Run `gh auth setup-git` on the office's machine so git uses gh's login"
	}
	if len(said) > 2 {
		said = said[len(said)-2:]
	}
	if s := strings.Join(said, " "); s != "" {
		return s
	}
	return "gh failed"
}

// End is how a clone ended: stopped (and why), or the process's exit code (nil when an office before
// this one started it).
type End struct {
	Stopped string
	Code    *int
	// Output is the end of what gh and git said.
	Output string
}

// Options say how a clone is watched (tests shorten these).
type Options struct {
	// Changed hears about new progress, at most once a tick. It's called with nothing locked.
	Changed func()
	Stall   time.Duration
	Tick    time.Duration
}

// Run is a clone the office is watching, whether it started it or an office before it did.
type Run struct {
	Pid int
	// Log is where gh and git write; the office reads it.
	Log  string
	cmd  *exec.Cmd
	opts Options

	mu       sync.Mutex
	progress *protocol.CloneProgress
	stopped  string
	ended    bool
	size     int64
	grewAt   time.Time
	ticker   *time.Ticker
	quit     chan struct{}
	kill     *time.Timer
	end      End
	done     chan struct{}
}

func newRun(pid int, log string, cmd *exec.Cmd, opts Options) *Run {
	if opts.Stall <= 0 {
		opts.Stall = StallAfter
	}
	if opts.Tick <= 0 {
		opts.Tick = time.Second
	}
	r := &Run{Pid: pid, Log: log, cmd: cmd, opts: opts, size: -1, grewAt: time.Now(), quit: make(chan struct{}), done: make(chan struct{})}
	r.ticker = time.NewTicker(opts.Tick)
	go func() {
		for {
			select {
			case <-r.ticker.C:
				r.tick()
			case <-r.quit:
				return
			}
		}
	}()
	return r
}

// Start starts `gh repo clone repo dest`, writing to log, or says why it couldn't.
func Start(repo, dest, log string, opts Options) (*Run, string) {
	f, err := os.OpenFile(log, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Sprintf("Couldn't write %s: %v", log, err)
	}
	defer f.Close()
	cmd := exec.Command("gh", "repo", "clone", repo, dest, "--", "--progress")
	cmd.Dir = filepath.Dir(dest)
	cmd.Stdout, cmd.Stderr = f, f
	// No prompts: nobody would see them. What would have asked says so and fails instead.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GH_PROMPT_DISABLED=1")
	detach(cmd)
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, "The GitHub CLI (gh) isn't installed on the office's machine"
		}
		return nil, "Couldn't run gh: " + err.Error()
	}
	r := newRun(cmd.Process.Pid, log, cmd, opts)
	go func() {
		_ = cmd.Wait()
		code := cmd.ProcessState.ExitCode()
		r.finish(&code)
	}()
	return r, ""
}

// Adopt picks up a clone an office before this one started, if it's still going: its log is still
// being written, so it goes on like any other. Nil if that process is gone (or isn't a clone).
func Adopt(pid int, log string, opts Options) *Run {
	if !groups || !alive(pid) || !isClone(pid) {
		return nil
	}
	return newRun(pid, log, nil, opts)
}

// Progress is how far it's got, once git says.
func (r *Run) Progress() *protocol.CloneProgress {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.progress
}

// Wait waits for the clone to end, and says how.
func (r *Run) Wait() End {
	<-r.done
	return r.end
}

// Stop stops the clone (git tidies away what it had cloned). Wait says why.
func (r *Run) Stop(why string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return
	}
	if r.stopped == "" {
		r.stopped = why
	}
	r.signal(sigTerm)
	if r.kill == nil {
		r.kill = time.AfterFunc(10*time.Second, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.signal(sigKill)
		})
	}
}

// Release stops watching and leaves the clone running, for the next office to pick up.
func (r *Run) Release() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopWatching()
	r.ended = true
}

func (r *Run) stopWatching() {
	if !r.ended {
		r.ticker.Stop()
		close(r.quit)
	}
	if r.kill != nil {
		r.kill.Stop()
	}
}

// signal signals the clone; r.mu is held.
func (r *Run) signal(sig sysSignal) {
	// An adopted clone's pid was only checked when it was picked up: make sure it hasn't been handed
	// to something else since, so a stall or a Stop never signals a stranger's process group.
	if r.cmd == nil && !(alive(r.Pid) && isClone(r.Pid)) {
		return
	}
	signalGroup(r.Pid, sig)
}

func (r *Run) tick() {
	r.mu.Lock()
	if r.ended {
		r.mu.Unlock()
		return
	}
	// One an office before this one started: nothing says when it exits but its pid going away.
	if r.cmd == nil && !alive(r.Pid) {
		r.mu.Unlock()
		r.finish(nil)
		return
	}
	text, size := r.read()
	changed := false
	if size != r.size {
		r.size, r.grewAt = size, time.Now()
		if p := ParseProgress(text); !reflect.DeepEqual(p, r.progress) {
			r.progress, changed = p, true
		}
	} else if time.Since(r.grewAt) > r.opts.Stall {
		mins := max(1, int(math.Round(r.opts.Stall.Minutes())))
		s := "s"
		if mins == 1 {
			s = ""
		}
		r.mu.Unlock()
		r.Stop(fmt.Sprintf("Cloning stalled: nothing new from GitHub in %d minute%s. Try again, or check the office machine's connection", mins, s))
		return
	}
	r.mu.Unlock()
	if changed && r.opts.Changed != nil {
		r.opts.Changed()
	}
}

// read is the end of the log, and how long it is.
func (r *Run) read() (string, int64) {
	f, err := os.Open(r.Log)
	if err != nil {
		return "", 0
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", 0
	}
	size := st.Size()
	n := min(int64(tailBytes), size)
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, size-n); err != nil && err != io.EOF {
		return "", 0
	}
	return string(buf), size
}

func (r *Run) finish(code *int) {
	r.mu.Lock()
	if r.ended {
		r.mu.Unlock()
		return
	}
	r.stopWatching()
	r.ended = true
	// gh goes at once on SIGTERM; a git, ssh or index-pack still hanging in its group goes with it.
	if r.stopped != "" && r.cmd != nil && groups {
		signalGroup(r.Pid, sigKill)
	}
	text, _ := r.read()
	r.end = End{Stopped: r.stopped, Code: code, Output: text}
	r.mu.Unlock()
	close(r.done)
}

// DropLog deletes a clone's log.
func DropLog(log string) { _ = os.Remove(log) }

func isClone(pid int) bool {
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && repoClone.Match(out)
}
