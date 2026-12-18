package deps

import (
	"strings"
	"sync"
	"testing"

	"github.com/kritnambutt/hive-deck/internal/hands"
)

// mac is macOS's permissions as a test sets them.
type mac struct {
	hands.Driver
	mu    sync.Mutex
	acc   hands.Access
	asked []hands.Access
}

func (m *mac) Access() hands.Access {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.acc
}

func (m *mac) Ask(want hands.Access) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, want)
}

func TestAllowAsksForItsOwnPermissionThenSaysWhatsLeft(t *testing.T) {
	d := &mac{}
	var opened []string
	m := &Manager{Env: &Env{Hands: d, Opener: func(s string) error { opened = append(opened, s); return nil }}, Needs: All(), GOOS: "darwin"}
	it := item(m, "accessibility")
	if it.Found.OK || it.Found.Note != "Not allowed yet" || it.OpenLabel != "Allow" {
		t.Fatalf("before asking %+v", it)
	}
	if err := m.Open("accessibility"); err != nil {
		t.Fatal(err)
	}
	if len(d.asked) != 1 || !d.asked[0].Accessibility || d.asked[0].ScreenRecording {
		t.Errorf("asked %+v, want only Accessibility", d.asked)
	}
	if len(opened) != 1 || !strings.HasSuffix(opened[0], "?Privacy_Accessibility") {
		t.Errorf("opened %v", opened)
	}
	it = item(m, "accessibility")
	if it.OpenLabel != "Ask again" || !strings.Contains(it.Found.Note, "already on") {
		t.Errorf("after asking %+v", it)
	}
	if sr := item(m, "screen-recording"); sr.OpenLabel != "Allow" {
		t.Errorf("screen recording wasn't asked for, but %+v", sr)
	}

	// The switch turned on in System Settings shows without reopening anything.
	d.mu.Lock()
	d.acc.Accessibility = true
	d.mu.Unlock()
	m.Env.ask.mu.Lock()
	m.Env.ask.at = m.Env.ask.at.AddDate(0, 0, -1)
	m.Env.ask.mu.Unlock()
	m.mu.Lock()
	delete(m.checked, "accessibility")
	m.mu.Unlock()
	if it = item(m, "accessibility"); !it.Found.OK || it.Found.Where != "Allowed" {
		t.Errorf("once allowed %+v", it)
	}
}

func TestScreenRecordingSaysLaterIsFine(t *testing.T) {
	d := &mac{}
	m := &Manager{Env: &Env{Hands: d, Opener: func(string) error { return nil }}, Needs: All(), GOOS: "darwin"}
	if err := m.Open("screen-recording"); err != nil {
		t.Fatal(err)
	}
	if len(d.asked) != 1 || !d.asked[0].ScreenRecording || d.asked[0].Accessibility {
		t.Errorf("asked %+v, want only Screen Recording", d.asked)
	}
	if it := item(m, "screen-recording"); !strings.Contains(it.Found.Note, "Later is fine") {
		t.Errorf("after asking %+v", it)
	}
}

func TestAllowAsksNothingWhenItsAlreadyAllowed(t *testing.T) {
	d := &mac{acc: hands.Access{Accessibility: true}}
	var opened []string
	m := &Manager{Env: &Env{Hands: d, Opener: func(s string) error { opened = append(opened, s); return nil }}, Needs: All(), GOOS: "darwin"}
	if err := m.Open("accessibility"); err != nil {
		t.Fatal(err)
	}
	if len(d.asked) != 0 || len(opened) != 0 {
		t.Errorf("asked %v, opened %v", d.asked, opened)
	}
}
