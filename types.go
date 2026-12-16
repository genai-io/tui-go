package tui

import (
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
)

// High-frequency terminal and theme types re-exported as Go type aliases so
// applications rarely need to import subpackages directly.
type (
	Event            = term.Event
	KeyEvent         = term.KeyEvent
	KeyCode          = term.KeyCode
	Modifiers        = term.Modifiers
	MouseEvent       = term.MouseEvent
	MouseButton      = term.MouseButton
	MouseType        = term.MouseType
	PasteEvent       = term.PasteEvent
	ResizeEvent      = term.ResizeEvent
	FocusEvent       = term.FocusEvent
	ColorSchemeEvent = term.ColorSchemeEvent
	Size             = term.Size

	Theme = theme.Theme
	Style = theme.Style
	Color = theme.Color
)

// Common key codes re-exported from package term.
const (
	KeyRune      = term.KeyRune
	KeyEnter     = term.KeyEnter
	KeyEscape    = term.KeyEscape
	KeyTab       = term.KeyTab
	KeyBackspace = term.KeyBackspace
	KeyDelete    = term.KeyDelete
	KeyUp        = term.KeyUp
	KeyDown      = term.KeyDown
	KeyLeft      = term.KeyLeft
	KeyRight     = term.KeyRight
	KeyHome      = term.KeyHome
	KeyEnd       = term.KeyEnd
	KeyPgUp      = term.KeyPgUp
	KeyPgDown    = term.KeyPgDown
)

// Modifier flags re-exported from package term.
const (
	ModShift = term.ModShift
	ModAlt   = term.ModAlt
	ModCtrl  = term.ModCtrl
)

// Mouse event types and buttons re-exported from package term.
const (
	MousePress   = term.MousePress
	MouseRelease = term.MouseRelease
	MouseDrag    = term.MouseDrag
	MouseMove    = term.MouseMove
	MouseWheel   = term.MouseWheel

	MouseNone   = term.MouseNone
	MouseLeft   = term.MouseLeft
	MouseMiddle = term.MouseMiddle
	MouseRight  = term.MouseRight
)

// DefaultDark returns the built-in WCAG-verified dark Theme.
func DefaultDark() *Theme { return theme.DefaultDark() }

// DefaultLight returns the built-in WCAG-verified light Theme.
func DefaultLight() *Theme { return theme.DefaultLight() }

// Hex parses a "#RRGGBB" or "#RGB" color string.
func Hex(hex string) Color { return theme.Hex(hex) }
