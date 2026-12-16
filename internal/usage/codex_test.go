package usage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCodexReaderReadsOnlyTheRolloutItsHooksName(t *testing.T) {
	home := t.TempDir()
	id := "0199a-b2c3"
	file := filepath.Join(home, "sessions", "2026", "12", "rollout-x-"+id+".jsonl")
	_ = os.MkdirAll(filepath.Dir(file), 0o700)
	write := func(text string) {
		f, _ := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		_, _ = f.WriteString(text)
		_ = f.Close()
	}
	write(`{"type":"session_meta","payload":{"id":"` + id + `"}}` + "\n")
	tokens := func(in int) string {
		return `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + itoa(in) + `,"output_tokens":5,"cached_input_tokens":2,"reasoning_output_tokens":1,"total_tokens":` + itoa(in+5) + `}}}}` + "\n"
	}
	var r CodexReader
	if r.Read(file, id, home) != nil {
		t.Fatal("usage before any token count")
	}
	write(tokens(10) + tokens(20) + `{"type":"event_msg","payload":{"type":"token_count"`)
	u := r.Read(file, id, home)
	if u == nil || u.Input != 18 || u.Output != 4 || *u.Reasoning != 1 || u.CacheRead != 2 || *u.TotalTokens != 25 {
		t.Fatalf("%+v", u)
	}
	if r.Read(file, id, home) != nil {
		t.Error("read again with nothing new")
	}
	var fresh CodexReader
	for _, c := range []struct{ file, id, home string }{
		{file, "other", home},
		{file, "bad id!", home},
		{"relative.jsonl", id, home},
		{file, id, filepath.Join(home, "sessions", "2026")},
	} {
		if fresh.Read(c.file, c.id, c.home) != nil {
			t.Errorf("read %+v", c)
		}
	}
	if got := CodexHome("/w", func(k string) string { return map[string]string{"CODEX_HOME": "rel/x", "HOME": "/h"}[k] }); got != "/w/rel/x" {
		t.Error(got)
	}
	if got := CodexHome("/w", func(k string) string { return map[string]string{"HOME": "/h"}[k] }); got != "/h/.codex" {
		t.Error(got)
	}
}

func itoa(n int) string {
	b := []byte{}
	for {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
		if n == 0 {
			return string(b)
		}
	}
}
