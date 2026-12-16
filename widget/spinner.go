// Package widget provides interactive, high-value Agent CLI components built on
// top of package tui: Editor, Markdown, Select, StatusBar, Spinner, and Image.
package widget

import (
	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
)

var defaultSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// Spinner renders an animated single-line activity indicator.
type Spinner struct {
	tui.Node
	frames []string
	index  int
	label  string
}

func NewSpinner(label string) *Spinner {
	return &Spinner{
		frames: defaultSpinnerFrames,
		label:  label,
	}
}

func (s *Spinner) SetLabel(label string) {
	if s.label == label {
		return
	}
	s.label = label
	s.Changed()
}

func (s *Spinner) Tick() {
	s.index = (s.index + 1) % len(s.frames)
	s.Changed()
}

func (s *Spinner) Render(ctx tui.RenderContext, width int) []string {
	return s.Cache(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		glyph := th.Fg(th.Accent, s.frames[s.index])
		if s.label == "" {
			return []string{glyph}
		}
		return []string{ansi.Truncate(glyph+" "+th.Fg(th.Muted, s.label), w, "…")}
	})
}
