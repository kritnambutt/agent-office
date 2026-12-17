package workers

import (
	"strings"
	"testing"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func TestOwnPrIsTheLastURLGhPrCreatePrinted(t *testing.T) {
	out := "Creating pull request for x into main\n\nhttps://github.com/o/r/pull/3\nhttps://github.com/O/R/pull/12\n"
	for _, c := range []struct {
		command any
		ok      bool
	}{
		{"gh pr create --fill", true},
		{"git push && gh pr create -t x", true},
		{"(gh pr create)", true},
		{"grep 'gh pr create' notes", false},
		{"echo gh-pr create", false},
		{3, false},
	} {
		repo, n, url, ok := OwnPr(c.command, out)
		if ok != c.ok {
			t.Errorf("%v: ok %v", c.command, ok)
			continue
		}
		if ok && (repo != "O/R" || n != 12 || url != "https://github.com/O/R/pull/12") {
			t.Errorf("%v: %s #%d %s", c.command, repo, n, url)
		}
	}
	if _, _, _, ok := OwnPr("gh pr create", "no link here"); ok {
		t.Error("no URL printed, no pull request")
	}
}

func TestDraftPrFromTheTask(t *testing.T) {
	prompt := `Work on GitHub issue #12: "Fix the login page".` + "\n\nIt fails on Safari."
	info := protocol.WorkerInfo{Name: "Pixel", DeskId: "desk-1", Prompt: &prompt}
	title, body := draftPr(info, []string{"abc1234 Fix login", "def5678 Add a test"}, "ada")
	if title != "Fix the login page" {
		t.Errorf("title %q", title)
	}
	for _, want := range []string{"## Task\n\nWork on GitHub issue #12", "## Commits\n\n- `abc1234` Fix login\n- `def5678` Add a test", "Closes #12", "_Opened from Agent Office by ada · Pixel at "} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}

	plain := "Tidy the README: it's out of date."
	info.Prompt = &plain
	if title, body = draftPr(info, []string{"abc1234 Tidy"}, "ada"); title != "Tidy the README: it's out of date" || strings.Contains(body, "Closes") {
		t.Errorf("plain task: %q\n%s", title, body)
	}
	info.Prompt = nil
	if title, _ = draftPr(info, []string{"abc1234 Only a commit"}, "ada"); title != "Only a commit" {
		t.Errorf("no task: %q", title)
	}
	long := strings.Repeat("word ", 30)
	info.Prompt = &long
	if title, _ = draftPr(info, nil, "ada"); units(title) != prTitleMax || !strings.HasSuffix(title, "…") {
		t.Errorf("long title: %q", title)
	}
}
