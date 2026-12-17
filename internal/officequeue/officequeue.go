// Package officequeue is `agent-office office-queue`: the task queue from inside Agent Office, for
// the agents standing by the boards. The office puts it on their PATH and gives them their own
// address and token in AGENT_OFFICE_HOOK_URL, AGENT_OFFICE_WORKER_ID and AGENT_OFFICE_HOOK_TOKEN;
// it talks to the hook server's /office/queue with them. It's bin/office-queue.js, so a Go office
// needs no Node.
package officequeue

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kritnambutt/agent-office/internal/officeworkers"
)

// Usage is what `office-queue help` says.
const Usage = `Usage:
  office-queue list                                  what's on the queue: id, status, title, worker, PR
  office-queue add --title "…" [--issue 12] <<'EOF'  add a task, its prompt on stdin (or --prompt "…");
  …the prompt…                                       prints the new task's id
  EOF
  office-queue remove <id>                           take a waiting task off`

const (
	// retryFor is how long the office may take to come back when it's restarting.
	retryFor = 6 * time.Second
	timeout  = 15_000
)

// UsageError is a mistake in how the command was called: the usage is shown with it.
type UsageError struct{ msg string }

func (e *UsageError) Error() string { return e.msg }

func usage(format string, a ...any) error { return &UsageError{fmt.Sprintf(format, a...)} }

// Command is what the command line asks for: Cmd is help, list, add or remove.
type Command struct {
	Cmd    string  `json:"cmd"`
	ID     string  `json:"id,omitempty"`
	Title  string  `json:"title,omitempty"`
	Issue  *int    `json:"issue,omitempty"`
	Prompt *string `json:"prompt,omitempty"`
}

var issueRe = regexp.MustCompile(`^#?(\d+)$`)

// ParseArgs reads the arguments after the command's name.
func ParseArgs(argv []string) (Command, error) {
	help := func(a string) bool { return a == "-h" || a == "--help" }
	if len(argv) == 0 || argv[0] == "help" || help(argv[0]) || (len(argv) > 1 && help(argv[1])) {
		return Command{Cmd: "help"}, nil
	}
	cmd, rest := argv[0], argv[1:]
	switch cmd {
	case "list", "ls":
		if len(rest) > 0 {
			return Command{}, usage("list takes no arguments (got %s)", strings.Join(rest, " "))
		}
		return Command{Cmd: "list"}, nil
	case "remove", "rm":
		if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
			return Command{}, usage("remove takes one task id, e.g. office-queue remove 3f9c2a1b7d4e")
		}
		return Command{Cmd: "remove", ID: rest[0]}, nil
	case "add":
	default:
		return Command{}, usage("Unknown command: %s", cmd)
	}
	out := Command{Cmd: "add"}
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		eq := strings.Index(arg, "=")
		flag := arg
		if strings.HasPrefix(arg, "--") && eq > 0 {
			flag = arg[:eq]
		}
		if flag != "--title" && flag != "--issue" && flag != "--prompt" {
			if strings.HasPrefix(arg, "-") {
				return Command{}, usage("Unknown option for add: %s", flag)
			}
			return Command{}, usage("Unexpected argument: %s (quote the title, and give the prompt on stdin or with --prompt)", arg)
		}
		var value string
		switch {
		case flag != arg:
			value = arg[eq+1:]
		case i+1 < len(rest):
			i++
			value = rest[i]
		default:
			return Command{}, usage("%s needs a value", flag)
		}
		switch flag {
		case "--title":
			out.Title = strings.TrimSpace(value)
		case "--prompt":
			out.Prompt = &value
		default:
			m := issueRe.FindStringSubmatch(strings.TrimSpace(value))
			n, err := 0, error(nil)
			if m != nil {
				n, err = strconv.Atoi(m[1])
			}
			if m == nil || err != nil || n < 1 {
				return Command{}, usage("--issue takes an issue number, e.g. --issue 12 (got %s)", value)
			}
			out.Issue = &n
		}
	}
	if out.Title == "" {
		return Command{}, usage(`Give the task a --title, e.g. office-queue add --title "Fix the login redirect"`)
	}
	return out, nil
}

// Office is where the office is, and who's asking.
type Office struct{ URL, Worker, Token string }

var envKeys = []string{"AGENT_OFFICE_HOOK_URL", "AGENT_OFFICE_WORKER_ID", "AGENT_OFFICE_HOOK_TOKEN"}

