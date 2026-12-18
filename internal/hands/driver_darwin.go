//go:build darwin

package hands

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The Mac's own frameworks, called through purego so the office still builds without cgo. These are
// the same calls Opensky makes from app/native.js and app/controls/mac.js (MIT).
var frameworks = []string{
	"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation",
	"/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics",
	"/System/Library/Frameworks/ApplicationServices.framework/Frameworks/HIServices.framework/HIServices",
	"/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices",
}

type cgPoint struct{ X, Y float64 }
type cgSize struct{ W, H float64 }
type cgRect struct {
	Origin cgPoint
	Size   cgSize
}

const (
	utf8Encoding = 0x08000100 // kCFStringEncodingUTF8

	// CGEventType
	evLeftDown     = 1
	evLeftUp       = 2
	evRightDown    = 3
	evRightUp      = 4
	evMouseMoved   = 5
	evLeftDragged  = 6
	buttonLeft     = 0
	buttonRight    = 1
	fieldClickStat = 1 // kCGMouseEventClickState
	hidTap         = 0 // kCGHIDEventTap
	scrollLines    = 1 // kCGScrollEventUnitLine

	axPointType = 1 // kAXValueCGPointType
	axSizeType  = 2 // kAXValueCGSizeType
)

var (
	cfRelease                  func(uintptr)
	cfRetain                   func(uintptr) uintptr
	cfGetTypeID                func(uintptr) uint64
	cfStringGetTypeID          func() uint64
	cfArrayGetTypeID           func() uint64
	cfStringCreateWithCString  func(alloc uintptr, s string, enc uint32) uintptr
	cfStringGetLength          func(uintptr) int64
	cfStringGetCString         func(s uintptr, buf *byte, size int64, enc uint32) bool
	cfArrayGetCount            func(uintptr) int64
	cfArrayGetValueAtIndex     func(uintptr, int64) uintptr
	cfDictionaryCreate         func(alloc uintptr, keys, values *uintptr, n int64, kcb, vcb uintptr) uintptr
	axIsProcessTrusted         func() bool
	axIsProcessTrustedWithOpts func(uintptr) bool
	axCreateSystemWide         func() uintptr
	axCopyAttributeValue       func(el, attr uintptr, out *uintptr) int32
	axPerformAction            func(el, action uintptr) int32
	axValueGetTypeID           func() uint64
	axValueGetValue            func(v uintptr, typ uint32, out unsafe.Pointer) bool
	cgPreflightScreenCapture   func() bool
	cgRequestScreenCapture     func() bool
	cgMainDisplayID            func() uint32
	cgDisplayBounds            func(uint32) cgRect
	cgEventCreateMouseEvent    func(src uintptr, typ uint32, at cgPoint, button uint32) uintptr
	cgEventSetIntegerField     func(ev uintptr, field uint32, v int64)
	cgEventCreateKeyboardEvent func(src uintptr, code uint16, down bool) uintptr
	cgEventSetFlags            func(ev uintptr, flags uint64)
	cgEventKeyboardSetUnicode  func(ev uintptr, n uint64, s *uint16)
	cgEventCreateScrollWheel2  func(src uintptr, units, wheels uint32, w1, w2, w3 int32) uintptr
	cgEventPost                func(tap uint32, ev uintptr)

	// Constants the frameworks export as data.
	cfBooleanTrue, axTrustedPrompt, cfKeyCallBacks, cfValueCallBacks uintptr
)

var (
	loadOnce sync.Once
	loadErr  error
)

