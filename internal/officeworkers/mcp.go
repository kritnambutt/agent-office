package officeworkers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// retryFor is how long the office may take to come back when it's restarting (a dev reload, an upgrade).
const retryFor = 6 * time.Second

// Fetch sends one request to the office: the status and body it answered, or why it couldn't.
type Fetch func(req Request) (status int, body string, err error)

// IO is what the command runs with: the environment, how it reaches the office, and its streams.
type IO struct {
	Env      func(string) string
	Fetch    Fetch
	Stdin    io.Reader
	StdinTTY bool
	Stdout   io.Writer
	Out, Err func(string)
}

// answer is what the office answered: its JSON in JavaScript's form, and read.
type answer struct {
	raw string
	v   any
}

func readAnswer(text string) answer {
	if text == "" {
		return answer{"{}", map[string]any{}}
	}
	if raw, ok := restringify([]byte(text), ""); ok {
		var v any
		_ = json.Unmarshal([]byte(raw), &v)
		return answer{raw, v}
	}
	said := cutUnits(text, 300)
	return answer{`{"error":` + jsonString(said) + `}`, map[string]any{"error": said}}
}

// sub is one of the answer's keys as JSON with this indent, {} when it hasn't it (answer.k ?? {}).
func (a answer) sub(k, indent string) string {
	if s := field(a.raw, k, indent); s != "" && s != "null" {
		return s
	}
	return "{}"
}

// HTTPFetch reaches the office over HTTP.
func HTTPFetch(req Request) (int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(req.Timeout)*time.Millisecond)
	defer cancel()
	var body io.Reader
	if req.Body != nil {
		body = strings.NewReader(*req.Body)
	}
	r, err := http.NewRequestWithContext(ctx, req.Method, req.URL, body)
	if err != nil {
		return 0, "", err
	}
	for k, v := range req.Headers {
		r.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	text, err := io.ReadAll(res.Body)
	if err != nil {
		return 0, "", err
	}
	return res.StatusCode, string(text), nil
}

// errCode is why a request didn't reach the office, as Node names it.
func errCode(err error) string {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return "ECONNREFUSED"
	case errors.Is(err, context.DeadlineExceeded):
		return "TimeoutError"
	}
	return err.Error()
}

// call makes one call to the office: what it answered, or why it said no.
func call(what string, body []byte, o IO) (answer, error) {
	office, err := OfficeEnv(o.Env)
	if err != nil {
		return answer{}, err
	}
	req := BuildRequest(what, office, body)
	until := time.Now().Add(retryFor)
	for {
		status, text, err := o.Fetch(req)
		if err != nil {
			code := errCode(err)
			if code == "ECONNREFUSED" && time.Now().Before(until) {
				time.Sleep(time.Second)
				continue
			}
			origin := req.URL
			if u, perr := url.Parse(req.URL); perr == nil {
				origin = u.Scheme + "://" + u.Host
			}
			return answer{}, fmt.Errorf("Couldn't reach the office at %s (%s). Is it running?", origin, code)
		}
		a := readAnswer(text)
		if status < 200 || status >= 300 {
			return answer{}, errors.New(Refusal(status, a.v))
		}
		return a, nil
	}
}

// --- MCP ------------------------------------------------------------------------------------------

// mcpVersions are the MCP protocol versions this server speaks; it answers in the client's when it knows it.
var mcpVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// runTool runs a tool: its text, and whether nothing it was asked came off, or why it failed.
func runTool(name string, args json.RawMessage, o IO) (string, bool, error) {
	body, a := []byte("{}"), any(map[string]any{})
	if raw, ok := restringify(args, ""); ok && (strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "[")) {
		body = []byte(raw)
		_ = json.Unmarshal(body, &a)
	}
	switch name {
	case "list_workers":
		ans, err := call("list", nil, o)
		if err != nil {
			return "", false, err
		}
		text, _ := restringify([]byte(ans.raw), " ")
		return text, false, nil
	case "hire_worker":
		ans, err := call("hire", body, o)
		if err != nil {
			return "", false, err
		}
		w := orObj(get(ans.v, "worker"))
		on := ""
		if wt := get(w, "worktree"); truthy(wt) {
			on = " on branch " + str(get(wt, "branch"))
		}
		return fmt.Sprintf("Hired %s at %s%s (id %s).\n%s", str(get(w, "name")), str(get(w, "desk")), on, str(get(w, "id")), ans.sub("worker", " ")), false, nil
	case "send_home":
		ans, err := call("home", body, o)
		if err != nil {
			return "", false, err
		}
		results := list(get(ans.v, "results"))
		failed := slices.ContainsFunc(results, func(r any) bool { return truthy(get(r, "error")) })
		came := slices.ContainsFunc(results, func(r any) bool { return truthy(get(r, "went")) || truthy(get(r, "skipped")) })
		return FormatHome(ans.v, get(a, "merged") == true), failed && !came, nil
	case "tell_worker":
		ans, err := call("tell", body, o)
		if err != nil {
			return "", false, err
		}
		return "Told " + str(nullish(get(get(ans.v, "worker"), "name"), get(a, "worker"))) + ".", false, nil
	case "link_pr":
		ans, err := call("pr", body, o)
		if err != nil {
			return "", false, err
		}
		return FormatLinked(ans.v), false, nil
	}
	return "", false, fmt.Errorf("Unknown tool: %s", name)
}

