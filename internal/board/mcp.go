package board

// `agent-office office-board mcp`: the board as an MCP server, so a /team or /swarm worker reads,
// posts and waits with tools of its own (mcp__office-board__wait) instead of shell commands. It
// calls the same /office/board routes on the hook server as the office-board command.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
)

// MCPName is the board's MCP server, as agents name its tools (mcp__office-board__post_message).
const MCPName = "office-board"

// Instructions tell an agent what the board is for.
const Instructions = "Your team's shared board, for a /team or /swarm project. read_board shows what's new " +
	"(who joined, plans, handoffs, notes, the office's summaries and checks). post_message posts a short note: " +
	"@Name wakes a teammate, @all everyone. wait_for_mention waits until someone mentions you while the office " +
	"holds the call, so waiting uses no tokens. team shows who is on the project, their roles and focus. " +
	"swarm shows where the run stands: its plan, each part, the budget and any forks. fork hands a side task to a " +
	"helper of your own, whose handoff comes back to you on the board. A control post (planner or lead only) " +
	"steers everyone and wakes them all. Keep posts short summaries, not transcripts: the lead reads them " +
	"instead of your whole session."

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func object(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var mcpTools = []mcpTool{
	{"read_board", "What's new on your team's board since you last read it, or every post after post number `after`.",
		object(map[string]any{"after": map[string]any{"type": "integer", "minimum": 0, "description": "Show the posts after this one."}})},
	{"post_message", "Post a short note to your team's board. @Name wakes a teammate, @all everyone. kind \"control\" (the planner or lead only) steers the whole team and wakes everyone.",
		object(map[string]any{"text": map[string]any{"type": "string", "maxLength": MaxPost, "description": "The note."},
			"kind": map[string]any{"type": "string", "enum": []string{"note", Control}, "description": "note (the default) or control."}}, "text")},
	{"wait_for_mention", "Wait until someone on the board mentions you (or @all), then show what's new. The office holds the wait, so it uses no tokens.",
		object(map[string]any{"timeout": map[string]any{"type": "integer", "minimum": 1, "maximum": MaxWait, "description": "Seconds to wait (100 if not set)."}})},
	{"team", "Who is on your project: each member's role, phase (RUNNING or DONE) and focus, and the project's goal.",
		object(map[string]any{})},
	{"swarm", "Where your run stands: its status, plan and what done looks like, each part's worker and whether it handed off, the budget and what's spent, and any forks.",
		object(map[string]any{})},
	{"fork", "Hand a side task to a helper of your own: the office hires it at a free desk with your agent, it works in its own worktree, and its handoff is posted on the board for you. At most 2 going at once.",
		object(map[string]any{"task": map[string]any{"type": "string", "maxLength": MaxForkTask, "description": "What the helper should do and hand back, on its own."}}, "task")},
}

// MaxForkTask is the most a fork's task may say, in bytes.
const MaxForkTask = 2000

// MCPCall runs one board tool for the worker this process runs as.
type MCPCall func(tool string, args map[string]any) (string, error)

// HandleMCP answers one JSON-RPC message ("" for a notification).
func HandleMCP(raw []byte, call MCPCall) string {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Method == "" {
		return `{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"Invalid request"}}`
	}
	if len(m.ID) == 0 {
		return ""
	}
	reply := func(key string, v any) string {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, key: v})
		return string(b)
	}
	text := func(s string, isError bool) string {
		out := map[string]any{"content": []map[string]string{{"type": "text", "text": s}}}
		if isError {
			out["isError"] = true
		}
		return reply("result", out)
	}
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-06-18"
		}
		return reply("result", map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo": map[string]string{"name": MCPName, "title": "Agent Office team board", "version": "1.0.0"}, "instructions": Instructions})
	case "ping":
		return reply("result", map[string]any{})
	case "tools/list":
		return reply("result", map[string]any{"tools": mcpTools})
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(m.Params, &p)
		known := false
		for _, t := range mcpTools {
			known = known || t.Name == p.Name
		}
		if !known {
			return reply("error", map[string]any{"code": -32602, "message": "Unknown tool: " + p.Name})
		}
		out, err := call(p.Name, p.Arguments)
		if err != nil {
			return text(err.Error(), true)
		}
		return text(out, false)
	}
	return reply("error", map[string]any{"code": -32601, "message": "Method not found: " + m.Method})
}

