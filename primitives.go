package tui

import (
	"strings"

	"github.com/genai-io/tui-go/ansi"
)

// TextView renders styled, word-wrapped (or single-line truncated) text with
// optional padding.
type TextView struct {
	Node
	content    string
	builder    func(*Theme) string
	padX       int
	padY       int
	singleLine bool
}

// Text creates a static TextView.
func Text(content string) *TextView {
	return &TextView{content: content}
}

// ThemedText creates a TextView whose styled content is generated from the
// active Theme on render so theme switches re-color it automatically.
func ThemedText(builder func(*Theme) string) *TextView {
	return &TextView{builder: builder}
}

// Pad configures horizontal and vertical padding in cells/rows.
func (t *TextView) Pad(x, y int) *TextView {
	t.padX = max(0, x)
	t.padY = max(0, y)
	t.Changed()
	return t
}

// SingleLine switches the TextView to single-line ellipsis truncation instead
// of word wrapping.
func (t *TextView) SingleLine() *TextView {
	t.singleLine = true
	t.Changed()
	return t
}

// Set replaces the text content and marks the node changed.
func (t *TextView) Set(s string) {
	if t.content == s && t.builder == nil {
		return
	}
	t.content = s
	t.builder = nil
	t.Changed()
}

// SetBuilder replaces the theme-aware text builder and marks the node changed.
func (t *TextView) SetBuilder(fn func(*Theme) string) {
	t.builder = fn
	t.Changed()
}

func (t *TextView) Render(ctx RenderContext, width int) []string {
	return t.Cache(ctx, width, func(w int) []string {
		raw := t.content
		if t.builder != nil {
			raw = t.builder(ctx.ThemeOrDefault())
		}
		innerW := max(1, w-2*t.padX)
		pad := ""
		if t.padX > 0 {
			pad = strings.Repeat(" ", t.padX)
		}
		if t.singleLine {
			if nl := strings.IndexByte(raw, '\n'); nl >= 0 {
				raw = raw[:nl]
			}
			line := pad + ansi.Truncate(raw, innerW, "…")
			if t.padY == 0 {
				return []string{line}
			}
			out := make([]string, 0, 1+2*t.padY)
			for i := 0; i < t.padY; i++ {
				out = append(out, "")
			}
			out = append(out, line)
			for i := 0; i < t.padY; i++ {
				out = append(out, "")
			}
			return out
		}
		wrapped := ansi.Wrap(raw, innerW)
		if t.padX == 0 && t.padY == 0 {
			return wrapped
		}
		out := make([]string, 0, len(wrapped)+2*t.padY)
		for i := 0; i < t.padY; i++ {
			out = append(out, "")
		}
		for _, line := range wrapped {
			out = append(out, pad+line)
		}
		for i := 0; i < t.padY; i++ {
			out = append(out, "")
		}
		return out
	})
}

// SpacerView emits N empty lines.
type SpacerView struct {
	Node
	lines int
}

// Spacer creates a SpacerView of n blank lines.
func Spacer(lines int) *SpacerView {
	return &SpacerView{lines: max(0, lines)}
}

func (s *SpacerView) Render(ctx RenderContext, width int) []string {
	return s.Cache(ctx, width, func(_ int) []string {
		return make([]string, s.lines)
	})
}

// RuleView draws a full-width horizontal divider line.
type RuleView struct {
	Node
	char string
}

// Rule creates a horizontal divider line ("─").
func Rule() *RuleView { return &RuleView{char: "─"} }

// Char overrides the repeated rune/string used to draw the rule.
func (r *RuleView) Char(ch string) *RuleView {
	r.char = ch
	r.Changed()
	return r
}

func (r *RuleView) Render(ctx RenderContext, width int) []string {
	return r.Cache(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		ch := r.char
		if ch == "" {
			ch = "─"
		}
		return []string{th.Fg(th.Border, strings.Repeat(ch, max(1, w)))}
	})
}

// BorderStyle selects a BoxView's frame border style.
type BorderStyle uint8

const (
	BorderRounded BorderStyle = iota
	BorderSingle
	BorderNone
)

