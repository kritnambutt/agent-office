// Package officeworkers is `agent-office office-workers`: the office's workers, from inside Agent
// Office. Who's at which desk and where their pull requests stand, hiring one, sending some home,
// telling one something, and saying which pull request is one's. The office puts it on every
// worker's PATH and gives each its own address and token in AGENT_OFFICE_HOOK_URL,
// AGENT_OFFICE_WORKER_ID and AGENT_OFFICE_HOOK_TOKEN; it talks to the /office/workers routes of the
// hook server with them. `office-workers mcp` is the same as an MCP server on stdio, which the
// office hands the agents that take one. It's bin/office-workers.js, so a Go office needs no Node.
package officeworkers

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// node.json is what the Node command says that this one says too: its usage, its MCP tools and its
// MCP server's instructions (written by scripts/go-office-workers-vectors.ts).
//
//go:embed node.json
var nodeJSON []byte

var node struct {
	Usage        string          `json:"usage"`
	Instructions string          `json:"instructions"`
	Tools        json.RawMessage `json:"tools"`
	tools        string
	toolNames    []string
}

func init() {
	if err := json.Unmarshal(nodeJSON, &node); err != nil {
		panic(err)
	}
	node.tools, _ = restringify(node.Tools, "")
	var tools []struct{ Name string }
	_ = json.Unmarshal(node.Tools, &tools)
	for _, t := range tools {
		node.toolNames = append(node.toolNames, t.Name)
	}
}

// UsageError is a mistake in how the command was called: the usage is shown with it.
type UsageError struct{ msg string }

func (e *UsageError) Error() string { return e.msg }

func usage(format string, a ...any) error { return &UsageError{fmt.Sprintf(format, a...)} }

var (
	envKeys  = []string{"AGENT_OFFICE_HOOK_URL", "AGENT_OFFICE_WORKER_ID", "AGENT_OFFICE_HOOK_TOKEN"}
	cleanups = []string{"auto", "keep", "worktree", "all"}
	efforts  = []string{"low", "medium", "high", "xhigh", "max"}
	// timeouts: sending several workers home waits on git for each; hiring may fetch from GitHub first.
	timeouts = map[string]int{"list": 15_000, "tell": 15_000, "pr": 45_000, "hire": 90_000, "home": 300_000}
	// paths are where each call goes, under /office/workers.
	paths = map[string]string{"list": "", "hire": "", "home": "/home", "tell": "/tell", "pr": "/pr"}
)

// option is one of a command's options: a value, or a flag given bare.
type option struct {
	value string
	bare  bool
}

// options reads `--flag value` and `--flag=value` options, and the words that aren't options.
func options(args, valued, bare []string) (map[string]option, []string, error) {
	opts := map[string]option{}
	var words []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "--") {
			if strings.HasPrefix(arg, "-") && len(arg) > 1 {
				return nil, nil, usage("Unknown option: %s", arg)
			}
			words = append(words, arg)
			continue
		}
		eq := strings.Index(arg, "=")
		flag := arg
		if eq > 0 {
			flag = arg[:eq]
		}
		switch {
		case slices.Contains(bare, flag):
			if eq > 0 {
				return nil, nil, usage("%s takes no value", flag)
			}
			opts[flag] = option{bare: true}
		case slices.Contains(valued, flag):
			if eq > 0 {
				opts[flag] = option{value: arg[eq+1:]}
			} else if i+1 < len(args) {
				i++
				opts[flag] = option{value: args[i]}
			} else {
				return nil, nil, usage("%s needs a value", flag)
			}
		default:
			return nil, nil, usage("Unknown option: %s", flag)
		}
	}
	return opts, words, nil
}

// kv is one key of an object whose keys keep their order.
type kv struct {
	k string
	v any
}

// Command is what a command line asks for: its name, and the rest as the Node command has it, in
// the same order (a hire's body goes to the office as it is).
type Command struct {
	Name   string
	Fields []kv
}

func (c Command) get(k string) (any, bool) {
	for _, f := range c.Fields {
		if f.k == k {
			return f.v, true
		}
	}
	return nil, false
}

func (c *Command) set(k string, v any) {
	for i, f := range c.Fields {
		if f.k == k {
			c.Fields[i].v = v
			return
		}
	}
	c.Fields = append(c.Fields, kv{k, v})
}

