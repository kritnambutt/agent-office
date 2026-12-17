package board

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/agyswarm"
)

func texts(posts []agyswarm.Post) string {
	var out []string
	for _, p := range posts {
		out = append(out, p.Agent+":"+p.Text)
	}
	return strings.Join(out, "|")
}

func TestBoard(t *testing.T) {
	root := t.TempDir()
	b, err := Create(root, "Yo's swarm", "Build a calendar")
	if err != nil {
		t.Fatal(err)
	}
	b.Join("Pixel", "Planner", "opus", "Scope")
	b.Join("Byte", "Developer A", "", "Core")
	if _, err := b.Post("Pixel", "", " "); err == nil {
		t.Fatal("an empty post was taken")
	}
	if _, err := b.Post("Pixel", "", strings.Repeat("x", MaxPost+1)); err == nil {
		t.Fatal("a long post was taken")
	}
	b.Post("office", "brief", "the goal")
	b.Post("Pixel", "", "API first")
	// Byte reads everything new, then nothing more.
	if got := texts(b.Read("Byte", -1)); got != "office:the goal|Pixel:API first" {
		t.Fatalf("read %q", got)
	}
	if got := b.Read("Byte", -1); len(got) != 0 {
		t.Fatalf("read again %v", got)
	}
	if got := texts(b.Read("Byte", 1)); got != "Pixel:API first" {
		t.Fatalf("after 1: %q", got)
	}

	// A wait ends when someone mentions Byte, not before; its own posts and others' don't count.
	done := make(chan []agyswarm.Post)
	go func() {
		posts, called := b.Wait(context.Background(), "Byte", 2)
		if !called {
			t.Error("not called")
		}
		done <- posts
	}()
	b.Post("Byte", "", "@byte talking to myself")
	b.Post("Pixel", "", "@Lumen over to you")
	select {
	case <-done:
		t.Fatal("woke without a mention")
	case <-time.After(100 * time.Millisecond):
	}
	b.Post("Pixel", "", "@BYTE your turn")
	select {
	case posts := <-done:
		if got := texts(posts); got != "Byte:@byte talking to myself|Pixel:@Lumen over to you|Pixel:@BYTE your turn" {
			t.Fatalf("woke with %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never woke")
	}
	// @all wakes everyone; a wait that times out says so.
	b.Post("Pixel", "", "@all stand-up")
	if posts, called := b.Wait(context.Background(), "Byte", -1); !called || texts(posts) != "Pixel:@all stand-up" {
		t.Fatalf("all: %v %v", called, posts)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if posts, called := b.Wait(ctx, "Byte", -1); called || len(posts) != 0 {
		t.Fatalf("timeout: %v %v", called, posts)
	}
	b.Leave("Pixel")

	// An office that restarted finds it as it was, and the swarms tab reads it as Antigravity's.
	again, err := Open(root, b.ID)
	if err != nil || !again.Member("Byte") || again.seq != b.seq {
		t.Fatalf("open: %v %+v", err, again)
	}
	if seq, _ := again.Post("Byte", "", "back"); seq != b.seq+1 {
		t.Fatalf("seq %d after %d", seq, b.seq)
	}
	if _, err := Open(root, "../x"); err == nil {
		t.Fatal("opened a path")
	}
	r := &agyswarm.Reader{Roots: map[string]string{App: root}}
	list := r.List()
	if len(list) != 1 || list[0].App != App || list[0].Title != "Yo's swarm" || list[0].Goal != "Build a calendar" || list[0].Agents != 2 || list[0].Running != 1 {
		t.Fatalf("list %+v", list)
	}
	read, err := r.Read(b.ID, 0, 0)
	if err != nil || len(read.Posts) != 7 || read.Swarm.Members[0].Task == "" || read.Posts[0].Kind != "brief" {
		t.Fatalf("read %v %+v", err, read)
	}
}

func TestCommand(t *testing.T) {
	var got struct{ method, path, query, auth, body string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := new(bytes.Buffer)
		_, _ = b.ReadFrom(r.Body)
		got.method, got.path, got.query, got.auth, got.body = r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), b.String()
		switch {
		case r.Method == "POST":
			_, _ = w.Write([]byte(`{"seq":7}`))
		case r.URL.Query().Get("worker") == "lost":
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":"You aren't on a team's board."}`))
		case r.URL.Path == "/office/board/wait":
			_, _ = w.Write([]byte(`{"posts":[],"called":false}`))
		default:
			_, _ = w.Write([]byte(`{"posts":[{"seq":3,"agent":"Pixel","kind":"handoff","text":"API first"},{"seq":4,"agent":"Byte","text":"ok"}]}`))
		}
	}))
	defer srv.Close()
	env := map[string]string{"AGENT_OFFICE_HOOK_URL": srv.URL, "AGENT_OFFICE_WORKER_ID": "w1", "AGENT_OFFICE_HOOK_TOKEN": "tok"}
	run := func(stdin string, env map[string]string, args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := Main(Command{Args: args, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string { return env[k] }})
		return code, out.String(), errOut.String()
	}
	if code, out, _ := run("", env, "read", "--after", "2"); code != 0 || out != "#3 Pixel [handoff]: API first\n#4 Byte: ok\n" || got.query != "after=2&worker=w1" || got.auth != "Bearer tok" {
		t.Fatalf("read: %d %q %+v", code, out, got)
	}
	if code, out, _ := run(" a note \n", env, "post"); code != 0 || out != "Posted #7.\n" || got.method != "POST" || got.body != "a note" {
		t.Fatalf("post: %d %q %+v", code, out, got)
	}
	if code, _, _ := run("", env, "post", "@Byte", "go"); code != 0 || got.body != "@Byte go" {
		t.Fatalf("post args: %+v", got)
	}
	if code, out, _ := run("", env, "post", "--control", "stop"); code != 0 || out != "Posted #7.\n" || got.query != "kind=control&worker=w1" || got.body != "stop" {
		t.Fatalf("control: %d %q %+v", code, out, got)
	}
	if code, out, _ := run("", env, "wait", "--timeout=5"); code != 0 || out != "Nobody mentioned you in 5 s.\nNothing new on the board.\n" || got.path != "/office/board/wait" || got.query != "timeout=5&worker=w1" {
		t.Fatalf("wait: %d %q %+v", code, out, got)
	}
	lost := map[string]string{"AGENT_OFFICE_HOOK_URL": srv.URL, "AGENT_OFFICE_WORKER_ID": "lost", "AGENT_OFFICE_HOOK_TOKEN": "tok"}
	for _, c := range []struct {
		args []string
		env  map[string]string
		code int
		want string
	}{
		{[]string{"read"}, map[string]string{}, 1, "office-board: Run this inside an Agent Office worker.\n"},
		{[]string{"read"}, lost, 1, "office-board: You aren't on a team's board.\n"},
		{[]string{"post"}, env, 1, "office-board: Post 1 to 4000 bytes.\n"},
		{[]string{"wait", "--timeout", "601"}, env, 2, "office-board: --timeout takes a number (--timeout 1 to 600)\n"},
		{[]string{"read", "--timeout", "5"}, env, 2, "office-board: Unknown option: --timeout\n"},
		{[]string{"shout"}, env, 2, "office-board: Unknown command: shout\n"},
	} {
		code, _, errOut := run("", c.env, c.args...)
		if code != c.code || !strings.HasPrefix(errOut, c.want) {
			t.Errorf("%v: %d %q", c.args, code, errOut)
		}
	}
}

