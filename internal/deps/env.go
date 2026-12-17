package deps

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kritnambutt/hive-deck/internal/hands"
	"github.com/kritnambutt/hive-deck/internal/voice"
)

// Env is the computer the needs are checked and installed on.
type Env struct {
	// DataDir is the office's data (~/.agent-office): what it builds is made under DataDir/setup.
	DataDir string
	// Home is the person's home folder: tools it installs go in Home/.local/bin.
	Home string
	// Ears is the dictation's whisper-server and model (internal/voice).
	Ears *voice.Ears
	// Hands is the Mac's Accessibility and Screen Recording (internal/hands); nil asks the system's.
	Hands hands.Driver
	// Client downloads; one with no overall timeout when nil (the model is 550 MB).
	Client *http.Client
	// LookPath finds a command; exec.LookPath, then the usual folders, when nil.
	LookPath func(string) (string, error)
	// Command makes the commands it runs; exec.CommandContext when nil.
	Command func(ctx context.Context, name string, args ...string) *exec.Cmd
	// Opener opens a link or a file the way a double-click would; `open` / `xdg-open` when nil.
	Opener func(target string) error
}

// NewEnv is the Env for an office whose data is in dataDir.
func NewEnv(dataDir string, ears *voice.Ears) *Env {
	home, _ := os.UserHomeDir()
	return &Env{DataDir: dataDir, Home: home, Ears: ears}
}

// BinDir is where the tools it installs itself go: a folder already on most people's PATH, which
// the office looks in too.
func (e *Env) BinDir() string { return filepath.Join(e.Home, ".local", "bin") }

// folders are where a command is when it isn't on the PATH: an app started from the Dock has only
// the system's.
func (e *Env) folders() []string {
	return []string{"/opt/homebrew/bin", "/usr/local/bin", e.BinDir(), filepath.Join(e.Home, ".cargo", "bin")}
}

// Look finds a command on the PATH or in the usual folders, "" when there's none.
func (e *Env) Look(name string) string {
	if e.LookPath != nil {
		p, err := e.LookPath(name)
		if err != nil {
			return ""
		}
		return p
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, dir := range e.folders() {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func (e *Env) client() *http.Client {
	if e.Client != nil {
		return e.Client
	}
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 60 * time.Second}}
}

func (e *Env) open(target string) error {
	if e.Opener != nil {
		return e.Opener(target)
	}
	name := "xdg-open"
	if _, err := os.Stat("/usr/bin/open"); err == nil {
		name = "/usr/bin/open"
	}
	return exec.Command(name, target).Start()
}

func (e *Env) hands() hands.Driver {
	if e.Hands == nil {
		e.Hands = hands.NewDriver()
	}
	return e.Hands
}

// percent is a "45%" or "[ 45%]" in a line: curl's bar in Homebrew's downloads, cmake's build.
var percent = regexp.MustCompile(`(\d{1,3}(?:\.\d+)?)%`)

// Run runs a command, keeping what it prints in the job's log and taking its progress from the
// percentages it prints. Homebrew is told not to update itself or ask anything first.
func (e *Env) Run(ctx context.Context, j *Job, dir string, name string, args ...string) error {
	mk := e.Command
	if mk == nil {
		mk = exec.CommandContext
	}
	cmd := mk(ctx, name, args...)
	cmd.Dir = dir
	path := os.Getenv("PATH")
	for _, f := range e.folders() {
		if !strings.Contains(":"+path+":", ":"+f+":") {
			path += ":" + f
		}
	}
	cmd.Env = append(os.Environ(), "PATH="+path, "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1", "NONINTERACTIVE=1", "CI=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("couldn't run %s: %w", filepath.Base(name), err)
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	sc.Split(lines)
	for sc.Scan() {
		line := sc.Text()
		if m := percent.FindStringSubmatch(line); m != nil {
			if p, err := strconv.ParseFloat(m[1], 64); err == nil && p <= 100 {
				j.Progress(p / 100)
			}
			if strings.Trim(line, "#=-O ") == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue // a bar on its own says nothing the progress doesn't
			}
		}
		j.Log(line)
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s %s failed (%v)", filepath.Base(name), strings.Join(args[:min(len(args), 2)], " "), err)
	}
	return nil
}

// lines splits on \n and on \r, which bars redraw themselves with.
func lines(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// Brew is Homebrew's command, "" when there's none.
func (e *Env) Brew() string { return e.Look("brew") }

// BrewInstall installs a formula with Homebrew.
func (e *Env) BrewInstall(ctx context.Context, j *Job, formula string) error {
	brew := e.Brew()
	if brew == "" {
		return errors.New("Homebrew isn't installed")
	}
	j.Step("brew install " + formula)
	return e.Run(ctx, j, "", brew, "install", formula)
}

// Download fetches url into dest, picking up where an earlier try stopped, and checks its SHA-256
// when sum isn't "". It's written beside dest and moved there whole.
func (e *Env) Download(ctx context.Context, j *Job, url, dest, sum string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := dest + ".part"
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	resp, err := e.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		flags |= os.O_APPEND
		j.Log(fmt.Sprintf("Picking up from %d MB", have>>20))
	case resp.StatusCode == http.StatusOK:
		flags |= os.O_TRUNC
		have = 0
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		_ = os.Remove(part)
		return e.Download(ctx, j, url, dest, sum)
	default:
		return fmt.Errorf("%s answered %s", url, resp.Status)
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	total := resp.ContentLength
	if total > 0 {
		total += have
	}
	got := have
	buf := make([]byte, 1<<20)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			got += int64(n)
			if total > 0 {
				j.Progress(float64(got) / float64(total))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr // the part stays, for the next try to pick up
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if total > 0 && got != total {
		return fmt.Errorf("the download stopped at %d of %d MB", got>>20, total>>20)
	}
	if sum != "" {
		if err := checkSum(part, sum); err != nil {
			_ = os.Remove(part)
			return err
		}
	}
	return os.Rename(part, dest)
}

func checkSum(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, strings.TrimSpace(want)) {
		return fmt.Errorf("the download isn't what it should be (SHA-256 %s…, expected %s…)", got[:12], want[:min(12, len(want))])
	}
	return nil
}

// Untar unpacks a .tar.gz into dir, refusing anything that would land outside it.
func Untar(archive, dir string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		to := filepath.Join(root, h.Name)
		if to != root && !strings.HasPrefix(to, root+string(filepath.Separator)) {
			return fmt.Errorf("the archive has a file outside itself: %s", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(to, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(h.Mode)&0o755|0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, io.LimitReader(tr, h.Size)); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
		// Links and the rest aren't needed to build, so they're left out.
	}
}

// Place copies a file into BinDir as name, runnable.
func (e *Env) Place(src, name string) (string, error) {
	if err := os.MkdirAll(e.BinDir(), 0o755); err != nil {
		return "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	dest := filepath.Join(e.BinDir(), name)
	tmp := dest + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return dest, os.Rename(tmp, dest)
}
