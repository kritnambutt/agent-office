package events

import (
	"reflect"
	"testing"
)

func TestSecretsAreTakenOut(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"ANTHROPIC_API_KEY=sk-ant-api03-abcdefghijklmnopqrstuvwxyz npm test", "ANTHROPIC_API_KEY=[redacted] npm test"},
		{"export GH_TOKEN='ghp_abcdefghijklmnopqrstuvwxyz0123456789'", "export GH_TOKEN=[redacted]"},
		{"git push https://ada:hunter2secret@github.com/a/b", "git push https://ada:[redacted]@github.com/a/b"},
		{"key ghp_abcdefghijklmnopqrstuvwxyz0123456789 in a note", "key [redacted] in a note"},
		{"github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz", "[redacted]"},
		{"aws AKIAABCDEFGHIJKLMNOP done", "aws [redacted] done"},
		{"slack xoxb-1234567890-abcdefghij", "slack [redacted]"},
		{"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U ok", "jwt [redacted] ok"},
		{"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----\nafter", "[redacted]\nafter"},
		{"sk-proj-abcdefghijklmnopqrstuvwxyz", "[redacted]"},
		// What only looks a little like one stays.
		{"go test ./... && git log --oneline -1 0688d48d0b9a8c6c6f4b2f1e0f8e3f6a7b8c9d0e", "go test ./... && git log --oneline -1 0688d48d0b9a8c6c6f4b2f1e0f8e3f6a7b8c9d0e"},
		{"count the input tokens: 1000", "count the input tokens: 1000"},
		{"sk-short", "sk-short"},
	} {
		if got := scrubString(c.in); got != c.want {
			t.Errorf("scrub(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	in := map[string]any{
		"password": "x", "Authorization": "Basic abc", "cookie": "", "max_tokens": 5.0, "hookToken": true,
		"credentials": map[string]any{"user": "ada"}, "env": map[string]any{"PATH": "/bin", "OPENAI_API_KEY": "abc"},
		"list": []any{"sk-ant-abcdefghijklmnopqrstuvwx", 3.0},
	}
	want := map[string]any{
		"password": Redacted, "Authorization": Redacted, "cookie": "", "max_tokens": 5.0, "hookToken": true,
		"credentials": Redacted, "env": map[string]any{"PATH": "/bin", "OPENAI_API_KEY": Redacted},
		"list": []any{Redacted, 3.0},
	}
	if got := Scrub(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("Scrub = %#v", got)
	}
}
