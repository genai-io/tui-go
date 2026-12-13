// Package widget provides standard, reusable TUI components built on top of
// package tui: Text, TruncatedText, Spacer, Rule, Box, Editor, SelectList,
// StatusBar, and Spinner.
package widget

import (
	"strings"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/theme"
)

// Text renders styled, word-wrapped text with optional horizontal/vertical padding.
// When created via NewThemedText, its content is built from the active Theme on
// render so theme switches re-color it automatically.
type Text struct {
	tui.RenderCache
	content string
	builder func(*theme.Theme) string
	padX    int
	padY    int
}

// NewText creates a static Text component.
func NewText(content string, padX, padY int) *Text {
	return &Text{content: content, padX: max(0, padX), padY: max(0, padY)}
}

// NewThemedText creates a Text component whose styled content is generated from
// the active Theme on render.
func NewThemedText(builder func(*theme.Theme) string, padX, padY int) *Text {
	return &Text{builder: builder, padX: max(0, padX), padY: max(0, padY)}
}

func (t *Text) SetText(s string) {
	if t.content == s && t.builder == nil {
		return
	}
	t.content = s
	t.builder = nil
	t.Invalidate()
}

func (t *Text) Render(ctx tui.RenderContext, width int) tui.Lines {
	return t.Cached(ctx, width, func(w int) []string {
		raw := t.content
		if t.builder != nil {
			raw = t.builder(ctx.ThemeOrDefault())
		}
		innerW := max(1, w-2*t.padX)
		wrapped := ansi.Wrap(raw, innerW)
		pad := strings.Repeat(" ", t.padX)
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

// TruncatedText renders a single line truncated cleanly to fit width.
type TruncatedText struct {
	tui.RenderCache
	content string
	builder func(*theme.Theme) string
	padX    int
}

func NewTruncatedText(content string, padX int) *TruncatedText {
	return &TruncatedText{content: content, padX: max(0, padX)}
}

func NewThemedTruncatedText(builder func(*theme.Theme) string, padX int) *TruncatedText {
	return &TruncatedText{builder: builder, padX: max(0, padX)}
}

func (t *TruncatedText) SetText(s string) {
	t.content = s
	t.builder = nil
	t.Invalidate()
}

func (t *TruncatedText) Render(ctx tui.RenderContext, width int) tui.Lines {
	return t.Cached(ctx, width, func(w int) []string {
		raw := t.content
		if t.builder != nil {
			raw = t.builder(ctx.ThemeOrDefault())
		}
		if nl := strings.IndexByte(raw, '\n'); nl >= 0 {
			raw = raw[:nl]
		}
		innerW := max(1, w-2*t.padX)
		return []string{strings.Repeat(" ", t.padX) + ansi.Truncate(raw, innerW, "…")}
	})
}

// Spacer emits N empty lines.
type Spacer struct {
	tui.RenderCache
	lines int
}

func NewSpacer(lines int) *Spacer {
	return &Spacer{lines: max(0, lines)}
}

func (s *Spacer) Render(ctx tui.RenderContext, width int) tui.Lines {
	return s.Cached(ctx, width, func(_ int) []string {
		return make([]string, s.lines)
	})
}

// Rule draws a full-width horizontal divider line.
type Rule struct {
	tui.RenderCache
	char string
}

func NewRule() *Rule { return &Rule{char: "─"} }

func (r *Rule) Render(ctx tui.RenderContext, width int) tui.Lines {
	return r.Cached(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		ch := r.char
		if ch == "" {
			ch = "─"
		}
		return []string{th.Fg(th.Border, strings.Repeat(ch, max(1, w)))}
	})
}
