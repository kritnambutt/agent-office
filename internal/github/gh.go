// Package github is a floor's GitHub boards: its issues and pull requests, listed with the GitHub
// CLI (gh) every 90 seconds and whenever the office changes one, and what the office does to them
// (merge, comment, close, label, take an issue for a worker). A port of src/server/github.ts.
package github

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Runner runs gh with args in dir; env, when set, is the whole environment (someone signed in to
// their own GitHub), else the office's own. It returns gh's output, or the error a person can act on.
type Runner func(args []string, dir string, timeout time.Duration, env []string) (string, error)

// As is who an action runs as: someone signed in to their own GitHub. nil is the office's own gh.
type As struct {
	Env []string
}

func (a *As) env() []string {
	if a == nil {
		return nil
	}
	return a.Env
}

var (
	unknownField = regexp.MustCompile(`(?i)^Unknown JSON field:`)
	noRemote     = regexp.MustCompile(`(?i)no git remotes found|none of the git remotes`)
	notRepo      = regexp.MustCompile(`(?i)not a git repository`)
	signedOut    = regexp.MustCompile(`(?i)auth login|not logged in|authentication`)
	notFound     = regexp.MustCompile(`(?i)could not resolve to a repository|not found`)
)

// FriendlyError turns gh's stderr into something a person standing at the board can act on.
func FriendlyError(raw string) string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(raw), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	text := strings.Join(lines, " ")
	first := strings.TrimSpace(raw)
	if len(lines) > 0 {
		first = lines[0]
	}
	switch {
	case unknownField.MatchString(first):
		return first
	case noRemote.MatchString(text):
		return "This project has no GitHub remote yet. Push it to GitHub (git remote add origin <url>) to fill the boards."
	case notRepo.MatchString(text):
		return "This folder isn't a git repository"
	case signedOut.MatchString(text):
		return "gh isn't signed in to GitHub on the office's machine — run `gh auth login` there"
	case notFound.MatchString(text):
		return "gh can't find this repository on GitHub (check the remote and access)"
	}
	if len(lines) > 2 {
		lines = lines[len(lines)-2:]
	}
	if s := strings.Join(lines, " "); s != "" {
		return s
	}
	return raw
}

// Gh runs the gh on the PATH: the Runner the office uses.
func Gh(args []string, dir string, timeout time.Duration, env []string) (string, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	if err == nil {
		return out.String(), nil
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return "", errors.New("GitHub CLI (gh) is not installed on the server")
	}
	msg := strings.TrimSpace(stderr.String())
	if msg == "" {
		msg = err.Error()
	}
	if env != nil && signedOut.MatchString(msg) {
		return "", errors.New("Your GitHub sign-in stopped working — sign in again (☰ → 🔐 Your sign-ins)")
	}
	return "", errors.New(FriendlyError(msg))
}
