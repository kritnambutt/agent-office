package officeworkers

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

// The Node command's answers, recorded by scripts/go-office-workers-vectors.ts.
type vectors struct {
	Parse []struct {
		Argv   []string
		Result struct {
			Ok    json.RawMessage
			Error *string
			Usage bool
		}
	}
	Env []struct {
		Env    map[string]string
		Result struct {
			Ok    *struct{ URL, Worker, Token string }
			Error *string
		}
	}
	Requests []struct {
		What    string
		Body    json.RawMessage
		Request Request
	}
	Refusals []struct {
		Status int
		Body   any
		Text   string
	}
	Rows []struct {
		Row  any
		Text string
	}
	Views []struct {
		View any
		Text string
	}
	Homes []struct {
		Answer any
		Merged bool
		Text   string
	}
	Linked []struct {
		Answer any
		Text   string
	}
	Tools string
	MCP   []struct {
		Office  string
		Answers map[string]struct {
			Status int
			Body   string
		}
		Replies []struct {
			Msg   json.RawMessage
			Reply *string
			Asked []any
		}
	}
}

func load(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

var nodeEnv = map[string]string{"AGENT_OFFICE_HOOK_URL": "http://127.0.0.1:4100/", "AGENT_OFFICE_WORKER_ID": "w-me", "AGENT_OFFICE_HOOK_TOKEN": "tok"}

func TestParseArgsMatchesNode(t *testing.T) {
	for _, c := range load(t).Parse {
		cmd, err := ParseArgs(c.Argv)
		if c.Result.Error != nil {
			var u *UsageError
			if err == nil || err.Error() != *c.Result.Error || errors.As(err, &u) != c.Result.Usage {
				t.Errorf("%q: got %v, want error %q", c.Argv, err, *c.Result.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.Argv, err)
			continue
		}
		got := string(Command{Fields: append([]kv{{"cmd", cmd.Name}}, cmd.Fields...)}.body())
		want, _ := restringify(c.Result.Ok, "")
		if got != want {
			t.Errorf("%q:\n got %s\nwant %s", c.Argv, got, want)
		}
	}
}

func TestEnvAndRequestsMatchNode(t *testing.T) {
	v := load(t)
	for _, c := range v.Env {
		o, err := OfficeEnv(env(c.Env))
		if c.Result.Error != nil {
			if err == nil || err.Error() != *c.Result.Error {
				t.Errorf("%v: got %v, want %q", c.Env, err, *c.Result.Error)
			}
		} else if err != nil || o != (Office{c.Result.Ok.URL, c.Result.Ok.Worker, c.Result.Ok.Token}) {
			t.Errorf("%v: got %+v %v", c.Env, o, err)
		}
	}
	o, _ := OfficeEnv(env(nodeEnv))
	for _, c := range v.Requests {
		var body []byte
		if string(c.Body) != "null" {
			compact, _ := restringify(c.Body, "")
			body = []byte(compact)
		}
		if got := BuildRequest(c.What, o, body); !reflect.DeepEqual(got, c.Request) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.What, got, c.Request)
		}
	}
	for _, c := range v.Refusals {
		if got := Refusal(c.Status, c.Body); got != c.Text {
			t.Errorf("%d %v: got %q, want %q", c.Status, c.Body, got, c.Text)
		}
	}
}

func TestWordingMatchesNode(t *testing.T) {
	v := load(t)
	for _, c := range v.Rows {
		if got := FormatWorker(c.Row); got != c.Text {
			t.Errorf("row:\n got %q\nwant %q", got, c.Text)
		}
	}
	for _, c := range v.Views {
		if got := FormatWorkers(c.View); got != c.Text {
			t.Errorf("view:\n got %q\nwant %q", got, c.Text)
		}
	}
	for _, c := range v.Homes {
		if got := FormatHome(c.Answer, c.Merged); got != c.Text {
			t.Errorf("home:\n got %q\nwant %q", got, c.Text)
		}
	}
	for _, c := range v.Linked {
		if got := FormatLinked(c.Answer); got != c.Text {
			t.Errorf("linked:\n got %q\nwant %q", got, c.Text)
		}
	}
	if node.tools != v.Tools {
		t.Errorf("tools differ from Node's")
	}
}

// office is a stand-in office: canned answers by path, and a log of what it was asked.
func office(answers map[string]struct {
	Status int
	Body   string
}, log *[]any) Fetch {
	return func(req Request) (int, string, error) {
		var body any
		if req.Body != nil {
			body = *req.Body
		}
		headers := map[string]any{}
		for k, v := range req.Headers {
			headers[k] = v
		}
		*log = append(*log, map[string]any{"method": req.Method, "url": req.URL, "headers": headers, "body": body})
		u, _ := url.Parse(req.URL)
		a, ok := answers[u.Path]
		if !ok {
			return 404, "", nil
		}
		return a.Status, a.Body, nil
	}
}

func TestMCPMatchesNode(t *testing.T) {
	for _, run := range load(t).MCP {
		for _, r := range run.Replies {
			var log []any
			got := HandleMCP(r.Msg, IO{Env: env(nodeEnv), Fetch: office(run.Answers, &log)})
			want := ""
			if r.Reply != nil {
				want = *r.Reply
			}
			if got != want {
				t.Errorf("%s %s:\n got %s\nwant %s", run.Office, r.Msg, got, want)
			}
			if len(log) == 0 && len(r.Asked) == 0 {
				continue
			}
			if !reflect.DeepEqual(log, r.Asked) {
				t.Errorf("%s %s asked:\n got %v\nwant %v", run.Office, r.Msg, log, r.Asked)
			}
		}
	}
}