// Posts from many members at once each get a seq of their own, and every line stays whole.
func TestConcurrentPosts(t *testing.T) {
	b, err := Create(t.TempDir(), "t", "g")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("W%d", i%4)
			if _, err := b.Post(name, "", strings.Repeat("x", 500)+fmt.Sprint(i)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	posts := b.Read("nobody", 0)
	seen := map[int64]bool{}
	for _, p := range posts {
		if seen[p.Seq] || len(p.Text) < 501 {
			t.Fatalf("post %+v collided", p)
		}
		seen[p.Seq] = true
	}
	if len(posts) != 20 || !seen[1] || !seen[20] {
		t.Fatalf("%d posts", len(posts))
	}
}

func TestMentionsNamesOfMoreThanOneWord(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{
		{"@Worker 2 over to you", true},
		{"thanks @worker 2.", true},
		{"@Worker 21 not you", false},
		{"@Worker", false},
	} {
		if got := Mentions(agyswarm.Post{Agent: "x", Text: c.text}, "Worker 2"); got != c.want {
			t.Errorf("%q: %v", c.text, got)
		}
	}
	if !Mentions(agyswarm.Post{Agent: "x", Kind: Control, Text: "stop"}, "Worker 2") {
		t.Error("a control post didn't call on everyone")
	}
}
