package board

// `agent-office office-board`: a /team or /swarm worker's way onto its project's board. The office
// puts it on every worker's PATH with the worker's own address and token; it talks to
// /office/board on the hook server.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
)

// Usage is office-board's help.
const Usage = `Usage:
  office-board read [--after N]         what's new on your team's board (or everything after post N)
  office-board post <<'EOF'             post a short note; @Name wakes a teammate, @all everyone
  …your note…
  EOF
  office-board post "a short note"      the same, from the command line
  office-board wait [--timeout S]       wait until someone @mentions you (default 100 s, at most 600);
                                        the office holds the wait, so it costs no tokens
  office-board post --control "…"       a control post (planner or lead only): steers everyone, wakes all
  office-board team                     who is on the project: roles, phases and focus
  office-board swarm                    where the run stands: plan, parts, budget and forks
  office-board fork <<'EOF'             hand a side task to a helper of your own; its handoff comes
  …the task…                            back to you on the board (at most 2 going at once)
  EOF
  office-board mcp                      serve the board to an agent over MCP`

// DefaultWait and MaxWait are how long a wait holds, in seconds.
const (
	DefaultWait = 100
	MaxWait     = 600
)

// Command is what office-board runs with.
type Command struct {
	Args           []string
	Stdin          io.Reader
	StdinIsTTY     bool
	Stdout, Stderr io.Writer
	Getenv         func(string) string
	Client         *http.Client
}

type usageError string

func (e usageError) Error() string { return string(e) }

// Main runs office-board and returns its exit code.
func Main(cmd Command) int {
	err := cmd.run()
	if err == nil {
		return 0
	}
	fmt.Fprintln(cmd.Stderr, "office-board: "+err.Error())
	if _, ok := err.(usageError); ok {
		fmt.Fprintln(cmd.Stderr, "\n"+Usage)
		return 2
	}
	return 1
}

func (cmd Command) run() error {
	args := cmd.Args
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(cmd.Stdout, Usage)
		return nil
	}
	verb, rest := args[0], args[1:]
	q := url.Values{}
	method, path, body := http.MethodGet, "/office/board", ""
	timeout := 15 * time.Second
	switch verb {
	case "read", "post", "wait":
	case "team", "swarm", "fork":
		args := map[string]any{}
		if verb == "fork" {
			task := strings.Join(rest, " ")
			if len(rest) == 0 && !cmd.StdinIsTTY {
				raw, _ := io.ReadAll(io.LimitReader(cmd.Stdin, MaxForkTask*4))
				task = string(raw)
			}
			args["task"] = task
		}
		out, err := cmd.remote().Tool(verb, args)
		if err != nil {
			return err
		}
		fmt.Fprintln(cmd.Stdout, out)
		return nil
	default:
		return usageError("Unknown command: " + verb)
	}
	if verb == "post" {
		if len(rest) > 0 && rest[0] == "--control" {
			q.Set("kind", Control)
			rest = rest[1:]
		}
		body = strings.Join(rest, " ")
		if len(rest) == 0 {
			if cmd.StdinIsTTY {
				return usageError("Give the note on stdin or as arguments.")
			}
			raw, _ := io.ReadAll(io.LimitReader(cmd.Stdin, MaxPost*4))
			body = string(raw)
		}
		if body = strings.TrimSpace(body); body == "" || len(body) > MaxPost {
			return fmt.Errorf("Post 1 to %d bytes.", MaxPost)
		}
		method = http.MethodPost
	} else {
		wait := DefaultWait
		for i := 0; i < len(rest); i++ {
			flag, value, has := strings.Cut(rest[i], "=")
			if !has {
				if i+1 >= len(rest) {
					return usageError(flag + " needs a value")
				}
				i++
				value = rest[i]
			}
			n, err := strconv.Atoi(value)
			switch {
			case flag == "--after" && err == nil && n >= 0:
				q.Set("after", value)
			case flag == "--timeout" && verb == "wait" && err == nil && n >= 1 && n <= MaxWait:
				wait = n
			case flag == "--after" || flag == "--timeout" && verb == "wait":
				return usageError(fmt.Sprintf("%s takes a number (--timeout 1 to %d)", flag, MaxWait))
			default:
				return usageError("Unknown option: " + flag)
			}
		}
		if verb == "wait" {
			path += "/wait"
			q.Set("timeout", strconv.Itoa(wait))
			timeout = time.Duration(wait)*time.Second + 15*time.Second
		}
	}
	base, id, token := cmd.Getenv("AGENT_OFFICE_HOOK_URL"), cmd.Getenv("AGENT_OFFICE_WORKER_ID"), cmd.Getenv("AGENT_OFFICE_HOOK_TOKEN")
	if base == "" || id == "" || token == "" {
		return errors.New("Run this inside an Agent Office worker.")
	}
	u, err := url.Parse(base)
	if err != nil {
		return err
	}
	q.Set("worker", id)
	u.Path, u.RawQuery = path, q.Encode()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "text/plain")
	}
	client := cmd.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Couldn't reach the office (%v). Is it running?", err)
	}
	defer res.Body.Close()
	var reply struct {
		Error  string          `json:"error"`
		Seq    int64           `json:"seq"`
		Posts  []agyswarm.Post `json:"posts"`
		Called bool            `json:"called"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&reply)
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return errors.New(cmpOr(reply.Error, "The office said no ("+strconv.Itoa(res.StatusCode)+")."))
	}
	switch verb {
	case "post":
		fmt.Fprintf(cmd.Stdout, "Posted #%d.\n", reply.Seq)
	case "wait":
		if !reply.Called {
			fmt.Fprintf(cmd.Stdout, "Nobody mentioned you in %s s.\n", q.Get("timeout"))
		}
		fallthrough
	default:
		printPosts(cmd.Stdout, reply.Posts)
	}
	return nil
}

func (cmd Command) remote() Remote {
	r, _ := RemoteFromEnv(cmd.Getenv)
	r.Client = cmd.Client
	return r
}

func printPosts(w io.Writer, posts []agyswarm.Post) {
	if len(posts) == 0 {
		fmt.Fprintln(w, "Nothing new on the board.")
		return
	}
	for _, p := range posts {
		kind := ""
		if p.Kind != "" {
			kind = " [" + p.Kind + "]"
		}
		fmt.Fprintf(w, "#%d %s%s: %s\n", p.Seq, p.Agent, kind, p.Text)
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// RunCommand is office-board on this process's own arguments, stdin, stdout and environment.
func RunCommand(args []string) int {
	if len(args) > 0 && args[0] == "mcp" {
		return MainMCP(os.Stdin, os.Stdout, os.Getenv)
	}
	tty := false
	if info, err := os.Stdin.Stat(); err == nil {
		tty = info.Mode()&os.ModeCharDevice != 0
	}
	return Main(Command{Args: args, Stdin: os.Stdin, StdinIsTTY: tty, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv})
}