func TestServeMCP(t *testing.T) {
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		``,
		`{oops`,
		`[{"jsonrpc":"2.0","id":2,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"}]`,
		`[{"jsonrpc":"2.0","method":"notifications/initialized"}]`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_workers"}}` + "\r",
	}, "\n")
	var out strings.Builder
	ServeMCP(IO{Env: env(map[string]string{}), Stdin: strings.NewReader(in), Stdout: &out})
	got := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	want := []string{
		`{"jsonrpc":"2.0","id":1,"result":{}}`,
		`{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}`,
		`[{"jsonrpc":"2.0","id":2,"result":{}}]`,
		`{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"AGENT_OFFICE_HOOK_URL, AGENT_OFFICE_WORKER_ID, AGENT_OFFICE_HOOK_TOKEN aren't set. office-workers only works inside Agent Office, from a worker's terminal."}],"isError":true}}`,
	}
	// Replies come as each is done, so in any order.
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			found = found || g == w
		}
		if !found {
			t.Errorf("no reply %s in %q", w, got)
		}
	}
}

func TestMain(t *testing.T) {
	type said struct {
		code     int
		out, err []string
		asked    []any
	}
	runMain := func(argv []string, stdin string, answers map[string]struct {
		Status int
		Body   string
	}) said {
		var s said
		s.code = Main(argv, IO{
			Env: env(nodeEnv), Fetch: office(answers, &s.asked), Stdin: strings.NewReader(stdin),
			Out: func(x string) { s.out = append(s.out, x) }, Err: func(x string) { s.err = append(s.err, x) },
		})
		return s
	}
	type ans = map[string]struct {
		Status int
		Body   string
	}
	row := `{"id":"w-1","name":"Mochi","desk":"Desk 1","worktree":{"branch":"office/mochi"}}`

	s := runMain([]string{"hire", "--provider", "codex"}, "  Fix it\n", ans{"/office/workers": {200, `{"ok":true,"worker":` + row + `}`}})
	if s.code != 0 || !reflect.DeepEqual(s.out, []string{"w-1"}) || !reflect.DeepEqual(s.err, []string{"Hired Mochi at Desk 1 on branch office/mochi."}) {
		t.Errorf("hire: %+v", s)
	}
	if body := s.asked[0].(map[string]any)["body"]; body != `{"provider":"codex","prompt":"Fix it"}` {
		t.Errorf("hire sent %v", body)
	}

	s = runMain([]string{"hire"}, " \n", nil)
	if s.code != 2 || s.err[0] != `office-workers: The new worker needs a task: pipe it in or pass --prompt "…"` || s.err[1] != "\n"+node.Usage {
		t.Errorf("empty hire: %+v", s)
	}

	s = runMain([]string{"home", "Mochi", "Bo"}, "", ans{"/office/workers/home": {200, `{"results":[{"worker":"Mochi","went":true},{"worker":"Bo","error":"No worker"}]}`}})
	if s.code != 1 || s.out[0] != "✓ Mochi went home\n✗ Bo: No worker" {
		t.Errorf("home: %+v", s)
	}
	if body := s.asked[0].(map[string]any)["body"]; body != `{"workers":["Mochi","Bo"]}` {
		t.Errorf("home sent %v", body)
	}

	s = runMain([]string{"tell", "Mochi"}, "go on\n", ans{"/office/workers/tell": {200, `{"ok":true,"worker":{"name":"Mochi"}}`}})
	if s.code != 0 || s.err[0] != "Told Mochi." || s.asked[0].(map[string]any)["body"] != `{"worker":"Mochi","prompt":"go on"}` {
		t.Errorf("tell: %+v", s)
	}

	s = runMain([]string{"pr", "12", "--json"}, "", ans{"/office/workers/pr": {200, `{"ok":true,"worker":{"name":"Mochi","pr":{"number":12}}}`}})
	if s.code != 0 || s.out[0] != "{\n  \"name\": \"Mochi\",\n  \"pr\": {\n    \"number\": 12\n  }\n}" || s.asked[0].(map[string]any)["body"] != `{"pr":"12"}` {
		t.Errorf("pr: %+v", s)
	}

	s = runMain([]string{"list"}, "", ans{"/office/workers": {401, `{"error":"Send your own"}`}})
	if s.code != 1 || s.err[0] != "office-workers: The office didn't accept this worker's token (401): Send your own. Is this a worker's terminal that's still running?" {
		t.Errorf("list refused: %+v", s)
	}

	var none []string
	s = said{code: Main([]string{"list"}, IO{Env: env(map[string]string{}), Out: func(x string) { none = append(none, x) }, Err: func(x string) { none = append(none, x) }})}
	if s.code != 1 || !strings.HasSuffix(none[0], "aren't set. office-workers only works inside Agent Office, from a worker's terminal.") {
		t.Errorf("no env: %d %q", s.code, none)
	}
}

func TestUnreachableOffice(t *testing.T) {
	calls := 0
	_, err := call("list", nil, IO{Env: env(nodeEnv), Fetch: func(Request) (int, string, error) {
		calls++
		return 0, "", errors.New("dial: x")
	}})
	if calls != 1 || err.Error() != "Couldn't reach the office at http://127.0.0.1:4100 (dial: x). Is it running?" {
		t.Errorf("%d %v", calls, err)
	}
	if errCode(&url.Error{Err: syscall.ECONNREFUSED}) != "ECONNREFUSED" {
		t.Error("connection refused isn't named as Node names it")
	}
}
