package schedule

import (
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.UTC)
	if err != nil {
		panic(err)
	}
	return t
}

func TestNext(t *testing.T) {
	cases := []struct{ line, from, want string }{
		{"*/15 * * * *", "2026-12-17 10:07", "2026-12-17 10:15"},
		{"0 9 * * 1-5", "2026-12-18 09:00", "2026-12-21 09:00"}, // Friday 9:00 -> Monday
		{"@daily", "2026-12-31 23:59", "2027-01-01 00:00"},
		{"@hourly", "2026-12-17 10:00", "2026-12-17 11:00"},
		{"30 8 1 * *", "2026-02-15 00:00", "2026-03-01 08:30"},
		{"0 0 * * 7", "2026-12-17 00:00", "2026-12-20 00:00"},   // 7 is Sunday
		{"0 12 13 * 5", "2026-12-17 00:00", "2026-12-18 12:00"}, // the 13th or a Friday
		{"5,10 0 * * *", "2026-12-17 00:06", "2026-12-17 00:10"},
		{"0 0 29 2 *", "2026-03-01 00:00", "2028-02-29 00:00"},
	}
	for _, c := range cases {
		s, err := Parse(c.line)
		if err != nil {
			t.Fatalf("%s: %v", c.line, err)
		}
		if got := s.Next(at(c.from)); !got.Equal(at(c.want)) {
			t.Errorf("%s from %s: %s, want %s", c.line, c.from, got.Format("2006-01-02 15:04"), c.want)
		}
	}
	s, _ := Parse("0 0 31 2 *")
	if got := s.Next(at("2026-01-01 00:00")); !got.IsZero() {
		t.Errorf("the 31st of February came round: %s", got)
	}
	for _, bad := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "*/0 * * * *", "5-1 * * * *", "x * * * *", "* * * * 8"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	clock := at("2026-12-17 08:58")
	var hired []string
	hire := func(j Job) (string, string) {
		hired = append(hired, j.Prompt)
		if j.Prompt == "broken" {
			return "", "Every desk is taken"
		}
		return "Worker 1", ""
	}
	s := Open(dir, hire, func() time.Time { return clock })
	j, err := s.Add(Job{Cron: "0 9 * * *", Prompt: "  triage the issues  ", Floor: "f1"})
	if err != nil {
		t.Fatal(err)
	}
	if j.ID == "" || !j.Enabled || j.Prompt != "triage the issues" || j.NextRun != at("2026-12-17 09:00").UnixMilli() {
		t.Fatalf("job: %+v", j)
	}
	if _, err := s.Add(Job{Cron: "nope", Prompt: "x"}); err == nil {
		t.Fatal("a bad cron line was kept")
	}
	if _, err := s.Add(Job{Cron: "@daily", Prompt: "  "}); err == nil || !strings.Contains(err.Error(), "prompt") {
		t.Fatalf("an empty prompt: %v", err)
	}
	b, _ := s.Add(Job{Cron: "0 9 * * *", Prompt: "broken"})

	if ran := s.Tick(at("2026-12-17 08:59")); len(ran) != 0 || len(hired) != 0 {
		t.Fatalf("ran early: %v", ran)
	}
	// Two hours late it still runs once, then next at 9 tomorrow.
	ran := s.Tick(at("2026-12-17 11:00"))
	if len(ran) != 2 || len(hired) != 2 {
		t.Fatalf("ran %v, hired %v", ran, hired)
	}
	got := s.List()
	if got[0].LastWorker != "Worker 1" || got[0].LastError != "" || got[0].NextRun != at("2026-12-18 09:00").UnixMilli() {
		t.Fatalf("after a run: %+v", got[0])
	}
	if got[1].LastError != "Every desk is taken" {
		t.Fatalf("a failed run: %+v", got[1])
	}
	if ran := s.Tick(at("2026-12-17 11:01")); len(ran) != 0 {
		t.Fatalf("ran twice: %v", ran)
	}

	// Paused, it doesn't run.
	if _, ok := s.SetEnabled(b.ID, false); !ok {
		t.Fatal("couldn't pause")
	}
	hired = nil
	s.Tick(at("2026-12-18 09:00"))
	if len(hired) != 1 || hired[0] != "triage the issues" {
		t.Fatalf("hired %v", hired)
	}

	// Kept across a restart, a missed run isn't made up.
	clock = at("2026-12-20 12:00")
	s2 := Open(dir, hire, func() time.Time { return clock })
	got = s2.List()
	if len(got) != 2 || got[0].NextRun != at("2026-12-21 09:00").UnixMilli() || got[1].Enabled {
		t.Fatalf("after a restart: %+v", got)
	}
	if !s2.Remove(b.ID) || s2.Remove(b.ID) || len(s2.List()) != 1 {
		t.Fatal("remove")
	}
	if s3 := Open(dir, hire, nil); len(s3.List()) != 1 {
		t.Fatal("the removal wasn't kept")
	}
}

func TestMaxJobs(t *testing.T) {
	s := Open(t.TempDir(), func(Job) (string, string) { return "", "" }, nil)
	for i := 0; i < MaxJobs; i++ {
		if _, err := s.Add(Job{Cron: "@daily", Prompt: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Add(Job{Cron: "@daily", Prompt: "x"}); err == nil {
		t.Fatal("kept more than MaxJobs")
	}
}
