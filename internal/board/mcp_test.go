package board

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPListsAndCalls(t *testing.T) {
	var asked []string
	call := func(tool string, args map[string]any) (string, error) {
		b, _ := json.Marshal(args)
		asked = append(asked, tool+" "+string(b))
		return "ok " + tool, nil
	}
	if r := HandleMCP([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), call); !strings.Contains(r, `"wait_for_mention"`) || !strings.Contains(r, `"team"`) || !strings.Contains(r, `"swarm"`) || !strings.Contains(r, `"fork"`) {
		t.Errorf("list: %s", r)
	}
	if r := HandleMCP([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"post_message","arguments":{"text":"hi @Ana"}}}`), call); !strings.Contains(r, `ok post_message`) {
		t.Errorf("call: %s", r)
	}
	if r := HandleMCP([]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"nope"}}`), call); !strings.Contains(r, `"error"`) {
		t.Errorf("unknown: %s", r)
	}
	if r := HandleMCP([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`), call); r != "" {
		t.Errorf("notification answered: %s", r)
	}
	if len(asked) != 1 || asked[0] != `post_message {"text":"hi @Ana"}` {
		t.Errorf("asked %q", asked)
	}
}

func TestRemoteTools(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/office/board/team":
			_, _ = w.Write([]byte(`{"team":{"title":"ada's swarm","goal":"ship it","members":[{"name":"Pixel","role":"Lead","phase":"RUNNING","focus":"integrate"}]}}`))
		case "/office/board/swarm":
			_, _ = w.Write([]byte(`{"status":"swarm · running"}`))
		case "/office/board/fork":
			_, _ = w.Write([]byte(`{"fork":"Lumen"}`))
		case "/office/board/wait":
			_, _ = w.Write([]byte(`{"posts":[{"seq":3,"agent":"Ana","text":"@Pixel done"}],"called":true}`))
		default:
			if r.Method == http.MethodPost {
				_, _ = w.Write([]byte(`{"seq":4}`))
				return
			}
			_, _ = w.Write([]byte(`{"posts":[]}`))
		}
	}))
	defer srv.Close()
	r := Remote{URL: srv.URL, Worker: "w1", Token: "tok"}
	if out, err := r.Tool("team", nil); err != nil || !strings.Contains(out, "- Pixel (Lead) RUNNING: integrate") {
		t.Errorf("team %q %v", out, err)
	}
	if out, err := r.Tool("wait_for_mention", map[string]any{"timeout": float64(5)}); err != nil || !strings.Contains(out, "#3 Ana: @Pixel done") {
		t.Errorf("wait %q %v", out, err)
	}
	if out, err := r.Tool("post_message", map[string]any{"text": "  "}); err == nil {
		t.Errorf("empty post went: %q", out)
	}
	if out, err := r.Tool("post_message", map[string]any{"text": "hello"}); err != nil || out != "Posted #4." {
		t.Errorf("post %q %v", out, err)
	}
	if out, err := r.Tool("read_board", map[string]any{"after": float64(2)}); err != nil || out != "Nothing new on the board." {
		t.Errorf("read %q %v", out, err)
	}
	if out, err := r.Tool("post_message", map[string]any{"text": "stop", "kind": "control"}); err != nil || out != "Posted #4." {
		t.Errorf("control %q %v", out, err)
	}
	if _, err := r.Tool("post_message", map[string]any{"text": "x", "kind": "shout"}); err == nil {
		t.Error("an unknown kind went")
	}
	if out, err := r.Tool("swarm", nil); err != nil || out != "swarm · running" {
		t.Errorf("swarm %q %v", out, err)
	}
	if out, err := r.Tool("fork", map[string]any{"task": "fixtures"}); err != nil || !strings.HasPrefix(out, "Hired Lumen") {
		t.Errorf("fork %q %v", out, err)
	}
	if _, err := r.Tool("fork", map[string]any{"task": " "}); err == nil {
		t.Error("an empty fork went")
	}
	want := []string{"GET /office/board/team?worker=w1 Bearer tok", "GET /office/board/wait?timeout=5&worker=w1 Bearer tok", "POST /office/board?worker=w1 Bearer tok", "GET /office/board?after=2&worker=w1 Bearer tok",
		"POST /office/board?kind=control&worker=w1 Bearer tok", "GET /office/board/swarm?worker=w1 Bearer tok", "POST /office/board/fork?worker=w1 Bearer tok"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests:\n%s", strings.Join(got, "\n"))
	}
}

func TestRoster(t *testing.T) {
	b, err := Create(t.TempDir(), "ada's team", "goal")
	if err != nil {
		t.Fatal(err)
	}
	b.Join("Pixel", "Lead", "", "integrate")
	b.Join("Ana", "Developer", "", "build")
	b.Leave("Ana")
	r := b.Roster()
	if len(r.Members) != 2 || r.Members[0].Name != "Ana" || r.Members[0].Phase != "DONE" || r.Goal != "goal" {
		t.Errorf("%+v", r)
	}
}