func load() error {
	loadOnce.Do(func() {
		var libs []uintptr
		for _, path := range frameworks {
			h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil {
				loadErr = fmt.Errorf("can't load %s: %w", path, err)
				return
			}
			libs = append(libs, h)
		}
		sym := func(name string) uintptr {
			for _, h := range libs {
				if p, err := purego.Dlsym(h, name); err == nil && p != 0 {
					return p
				}
			}
			if loadErr == nil {
				loadErr = fmt.Errorf("macOS has no %s", name)
			}
			return 0
		}
		fn := func(ptr any, name string) {
			if p := sym(name); p != 0 {
				purego.RegisterFunc(ptr, p)
			}
		}
		// data reads a pointer-sized constant the framework exports.
		data := func(name string) uintptr {
			p := sym(name)
			if p == 0 {
				return 0
			}
			return **(**uintptr)(unsafe.Pointer(&p))
		}
		fn(&cfRelease, "CFRelease")
		fn(&cfRetain, "CFRetain")
		fn(&cfGetTypeID, "CFGetTypeID")
		fn(&cfStringGetTypeID, "CFStringGetTypeID")
		fn(&cfArrayGetTypeID, "CFArrayGetTypeID")
		fn(&cfStringCreateWithCString, "CFStringCreateWithCString")
		fn(&cfStringGetLength, "CFStringGetLength")
		fn(&cfStringGetCString, "CFStringGetCString")
		fn(&cfArrayGetCount, "CFArrayGetCount")
		fn(&cfArrayGetValueAtIndex, "CFArrayGetValueAtIndex")
		fn(&cfDictionaryCreate, "CFDictionaryCreate")
		fn(&axIsProcessTrusted, "AXIsProcessTrusted")
		fn(&axIsProcessTrustedWithOpts, "AXIsProcessTrustedWithOptions")
		fn(&axCreateSystemWide, "AXUIElementCreateSystemWide")
		fn(&axCopyAttributeValue, "AXUIElementCopyAttributeValue")
		fn(&axPerformAction, "AXUIElementPerformAction")
		fn(&axValueGetTypeID, "AXValueGetTypeID")
		fn(&axValueGetValue, "AXValueGetValue")
		fn(&cgPreflightScreenCapture, "CGPreflightScreenCaptureAccess")
		fn(&cgRequestScreenCapture, "CGRequestScreenCaptureAccess")
		fn(&cgMainDisplayID, "CGMainDisplayID")
		fn(&cgDisplayBounds, "CGDisplayBounds")
		fn(&cgEventCreateMouseEvent, "CGEventCreateMouseEvent")
		fn(&cgEventSetIntegerField, "CGEventSetIntegerValueField")
		fn(&cgEventCreateKeyboardEvent, "CGEventCreateKeyboardEvent")
		fn(&cgEventSetFlags, "CGEventSetFlags")
		fn(&cgEventKeyboardSetUnicode, "CGEventKeyboardSetUnicodeString")
		fn(&cgEventCreateScrollWheel2, "CGEventCreateScrollWheelEvent2")
		fn(&cgEventPost, "CGEventPost")
		cfBooleanTrue = data("kCFBooleanTrue")
		axTrustedPrompt = data("kAXTrustedCheckOptionPrompt")
		cfKeyCallBacks = sym("kCFTypeDictionaryKeyCallBacks")
		cfValueCallBacks = sym("kCFTypeDictionaryValueCallBacks")
	})
	return loadErr
}

// NewDriver is the Mac's own input and Accessibility, or a driver that says why it can't be.
func NewDriver() Driver {
	if err := load(); err != nil {
		return broken{err}
	}
	return &mac{}
}

type broken struct{ err error }

func (b broken) Access() Access                 { return Access{} }
func (b broken) Ask(Access)                     {}
func (b broken) Screen() (Size, error)          { return Size{}, b.err }
func (b broken) Capture(Size) ([]byte, error)   { return nil, b.err }
func (b broken) Move(Point) error               { return b.err }
func (b broken) Click(Point, string, int) error { return b.err }
func (b broken) Drag(Point, Point) error        { return b.err }
func (b broken) Scroll(Point, int, int) error   { return b.err }
func (b broken) Type(string) error              { return b.err }
func (b broken) Key(Chord) error                { return b.err }
func (b broken) Elements() ([]Element, error)   { return nil, b.err }
func (b broken) Press(int) error                { return b.err }
func (b broken) Open(string) error              { return b.err }

type mac struct {
	mu   sync.Mutex
	kept []uintptr // the AXUIElements of the last Elements, retained until the next
}

// cfstr is a CFString the caller releases.
func cfstr(s string) uintptr { return cfStringCreateWithCString(0, s, utf8Encoding) }

