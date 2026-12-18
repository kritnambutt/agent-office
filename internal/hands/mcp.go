package hands

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
)

// MCPName is the server's name, as agents put it before its tools (mcp__office-hands__click).
const MCPName = "office-hands"

// EnvVar, "on" in a worker's environment, makes the server list its tools.
const EnvVar = "AGENT_OFFICE_HANDS"

// Instructions tell an agent how to use the computer well.
const Instructions = "Use the computer the way a person would. Take a screenshot first and after each step that changes the screen " +
	"(or pass look: true to get one back with the action). x and y are pixels in the latest screenshot. To press a button, " +
	"prefer elements and then press by number: it doesn't move the person's pointer and doesn't miss. Click into a field " +
	"before typing. Keep each step small and check it worked. Before anything that sends, posts, buys, pays, deletes, " +
	"installs or accepts terms, stop and ask the person first."

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

func schema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var (
	xProp    = prop("number", "Pixels from the left of the latest screenshot.")
	yProp    = prop("number", "Pixels from the top of the latest screenshot.")
	lookProp = prop("boolean", "Take a screenshot after it and send it back.")

	tools = []tool{
		{"screenshot", "A picture of the main display. Coordinates for the other tools are pixels in it.", schema(nil, map[string]any{})},
		{"elements", "The front window's buttons, links, fields and other controls, numbered, with where each one is.", schema(nil, map[string]any{})},
		{"press", "Press a control from the last elements list by its number, without moving the pointer.",
			schema([]string{"id"}, map[string]any{"id": prop("integer", "Its number in the elements list."), "look": lookProp})},
		{"click", "Click at a point.", schema([]string{"x", "y"}, map[string]any{"x": xProp, "y": yProp,
			"button": map[string]any{"type": "string", "enum": []string{"left", "right"}, "description": "left (the default) or right."},
			"count":  prop("integer", "2 for a double click, 3 for a triple click."), "look": lookProp})},
		{"move", "Move the pointer, to hover.", schema([]string{"x", "y"}, map[string]any{"x": xProp, "y": yProp, "look": lookProp})},
		{"drag", "Press at x,y, move to to_x,to_y and let go.", schema([]string{"x", "y", "to_x", "to_y"},
			map[string]any{"x": xProp, "y": yProp, "to_x": prop("number", "Where to let go, from the left."), "to_y": prop("number", "Where to let go, from the top."), "look": lookProp})},
		{"scroll", "Scroll over a point.", schema([]string{"x", "y"}, map[string]any{"x": xProp, "y": yProp,
			"dy": prop("integer", "Lines down; negative scrolls up."), "dx": prop("integer", "Lines right; negative scrolls left."), "look": lookProp})},
		{"type", "Type text where the keyboard focus is (any language). A newline presses Return.",
			schema([]string{"text"}, map[string]any{"text": prop("string", "What to type."), "look": lookProp})},
		{"key", "Press keys or shortcuts, one after another: cmd+t, cmd+shift+4, enter, escape, tab, up, pagedown, f5.",
			schema([]string{"keys"}, map[string]any{"keys": prop("string", "Space-separated, such as \"cmd+l\" or \"down down enter\"."), "look": lookProp})},
		{"open", "Open an app by name, or bring it to the front.", schema([]string{"app"}, map[string]any{"app": prop("string", "Such as Safari, Notes or Google Chrome."), "look": lookProp})},
		{"wait", "Wait for something to load.", schema([]string{"seconds"}, map[string]any{"seconds": prop("number", "Up to 10."), "look": lookProp})},
	}
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// HandleMCP answers one JSON-RPC message; "" for a notification. With on false it lists no tools.
func HandleMCP(raw []byte, on bool, h *Hands) string {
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
	list, instructions := tools, Instructions
	if !on {
		list, instructions = []tool{}, ""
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
			"serverInfo": map[string]string{"name": MCPName, "title": "Hive Deck computer use", "version": "1.0.0"}, "instructions": instructions}, nil)
	case "ping":
		return reply(map[string]any{}, nil)
	case "tools/list":
		return reply(map[string]any{"tools": list}, nil)
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(m.Params, &p)
		known := false
		for _, t := range list {
			known = known || t.Name == p.Name
		}
		if !known {
			return reply(nil, &rpcError{Code: -32602, Message: "Unknown tool: " + p.Name})
		}
		var a Args
		if len(p.Arguments) > 0 {
			if err := json.Unmarshal(p.Arguments, &a); err != nil {
				return reply(result([]Content{{Text: "Bad arguments: " + err.Error()}}, true), nil)
			}
		}
		out, err := h.Do(p.Name, a)
		if err != nil {
			return reply(result([]Content{{Text: err.Error()}}, true), nil)
		}
		return reply(result(out, false), nil)
	}
	return reply(nil, &rpcError{Code: -32601, Message: "Method not found: " + m.Method})
}

