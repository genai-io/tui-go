// Package term abstracts terminal I/O, input protocol decoding, and headless
// virtual terminals for testing.
package term

import (
	"os"
	"strings"
)

// Size holds terminal dimensions in character cells and, when available from
// the terminal (e.g. TIOCGWINSZ), the window's pixel dimensions.
type Size struct {
	Width       int
	Height      int
	PixelWidth  int
	PixelHeight int
}

// Terminal is the minimal I/O boundary between the TUI engine and a real or
// simulated terminal.
type Terminal interface {
	Start(onInput func([]byte), onResize func(Size)) error
	Stop() error
	Write(p []byte) (int, error)
	Size() Size
	Multiplexer() bool
}

// Event is any decoded terminal event delivered to the UI loop.
type Event interface {
	termEvent()
}

// KeyCode identifies non-character keys.
type KeyCode uint16

const (
	KeyRune KeyCode = iota
	KeyEnter
	KeyTab
	KeyBackspace
	KeyEscape
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPgUp
	KeyPgDown
	KeyDelete
	KeyInsert
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// Modifiers is a bitmask of keyboard/mouse modifiers.
type Modifiers uint8

const (
	ModShift Modifiers = 1 << iota
	ModAlt
	ModCtrl
)

func (m Modifiers) Has(flag Modifiers) bool { return m&flag != 0 }

// KeyEvent represents a decoded keyboard press.
type KeyEvent struct {
	Code KeyCode
	Rune rune
	Mod  Modifiers
}

func (KeyEvent) termEvent() {}

// String returns a human-readable canonical key name like "ctrl+p", "shift+tab", "enter", "a".
func (k KeyEvent) String() string {
	var parts []string
	if k.Mod.Has(ModCtrl) {
		parts = append(parts, "ctrl")
	}
	if k.Mod.Has(ModAlt) {
		parts = append(parts, "alt")
	}
	if k.Mod.Has(ModShift) && (k.Code != KeyRune || k.Mod.Has(ModCtrl) || k.Mod.Has(ModAlt)) {
		parts = append(parts, "shift")
	}
	var name string
	switch k.Code {
	case KeyRune:
		if k.Rune == ' ' {
			name = "space"
		} else {
			name = string(k.Rune)
		}
	case KeyEnter:
		name = "enter"
	case KeyTab:
		name = "tab"
	case KeyBackspace:
		name = "backspace"
	case KeyEscape:
		name = "esc"
	case KeyUp:
		name = "up"
	case KeyDown:
		name = "down"
	case KeyLeft:
		name = "left"
	case KeyRight:
		name = "right"
	case KeyHome:
		name = "home"
	case KeyEnd:
		name = "end"
	case KeyPgUp:
		name = "pgup"
	case KeyPgDown:
		name = "pgdn"
	case KeyDelete:
		name = "delete"
	case KeyInsert:
		name = "insert"
	default:
		if k.Code >= KeyF1 && k.Code <= KeyF12 {
			name = "f" + string(rune('0'+int(k.Code-KeyF1+1)))
		}
	}
	parts = append(parts, name)
	return strings.Join(parts, "+")
}

// PasteEvent carries bracketed-paste text.
type PasteEvent struct {
	Text string
}

func (PasteEvent) termEvent() {}

// MouseType classifies a mouse event.
type MouseType uint8

const (
	MousePress MouseType = iota
	MouseRelease
	MouseMove
	MouseDrag
	MouseWheel
)

// MouseButton identifies which mouse button triggered an event.
type MouseButton uint8

const (
	MouseNone MouseButton = iota
	MouseLeft
	MouseMiddle
	MouseRight
)

// MouseEvent is a normalized zero-based cell mouse event.
type MouseEvent struct {
	Type       MouseType
	Button     MouseButton
	X, Y       int // local coordinates when routed to a component
	ScreenX    int // absolute terminal column (0-based)
	ScreenY    int // absolute terminal row (0-based)
	Width      int // target component width
	Height     int // target component height
	Mod        Modifiers
	WheelDelta int // negative = scroll up, positive = scroll down
}

func (MouseEvent) termEvent() {}

// ResizeEvent is emitted when the terminal dimensions change.
type ResizeEvent struct {
	Size Size
}

func (ResizeEvent) termEvent() {}

// FocusEvent reports terminal window focus gain/loss (CSI I / CSI O).
type FocusEvent struct {
	Focused bool
}

func (FocusEvent) termEvent() {}

// ColorSchemeEvent reports a terminal dark/light scheme notification (Mode 2031).
type ColorSchemeEvent struct {
	Dark bool
}

func (ColorSchemeEvent) termEvent() {}

// DetectMultiplexer reports whether the process runs inside tmux, zellij, or GNU screen.
func DetectMultiplexer() bool {
	if os.Getenv("TMUX") != "" || os.Getenv("ZELLIJ") != "" || os.Getenv("STY") != "" {
		return true
	}
	t := strings.ToLower(os.Getenv("TERM"))
	return strings.HasPrefix(t, "tmux") || strings.HasPrefix(t, "screen")
}
