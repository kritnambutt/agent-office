package hands

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// fake is a 1512x982 screen (a 14-inch MacBook Pro in points) that records what it's told.
type fake struct {
	acc    Access
	asked  int
	did    []string
	pic    Size
	points []Point
	chords []Chord
}

func (f *fake) Access() Access        { return f.acc }
func (f *fake) Ask()                  { f.asked++ }
func (f *fake) Screen() (Size, error) { return Size{1512, 982}, nil }
func (f *fake) Capture(s Size) ([]byte, error) {
	f.pic = s
	return []byte("\x89PNG"), nil
}
func (f *fake) Move(p Point) error {
	f.points = append(f.points, p)
	f.did = append(f.did, "move")
	return nil
}
func (f *fake) Click(p Point, b string, n int) error {
	f.points = append(f.points, p)
	f.did = append(f.did, "click "+b+" "+strings.Repeat("x", n))
	return nil
}
func (f *fake) Drag(a, b Point) error {
	f.points = append(f.points, a, b)
	f.did = append(f.did, "drag")
	return nil
}
func (f *fake) Scroll(p Point, dy, dx int) error {
	f.points = append(f.points, p)
	f.did = append(f.did, "scroll")
	return nil
}
func (f *fake) Type(s string) error   { f.did = append(f.did, "type "+s); return nil }
func (f *fake) Key(c Chord) error     { f.chords = append(f.chords, c); return nil }
func (f *fake) Open(app string) error { f.did = append(f.did, "open "+app); return nil }
func (f *fake) Press(i int) error     { f.did = append(f.did, "press"); return nil }
func (f *fake) Elements() ([]Element, error) {
	return []Element{{Role: "AXButton", Name: "Send", At: Point{100, 200}, Size: Size{80, 30}}, {Role: "AXTextField", At: Point{0, 0}, Size: Size{1512, 40}}}, nil
}

func newHands() (*Hands, *fake) {
	f := &fake{acc: Access{Accessibility: true, ScreenRecording: true}}
	return &Hands{D: f, Sleep: func(time.Duration) {}}, f
}

func num(v float64) *float64 { return &v }

