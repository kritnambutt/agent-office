package code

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
	"strings"
	"sync"
	"time"
)

// MCPName is the code tools' MCP server, as agents name its tools (mcp__office-code__outline).
const MCPName = "office-code"

// Instructions tell an agent when the tools are worth it.
const Instructions = "Code tools that read and change code by symbol through a language server (Go, TypeScript/JavaScript, Python), " +
	"so you needn't read whole files. Use outline to see a file's structure, symbol (body: true) to read one function or class, " +
	"refs to find where a symbol is used, and diagnostics to see a file's errors. A symbol is a name path: a name, or names " +
	"from the outside in (Server/Start, Cart/total). rename renames a symbol everywhere; replace_symbol replaces a symbol's lines. " +
	"Paths are relative to your working folder."

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

func schema(required []string, props map[string]any) map[string]any {
	props["max_chars"] = prop("integer", "The longest answer to give (20000 if not set); past it you're asked to narrow the question.")
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var (
	fileProp   = prop("string", "A file, relative to your working folder.")
	symbolProp = prop("string", "A name path: a name (Start) or names from the outside in (Server/Start); a leading / means from the top of the file.")
	inProp     = prop("string", "The file it's in: needed when the name is in more than one.")

	tools = []tool{
		{"outline", "A file's symbols (types, functions, methods) with their lines, without their code.",
			schema([]string{"file"}, map[string]any{"file": fileProp, "depth": prop("integer", "How deep to go: 0 for the top level only; 1 (the default) adds methods.")})},
		{"symbol", "Find a symbol by name path anywhere in the project (or in one file): where it is, and its code with body: true.",
			schema([]string{"symbol"}, map[string]any{"symbol": symbolProp, "file": inProp, "body": prop("boolean", "Include its code.")})},
		{"refs", "Where a symbol is used, as file:line and the line.",
			schema([]string{"symbol"}, map[string]any{"symbol": symbolProp, "file": inProp})},
		{"diagnostics", "The errors and warnings the language server finds in a file.",
			schema([]string{"file"}, map[string]any{"file": fileProp})},
		{"rename", "Rename a symbol, and every use of it, across the project.",
			schema([]string{"symbol", "new_name"}, map[string]any{"symbol": symbolProp, "file": inProp, "new_name": prop("string", "Its new name.")})},
		{"replace_symbol", "Replace a symbol's lines (as symbol with body: true shows them: its signature and body) with new text.",
			schema([]string{"symbol", "text"}, map[string]any{"symbol": symbolProp, "file": inProp, "text": prop("string", "What goes in its place.")})},
	}
)

// Client calls the office's code tools for one worker.
type Client struct{ URL, Worker, Token string }

// ClientFromEnv is the office's code tools, from a worker's environment.
func ClientFromEnv(env func(string) string) (Client, error) {
	c := Client{strings.TrimRight(env("AGENT_OFFICE_HOOK_URL"), "/"), env("AGENT_OFFICE_WORKER_ID"), env("AGENT_OFFICE_HOOK_TOKEN")}
	if c.URL == "" || c.Worker == "" || c.Token == "" {
		return c, errors.New("office-code only works inside Agent Office, from a worker (AGENT_OFFICE_HOOK_URL, AGENT_OFFICE_WORKER_ID and AGENT_OFFICE_HOOK_TOKEN aren't set)")
	}
	return c, nil
}

// Call runs one tool at the office: its answer, or why not.
func (c Client) Call(r Request) (string, error) {
	body, _ := json.Marshal(r)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/office/code?worker="+url.QueryEscape(c.Worker), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("authorization", "Bearer "+c.Token)
	req.Header.Set("content-type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("couldn't reach the office: %v", err)
	}
	defer res.Body.Close()
	var a struct{ Text, Error string }
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&a); err != nil {
		return "", fmt.Errorf("the office answered %s", res.Status)
	}
	if a.Error != "" {
		return "", errors.New(a.Error)
	}
	return a.Text, nil
}