// BoxOptions configures a BoxView container.
type BoxOptions struct {
	Title  string
	Border BorderStyle
	PadX   int
	PadY   int
}

// BoxView frames a single child component with optional border, title, and
// padding, forwarding focus, key, paste, and mouse events to the inner child.
type BoxView struct {
	child   Component
	title   string
	border  BorderStyle
	padX    int
	padY    int
	focused bool
}

// Box wraps child in a styled BoxView.
func Box(child Component, opts BoxOptions) *BoxView {
	return &BoxView{
		child:  child,
		title:  opts.Title,
		border: opts.Border,
		padX:   max(0, opts.PadX),
		padY:   max(0, opts.PadY),
	}
}

func (b *BoxView) SetTitle(title string) { b.title = title }
func (b *BoxView) Children() []Component { return []Component{b.child} }
func (b *BoxView) Focused() bool         { return b.focused }

func (b *BoxView) SetFocused(focused bool) {
	b.focused = focused
	if f, ok := b.child.(Focusable); ok {
		f.SetFocused(focused)
	}
}

func (b *BoxView) HandleKey(e KeyEvent) bool {
	if kh, ok := b.child.(KeyHandler); ok {
		return kh.HandleKey(e)
	}
	return false
}

func (b *BoxView) HandlePaste(e PasteEvent) bool {
	if ph, ok := b.child.(PasteHandler); ok {
		return ph.HandlePaste(e)
	}
	return false
}

func (b *BoxView) HandleMouse(e MouseEvent) MouseResult {
	if mh, ok := b.child.(MouseHandler); ok {
		insetX := b.padX
		insetY := b.padY
		if b.border != BorderNone {
			insetX++
			insetY++
		}
		local := e
		local.X -= insetX
		local.Y -= insetY
		local.Width = max(0, e.Width-2*insetX)
		local.Height = max(0, e.Height-2*insetY)
		return mh.HandleMouse(local)
	}
	return MouseResult{}
}

func (b *BoxView) Render(ctx RenderContext, width int) []string {
	th := ctx.ThemeOrDefault()
	hasBorder := b.border != BorderNone && width >= 4
	borderCols := 0
	if hasBorder {
		borderCols = 2
	}
	innerW := max(1, width-borderCols-2*b.padX)
	var childRows []string
	if b.child != nil {
		childRows = b.child.Render(ctx, innerW)
	}

	tl, tr, bl, br, hz, vt := "╭", "╮", "╰", "╯", "─", "│"
	if b.border == BorderSingle {
		tl, tr, bl, br, hz, vt = "┌", "┐", "└", "┘", "─", "│"
	}

	borderColor := th.Border
	if b.focused {
		borderColor = th.BorderFocus
	}
	paintBorder := func(s string) string { return th.Fg(borderColor, s) }

	pad := strings.Repeat(" ", b.padX)
	contentSpan := max(0, width-borderCols)
	out := make([]string, 0, len(childRows)+2*b.padY+2)

	if hasBorder {
		if b.title != "" && contentSpan >= 4 {
			titleText := ansi.Truncate(" "+b.title+" ", contentSpan-2, "…")
			titleW := ansi.Width(titleText)
			rightBar := max(0, contentSpan-1-titleW)
			top := paintBorder(tl+hz) + th.Style().Fg(th.TextBright).Bold().Render(titleText) + paintBorder(strings.Repeat(hz, rightBar)+tr)
			out = append(out, top)
		} else {
			out = append(out, paintBorder(tl+strings.Repeat(hz, contentSpan)+tr))
		}
	}

	emitBodyRow := func(row string) {
		padded := ansi.PadRight(pad+row, contentSpan)
		if hasBorder {
			out = append(out, paintBorder(vt)+padded+ansi.SegmentReset+paintBorder(vt))
		} else {
			out = append(out, padded)
		}
	}

	for i := 0; i < b.padY; i++ {
		emitBodyRow("")
	}
	for _, l := range childRows {
		emitBodyRow(l)
	}
	for i := 0; i < b.padY; i++ {
		emitBodyRow("")
	}

	if hasBorder {
		out = append(out, paintBorder(bl+strings.Repeat(hz, contentSpan)+br))
	}
	return out
}
