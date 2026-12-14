package widget

import (
	"strings"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
)

// BorderStyle selects a Box's frame border style.
type BorderStyle uint8

const (
	BorderRounded BorderStyle = iota
	BorderSingle
	BorderNone
)

// BoxOptions configures a Box container.
type BoxOptions struct {
	Title  string
	Border BorderStyle
	PadX   int
	PadY   int
}

// Box frames a single child component with optional border, title, and padding.
// Focus, key, paste, and mouse events are forwarded to the inner child so
// wrapping an Editor or SelectList preserves IME and keyboard behavior.
type Box struct {
	child   tui.Component
	title   string
	border  BorderStyle
	padX    int
	padY    int
	focused bool
}

// NewBox wraps child in a styled Box.
func NewBox(child tui.Component, opts BoxOptions) *Box {
	return &Box{
		child:  child,
		title:  opts.Title,
		border: opts.Border,
		padX:   max(0, opts.PadX),
		padY:   max(0, opts.PadY),
	}
}

func (b *Box) SetTitle(title string)     { b.title = title }
func (b *Box) Children() []tui.Component { return []tui.Component{b.child} }
func (b *Box) Focused() bool             { return b.focused }

func (b *Box) SetFocused(focused bool) {
	b.focused = focused
	if f, ok := b.child.(tui.Focusable); ok {
		f.SetFocused(focused)
	}
}

func (b *Box) HandleKey(e term.KeyEvent) tui.KeyResult {
	if kh, ok := b.child.(tui.KeyHandler); ok {
		return kh.HandleKey(e)
	}
	return tui.KeyResult{}
}

func (b *Box) HandlePaste(e term.PasteEvent) tui.KeyResult {
	if ph, ok := b.child.(tui.PasteHandler); ok {
		return ph.HandlePaste(e)
	}
	return tui.KeyResult{}
}

func (b *Box) HandleMouse(e term.MouseEvent) tui.MouseResult {
	if mh, ok := b.child.(tui.MouseHandler); ok {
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
	return tui.MouseResult{}
}

func (b *Box) Render(ctx tui.RenderContext, width int) tui.Lines {
	th := ctx.ThemeOrDefault()
	hasBorder := b.border != BorderNone && width >= 4
	borderCols := 0
	if hasBorder {
		borderCols = 2
	}
	innerW := max(1, width-borderCols-2*b.padX)
	var childLines tui.Lines
	if b.child != nil {
		childLines = b.child.Render(ctx, innerW)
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
	out := make([]string, 0, len(childLines.Rows)+2*b.padY+2)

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
	for _, l := range childLines.Rows {
		emitBodyRow(l)
	}
	for i := 0; i < b.padY; i++ {
		emitBodyRow("")
	}

	if hasBorder {
		out = append(out, paintBorder(bl+strings.Repeat(hz, contentSpan)+br))
	}

	return tui.Lines{Rows: out, Width: width, Version: childLines.Version + th.Version}
}
