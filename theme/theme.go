// Package theme provides immutable color themes and lightweight ANSI styling
// without relying on package-global mutable styles.
package theme

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Appearance describes the terminal's background polarity.
type Appearance uint8

const (
	AppearanceDark Appearance = iota
	AppearanceLight
)

// Profile describes the terminal's color depth.
type Profile uint8

const (
	ProfileTrueColor Profile = iota
	ProfileANSI256
	ProfileANSI16
	ProfileNone
)

// Color represents an RGB color or the terminal default (Set == false).
type Color struct {
	R, G, B uint8
	Set     bool
}

// DefaultColor uses the terminal's own foreground or background color.
var DefaultColor = Color{}

// Hex parses a "#RRGGBB" or "RRGGBB" string into a Color.
func Hex(hex string) Color {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return DefaultColor
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return DefaultColor
	}
	return Color{
		R:   uint8(v >> 16),
		G:   uint8(v >> 8),
		B:   uint8(v),
		Set: true,
	}
}

// ANSI returns the SGR sequence fragment for this color as foreground or background.
func (c Color) ANSI(fg bool, profile Profile) string {
	if !c.Set || profile == ProfileNone {
		return ""
	}
	switch profile {
	case ProfileTrueColor:
		if fg {
			return fmt.Sprintf("38;2;%d;%d;%d", c.R, c.G, c.B)
		}
		return fmt.Sprintf("48;2;%d;%d;%d", c.R, c.G, c.B)
	case ProfileANSI256:
		idx := rgbToANSI256(c.R, c.G, c.B)
		if fg {
			return fmt.Sprintf("38;5;%d", idx)
		}
		return fmt.Sprintf("48;5;%d", idx)
	case ProfileANSI16:
		idx := rgbToANSI16(c.R, c.G, c.B, fg)
		return strconv.Itoa(idx)
	default:
		return ""
	}
}

// Theme is an immutable snapshot of semantic colors. Swapping to a new Theme
// with a higher Rev invalidates cached component renders cleanly.
type Theme struct {
	Name       string
	Appearance Appearance
	Profile    Profile
	Rev        uint64

	Text           Color
	TextBright     Color
	Muted          Color
	Dim            Color
	Accent         Color
	Focus          Color
	Success        Color
	Warning        Color
	Error          Color
	Border         Color
	BorderFocus    Color
	SurfaceBg      Color
	SelectionBg    Color
	SelectionFg    Color
	ScrollbarTrack Color
	ScrollbarThumb Color
}

// WithProfile returns a copy of the theme with the given color profile and a
// bumped revision.
func (t *Theme) WithProfile(p Profile) *Theme {
	cp := *t
	cp.Profile = p
	cp.Rev++
	return &cp
}

// WithRev returns a shallow copy with an explicit revision number.
func (t *Theme) WithRev(rev uint64) *Theme {
	cp := *t
	cp.Rev = rev
	return &cp
}

// DefaultDark returns the built-in dark palette.
func DefaultDark() *Theme {
	return &Theme{
		Name:           "dark",
		Appearance:     AppearanceDark,
		Profile:        ProfileTrueColor,
		Rev:            1,
		Text:           Hex("#D8E2F0"),
		TextBright:     Hex("#F1F5F9"),
		Muted:          Hex("#94A3B8"),
		Dim:            Hex("#64748B"),
		Accent:         Hex("#80A8F1"),
		Focus:          Hex("#80A8F1"),
		Success:        Hex("#86D9A3"),
		Warning:        Hex("#E8BD70"),
		Error:          Hex("#F59B9B"),
		Border:         Hex("#334155"),
		BorderFocus:    Hex("#80A8F1"),
		SurfaceBg:      Hex("#1E293B"),
		SelectionBg:    Hex("#334E68"),
		SelectionFg:    Hex("#F8FAFC"),
		ScrollbarTrack: Hex("#334155"),
		ScrollbarThumb: Hex("#94A3B8"),
	}
}

// DefaultLight returns the built-in light palette.
func DefaultLight() *Theme {
	return &Theme{
		Name:           "light",
		Appearance:     AppearanceLight,
		Profile:        ProfileTrueColor,
		Rev:            2,
		Text:           Hex("#1F2937"),
		TextBright:     Hex("#0F172A"),
		Muted:          Hex("#64748B"),
		Dim:            Hex("#94A3B8"),
		Accent:         Hex("#2563EB"),
		Focus:          Hex("#2563EB"),
		Success:        Hex("#15803D"),
		Warning:        Hex("#B45309"),
		Error:          Hex("#B91C1C"),
		Border:         Hex("#CBD5E1"),
		BorderFocus:    Hex("#2563EB"),
		SurfaceBg:      Hex("#F1F5F9"),
		SelectionBg:    Hex("#DBEAFE"),
		SelectionFg:    Hex("#0F172A"),
		ScrollbarTrack: Hex("#E2E8F0"),
		ScrollbarThumb: Hex("#64748B"),
	}
}

