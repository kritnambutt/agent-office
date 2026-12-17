package code

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTheMCPServerListsAndRunsTheTools(t *testing.T) {
	var asked []Request
	call := func(r Request) (string, error) {
		asked = append(asked, r)
		if r.Symbol == "Nope" {
			return "", errors.New("no symbol Nope")
		}
		return "a.go\nfunc New L1-3", nil
	}
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	}, "\n")
	var out bytes.Buffer
	ServeMCP(strings.NewReader(in), &out, call)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("answers: %q", lines)
	}
	byID := map[float64]map[string]any{}
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		byID[m["id"].(float64)] = m["result"].(map[string]any)
	}
	if byID[1]["protocolVersion"] != "2025-06-18" || byID[1]["serverInfo"].(map[string]any)["name"] != "office-code" {
		t.Fatalf("initialize: %v", byID[1])
	}
	var names []string
	for _, tl := range byID[2]["tools"].([]any) {
		names = append(names, tl.(map[string]any)["name"].(string))
	}
	if strings.Join(names, " ") != "outline symbol refs diagnostics rename edit_symbol impls insert_symbol read_range grep" {
		t.Fatalf("tools: %v", names)
	}

	got := HandleMCP([]byte(`{"jsonrpc":"2.0","id":"x","method":"tools/call","params":{"name":"symbol","arguments":{"symbol":"Server/Start","body":true}}}`), call)
	if got != `{"id":"x","jsonrpc":"2.0","result":{"content":[{"text":"a.go\nfunc New L1-3","type":"text"}]}}` {
		t.Fatalf("call: %s", got)
	}
	if r := asked[len(asked)-1]; r.Tool != "symbol" || r.Symbol != "Server/Start" || !r.Body {
		t.Fatalf("asked %+v", r)
	}
	if got := HandleMCP([]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"refs","arguments":{"symbol":"Nope"}}}`), call); !strings.Contains(got, `"isError":true`) || !strings.Contains(got, "no symbol Nope") {
		t.Fatalf("a failed call: %s", got)
	}
	if got := HandleMCP([]byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"rm"}}`), call); !strings.Contains(got, `"code":-32602`) {
		t.Fatalf("unknown tool: %s", got)
	}
	if got := HandleMCP([]byte(`{"jsonrpc":"2.0","id":5,"method":"resources/list"}`), call); !strings.Contains(got, `"code":-32601`) {
		t.Fatalf("unknown method: %s", got)
	}
}

func TestEachCLIGetsTheToolsItHasNoneOf(t *testing.T) {
	names := func(profile string) string {
		var out []string
		for _, tl := range ToolsFor(profile) {
			out = append(out, tl.Name)
		}
		return strings.Join(out, " ")
	}
	if got := names("claude"); got != "outline symbol refs diagnostics rename edit_symbol impls insert_symbol" {
		t.Fatalf("claude: %s", got)
	}
	if got := names("codex"); !strings.HasSuffix(got, "read_range grep") {
		t.Fatalf("codex: %s", got)
	}
	call := func(Request) (string, error) { return "ran", nil }
	off := HandleMCPAs([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), "off", call)
	if off != `{"id":1,"jsonrpc":"2.0","result":{"tools":[]}}` {
		t.Fatalf("off: %s", off)
	}
	if got := HandleMCPAs([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"outline","arguments":{"file":"a.go"}}}`), "off", call); !strings.Contains(got, `"code":-32602`) {
		t.Fatalf("a call with the tools off: %s", got)
	}
	if got := HandleMCPAs([]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"replace_symbol","arguments":{"symbol":"A","text":"x"}}}`), "claude", call); !strings.Contains(got, `"ran"`) {
		t.Fatalf("the old name: %s", got)
	}
	if got := HandleMCPAs([]byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"grep","arguments":{"pattern":"x"}}}`), "claude", call); !strings.Contains(got, `"code":-32602`) {
		t.Fatalf("grep for claude: %s", got)
	}
}

func TestTheClientCallsTheOffice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/office/code" || r.URL.Query().Get("worker") != "w 1" || r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"who?"}`))
			return
		}
		var req Request
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Tool == "diagnostics" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"usage: give a file"}`))
			return
		}
		_, _ = w.Write([]byte(`{"text":"` + req.Tool + ` ` + req.File + `"}`))
	}))
	defer srv.Close()
	env := map[string]string{"AGENT_OFFICE_HOOK_URL": srv.URL + "/", "AGENT_OFFICE_WORKER_ID": "w 1", "AGENT_OFFICE_HOOK_TOKEN": "tok"}
	var out, errb bytes.Buffer
	if code := Main([]string{"outline", "a.go"}, nil, &out, &errb, func(k string) string { return env[k] }); code != 0 || out.String() != "outline a.go\n" {
		t.Fatalf("%d %q %q", code, out.String(), errb.String())
	}
	out.Reset()
	if code := Main([]string{"diagnostics", "x"}, nil, &out, &errb, func(k string) string { return env[k] }); code != 1 || !strings.Contains(errb.String(), "give a file") {
		t.Fatalf("%d %q", code, errb.String())
	}
	if code := Main([]string{"rename", "x"}, nil, &out, &errb, func(k string) string { return env[k] }); code != 2 {
		t.Fatalf("rename from the shell: %d", code)
	}
	errb.Reset()
	if code := Main([]string{"outline", "a.go"}, nil, &out, &errb, func(string) string { return "" }); code != 1 || !strings.Contains(errb.String(), "only works inside Agent Office") {
		t.Fatalf("outside: %d %q", code, errb.String())
	}
}