func goString(s uintptr) string {
	if s == 0 || cfGetTypeID(s) != cfStringGetTypeID() {
		return ""
	}
	n := cfStringGetLength(s)*4 + 1
	buf := make([]byte, n)
	if !cfStringGetCString(s, &buf[0], n, utf8Encoding) {
		return ""
	}
	for i, c := range buf {
		if c == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}

// attr is an element's attribute value, which the caller releases; 0 when it has none.
func attr(el uintptr, name string) uintptr {
	key := cfstr(name)
	defer cfRelease(key)
	var v uintptr
	if axCopyAttributeValue(el, key, &v) != 0 {
		return 0
	}
	return v
}

func attrString(el uintptr, name string) string {
	v := attr(el, name)
	if v == 0 {
		return ""
	}
	defer cfRelease(v)
	return goString(v)
}

func attrPoint(el uintptr, name string, typ uint32, out unsafe.Pointer) bool {
	v := attr(el, name)
	if v == 0 {
		return false
	}
	defer cfRelease(v)
	return cfGetTypeID(v) == axValueGetTypeID() && axValueGetValue(v, typ, out)
}

func (m *mac) Access() Access {
	return Access{Accessibility: axIsProcessTrusted(), ScreenRecording: cgPreflightScreenCapture()}
}

// Ask shows macOS's own prompts for what want names: Accessibility's puts the app in its list (off)
// and offers to open System Settings; screen recording's does the same for its own list.
func (m *mac) Ask(want Access) {
	if want.Accessibility && !axIsProcessTrusted() && axTrustedPrompt != 0 && cfBooleanTrue != 0 {
		keys, values := []uintptr{axTrustedPrompt}, []uintptr{cfBooleanTrue}
		opts := cfDictionaryCreate(0, &keys[0], &values[0], 1, cfKeyCallBacks, cfValueCallBacks)
		axIsProcessTrustedWithOpts(opts)
		cfRelease(opts)
	}
	if want.ScreenRecording && !cgPreflightScreenCapture() {
		cgRequestScreenCapture()
	}
}

func (m *mac) Screen() (Size, error) {
	r := cgDisplayBounds(cgMainDisplayID())
	if r.Size.W <= 0 || r.Size.H <= 0 {
		return Size{}, errors.New("can't find the main display")
	}
	return Size{r.Size.W, r.Size.H}, nil
}

// Capture uses macOS's own screencapture, then sips to shrink it from the display's pixels.
func (m *mac) Capture(size Size) ([]byte, error) {
	f, err := os.CreateTemp("", "office-hands-*.png")
	if err != nil {
		return nil, err
	}
	path := f.Name()
	f.Close()
	defer os.Remove(path)
	if out, err := exec.Command("/usr/sbin/screencapture", "-x", "-m", "-t", "png", path).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("screencapture: %v %s", err, out)
	}
	w, h := strconv.Itoa(int(size.W)), strconv.Itoa(int(size.H))
	if out, err := exec.Command("/usr/bin/sips", "-z", h, w, path).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("sips: %v %s", err, out)
	}
	return os.ReadFile(path)
}

func post(ev uintptr) error {
	if ev == 0 {
		return errors.New("macOS wouldn't make the event")
	}
	cgEventPost(hidTap, ev)
	cfRelease(ev)
	return nil
}

func mouse(typ uint32, p Point, button uint32, clicks int64) error {
	ev := cgEventCreateMouseEvent(0, typ, cgPoint{p.X, p.Y}, button)
	if ev != 0 && clicks > 0 {
		cgEventSetIntegerField(ev, fieldClickStat, clicks)
	}
	return post(ev)
}

func (m *mac) Move(p Point) error { return mouse(evMouseMoved, p, buttonLeft, 0) }

func (m *mac) Click(p Point, button string, count int) error {
	down, up, b := uint32(evLeftDown), uint32(evLeftUp), uint32(buttonLeft)
	if button == "right" {
		down, up, b = evRightDown, evRightUp, buttonRight
	}
	if err := m.Move(p); err != nil {
		return err
	}
	time.Sleep(15 * time.Millisecond)
	for i := 1; i <= count; i++ {
		if err := mouse(down, p, b, int64(i)); err != nil {
			return err
		}
		if err := mouse(up, p, b, int64(i)); err != nil {
			return err
		}
		time.Sleep(30 * time.Millisecond)
	}
	return nil
}

func (m *mac) Drag(from, to Point) error {
	if err := m.Move(from); err != nil {
		return err
	}
	if err := mouse(evLeftDown, from, buttonLeft, 1); err != nil {
		return err
	}
	const steps = 12
	for i := 1; i <= steps; i++ {
		time.Sleep(12 * time.Millisecond)
		k := float64(i) / steps
		if err := mouse(evLeftDragged, Point{from.X + (to.X-from.X)*k, from.Y + (to.Y-from.Y)*k}, buttonLeft, 0); err != nil {
			return err
		}
	}
	return mouse(evLeftUp, to, buttonLeft, 1)
}

func (m *mac) Scroll(p Point, dy, dx int) error {
	if err := m.Move(p); err != nil {
		return err
	}
	// The wheel counts up as positive; the tool counts down as positive.
	return post(cgEventCreateScrollWheel2(0, scrollLines, 2, int32(-dy), int32(-dx), 0))
}

func (m *mac) key(c Chord, down bool) error {
	ev := cgEventCreateKeyboardEvent(0, c.Code, down)
	if ev != 0 {
		cgEventSetFlags(ev, c.Flags)
	}
	return post(ev)
}

func (m *mac) Key(c Chord) error {
	if err := m.key(c, true); err != nil {
		return err
	}
	time.Sleep(8 * time.Millisecond)
	return m.key(c, false)
}