// OfficeEnv is the office's address and this agent's id and token, from the environment.
func OfficeEnv(env func(string) string) (Office, error) {
	var missing []string
	for _, k := range envKeys {
		if env(k) == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		verb := "aren't"
		if len(missing) == 1 {
			verb = "isn't"
		}
		return Office{}, fmt.Errorf("%s %s set. office-queue only works inside Agent Office, from the terminal of an agent standing by one of the boards.", strings.Join(missing, ", "), verb)
	}
	return Office{strings.TrimRight(env("AGENT_OFFICE_HOOK_URL"), "/"), env("AGENT_OFFICE_WORKER_ID"), env("AGENT_OFFICE_HOOK_TOKEN")}, nil
}

const noPrompt = `The task needs a prompt: pipe it in (office-queue add --title "…" <<'EOF' … EOF) or pass --prompt "…"`

// BuildRequest is the HTTP request for a parsed command (anything but help); prompt is what came in
// on stdin, for an add that didn't give --prompt.
func BuildRequest(cmd Command, o Office, prompt string) (officeworkers.Request, error) {
	// worker first, as URLSearchParams keeps them.
	query := "worker=" + url.QueryEscape(o.Worker)
	headers := map[string]string{"authorization": "Bearer " + o.Token}
	req := func(method string, body *string) officeworkers.Request {
		return officeworkers.Request{Method: method, URL: o.URL + "/office/queue?" + query, Headers: headers, Body: body, Timeout: timeout}
	}
	switch cmd.Cmd {
	case "list":
		return req("GET", nil), nil
	case "remove":
		query += "&task=" + url.QueryEscape(cmd.ID)
		return req("DELETE", nil), nil
	case "add":
	default:
		return officeworkers.Request{}, fmt.Errorf("No request for %s", cmd.Cmd)
	}
	text := prompt
	if cmd.Prompt != nil {
		text = *cmd.Prompt
	}
	text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
	if text == "" {
		return officeworkers.Request{}, usage(noPrompt)
	}
	body := struct {
		Title  string `json:"title"`
		Prompt string `json:"prompt"`
		Issue  *int   `json:"issue,omitempty"`
	}{cmd.Title, text, cmd.Issue}
	b, _ := json.Marshal(body)
	s := string(b)
	headers["content-type"] = "application/json"
	return req("POST", &s), nil
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case float64:
		return x != 0
	case bool:
		return x
	}
	return true
}

// FormatQueue is the queue as the office returns it, one line per task.
func FormatQueue(view any) string {
	v, _ := view.(map[string]any)
	tasks, _ := v["tasks"].([]any)
	limit := ""
	if n, ok := v["maxWorkers"].(float64); ok {
		limit = " · up to " + str(n) + " at a time"
	}
	if len(tasks) == 0 {
		return "The queue is empty" + limit + "."
	}
	plural := "s"
	if len(tasks) == 1 {
		plural = ""
	}
	lines := []string{fmt.Sprintf("%d task%s%s", len(tasks), plural, limit)}
	status := func(t map[string]any) string {
		if t["status"] == "done" && truthy(t["outcome"]) && t["outcome"] != "done" {
			return "done (" + str(t["outcome"]) + ")"
		}
		if t["status"] == nil {
			return "?"
		}
		return str(t["status"])
	}
	width := 0
	for _, x := range tasks {
		t, _ := x.(map[string]any)
		width = max(width, len([]rune(status(t))))
	}
	for _, x := range tasks {
		t, _ := x.(map[string]any)
		first := str(t["title"])
		if truthy(t["issue"]) {
			first += " (issue #" + str(t["issue"]) + ")"
		}
		parts := []string{first}
		if truthy(t["worker"]) {
			w := "worker " + str(t["worker"])
			if truthy(t["branch"]) {
				w += " on " + str(t["branch"])
			}
			parts = append(parts, w)
		}
		if pr, ok := t["pr"].(map[string]any); ok {
			p := "PR #" + str(pr["number"])
			if truthy(pr["state"]) {
				p += " " + strings.ToLower(str(pr["state"]))
			}
			parts = append(parts, p+" "+str(pr["url"]))
		}
		if truthy(t["error"]) {
			parts = append(parts, "error: "+str(t["error"]))
		}
		s := status(t)
		lines = append(lines, str(t["id"])+"  "+s+strings.Repeat(" ", width-len([]rune(s)))+"  "+strings.Join(parts, " · "))
	}
	return strings.Join(lines, "\n")
}