// Style is a lightweight, immutable value for applying ANSI SGR attributes.
type Style struct {
	fg        Color
	bg        Color
	profile   Profile
	bold      bool
	faint     bool
	italic    bool
	underline bool
	reverse   bool
}

// Style starts a new Style bound to the theme's ColorProfile.
func (t *Theme) Style() Style {
	p := ProfileTrueColor
	if t != nil {
		p = t.Profile
	}
	return Style{profile: p}
}

func (s Style) Fg(c Color) Style   { s.fg = c; return s }
func (s Style) Bg(c Color) Style   { s.bg = c; return s }
func (s Style) Bold() Style        { s.bold = true; return s }
func (s Style) Faint() Style       { s.faint = true; return s }
func (s Style) Italic() Style      { s.italic = true; return s }
func (s Style) Underline() Style   { s.underline = true; return s }
func (s Style) Reverse() Style     { s.reverse = true; return s }

// Render wraps text in the style's SGR prefix and reset suffix.
// Multi-line strings re-apply the prefix on every line so line slicing stays safe.
func (s Style) Render(text string) string {
	if text == "" || s.profile == ProfileNone {
		return text
	}
	var codes []string
	if s.bold {
		codes = append(codes, "1")
	}
	if s.faint {
		codes = append(codes, "2")
	}
	if s.italic {
		codes = append(codes, "3")
	}
	if s.underline {
		codes = append(codes, "4")
	}
	if s.reverse {
		codes = append(codes, "7")
	}
	if fg := s.fg.ANSI(true, s.profile); fg != "" {
		codes = append(codes, fg)
	}
	if bg := s.bg.ANSI(false, s.profile); bg != "" {
		codes = append(codes, bg)
	}
	if len(codes) == 0 {
		return text
	}
	prefix := "\x1b[" + strings.Join(codes, ";") + "m"
	const suffix = "\x1b[0m"
	if !strings.Contains(text, "\n") {
		return prefix + text + suffix
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = prefix + l + suffix
	}
	return strings.Join(lines, "\n")
}

// Fg is a convenience helper on Theme for coloring a single string.
func (t *Theme) Fg(c Color, text string) string {
	return t.Style().Fg(c).Render(text)
}

// rgbToANSI256 maps an sRGB color to xterm 256-color index, keeping low-chroma
// slate neutrals on the grayscale ramp so body text does not tint blue/teal.
func rgbToANSI256(r, g, b uint8) int {
	lr, lg, lb := srgbToLinear(r), srgbToLinear(g), srgbToLinear(b)
	l := math.Cbrt(0.4122214708*lr + 0.5363325363*lg + 0.0514459929*lb)
	m := math.Cbrt(0.2119034982*lr + 0.6806995451*lg + 0.1073969566*lb)
	s := math.Cbrt(0.0883024619*lr + 0.2817188376*lg + 0.6299787005*lb)
	okL := 0.2104542553*l + 0.7936177850*m - 0.0040720468*s
	okA := 1.9779984951*l - 2.4285922050*m + 0.4505937099*s
	okB := 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
	if math.Hypot(okA, okB) < 0.055 {
		gray := linearToSRGB(okL * okL * okL)
		if gray < 8 {
			return 16
		}
		if gray > 248 {
			return 231
		}
		return 232 + int(math.Round(float64(gray-8)/247.0*23.0))
	}
	ri := int(math.Round(float64(r) / 255.0 * 5.0))
	gi := int(math.Round(float64(g) / 255.0 * 5.0))
	bi := int(math.Round(float64(b) / 255.0 * 5.0))
	return 16 + 36*ri + 6*gi + bi
}

func rgbToANSI16(r, g, b uint8, fg bool) int {
	bright := int(r)+int(g)+int(b) > 382
	code := 0
	if r > 127 {
		code |= 1
	}
	if g > 127 {
		code |= 2
	}
	if b > 127 {
		code |= 4
	}
	if fg {
		if bright {
			return 90 + code
		}
		return 30 + code
	}
	if bright {
		return 100 + code
	}
	return 40 + code
}

func srgbToLinear(v uint8) float64 {
	c := float64(v) / 255.0
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func linearToSRGB(c float64) uint8 {
	if c <= 0.0031308 {
		c *= 12.92
	} else {
		c = 1.055*math.Pow(c, 1/2.4) - 0.055
	}
	return uint8(math.Round(math.Max(0, math.Min(1, c)) * 255))
}
