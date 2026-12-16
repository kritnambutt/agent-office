package events

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func use(input, output, cost float64, model string, costKnown *bool) *protocol.Usage {
	u := &protocol.Usage{Input: input, Output: output, CacheRead: 10, Cost: cost, Calls: 1, CostKnown: costKnown}
	if model != "" {
		u.Model = &model
	}
	return u
}

// A log's usage events add up per model, within a stretch of time, and the next read only reads
// what was written since.
func TestSpendIsSummedPerModel(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "events")
	s := Open(dir)
	no := false
	s.Append(Event{Worker: "w-1", Kind: Hire, At: 500})
	s.Append(Event{Worker: "w-1", Kind: Usage, At: 1000, Usage: use(100, 50, 0.5, "opus", nil)})
	s.Append(Event{Worker: "w-1", Kind: ToolStart, At: 1500, Tool: "Bash"})
	s.Append(Event{Worker: "w-1", Kind: Usage, At: 2000, Usage: use(10, 5, 0.1, "haiku", nil)})
	s.Append(Event{Worker: "w-1", Kind: Usage, At: 3000, Usage: use(200, 100, 1, "opus", nil)})
	s.Append(Event{Worker: "w-1", Kind: Usage, At: 4000, Model: "gemini-4", Usage: use(7, 3, 0, "", &no)})

	all, err := s.Spent("w-1", 0, 0)
	if err != nil || len(all) != 3 {
		t.Fatalf("spent %+v %v", all, err)
	}
	if all[0].Model != "opus" || all[0].Input != 300 || all[0].Output != 150 || all[0].Cost != 1.5 || all[0].Calls != 2 || all[0].CacheRead != 20 {
		t.Fatalf("opus %+v", all[0])
	}
	if all[1].Model != "haiku" || all[2].Model != "gemini-4" || !all[2].CostUnknown || all[0].CostUnknown {
		t.Fatalf("order and models %+v", all)
	}
	var total Tally
	for _, x := range all {
		total.Add(x)
	}
	if total.Tokens() != 300+150+10+5+7+3+40 || !total.CostUnknown {
		t.Fatalf("total %+v", total)
	}
	between, _ := s.Spent("w-1", 1500, 3500)
	if len(between) != 2 || between[0].Model != "opus" || between[0].Input != 200 {
		t.Fatalf("between %+v", between)
	}

	// More written, and a line still being written: only what's complete counts, once.
	s.Append(Event{Worker: "w-1", Kind: Usage, At: 5000, Usage: use(1, 1, 0.01, "haiku", nil)})
	f, _ := os.OpenFile(filepath.Join(dir, "w-1.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`{"seq":99,"at":6000,"worker":"w-1","kind":"usage","usage":{"input":1000`)
	f.Close()
	again, _ := s.Spent("w-1", 0, 0)
	if again[1].Model != "haiku" || again[1].Input != 11 || again[1].Calls != 2 {
		t.Fatalf("after more %+v", again)
	}
	f, _ = os.OpenFile(filepath.Join(dir, "w-1.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`,"output":0,"cacheRead":0,"cacheWrite":0,"cost":9,"calls":1,"model":"opus"}}` + "\n")
	f.Close()
	done, _ := s.Spent("w-1", 0, 0)
	if done[0].Model != "opus" || done[0].Input != 1300 || done[0].Cost != 10.5 {
		t.Fatalf("finished line %+v", done)
	}
	if _, err := s.Spent("w-none", 0, 0); err == nil {
		t.Fatal("no log, no error")
	}
	if _, err := s.Spent("../x", 0, 0); err == nil {
		t.Fatal("bad id")
	}
}