// Refusal is why the office turned a request down, in words.
func Refusal(status int, body any) string {
	b, _ := body.(map[string]any)
	said, _ := b["error"].(string)
	switch status {
	case 401:
		s := "The office didn't accept this agent's token (401)"
		if said != "" {
			s += ": " + said
		}
		return s + ". Is this the terminal of a board agent that's still running?"
	case 403:
		if said == "" {
			said = "only the agents standing by the boards can use the queue"
		}
		return "The office said no (403): " + said + "."
	}
	s := fmt.Sprintf("The office said no (%d)", status)
	if said != "" {
		s += ": " + said
	}
	return s + "."
}

// IO is what the command reads and writes; Main fills in what's left out.
type IO struct {
	Env      func(string) string
	Fetch    func(officeworkers.Request) (int, string, error)
	Stdin    io.Reader
	StdinTTY bool
	Out, Err func(string)
}

// send sends the request, retrying for a few seconds while nothing's listening (the office restarting).
func send(req officeworkers.Request, fetch func(officeworkers.Request) (int, string, error)) (int, any, error) {
	until := time.Now().Add(retryFor)
	for {
		status, text, err := fetch(req)
		if err != nil {
			refused := errors.Is(err, syscall.ECONNREFUSED)
			if refused && time.Now().Before(until) {
				time.Sleep(time.Second)
				continue
			}
			code := err.Error()
			if refused {
				code = "ECONNREFUSED"
			}
			origin := req.URL
			if u, perr := url.Parse(req.URL); perr == nil {
				origin = u.Scheme + "://" + u.Host
			}
			return 0, nil, fmt.Errorf("Couldn't reach the office at %s (%s). Is it running?", origin, code)
		}
		var body any = map[string]any{}
		if text != "" {
			if json.Unmarshal([]byte(text), &body) != nil {
				r := []rune(text)
				body = map[string]any{"error": string(r[:min(len(r), 300)])}
			}
		}
		return status, body, nil
	}
}

// Main runs `agent-office office-queue`; it returns the exit code.
func Main(argv []string, o IO) int {
	if o.Env == nil {
		o.Env = os.Getenv
	}
	if o.Fetch == nil {
		o.Fetch = officeworkers.HTTPFetch
	}
	if o.Stdin == nil {
		o.Stdin = os.Stdin
		if fi, err := os.Stdin.Stat(); err == nil {
			o.StdinTTY = fi.Mode()&os.ModeCharDevice != 0
		}
	}
	if o.Out == nil {
		o.Out = func(s string) { fmt.Fprintln(os.Stdout, s) }
	}
	if o.Err == nil {
		o.Err = func(s string) { fmt.Fprintln(os.Stderr, s) }
	}
	if err := run(argv, o); err != nil {
		o.Err("office-queue: " + err.Error())
		var u *UsageError
		if errors.As(err, &u) {
			o.Err("\n" + Usage)
			return 2
		}
		return 1
	}
	return 0
}

func run(argv []string, o IO) error {
	cmd, err := ParseArgs(argv)
	if err != nil {
		return err
	}
	if cmd.Cmd == "help" {
		o.Out(Usage)
		return nil
	}
	office, err := OfficeEnv(o.Env)
	if err != nil {
		return err
	}
	prompt := ""
	if cmd.Cmd == "add" && cmd.Prompt == nil {
		if o.StdinTTY {
			return usage(noPrompt)
		}
		b, err := io.ReadAll(o.Stdin)
		if err != nil {
			return err
		}
		prompt = string(b)
	}
	req, err := BuildRequest(cmd, office, prompt)
	if err != nil {
		return err
	}
	status, body, err := send(req, o.Fetch)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return errors.New(Refusal(status, body))
	}
	switch cmd.Cmd {
	case "list":
		o.Out(FormatQueue(body))
	case "remove":
		o.Out("Took " + cmd.ID + " off the queue.")
	default:
		b, _ := body.(map[string]any)
		task, _ := b["task"].(map[string]any)
		o.Out(str(task["id"]))
		title, st := cmd.Title, "queued"
		if t, ok := task["title"]; ok && t != nil {
			title = str(t)
		}
		if s, ok := task["status"]; ok && s != nil {
			st = str(s)
		}
		issue := ""
		if cmd.Issue != nil {
			issue = fmt.Sprintf(", issue #%d", *cmd.Issue)
		}
		o.Err("Queued “" + title + "” (" + st + issue + ").")
	}
	return nil
}