// Type sends the text as Unicode, a few characters an event (macOS takes up to 20), so any language
// types without a keyboard layout; newlines and tabs are their keys.
func (m *mac) Type(text string) error {
	var run []uint16
	flush := func() error {
		for len(run) > 0 {
			n := min(len(run), 16)
			for _, down := range []bool{true, false} {
				ev := cgEventCreateKeyboardEvent(0, 0, down)
				if ev != 0 {
					cgEventSetFlags(ev, 0)
					cgEventKeyboardSetUnicode(ev, uint64(n), &run[0])
				}
				if err := post(ev); err != nil {
					return err
				}
			}
			run = run[n:]
			time.Sleep(6 * time.Millisecond)
		}
		run = nil
		return nil
	}
	for _, r := range text {
		if r == '\n' || r == '\t' || r == '\r' {
			if err := flush(); err != nil {
				return err
			}
			if r == '\r' {
				continue
			}
			name := map[rune]string{'\n': "enter", '\t': "tab"}[r]
			if err := m.Key(Chord{Code: keyCodes[name]}); err != nil {
				return err
			}
			continue
		}
		run = append(run, utf16.Encode([]rune{r})...)
	}
	return flush()
}

var pressable = map[string]bool{
	"AXButton": true, "AXLink": true, "AXCheckBox": true, "AXRadioButton": true, "AXPopUpButton": true,
	"AXMenuButton": true, "AXTextField": true, "AXTextArea": true, "AXComboBox": true, "AXMenuItem": true,
	"AXSlider": true, "AXDisclosureTriangle": true, "AXSearchField": true, "AXTab": true,
}

const (
	maxElements = 150
	maxDepth    = 30
)

// Elements walks the front window, as Opensky's controls/mac.js does, and keeps what can be pressed.
func (m *mac) Elements() ([]Element, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, el := range m.kept {
		cfRelease(el)
	}
	m.kept = nil
	sys := axCreateSystemWide()
	if sys == 0 {
		return nil, errors.New("can't reach Accessibility")
	}
	defer cfRelease(sys)
	app := attr(sys, "AXFocusedApplication")
	if app == 0 {
		return nil, errors.New("no app is in front, or Accessibility isn't allowed")
	}
	defer cfRelease(app)
	win := attr(app, "AXFocusedWindow")
	if win == 0 {
		win = attr(app, "AXMainWindow")
	}
	if win == 0 {
		return nil, errors.New("the front app has no window")
	}
	defer cfRelease(win)
	var out []Element
	var walk func(el uintptr, depth int)
	walk = func(el uintptr, depth int) {
		if len(out) >= maxElements || depth > maxDepth {
			return
		}
		role := attrString(el, "AXRole")
		if pressable[role] {
			var at cgPoint
			var size cgSize
			if attrPoint(el, "AXPosition", axPointType, unsafe.Pointer(&at)) &&
				attrPoint(el, "AXSize", axSizeType, unsafe.Pointer(&size)) && size.W > 1 && size.H > 1 {
				name := ""
				for _, a := range []string{"AXTitle", "AXDescription", "AXValue", "AXHelp", "AXPlaceholderValue"} {
					if name = attrString(el, a); name != "" {
						break
					}
				}
				if len([]rune(name)) > 80 {
					name = string([]rune(name)[:80]) + "…"
				}
				m.kept = append(m.kept, cfRetain(el))
				out = append(out, Element{Role: role, Name: name, At: Point{at.X, at.Y}, Size: Size{size.W, size.H}})
			}
		}
		kids := attr(el, "AXChildren")
		if kids == 0 {
			return
		}
		defer cfRelease(kids)
		if cfGetTypeID(kids) != cfArrayGetTypeID() {
			return
		}
		for i, n := int64(0), cfArrayGetCount(kids); i < n && len(out) < maxElements; i++ {
			walk(cfArrayGetValueAtIndex(kids, i), depth+1)
		}
	}
	walk(win, 0)
	return out, nil
}

// Press asks the control to press itself; when it won't, it's clicked in its middle.
func (m *mac) Press(i int) error {
	m.mu.Lock()
	if i < 0 || i >= len(m.kept) {
		m.mu.Unlock()
		return errors.New("that control is gone: call elements again")
	}
	el := m.kept[i]
	action := cfstr("AXPress")
	rc := axPerformAction(el, action)
	cfRelease(action)
	var at cgPoint
	var size cgSize
	ok := rc != 0 && attrPoint(el, "AXPosition", axPointType, unsafe.Pointer(&at)) && attrPoint(el, "AXSize", axSizeType, unsafe.Pointer(&size))
	m.mu.Unlock()
	if rc == 0 {
		return nil
	}
	if !ok {
		return fmt.Errorf("the control wouldn't press (error %d) and has no place to click", rc)
	}
	return m.Click(Point{at.X + size.W/2, at.Y + size.H/2}, "left", 1)
}

func (m *mac) Open(app string) error {
	if out, err := exec.Command("/usr/bin/open", "-a", app).CombinedOutput(); err != nil {
		return fmt.Errorf("can't open %s: %s", app, out)
	}
	return nil
}