// HandleMCP answers one JSON-RPC message ("" for a notification), running tools with call.
func HandleMCP(raw []byte, call func(Request) (string, error)) string {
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
	reply := func(result any, err *rpcError) string {
		out := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		if err != nil {
			out["error"] = err
		} else {
			out["result"] = result
		}
		b, _ := json.Marshal(out)
		return string(b)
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
		return reply(map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo": map[string]string{"name": MCPName, "title": "Agent Office code tools", "version": "1.0.0"}, "instructions": Instructions}, nil)
	case "ping":
		return reply(map[string]any{}, nil)
	case "tools/list":
		return reply(map[string]any{"tools": tools}, nil)
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(m.Params, &p)
		known := false
		for _, t := range tools {
			known = known || t.Name == p.Name
		}
		if !known {
			return reply(nil, &rpcError{Code: -32602, Message: "Unknown tool: " + p.Name})
		}
		var r Request
		if len(p.Arguments) > 0 {
			if err := json.Unmarshal(p.Arguments, &r); err != nil {
				return reply(textResult("Bad arguments: "+err.Error(), true), nil)
			}
		}
		r.Tool = p.Name
		text, err := call(r)
		if err != nil {
			return reply(textResult(err.Error(), true), nil)
		}
		return reply(textResult(text, false), nil)
	}
	return reply(nil, &rpcError{Code: -32601, Message: "Method not found: " + m.Method})
}

func textResult(text string, isError bool) map[string]any {
	out := map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}
	if isError {
		out["isError"] = true
	}
	return out
}

// ServeMCP serves MCP on stdio, a JSON-RPC message per line each way, until in closes.
func ServeMCP(in io.Reader, out io.Writer, call func(Request) (string, error)) {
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

// Main is `agent-office office-code`: `mcp` serves the tools to an agent over MCP, and
//
//	office-code outline <file> | symbol <name path> [file] [--body] | refs <name path> [file] | diagnostics <file>
//
// runs one from a worker's shell.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer, env func(string) string) int {
	c, err := ClientFromEnv(env)
	if len(args) > 0 && args[0] == "mcp" {
		ServeMCP(stdin, stdout, func(r Request) (string, error) {
			if err != nil {
				return "", err
			}
			return c.Call(r)
		})
		return 0
	}
	r, uerr := parseArgs(args)
	if uerr != nil {
		fmt.Fprintln(stderr, uerr)
		fmt.Fprintln(stderr, "usage: office-code outline <file> | symbol <name path> [file] [--body] | refs <name path> [file] | diagnostics <file>")
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "office-code:", err)
		return 1
	}
	text, err := c.Call(r)
	if err != nil {
		fmt.Fprintln(stderr, "office-code:", err)
		return 1
	}
	fmt.Fprintln(stdout, text)
	return 0
}

func parseArgs(args []string) (Request, error) {
	var r Request
	var words []string
	for _, a := range args {
		if a == "--body" {
			r.Body = true
		} else {
			words = append(words, a)
		}
	}
	if len(words) == 0 {
		return r, errors.New("office-code: which tool?")
	}
	r.Tool = words[0]
	rest := words[1:]
	switch r.Tool {
	case "outline", "diagnostics":
		if len(rest) != 1 {
			return r, fmt.Errorf("office-code %s takes a file", r.Tool)
		}
		r.File = rest[0]
	case "symbol", "refs":
		if len(rest) < 1 || len(rest) > 2 {
			return r, fmt.Errorf("office-code %s takes a name path and maybe a file", r.Tool)
		}
		r.Symbol = rest[0]
		if len(rest) == 2 {
			r.File = rest[1]
		}
	default:
		return r, fmt.Errorf("office-code: no tool %q here (rename and replace_symbol are MCP tools)", r.Tool)
	}
	return r, nil
}
