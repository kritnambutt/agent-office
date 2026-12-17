package limits

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func TestReadsThePlan(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
read line
case "$line" in *get_usage*) ;; *) exit 1 ;; esac
echo '{"type":"system"}'
echo '{"type":"control_response","response":{"request_id":"usage","subtype":"success","response":{"subscription_type":"max","rate_limits":{"five_hour":{"utilization":12.5,"resets_at":"2026-12-17T05:00:00Z"},"seven_day":{"utilization":140},"model_scoped":[{"display_name":" Fable ","utilization":3},{"display_name":""}]}}}}'
cat >/dev/null
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	got := make(chan protocol.PlanLimits, 1)
	r := New(bin, os.Environ(), func() bool { return true }, func(l protocol.PlanLimits) { got <- l })
	defer r.Close()
	select {
	case l := <-got:
		if l.Plan == nil || *l.Plan != "max" || len(l.Windows) != 3 {
			t.Fatalf("limits: %+v", l)
		}
		w := l.Windows
		if w[0].Label != "5h session" || w[0].Pct != 12.5 || w[0].ResetsAt == nil || *w[0].ResetsAt != 1797483600000 {
			t.Fatalf("session: %+v", w[0])
		}
		if w[1].Label != "Week" || w[1].Pct != 100 || w[2].Label != "Fable week" {
			t.Fatalf("weeks: %+v", w[1:])
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no limits")
	}
}

func TestNoClaudeNoReads(t *testing.T) {
	r := New("", nil, func() bool { t.Error("asked"); return true }, func(protocol.PlanLimits) { t.Error("told") })
	r.Refresh()
	time.Sleep(50 * time.Millisecond)
	r.Close()
}