// body is the command's fields but these, as a JSON object.
func (c Command) body(leave ...string) []byte {
	var b strings.Builder
	b.WriteString("{")
	n := 0
	for _, f := range c.Fields {
		if slices.Contains(leave, f.k) {
			continue
		}
		if n > 0 {
			b.WriteString(",")
		}
		n++
		raw, _ := json.Marshal(f.v)
		val, _ := restringify(raw, "")
		b.WriteString(jsonString(f.k) + ":" + val)
	}
	b.WriteString("}")
	return []byte(b.String())
}

func (c Command) bool(k string) bool { v, _ := c.get(k); return v == true }

func helpFlag(a string) bool { return a == "-h" || a == "--help" }

var issueNumber = regexp.MustCompile(`^#?(\d+)$`)

// ParseArgs is what a command line asks for.
func ParseArgs(argv []string) (Command, error) {
	if len(argv) == 0 || argv[0] == "help" || helpFlag(argv[0]) || slices.ContainsFunc(argv[1:], helpFlag) {
		return Command{Name: "help"}, nil
	}
	cmd, rest := argv[0], argv[1:]
	switch cmd {
	case "mcp":
		if len(rest) > 0 {
			return Command{}, usage("mcp takes no arguments (got %s)", strings.Join(rest, " "))
		}
		return Command{Name: "mcp"}, nil
	case "list", "ls":
		opts, words, err := options(rest, nil, []string{"--json"})
		if err != nil {
			return Command{}, err
		}
		if len(words) > 0 {
			return Command{}, usage("list takes no arguments (got %s)", strings.Join(words, " "))
		}
		return Command{"list", []kv{{"json", opts["--json"].bare}}}, nil
	case "home", "send-home":
		opts, words, err := options(rest, []string{"--cleanup"}, []string{"--merged", "--json"})
		if err != nil {
			return Command{}, err
		}
		merged := opts["--merged"].bare
		if len(words) == 0 && !merged {
			return Command{}, usage("Say who goes home: their names or ids, or --merged for everyone whose pull request merged")
		}
		if len(words) > 0 && merged {
			return Command{}, usage("Give names or --merged, not both")
		}
		c := Command{"home", []kv{{"workers", orEmpty(words)}, {"merged", merged}}}
		if o, ok := opts["--cleanup"]; ok {
			if !slices.Contains(cleanups, o.value) {
				return Command{}, usage("--cleanup is one of %s", strings.Join(cleanups, ", "))
			}
			c.set("cleanup", o.value)
		}
		c.set("json", opts["--json"].bare)
		return c, nil
	case "tell":
		opts, words, err := options(rest, []string{"--prompt"}, nil)
		if err != nil {
			return Command{}, err
		}
		if len(words) != 1 {
			return Command{}, usage(`tell takes one worker, its name or id, with the prompt on stdin or --prompt "…"`)
		}
		c := Command{"tell", []kv{{"worker", words[0]}}}
		if o, ok := opts["--prompt"]; ok {
			c.set("prompt", o.value)
		}
		return c, nil
	case "pr", "link-pr":
		opts, words, err := options(rest, []string{"--worker"}, []string{"--none", "--json"})
		if err != nil {
			return Command{}, err
		}
		none := opts["--none"].bare
		if (none && len(words) > 0) || (!none && len(words) != 1) {
			return Command{}, usage("pr takes one pull request, its number or URL, or --none to take it off (with --worker <name|id> when the worker isn't you)")
		}
		c := Command{Name: "pr"}
		if none {
			c.set("unlink", true)
		} else {
			c.set("pr", words[0])
		}
		if o, ok := opts["--worker"]; ok {
			c.set("worker", jsTrim(o.value))
		}
		c.set("json", opts["--json"].bare)
		return c, nil
	case "hire":
		opts, words, err := options(rest, []string{"--prompt", "--provider", "--model", "--effort", "--desk", "--issue"}, []string{"--no-worktree", "--json"})
		if err != nil {
			return Command{}, err
		}
		if len(words) > 0 {
			return Command{}, usage("Unexpected argument: %s (give the task on stdin or with --prompt)", words[0])
		}
		c := Command{"hire", []kv{{"json", opts["--json"].bare}}}
		if o, ok := opts["--prompt"]; ok {
			c.set("prompt", o.value)
		}
		for _, k := range []string{"provider", "model", "desk"} {
			if o, ok := opts["--"+k]; ok {
				c.set(k, jsTrim(o.value))
			}
		}
		if opts["--no-worktree"].bare {
			c.set("worktree", false)
		}
		if o, ok := opts["--effort"]; ok {
			if !slices.Contains(efforts, o.value) {
				return Command{}, usage("--effort is one of %s", strings.Join(efforts, ", "))
			}
			c.set("effort", o.value)
		}
		if o, ok := opts["--issue"]; ok {
			m := issueNumber.FindStringSubmatch(jsTrim(o.value))
			n := 0
			if m != nil {
				n, _ = strconv.Atoi(m[1])
			}
			if m == nil || n < 1 {
				return Command{}, usage("--issue takes an issue number, e.g. --issue 12 (got %s)", o.value)
			}
			c.set("issue", n)
		}
		return c, nil
	}
	return Command{}, usage("Unknown command: %s", cmd)
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Office is where the office is, and who's asking.
type Office struct{ URL, Worker, Token string }

// OfficeEnv is the office's address and this worker's id and token, from the environment.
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
		return Office{}, fmt.Errorf("%s %s set. office-workers only works inside Agent Office, from a worker's terminal.", strings.Join(missing, ", "), verb)
	}
	return Office{strings.TrimRight(env("AGENT_OFFICE_HOOK_URL"), "/"), env("AGENT_OFFICE_WORKER_ID"), env("AGENT_OFFICE_HOOK_TOKEN")}, nil
}