func result(parts []Content, isError bool) map[string]any {
	content := []map[string]string{}
	for _, c := range parts {
		if c.PNG != nil {
			content = append(content, map[string]string{"type": "image", "data": base64.StdEncoding.EncodeToString(c.PNG), "mimeType": "image/png"})
		} else {
			content = append(content, map[string]string{"type": "text", "text": c.Text})
		}
	}
	out := map[string]any{"content": content}
	if isError {
		out["isError"] = true
	}
	return out
}

// ServeMCP serves MCP on stdio, a JSON-RPC message per line each way, until in closes. Calls run
// one at a time, in order: two hands on one mouse would fight.
func ServeMCP(in io.Reader, out io.Writer, on bool, h *Hands) {
	var mu sync.Mutex
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if r := HandleMCP(line, on, h); r != "" {
			mu.Lock()
			_, _ = io.WriteString(out, r+"\n")
			mu.Unlock()
		}
	}
}

// Main is `agent-office office-hands`:
//
//	office-hands on | off | status    turn the tools on or off for new sessions on this machine
//	office-hands check                ask macOS for the access the tools need, and say what it allows
//	office-hands mcp                  serve the tools to an agent over MCP (what workers run)
//	office-hands do <tool> [json]     run one tool, for trying it out; a screenshot goes to a file
func Main(args []string, dataDir string, stdin io.Reader, stdout, stderr io.Writer, env func(string) string) int {
	h := &Hands{D: NewDriver()}
	usage := func() int {
		fmt.Fprintln(stderr, "usage: office-hands on | off | status [--json] | check | mcp | do <tool> [json arguments]")
		return 2
	}
	if len(args) == 0 {
		return usage()
	}
	switch args[0] {
	case "mcp":
		ServeMCP(stdin, stdout, env(EnvVar) == "on", h)
		return 0
	case "on", "off":
		if err := SetEnabled(dataDir, args[0] == "on"); err != nil {
			fmt.Fprintln(stderr, "office-hands:", err)
			return 1
		}
		fmt.Fprintf(stdout, "Computer use is %s for new sessions.\n", args[0])
		if args[0] == "on" {
			fmt.Fprintln(stdout, "Run `agent-office office-hands check` to let macOS allow it.")
		}
		return 0
	case "status":
		state := "off"
		if Enabled(dataDir) {
			state = "on"
		}
		acc := h.D.Access()
		if len(args) > 1 && args[1] == "--json" {
			// What the Setup window shows: asked of a new process, since one that's running keeps
			// the screen recording answer it had when it started.
			_ = json.NewEncoder(stdout).Encode(acc)
			return 0
		}
		fmt.Fprintf(stdout, "Computer use: %s\nAccessibility (click and type): %s\nScreen Recording (see the screen): %s\n", state, yes(acc.Accessibility), yes(acc.ScreenRecording))
		return 0
	case "check":
		acc := h.D.Access()
		if !acc.Accessibility || !acc.ScreenRecording {
			h.D.Ask(Access{Accessibility: !acc.Accessibility, ScreenRecording: !acc.ScreenRecording})
		}
		fmt.Fprintf(stdout, "Accessibility (click and type): %s\nScreen Recording (see the screen): %s\n", yes(acc.Accessibility), yes(acc.ScreenRecording))
		if !acc.Accessibility || !acc.ScreenRecording {
			fmt.Fprintln(stdout, "Allow what's missing in System Settings → Privacy & Security; `office-hands status` then shows it, with no restart.")
		}
		return 0
	case "do":
		if len(args) < 2 {
			return usage()
		}
		var a Args
		if len(args) > 2 {
			if err := json.Unmarshal([]byte(args[2]), &a); err != nil {
				fmt.Fprintln(stderr, "office-hands: bad arguments:", err)
				return 2
			}
		}
		out, err := h.Do(args[1], a)
		if err != nil {
			fmt.Fprintln(stderr, "office-hands:", err)
			return 1
		}
		for _, c := range out {
			if c.PNG == nil {
				fmt.Fprintln(stdout, c.Text)
				continue
			}
			f, err := os.CreateTemp("", "office-hands-*.png")
			if err == nil {
				_, err = f.Write(c.PNG)
				f.Close()
			}
			if err != nil {
				fmt.Fprintln(stderr, "office-hands:", err)
				return 1
			}
			fmt.Fprintln(stdout, "Screenshot:", f.Name())
		}
		return 0
	}
	return usage()
}

func yes(b bool) string {
	if b {
		return "allowed"
	}
	return "not allowed yet"
}