func TestParseChord(t *testing.T) {
	for in, want := range map[string]Chord{
		"enter":       {Code: 36},
		"cmd+t":       {Code: 17, Flags: FlagCommand},
		"Cmd+Shift+4": {Code: 21, Flags: FlagCommand | FlagShift},
		"ctrl-a":      {Code: 0, Flags: FlagControl},
		"cmd++":       {Code: 24, Flags: FlagCommand | FlagShift},
		"esc":         {Code: 53},
	} {
		got, err := ParseChord(in)
		if err != nil || got != want {
			t.Errorf("ParseChord(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "cmd+", "hyper+x", "cmd+nope"} {
		if _, err := ParseChord(bad); err == nil {
			t.Errorf("ParseChord(%q) took it", bad)
		}
	}
}

func TestFitKeepsTheLongEdgeUnderMax(t *testing.T) {
	for in, want := range map[Size]Size{
		{1512, 982}:  {1280, 831},
		{1024, 768}:  {1024, 768},
		{3008, 1692}: {1280, 720},
		{982, 1512}:  {831, 1280},
	} {
		if got := Fit(in); got != want {
			t.Errorf("Fit(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestClickIsInTheScreenshotsPixels(t *testing.T) {
	h, f := newHands()
	out, err := h.Do("click", Args{X: num(640), Y: num(415.5), Count: 2})
	if err != nil {
		t.Fatal(err)
	}
	p := f.points[0]
	if p.X != 756 || p.Y < 490.9 || p.Y > 491.1 || f.did[0] != "click left xx" || !strings.Contains(out[0].Text, "twice") {
		t.Errorf("clicked %v (%v): %q", p, f.did, out[0].Text)
	}
	if _, err := h.Do("click", Args{X: num(1281), Y: num(10)}); err == nil {
		t.Error("clicked off the screenshot")
	}
	if _, err := h.Do("click", Args{X: num(1)}); err == nil {
		t.Error("clicked without y")
	}
}

func TestWithoutAccessibilityItAsksAndSaysWhere(t *testing.T) {
	h, f := newHands()
	f.acc.Accessibility = false
	_, err := h.Do("type", Args{Text: "hi"})
	if err == nil || !strings.Contains(err.Error(), "Accessibility") || f.asked != 1 || len(f.did) != 0 {
		t.Errorf("err %v, asked %d, did %v", err, f.asked, f.did)
	}
	f.acc = Access{Accessibility: true}
	if _, err := h.Do("screenshot", Args{}); err == nil || !strings.Contains(err.Error(), "Screen & System Audio Recording") {
		t.Errorf("screenshot without screen recording: %v", err)
	}
}

func TestKeysAndLookAfter(t *testing.T) {
	h, f := newHands()
	out, err := h.Do("key", Args{Keys: "cmd+l down enter", Look: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.chords) != 3 || f.chords[0] != (Chord{37, FlagCommand}) || len(out) != 2 || out[1].PNG == nil || f.pic != (Size{1280, 831}) {
		t.Errorf("chords %v, out %v, picture %v", f.chords, out, f.pic)
	}
	if _, err := h.Do("key", Args{Keys: "cmd+l bogus"}); err == nil {
		t.Error("pressed a key that isn't one")
	}
}

func TestElementsThenPress(t *testing.T) {
	h, f := newHands()
	if _, err := h.Do("press", Args{ID: 1}); err == nil {
		t.Error("pressed before listing")
	}
	out, err := h.Do("elements", Args{})
	if err != nil {
		t.Fatal(err)
	}
	// The Send button's middle, 140,215 in points, is 119,182 in the 1280-wide screenshot.
	if !strings.Contains(out[0].Text, `1 Button "Send" at 119,182`) || !strings.Contains(out[0].Text, `2 TextField "(no name)"`) {
		t.Errorf("elements:\n%s", out[0].Text)
	}
	out, err = h.Do("press", Args{ID: 1})
	if err != nil || f.did[len(f.did)-1] != "press" || !strings.Contains(out[0].Text, `"Send"`) {
		t.Errorf("press: %v %v", out, err)
	}
}

func TestOpenTakesOnlyAName(t *testing.T) {
	h, _ := newHands()
	for _, bad := range []string{"", "/Applications/Evil.app", "../x"} {
		if _, err := h.Do("open", Args{App: bad}); err == nil {
			t.Errorf("opened %q", bad)
		}
	}
}

func call(t *testing.T, on bool, h *Hands, method string, params any) map[string]any {
	t.Helper()
	p, _ := json.Marshal(params)
	raw := HandleMCP([]byte(`{"jsonrpc":"2.0","id":7,"method":"`+method+`","params":`+string(p)+`}`), on, h)
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return out
}

func TestMCPListsToolsOnlyWhenOn(t *testing.T) {
	h, _ := newHands()
	off := call(t, false, h, "tools/list", map[string]any{})
	if tools := off["result"].(map[string]any)["tools"].([]any); len(tools) != 0 {
		t.Errorf("off lists %d tools", len(tools))
	}
	if r := call(t, false, h, "tools/call", map[string]any{"name": "click", "arguments": map[string]any{"x": 1, "y": 1}}); r["error"] == nil {
		t.Error("off still clicks")
	}
	on := call(t, true, h, "tools/list", map[string]any{})
	var names []string
	for _, tool := range on["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	if strings.Join(names, " ") != "screenshot elements press click move drag scroll type key open wait" {
		t.Errorf("tools %v", names)
	}
	init := call(t, true, h, "initialize", map[string]any{"protocolVersion": "2025-03-26"})["result"].(map[string]any)
	if init["protocolVersion"] != "2025-03-26" || !strings.Contains(init["instructions"].(string), "ask the person first") {
		t.Errorf("initialize %v", init)
	}
}

func TestMCPScreenshotIsAnImage(t *testing.T) {
	h, _ := newHands()
	r := call(t, true, h, "tools/call", map[string]any{"name": "screenshot"})["result"].(map[string]any)
	content := r["content"].([]any)
	img := content[1].(map[string]any)
	if r["isError"] != nil || img["type"] != "image" || img["mimeType"] != "image/png" || img["data"] != "iVBORw==" {
		t.Errorf("screenshot %v", r)
	}
	r = call(t, true, h, "tools/call", map[string]any{"name": "type", "arguments": map[string]any{"text": ""}})["result"].(map[string]any)
	if r["isError"] != true {
		t.Errorf("typing nothing: %v", r)
	}
}

func TestOnOffAndServe(t *testing.T) {
	dir := t.TempDir()
	if Enabled(dir) {
		t.Fatal("on before it was turned on")
	}
	var out, errs bytes.Buffer
	if Main([]string{"on"}, dir, nil, &out, &errs, func(string) string { return "" }) != 0 || !Enabled(dir) {
		t.Fatalf("on: %s %s", out.String(), errs.String())
	}
	if Main([]string{"off"}, dir, nil, &out, &errs, func(string) string { return "" }) != 0 || Enabled(dir) {
		t.Fatal("still on after off")
	}
	out.Reset()
	in := strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
	h, _ := newHands()
	ServeMCP(in, &out, true, h)
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 1 || !strings.Contains(lines[0], `"name":"screenshot"`) {
		t.Errorf("served %q", out.String())
	}
}