// Request is one of the office's worker calls.
type Request struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    *string           `json:"body,omitempty"`
	Timeout int               `json:"timeout"`
}

// BuildRequest is the HTTP request for one of the office's worker calls; body is JSON, nil for {}.
func BuildRequest(what string, o Office, body []byte) Request {
	u := o.URL + "/office/workers" + paths[what] + "?worker=" + formEscape(o.Worker)
	headers := map[string]string{"authorization": "Bearer " + o.Token}
	if what == "list" {
		return Request{"GET", u, headers, nil, timeouts["list"]}
	}
	headers["content-type"] = "application/json"
	b := "{}"
	if body != nil {
		b = string(body)
	}
	return Request{"POST", u, headers, &b, timeouts[what]}
}

// formEscape is a query value as URLSearchParams writes it.
func formEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '*', c == '-', c == '.', c == '_':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// Refusal is why the office turned a request down, in words.
func Refusal(status int, body any) string {
	said, _ := get(body, "error").(string)
	with := ""
	if said != "" {
		with = ": " + said
	}
	switch {
	case status == 401:
		return "The office didn't accept this worker's token (401)" + with + ". Is this a worker's terminal that's still running?"
	case status == 404 && said == "":
		return "The office doesn't know office-workers (404): it's running an older Agent Office than this command. Restart or upgrade it."
	case status == 405:
		return "The office doesn't know this one yet (405): it's running an older Agent Office than this command. Restart or upgrade it."
	case said != "":
		return said
	}
	return fmt.Sprintf("The office said no (%d).", status)
}

// --- The office's answers, in words ----------------------------------------------------------------

// undefined is a key an object doesn't have, as a template writes it.
type undefined struct{}

func get(v any, k string) any {
	if m, ok := v.(map[string]any); ok {
		if x, has := m[k]; has {
			return x
		}
	}
	return undefined{}
}

func truthy(v any) bool {
	switch t := v.(type) {
	case undefined, nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	}
	return true
}

// str is v as a template writes it.
func str(v any) string {
	switch t := v.(type) {
	case undefined:
		return "undefined"
	case nil:
		return "null"
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return jsNumber(t)
	case []any:
		return joinAll(t, ",")
	}
	return "[object Object]"
}

// joinAll is a list joined as Array.prototype.join does: null and undefined as nothing.
func joinAll(l []any, sep string) string {
	parts := make([]string, len(l))
	for i, e := range l {
		if e != nil {
			parts[i] = str(e)
		}
	}
	return strings.Join(parts, sep)
}

// list is v as a list, or none.
func list(v any) []any {
	l, _ := v.([]any)
	return l
}

// orObj is v ?? {}.
func orObj(v any) any {
	if _, missing := v.(undefined); missing || v == nil {
		return map[string]any{}
	}
	return v
}