// nullish is v ?? or.
func nullish(v, or any) any {
	if _, missing := v.(undefined); missing || v == nil {
		return or
	}
	return v
}

// HandleMCP is what the MCP server answers one JSON-RPC message with, as JSON; "" for a notification.
func HandleMCP(raw json.RawMessage, o IO) string {
	var msg map[string]json.RawMessage
	isObject := json.Unmarshal(raw, &msg) == nil && msg != nil
	idOf := func() string {
		if id, ok := msg["id"]; ok {
			if s, ok := restringify(id, ""); ok {
				return s
			}
		}
		return "null"
	}
	var version, method string
	if isObject {
		_ = json.Unmarshal(msg["jsonrpc"], &version)
	}
	_, hasMethod := msg["method"]
	methodIsString := hasMethod && json.Unmarshal(msg["method"], &method) == nil && strings.HasPrefix(strings.TrimSpace(string(msg["method"])), `"`)
	_, hasID := msg["id"]
	if !isObject || version != "2.0" || !methodIsString {
		if isObject && hasID && !hasMethod {
			return ""
		}
		return `{"jsonrpc":"2.0","id":` + idOf() + `,"error":{"code":-32600,"message":"Invalid request"}}`
	}
	if !hasID {
		return ""
	}
	id := idOf()
	ok := func(result string) string { return `{"jsonrpc":"2.0","id":` + id + `,"result":` + result + `}` }
	fail := func(code int, message string) string {
		return `{"jsonrpc":"2.0","id":` + id + `,"error":{"code":` + fmt.Sprint(code) + `,"message":` + jsonString(message) + `}}`
	}
	var params any
	_ = json.Unmarshal(msg["params"], &params)
	switch method {
	case "initialize":
		asked, _ := get(params, "protocolVersion").(string)
		if !slices.Contains(mcpVersions, asked) {
			asked = mcpVersions[0]
		}
		return ok(`{"protocolVersion":` + jsonString(asked) + `,"capabilities":{"tools":{"listChanged":false}},"serverInfo":{"name":"agent-office","title":"Agent Office","version":"1.0.0"},"instructions":` + jsonString(node.Instructions) + `}`)
	case "ping":
		return ok("{}")
	case "tools/list":
		return ok(`{"tools":` + node.tools + `}`)
	case "tools/call":
		name, isString := get(params, "name").(string)
		if !isString || !slices.Contains(node.toolNames, name) {
			return fail(-32602, "Unknown tool: "+str(get(params, "name")))
		}
		var args json.RawMessage
		var p map[string]json.RawMessage
		if json.Unmarshal(msg["params"], &p) == nil {
			args = p["arguments"]
		}
		text, isError, err := runTool(name, args, o)
		if err != nil {
			text, isError = err.Error(), true
		}
		result := `{"content":[{"type":"text","text":` + jsonString(text) + `}]`
		if isError {
			result += `,"isError":true`
		}
		return ok(result + "}")
	}
	return fail(-32601, "Method not found: "+method)
}

// ServeMCP serves MCP on stdio: a JSON-RPC message per line each way, until stdin closes.
func ServeMCP(o IO) {
	var (
		mu      sync.Mutex
		pending sync.WaitGroup
	)
	reply := func(s string) {
		if s == "" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		_, _ = io.WriteString(o.Stdout, s+"\n")
	}
	in := bufio.NewReader(o.Stdin)
	for {
		line, err := in.ReadString('\n')
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if jsTrim(line) != "" {
			if !json.Valid([]byte(line)) {
				reply(`{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}`)
			} else {
				pending.Add(1)
				go func(line string) {
					defer pending.Done()
					var batch []json.RawMessage
					if json.Unmarshal([]byte(line), &batch) != nil || !strings.HasPrefix(jsTrim(line), "[") {
						reply(HandleMCP(json.RawMessage(line), o))
						return
					}
					// A batch, from an older client.
					var all []string
					for _, m := range batch {
						if r := HandleMCP(m, o); r != "" {
							all = append(all, r)
						}
					}
					if len(all) > 0 {
						reply("[" + strings.Join(all, ",") + "]")
					}
				}(line)
			}
		}
		if err != nil {
			break
		}
	}
	pending.Wait()
}