// ServeMCP serves MCP on stdio, a JSON-RPC message per line each way, until in closes.
func ServeMCP(in io.Reader, out io.Writer, call MCPCall) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		msg := append([]byte(nil), line...)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := HandleMCP(msg, call); r != "" {
				mu.Lock()
				_, _ = io.WriteString(out, r+"\n")
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
}

// Remote is the board at the office, for the worker whose environment env is.
type Remote struct {
	URL, Worker, Token string
	Client             *http.Client
}

// RemoteFromEnv is the board for this worker, from its environment.
func RemoteFromEnv(env func(string) string) (Remote, error) {
	r := Remote{URL: strings.TrimRight(env("AGENT_OFFICE_HOOK_URL"), "/"), Worker: env("AGENT_OFFICE_WORKER_ID"), Token: env("AGENT_OFFICE_HOOK_TOKEN")}
	if r.URL == "" || r.Worker == "" || r.Token == "" {
		return r, errors.New("Run this inside an Agent Office worker.")
	}
	return r, nil
}

// Tool runs one board tool through the office.
func (r Remote) Tool(tool string, args map[string]any) (string, error) {
	num := func(key string) (int, bool) {
		f, ok := args[key].(float64)
		return int(f), ok && f == float64(int(f))
	}
	q := url.Values{}
	method, path, body, timeout := http.MethodGet, "/office/board", "", 15*time.Second
	switch tool {
	case "read_board":
		if n, ok := num("after"); ok && n >= 0 {
			q.Set("after", strconv.Itoa(n))
		}
	case "post_message":
		text, _ := args["text"].(string)
		if text = strings.TrimSpace(text); text == "" || len(text) > MaxPost {
			return "", fmt.Errorf("Post 1 to %d bytes.", MaxPost)
		}
		method, body = http.MethodPost, text
		switch kind, _ := args["kind"].(string); kind {
		case "", "note":
		case Control:
			q.Set("kind", Control)
		default:
			return "", errors.New("kind is note or control.")
		}
	case "fork":
		task, _ := args["task"].(string)
		if task = strings.TrimSpace(task); task == "" || len(task) > MaxForkTask {
			return "", fmt.Errorf("Give the fork a task of 1 to %d bytes.", MaxForkTask)
		}
		method, path, body = http.MethodPost, "/office/board/fork", task
	case "swarm":
		path = "/office/board/swarm"
	case "wait_for_mention":
		secs := DefaultWait
		if n, ok := num("timeout"); ok && n >= 1 && n <= MaxWait {
			secs = n
		}
		path = "/office/board/wait"
		q.Set("timeout", strconv.Itoa(secs))
		timeout = time.Duration(secs)*time.Second + 15*time.Second
	case "team":
		path = "/office/board/team"
	default:
		return "", errors.New("Unknown tool: " + tool)
	}
	q.Set("worker", r.Worker)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, r.URL+path+"?"+q.Encode(), strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+r.Token)
	client := r.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Couldn't reach the office (%v). Is it running?", err)
	}
	defer res.Body.Close()
	var reply struct {
		Error  string          `json:"error"`
		Seq    int64           `json:"seq"`
		Posts  []agyswarm.Post `json:"posts"`
		Called bool            `json:"called"`
		Team   *Roster         `json:"team"`
		Status string          `json:"status"`
		Fork   string          `json:"fork"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&reply)
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", errors.New(cmpOr(reply.Error, "The office said no ("+strconv.Itoa(res.StatusCode)+")."))
	}
	var w strings.Builder
	switch tool {
	case "post_message":
		fmt.Fprintf(&w, "Posted #%d.", reply.Seq)
	case "team":
		if reply.Team != nil {
			w.WriteString(reply.Team.Text())
		}
	case "swarm":
		w.WriteString(reply.Status)
	case "fork":
		fmt.Fprintf(&w, "Hired %s for it. Its handoff will be posted on the board for you; wait_for_mention to hear it.", reply.Fork)
	case "wait_for_mention":
		if !reply.Called {
			fmt.Fprintf(&w, "Nobody mentioned you in %s s.\n", q.Get("timeout"))
		}
		fallthrough
	default:
		printPosts(&w, reply.Posts)
	}
	return strings.TrimRight(w.String(), "\n"), nil
}

// MainMCP is `agent-office office-board mcp`.
func MainMCP(in io.Reader, out io.Writer, env func(string) string) int {
	r, err := RemoteFromEnv(env)
	ServeMCP(in, out, func(tool string, args map[string]any) (string, error) {
		if err != nil {
			return "", err
		}
		return r.Tool(tool, args)
	})
	return 0
}
