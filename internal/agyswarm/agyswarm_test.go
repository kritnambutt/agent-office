package agyswarm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const coord = "11111111-2222-3333-4444-555555555555"

// A swarm laid out as Antigravity leaves one (made up here, in its format).
func swarm(t *testing.T, home, app string) string {
	t.Helper()
	dir := filepath.Join(home, ".gemini", app, "brain", coord, ".system_generated", "swarm")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("swarm.json", `{"version":1,"backend":"local","swarm_id":"s1","created_at":"2026-12-09T15:52:44Z"}`)
	write("plan.json", `{"goal":{"title":"Build the docs site","line":"Ship it today"},"tasks":{"writer":"Write the pages","checker":"Check them"},"threads":[{"id":"t1","title":"Pages","goal":"All pages","tasks":["writer","checker"]}]}`)
	write("members.json", `{"title":"Docs site","members":{
		"writer":{"conversation_id":"aaaaaaaa-0000-0000-0000-000000000001","role":"worker","phase":"RUNNING","model":"gemini-x","wake_mode":"mentions","last_read_seq":2,"killed":false,"extra":1},
		"coordinator":{"conversation_id":"`+coord+`","role":"coordinator","phase":"RUNNING","applied_model":"gemini-y","wake_mode":"anything","last_read_seq":4},
		"checker":{"conversation_id":"aaaaaaaa-0000-0000-0000-000000000002","role":"worker","phase":"KILLED","model":"gemini-x","killed":true,"last_read_seq":1}}}`)
	write("board.jsonl", strings.Join([]string{
		`{"seq":1,"agent":"coordinator","kind":"brief","request_id":"r1","text":"@writer write the pages; @checker check #1 after","time":"2026-12-09 22:52:44"}`,
		`not json`,
		`{"seq":2,"agent":"writer","request_id":"r2","text":"@coordinator [done] pages up, see #1 and (#1). token ghp_abcdefghijklmnopqrstuvwxyz0123456789","time":"2026-12-09 23:00:00"}`,
		`{"seq":3,"agent":"checker","request_id":"r3","text":"` + strings.Repeat("é", MaxText) + `","time":"2026-12-09 23:10:00"}`,
		`{"seq":4,"agent":"coordinator","request_id":"r4","text":"thanks @writer","time":"2026-12-10 01:00:00"}`,
		`{"seq":5,"agent":"writer","text":"half a li`,
	}, "\n"))
	return dir
}

func TestSwarmsAreFoundAndRead(t *testing.T) {
	home := t.TempDir()
	swarm(t, home, "antigravity")
	// Not swarms: a conversation with none, and a folder that isn't a conversation.
	os.MkdirAll(filepath.Join(home, ".gemini", "antigravity", "brain", "99999999-2222-3333-4444-555555555555", ".system_generated", "logs"), 0o700)
	os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-cli", "brain", "notes", ".system_generated", "swarm"), 0o700)
	r := New(home)

	list := r.List()
	if len(list) != 1 {
		t.Fatalf("list %+v", list)
	}
	s := list[0]
	if s.ID != coord || s.App != "antigravity" || s.Title != "Docs site" || s.Goal != "Build the docs site" || s.Backend != "local" ||
		s.Posts != 4 || s.Agents != 3 || s.Running != 2 || s.CreatedAt != time.Date(2026, 12, 9, 15, 52, 44, 0, time.UTC).UnixMilli() || s.Members != nil {
		t.Fatalf("summary %+v", s)
	}

	b, err := r.Read(coord, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Posts) != 4 || b.More {
		t.Fatalf("posts %+v", b.Posts)
	}
	m := b.Swarm.Members
	if len(m) != 3 || m[0].Name != "coordinator" || m[0].Model != "gemini-y" || m[0].Posts != 2 || m[1].Name != "checker" || !m[1].Killed ||
		m[2].Name != "writer" || m[2].Task != "Write the pages" || m[2].WakeMode != "mentions" || m[2].LastReadSeq != 2 || m[2].Posts != 1 {
		t.Fatalf("members %+v", m)
	}
	if len(b.Swarm.Threads) != 1 || b.Swarm.Threads[0].Tasks[1] != "checker" {
		t.Fatalf("threads %+v", b.Swarm.Threads)
	}
	first, second, long := b.Posts[0], b.Posts[1], b.Posts[2]
	if first.Kind != "brief" || first.At != time.Date(2026, 12, 9, 22, 52, 44, 0, time.Local).UnixMilli() ||
		strings.Join(first.Mentions, ",") != "writer,checker" || len(first.Refs) != 1 || first.Refs[0] != 1 {
		t.Fatalf("first %+v", first)
	}
	if len(second.Refs) != 1 || strings.Contains(second.Text, "ghp_") || !strings.Contains(second.Text, "[redacted]") {
		t.Fatalf("second %+v", second)
	}
	if long.TextCut != 2*MaxText || len(long.Text) > MaxText || !strings.HasPrefix(long.Text, "éé") || strings.ContainsRune(long.Text, '\uFFFD') {
		t.Fatalf("long post: cut %d, %d bytes", long.TextCut, len(long.Text))
	}

	page, _ := r.Read(coord, 1, 2)
	if len(page.Posts) != 2 || page.Posts[0].Seq != 2 || !page.More {
		t.Fatalf("page %+v", page.Posts)
	}
	for _, bad := range []string{"../" + coord, "notes", "99999999-2222-3333-4444-555555555555"} {
		if _, err := r.Read(bad, 0, 0); err == nil {
			t.Errorf("%s read", bad)
		}
	}
}

func TestNoAntigravityNoSwarms(t *testing.T) {
	if got := New(t.TempDir()).List(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}
