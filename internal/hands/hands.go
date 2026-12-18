// Package hands lets an agent use the computer: look at the screen, click, type, press keys, scroll
// and open apps, like a person at the keyboard. It is an MCP server a worker's CLI starts
// (`agent-office office-hands mcp`), so Claude Code, Codex and OpenCode get the same tools.
//
// It follows the way Opensky (github.com/saadkamal/opensky, MIT) drives a Mac: the system's own
// input events (Quartz CGEvent) and Accessibility API, called directly, with no helper app. Buttons
// it can find through Accessibility are pressed without moving the pointer; anything else is a real
// click at a point on the screenshot.
//
// The tools are off until the machine turns them on (`agent-office office-hands on`): a worker that
// can click can also send, buy and delete.
package hands

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// MaxEdge is the longest side of a screenshot, in pixels: enough to read a screen, few enough tokens.
const MaxEdge = 1280

// Point is a place on the main display, in the system's points (top left is 0,0).
type Point struct{ X, Y float64 }

// Size is a width and height.
type Size struct{ W, H float64 }

// Element is a control in the front window that Accessibility can see.
type Element struct {
	Role string
	Name string
	At   Point // top left, in points
	Size Size
}

// Access is what macOS lets the office do.
type Access struct {
	// Accessibility lets it click and type.
	Accessibility bool `json:"accessibility"`
	// ScreenRecording lets it see other apps' windows.
	ScreenRecording bool `json:"screenRecording"`
}

// Driver is the computer under the tools: the Mac's own (driver_darwin.go), or none.
type Driver interface {
	Access() Access
	// Ask shows the system's requests for the access want names (its true fields) that is missing.
	Ask(want Access)
	// Screen is the main display's size in points.
	Screen() (Size, error)
	// Capture is a PNG of the main display scaled to exactly size.
	Capture(size Size) ([]byte, error)
	Move(p Point) error
	// Click presses a button ("left" or "right") count times at p.
	Click(p Point, button string, count int) error
	Drag(from, to Point) error
	// Scroll turns the wheel over p: dy lines down (up when negative), dx right.
	Scroll(p Point, dy, dx int) error
	Type(text string) error
	Key(c Chord) error
	// Elements are the front window's controls, which Press can then press by index.
	Elements() ([]Element, error)
	Press(i int) error
	Open(app string) error
}

// ErrUnsupported is what the tools say on a computer they can't drive yet.
var ErrUnsupported = errors.New("the computer-use tools only work on macOS for now")

// Hands runs the tools for one agent on a driver, in the screenshot's pixels.
type Hands struct {
	D Driver
	// Sleep waits between an action and the look after it; time.Sleep when nil.
	Sleep func(time.Duration)

	mu       sync.Mutex
	elements []Element
}

// Fit is the size a screenshot of a screen this big comes out at: the screen in points, shrunk so
// its long edge is at most MaxEdge. Coordinates the agent gives are in it.
func Fit(screen Size) Size {
	long := math.Max(screen.W, screen.H)
	if long <= MaxEdge || long == 0 {
		return Size{math.Round(screen.W), math.Round(screen.H)}
	}
	k := MaxEdge / long
	return Size{math.Round(screen.W * k), math.Round(screen.H * k)}
}

// toScreen turns a point on the screenshot into one on the screen.
func (h *Hands) toScreen(x, y float64) (Point, error) {
	screen, err := h.D.Screen()
	if err != nil {
		return Point{}, err
	}
	pic := Fit(screen)
	if x < 0 || y < 0 || x > pic.W || y > pic.H {
		return Point{}, fmt.Errorf("%g,%g is off the screenshot, which is %gx%g", x, y, pic.W, pic.H)
	}
	return Point{x * screen.W / pic.W, y * screen.H / pic.H}, nil
}

// toPicture turns a point on the screen into one on the screenshot.
func (h *Hands) toPicture(p Point) (int, int, error) {
	screen, err := h.D.Screen()
	if err != nil {
		return 0, 0, err
	}
	pic := Fit(screen)
	return int(math.Round(p.X * pic.W / screen.W)), int(math.Round(p.Y * pic.H / screen.H)), nil
}

// Content is one part of a tool's answer: text, or a PNG.
type Content struct {
	Text string
	PNG  []byte
}