func joinNames(v any, key string) string {
	var parts []string
	for _, x := range list(v) {
		s := ""
		if n := get(x, key); n != nil {
			if _, missing := n.(undefined); !missing {
				s = str(n)
			}
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

// FormatWorker is one worker, in a line.
func FormatWorker(w any) string {
	var tags []string
	if truthy(get(w, "you")) {
		tags = append(tags, "you")
	}
	if b := get(w, "board"); truthy(b) {
		tags = append(tags, str(b))
	}
	if truthy(get(w, "meeting")) {
		tags = append(tags, "meeting")
	}
	if get(w, "kind") == "shell" {
		tags = append(tags, "shell")
	} else if p := get(w, "provider"); truthy(p) {
		tags = append(tags, str(p))
	}
	name := str(get(w, "name"))
	if len(tags) > 0 {
		name += " (" + strings.Join(tags, ", ") + ")"
	}
	parts := []string{name, str(get(w, "status")), str(get(w, "desk"))}
	if wt := get(w, "worktree"); truthy(wt) {
		p := "branch " + str(get(wt, "branch"))
		if truthy(get(wt, "deleted")) {
			p += ", worktree deleted: rebuild it at its desk"
		}
		parts = append(parts, p)
	}
	if r := get(w, "repos"); len(list(r)) > 0 {
		parts = append(parts, "also in "+joinNames(r, "name"))
	}
	if pr := get(w, "pr"); truthy(pr) {
		parts = append(parts, prText(pr))
	}
	if truthy(get(w, "merged")) {
		if s := get(w, "staying"); truthy(s) {
			parts = append(parts, "landed, staying: "+str(s))
		} else {
			parts = append(parts, "landed: free to go home")
		}
	} else if v := get(w, "viewers"); len(list(v)) > 0 {
		parts = append(parts, "watched by "+joinAll(list(v), ", "))
	}
	if t := get(w, "task"); truthy(t) {
		parts = append(parts, str(t))
	}
	return str(get(w, "id")) + "  " + strings.Join(parts, " · ")
}

func prText(pr any) string {
	s := "PR #" + str(get(pr, "number")) + " " + str(get(pr, "state"))
	if t := get(pr, "title"); truthy(t) {
		s += " “" + str(t) + "”"
	}
	return s
}

// FormatWorkers is everyone on the floor, as the office lists them.
func FormatWorkers(view any) string {
	workers := list(get(view, "workers"))
	floor := "this floor"
	if f := get(view, "floor"); truthy(f) {
		floor = str(get(f, "name"))
		if r := get(f, "repo"); truthy(r) {
			floor += " (" + str(r) + ")"
		}
	}
	plural := "s"
	if len(workers) == 1 {
		plural = ""
	}
	head := fmt.Sprintf("%d worker%s on %s", len(workers), plural, floor)
	if !truthy(get(view, "freeDesk")) {
		head += " · no desk free"
	}
	if p := get(view, "hiringPaused"); truthy(p) {
		head += " · hiring paused: " + str(p)
	}
	head += " · go home once merged is " + map[bool]string{true: "on", false: "off"}[truthy(get(view, "leaveOnMerge"))]
	lines := []string{head}
	for _, w := range workers {
		lines = append(lines, FormatWorker(w))
	}
	return strings.Join(lines, "\n")
}

// FormatHome is how sending home went, a line per worker.
func FormatHome(answer any, merged bool) string {
	results := list(get(answer, "results"))
	if len(results) == 0 {
		if merged {
			return "Nobody's pull request has merged: nobody to send home."
		}
		return "Nobody went home."
	}
	lines := make([]string, len(results))
	for i, r := range results {
		who := str(get(r, "worker"))
		switch {
		case truthy(get(r, "skipped")):
			lines[i] = "– " + who + " stayed: " + str(get(r, "skipped"))
		case !truthy(get(r, "went")):
			lines[i] = "✗ " + who + ": " + str(get(r, "error"))
		default:
			lines[i] = "✓ " + who + " went home"
			if n := get(r, "note"); truthy(n) {
				lines[i] += " — " + str(n)
			}
			if e := get(r, "error"); truthy(e) {
				lines[i] += " — " + str(e)
			}
		}
	}
	return strings.Join(lines, "\n")
}

// FormatLinked is whose pull request is whose now, after `pr` said so.
func FormatLinked(answer any) string {
	w := orObj(get(answer, "worker"))
	name := str(get(w, "name"))
	pr := get(w, "pr")
	if !truthy(pr) {
		return name + " has no pull request now."
	}
	s := name + ": " + prText(pr)
	if truthy(get(w, "merged")) {
		if st := get(w, "staying"); truthy(st) {
			s += " · landed, staying: " + str(st)
		} else {
			s += " · landed: free to go home"
		}
	}
	return s
}

// cutUnits is s cut to n UTF-16 units, as String.prototype.slice does.
func cutUnits(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return s
	}
	return string(utf16.Decode(u[:n]))
}
