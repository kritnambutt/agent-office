package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func agyLine(step int, kind string, extra string) string {
	return `{"step_index":` + strconv.Itoa(step) + `,"source":"MODEL","type":"` + kind + `","status":"DONE","created_at":"2026-12-15T18:41:32Z"` + extra + "}\n"
}

func appendTo(t *testing.T, file, text string) {
	t.Helper()
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func TestAgyUsageIsReadOffItsTranscripts(t *testing.T) {
	home := t.TempDir()
	logs := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "c1", ".system_generated", "logs")
	sub := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "c2", ".system_generated", "logs")
	for _, d := range []string{logs, sub} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(logs, "transcript.jsonl")
	appendTo(t, main, agyLine(0, "USER_INPUT", `,"content":"hi"`)+
		agyLine(1, "PLANNER_RESPONSE", `,"model":"gemini-4-neon-high","input_tokens":10910,"cache_read_tokens":0,"output_tokens":144,"tool_calls":[{"name":"view_file","args":{"Path":"/a"}}]`)+
		agyLine(2, "GENERIC", `,"content":"ok"`)+
		agyLine(3, "PLANNER_RESPONSE", `,"model":"gemini-4-neon-high","input_tokens":2411,"cache_read_tokens":8680,"output_tokens":249`)+
		`{"step_index":5,"type":"PLANNER_RESPONSE","input_tokens":9`) // still being written

	// Only agy's own transcripts, under ~/.gemini.
	for _, bad := range []string{"relative/transcript.jsonl", filepath.Join(home, "transcript.jsonl"), filepath.Join(logs, "other.jsonl"), filepath.Join(home, ".gemini", "x", "transcript.jsonl")} {
		if got := AgyTranscript(bad, home); got != "" {
			t.Errorf("%s taken as %s", bad, got)
		}
	}
	real := AgyTranscript(filepath.Join(logs, "transcript_full.jsonl"), home)
	if real == "" || filepath.Base(real) != "transcript.jsonl" {
		t.Fatalf("transcript_full.jsonl: %q", real)
	}

	tr := RestoreAgy(nil)
	tr.Follow(real)
	if !tr.Scan() {
		t.Fatal("nothing read")
	}
	u := tr.Usage()
	if u.Input != 13321 || u.CacheRead != 8680 || u.Output != 393 || u.Calls != 2 || u.Cost != 0 || *u.CostKnown || *u.Model != "gemini-4-neon-high" {
		t.Fatalf("usage %+v", u)
	}
	if tr.Scan() {
		t.Fatal("read twice")
	}

	// The half-written line, finished; and a subagent's conversation on another model.
	appendTo(t, main, `0,"output_tokens":1,"model":"gemini-4-neon-medium"}`+"\n")
	subFile := filepath.Join(sub, "transcript.jsonl")
	appendTo(t, subFile, agyLine(1, "PLANNER_RESPONSE", `,"model":"gemini-4-hydrogen","input_tokens":100,"output_tokens":10`))
	tr.Follow(AgyTranscript(subFile, home))
	if !tr.Scan() {
		t.Fatal("nothing more read")
	}
	if u := tr.Usage(); u.Input != 13321+90+100 || u.Calls != 4 || u.Output != 404 {
		t.Fatalf("after more %+v", u)
	}

	// Saved and restored, then the transcript written afresh: no step is counted twice.
	raw, _ := jsonMarshal(tr)
	again := RestoreAgy(raw)
	if err := os.WriteFile(main, []byte(agyLine(1, "PLANNER_RESPONSE", `,"input_tokens":10910,"output_tokens":144`)+agyLine(7, "PLANNER_RESPONSE", `,"input_tokens":5,"output_tokens":5`)), 0o600); err != nil {
		t.Fatal(err)
	}
	if !again.Scan() || again.Usage().Calls != 5 || again.Usage().Input != tr.Usage().Input+5 {
		t.Fatalf("rewritten %+v", again.Usage())
	}
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