// Args are every tool's arguments; each takes the ones it needs.
type Args struct {
	X       *float64 `json:"x"`
	Y       *float64 `json:"y"`
	ToX     *float64 `json:"to_x"`
	ToY     *float64 `json:"to_y"`
	Button  string   `json:"button"`
	Count   int      `json:"count"`
	DY      int      `json:"dy"`
	DX      int      `json:"dx"`
	Text    string   `json:"text"`
	Keys    string   `json:"keys"`
	ID      int      `json:"id"`
	App     string   `json:"app"`
	Seconds float64  `json:"seconds"`
	Look    bool     `json:"look"`
}

func (a Args) at() (float64, float64, error) {
	if a.X == nil || a.Y == nil {
		return 0, 0, errors.New("needs x and y, in the screenshot's pixels")
	}
	return *a.X, *a.Y, nil
}

// Do runs one tool.
func (h *Hands) Do(tool string, a Args) ([]Content, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if tool != "screenshot" && tool != "wait" {
		if acc := h.D.Access(); !acc.Accessibility {
			h.D.Ask(Access{Accessibility: true})
			return nil, errors.New("macOS hasn't allowed this app to click and type: turn it on in System Settings → Privacy & Security → Accessibility (for Hive Deck, or the terminal that started the office), then try again")
		}
	}
	var done string
	switch tool {
	case "screenshot":
		return h.look("")
	case "wait":
		s := math.Min(math.Max(a.Seconds, 0.1), 10)
		h.sleep(time.Duration(s * float64(time.Second)))
		done = fmt.Sprintf("Waited %gs.", s)
	case "move", "click":
		x, y, err := a.at()
		if err != nil {
			return nil, err
		}
		p, err := h.toScreen(x, y)
		if err != nil {
			return nil, err
		}
		if tool == "move" {
			err, done = h.D.Move(p), fmt.Sprintf("Moved the pointer to %g,%g.", x, y)
		} else {
			button := strings.ToLower(a.Button)
			if button == "" {
				button = "left"
			}
			if button != "left" && button != "right" {
				return nil, errors.New("button is left or right")
			}
			count := min(max(a.Count, 1), 3)
			err = h.D.Click(p, button, count)
			done = fmt.Sprintf("Clicked %s at %g,%g%s.", button, x, y, map[int]string{1: "", 2: " twice", 3: " three times"}[count])
		}
		if err != nil {
			return nil, err
		}
	case "drag":
		x, y, err := a.at()
		if err != nil {
			return nil, err
		}
		if a.ToX == nil || a.ToY == nil {
			return nil, errors.New("needs to_x and to_y, where to let go")
		}
		from, err := h.toScreen(x, y)
		if err != nil {
			return nil, err
		}
		to, err := h.toScreen(*a.ToX, *a.ToY)
		if err != nil {
			return nil, err
		}
		if err := h.D.Drag(from, to); err != nil {
			return nil, err
		}
		done = fmt.Sprintf("Dragged from %g,%g to %g,%g.", x, y, *a.ToX, *a.ToY)
	case "scroll":
		x, y, err := a.at()
		if err != nil {
			return nil, err
		}
		if a.DY == 0 && a.DX == 0 {
			return nil, errors.New("needs dy (lines down, negative for up) or dx (right, negative for left)")
		}
		p, err := h.toScreen(x, y)
		if err != nil {
			return nil, err
		}
		dy, dx := clamp(a.DY, 50), clamp(a.DX, 50)
		if err := h.D.Scroll(p, dy, dx); err != nil {
			return nil, err
		}
		done = fmt.Sprintf("Scrolled %d down, %d right at %g,%g.", dy, dx, x, y)
	case "type":
		if a.Text == "" {
			return nil, errors.New("needs text")
		}
		if len([]rune(a.Text)) > 5000 {
			return nil, errors.New("type up to 5000 characters at a time")
		}
		if err := h.D.Type(a.Text); err != nil {
			return nil, err
		}
		done = fmt.Sprintf("Typed %d characters.", len([]rune(a.Text)))
	case "key":
		var pressed []string
		for _, k := range strings.Fields(a.Keys) {
			c, err := ParseChord(k)
			if err != nil {
				return nil, err
			}
			if err := h.D.Key(c); err != nil {
				return nil, err
			}
			pressed = append(pressed, k)
			h.sleep(20 * time.Millisecond)
		}
		if len(pressed) == 0 {
			return nil, errors.New("needs keys, such as cmd+t or enter")
		}
		done = "Pressed " + strings.Join(pressed, ", ") + "."
	case "elements":
		els, err := h.D.Elements()
		if err != nil {
			return nil, err
		}
		h.elements = els
		return []Content{{Text: h.list(els)}}, nil
	case "press":
		if a.ID < 1 || a.ID > len(h.elements) {
			return nil, fmt.Errorf("there's no control %d: call elements first, and use a number from its list", a.ID)
		}
		if err := h.D.Press(a.ID - 1); err != nil {
			return nil, err
		}
		e := h.elements[a.ID-1]
		done = fmt.Sprintf("Pressed %d, %s %q.", a.ID, e.Role, e.Name)
	case "open":
		app := strings.TrimSpace(a.App)
		if app == "" || strings.ContainsAny(app, "/\x00") {
			return nil, errors.New("needs an app's name, such as Safari or Notes")
		}
		if err := h.D.Open(app); err != nil {
			return nil, err
		}
		done = "Opened " + app + "."
	default:
		return nil, fmt.Errorf("there's no tool %q", tool)
	}
	if a.Look {
		h.sleep(400 * time.Millisecond)
		return h.look(done)
	}
	return []Content{{Text: done}}, nil
}

