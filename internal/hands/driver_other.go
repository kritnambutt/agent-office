//go:build !darwin

package hands

// NewDriver is a computer the tools can't drive yet: every action says so.
func NewDriver() Driver { return none{} }

type none struct{}

func (none) Access() Access                 { return Access{} }
func (none) Ask(Access)                     {}
func (none) Screen() (Size, error)          { return Size{}, ErrUnsupported }
func (none) Capture(Size) ([]byte, error)   { return nil, ErrUnsupported }
func (none) Move(Point) error               { return ErrUnsupported }
func (none) Click(Point, string, int) error { return ErrUnsupported }
func (none) Drag(Point, Point) error        { return ErrUnsupported }
func (none) Scroll(Point, int, int) error   { return ErrUnsupported }
func (none) Type(string) error              { return ErrUnsupported }
func (none) Key(Chord) error                { return ErrUnsupported }
func (none) Elements() ([]Element, error)   { return nil, ErrUnsupported }
func (none) Press(int) error                { return ErrUnsupported }
func (none) Open(string) error              { return ErrUnsupported }