// --- The command ----------------------------------------------------------------------------------

// Main runs `agent-office office-workers`; it returns the exit code.
func Main(argv []string, o IO) int {
	if o.Env == nil {
		o.Env = os.Getenv
	}
	if o.Fetch == nil {
		o.Fetch = HTTPFetch
	}
	if o.Stdin == nil {
		o.Stdin = os.Stdin
		if fi, err := os.Stdin.Stat(); err == nil {
			o.StdinTTY = fi.Mode()&os.ModeCharDevice != 0
		}
	}
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Out == nil {
		o.Out = func(s string) { fmt.Fprintln(os.Stdout, s) }
	}
	if o.Err == nil {
		o.Err = func(s string) { fmt.Fprintln(os.Stderr, s) }
	}
	code, err := run(argv, o)
	if err != nil {
		o.Err("office-workers: " + err.Error())
		var u *UsageError
		if errors.As(err, &u) {
			o.Err("\n" + node.Usage)
			return 2
		}
		return 1
	}
	return code
}

func run(argv []string, o IO) (int, error) {
	cmd, err := ParseArgs(argv)
	if err != nil {
		return 0, err
	}
	switch cmd.Name {
	case "help":
		o.Out(node.Usage)
		return 0, nil
	case "mcp":
		// Starts even without the office's variables, so the agent hears why each tool fails.
		ServeMCP(o)
		return 0, nil
	}
	if _, err := OfficeEnv(o.Env); err != nil {
		return 0, err
	}
	prompt := func() (string, error) {
		if p, ok := cmd.get("prompt"); ok {
			return str(p), nil
		}
		if o.StdinTTY {
			return "", usage(`Give the prompt on stdin (office-workers %s … <<'EOF' … EOF) or with --prompt "…"`, cmd.Name)
		}
		b, err := io.ReadAll(o.Stdin)
		return string(b), err
	}
	asJSON := cmd.bool("json")
	switch cmd.Name {
	case "list":
		ans, err := call("list", nil, o)
		if err != nil {
			return 0, err
		}
		if asJSON {
			s, _ := restringify([]byte(ans.raw), "  ")
			o.Out(s)
		} else {
			o.Out(FormatWorkers(ans.v))
		}
		return 0, nil
	case "home":
		ask := Command{}
		merged := cmd.bool("merged")
		if merged {
			ask.set("merged", true)
		} else {
			w, _ := cmd.get("workers")
			ask.set("workers", w)
		}
		if c, ok := cmd.get("cleanup"); ok {
			ask.set("cleanup", c)
		}
		ans, err := call("home", ask.body(), o)
		if err != nil {
			return 0, err
		}
		if asJSON {
			s, _ := restringify([]byte(ans.raw), "  ")
			o.Out(s)
		} else {
			o.Out(FormatHome(ans.v, merged))
		}
		if slices.ContainsFunc(list(get(ans.v, "results")), func(r any) bool { return truthy(get(r, "error")) }) {
			return 1, nil
		}
		return 0, nil
	case "tell":
		p, err := prompt()
		if err != nil {
			return 0, err
		}
		text := jsTrim(p)
		if text == "" {
			return 0, usage("The prompt is empty")
		}
		who, _ := cmd.get("worker")
		ans, err := call("tell", Command{Fields: []kv{{"worker", who}, {"prompt", text}}}.body(), o)
		if err != nil {
			return 0, err
		}
		o.Err("Told " + str(nullish(get(get(ans.v, "worker"), "name"), who)) + ".")
		return 0, nil
	case "pr":
		ans, err := call("pr", cmd.body("json"), o)
		if err != nil {
			return 0, err
		}
		if asJSON {
			s := field(ans.raw, "worker", "  ")
			if s == "" {
				s = "undefined"
			}
			o.Out(s)
		} else {
			o.Out(FormatLinked(ans.v))
		}
		return 0, nil
	}
	// hire
	p, err := prompt()
	if err != nil {
		return 0, err
	}
	cmd.set("prompt", jsTrim(p))
	if jsTrim(p) == "" {
		return 0, usage(`The new worker needs a task: pipe it in or pass --prompt "…"`)
	}
	ans, err := call("hire", cmd.body("json"), o)
	if err != nil {
		return 0, err
	}
	w := orObj(get(ans.v, "worker"))
	if asJSON {
		o.Out(ans.sub("worker", "  "))
	} else {
		id := nullish(get(w, "id"), "")
		o.Out(str(id))
		on := ""
		if wt := get(w, "worktree"); truthy(wt) {
			on = " on branch " + str(get(wt, "branch"))
		}
		o.Err(fmt.Sprintf("Hired %s at %s%s.", str(get(w, "name")), str(get(w, "desk")), on))
	}
	return 0, nil
}
