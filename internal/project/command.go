package project

// `agent-office office-project`: what a /solo, /team or /swarm worker pipes its plan or report to
// (bin/office-project.js). The office puts it on the workers' PATH and gives each its own address and
// token; it posts the handoff to /office/project on the hook server with them.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf16"
)

// Command is what office-project runs with.
type Command struct {
	Stdin          io.Reader
	StdinIsTTY     bool
	Stdout, Stderr io.Writer
	Getenv         func(string) string
	Client         *http.Client
}

// Main runs office-project and returns its exit code.
func Main(cmd Command) int {
	if err := cmd.run(); err != nil {
		fmt.Fprintln(cmd.Stderr, "office-project: "+err.Error())
		return 1
	}
	fmt.Fprintln(cmd.Stdout, "Handoff received. The office will coordinate the remaining work.")
	return 0
}

func (cmd Command) run() error {
	base, id, token := cmd.Getenv("AGENT_OFFICE_HOOK_URL"), cmd.Getenv("AGENT_OFFICE_WORKER_ID"), cmd.Getenv("AGENT_OFFICE_HOOK_TOKEN")
	if base == "" || id == "" || token == "" {
		return errors.New("Run this inside an Agent Office worker.")
	}
	if cmd.StdinIsTTY {
		return errors.New("Pipe your handoff to office-project on stdin.")
	}
	raw, _ := io.ReadAll(cmd.Stdin)
	body := jsTrim(string(raw))
	if n := len(utf16.Encode([]rune(body))); n == 0 || n > PlanLimit {
		return fmt.Errorf("Send a plan of up to %d characters or a report of up to %d.", PlanLimit, ReportLimit)
	}
	u, err := url.Parse(base)
	if err != nil {
		return err
	}
	u.Path = "/office/project"
	u.RawQuery = url.Values{"worker": {id}}.Encode()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "text/plain")
	client := cmd.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var said struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(&said)
		if said.Error == "" {
			said.Error = "Handoff refused."
		}
		return errors.New(said.Error)
	}
	return nil
}

// RunCommand is office-project on this process's own stdin, stdout and environment.
func RunCommand() int {
	tty := false
	if info, err := os.Stdin.Stat(); err == nil {
		tty = info.Mode()&os.ModeCharDevice != 0
	}
	return Main(Command{Stdin: os.Stdin, StdinIsTTY: tty, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv})
}