// look is a screenshot, after what was just done.
func (h *Hands) look(done string) ([]Content, error) {
	if acc := h.D.Access(); !acc.ScreenRecording {
		h.D.Ask(Access{ScreenRecording: true})
		return nil, errors.New(strings.TrimSpace(done + " macOS hasn't allowed this app to see the screen: turn it on in System Settings → Privacy & Security → Screen & System Audio Recording (for Hive Deck, or the terminal that started the office), then quit and reopen it"))
	}
	screen, err := h.D.Screen()
	if err != nil {
		return nil, err
	}
	pic := Fit(screen)
	png, err := h.D.Capture(pic)
	if err != nil {
		return nil, err
	}
	text := fmt.Sprintf("The screen, %gx%g pixels; x and y for the other tools are pixels in this picture.", pic.W, pic.H)
	if done != "" {
		text = done + " " + text
	}
	return []Content{{Text: text}, {PNG: png}}, nil
}

// list is the elements as the agent reads them: a number, what it is, its name, and its middle.
func (h *Hands) list(els []Element) string {
	if len(els) == 0 {
		return "Accessibility shows no controls in the front window: work from a screenshot instead."
	}
	var b strings.Builder
	b.WriteString("Controls in the front window (press one by its number, or click at its middle):\n")
	for i, e := range els {
		x, y, err := h.toPicture(Point{e.At.X + e.Size.W/2, e.At.Y + e.Size.H/2})
		if err != nil {
			return err.Error()
		}
		name := e.Name
		if name == "" {
			name = "(no name)"
		}
		fmt.Fprintf(&b, "%d %s %q at %d,%d\n", i+1, strings.TrimPrefix(e.Role, "AX"), name, x, y)
	}
	return strings.TrimRight(b.String(), "\n")
}

func (h *Hands) sleep(d time.Duration) {
	if h.Sleep != nil {
		h.Sleep(d)
		return
	}
	time.Sleep(d)
}

func clamp(n, limit int) int { return max(-limit, min(limit, n)) }

// settingFile, in the machine's custom folder (<data>/custom), says "on" when workers get the tools.
const settingFile = "computer-use"

// Enabled is whether the machine has the tools on for new sessions; they're off until it does.
func Enabled(dataDir string) bool {
	b, err := os.ReadFile(filepath.Join(dataDir, "custom", settingFile))
	return err == nil && strings.TrimSpace(string(b)) == "on"
}

// SetEnabled turns them on or off for the machine.
func SetEnabled(dataDir string, on bool) error {
	dir := filepath.Join(dataDir, "custom")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	v := "off"
	if on {
		v = "on"
	}
	return os.WriteFile(filepath.Join(dir, settingFile), []byte(v+"\n"), 0o600)
}
