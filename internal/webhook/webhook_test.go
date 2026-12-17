package webhook

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func TestKindsAndHints(t *testing.T) {
	for raw, want := range map[string]protocol.WebhookKind{
		"https://hooks.slack.com/services/T0/B0/abcdefgh": "slack",
		"https://discord.com/api/webhooks/1/xyz":          "discord",
		"https://ptb.discordapp.com/api/webhooks/1/xyz":   "discord",
		"https://discord.com/channels/1":                  "other",
		"https://example.com/hook":                        "other",
	} {
		u, _ := url.Parse(raw)
		if got := Kind(u); got != want {
			t.Errorf("Kind(%s) = %s, want %s", raw, got, want)
		}
	}
	u, _ := url.Parse("https://hooks.slack.com/services/T0/B0/abcdefgh/")
	if h := hint(u); h != "hooks.slack.com/…efgh" {
		t.Errorf("hint: %q", h)
	}
}

func TestPostsWhenAWorkerWaits(t *testing.T) {
	Settle, gap = 20*time.Millisecond, 0
	got := make(chan map[string]any, 4)
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		w.WriteHeader(status)
		if status != http.StatusOK {
			w.Write([]byte("no such hook"))
		}
		got <- body
	}))
	defer srv.Close()
	states := make(chan protocol.NotifyState, 8)
	w := Open(t.TempDir(), func(s protocol.NotifyState) { states <- s })
	defer w.Stop()
	if why := w.Set("not a link", "ada"); why == "" {
		t.Fatal("took a non-link")
	}
	if why := w.Set(srv.URL+"/hook", "ada"); why != "" {
		t.Fatal(why)
	}
	summary := "Saying hello"
	worker := protocol.WorkerInfo{Id: "w1", Kind: "agent", Name: "Pixel", Status: "working", DeskId: "desk-1"}
	w.OnWorker(worker, "alpha")
	worker.Status, worker.Task = "done", &protocol.WorkerTask{Name: "Greeter", Summary: summary}
	w.OnWorker(worker, "alpha")
	select {
	case body := <-got:
		if body["text"] != "✅ Pixel is done in alpha — Greeter\nSaying hello" || body["event"] != "done" || body["project"] != "alpha" {
			t.Fatalf("body: %v", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing posted")
	}
	if s := <-states; s.LastSentAt == nil || s.Error != nil {
		t.Fatalf("state: %+v", s)
	}
	status = http.StatusNotFound
	if why := w.Test("ada", "alpha"); why != "The webhook answered 404: no such hook" {
		t.Fatalf("test: %q", why)
	}
	<-got
}
