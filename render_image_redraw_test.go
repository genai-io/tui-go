package tui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/genai-io/tui-go/term"
)

type staticLinesComponent struct {
	Node
	lines []string
}

func (c *staticLinesComponent) Render(_ RenderContext, _ int) []string {
	return c.lines
}

type captureTerminal struct {
	term.Terminal
	buf  bytes.Buffer
	size term.Size
}

func (c *captureTerminal) Size() term.Size              { return c.size }
func (c *captureTerminal) Write(p []byte) (int, error)  { return c.buf.Write(p) }
func (c *captureTerminal) Multiplexer() bool            { return false }

func TestFullscreenPartialRedrawReemitsITerm2Anchor(t *testing.T) {
	var r fullscreenRenderer
	ct := &captureTerminal{size: term.Size{Width: 80, Height: 10}}
	comp := &staticLinesComponent{
		lines: []string{
			"",
			"",
			"\x1b[13C/old/path",
			"\x1b[2A  \x1b]1337;File=inline=1;width=8;height=3:AAAA\x07",
			"",
		},
	}

	r.render(ct, comp, nil, RenderContext{}, renderOptions{})
	ct.buf.Reset()

	// Change only row 2 (middle of the 3-row iTerm2 image).
	comp.lines = []string{
		"",
		"",
		"\x1b[13C/new/path",
		"\x1b[2A  \x1b]1337;File=inline=1;width=8;height=3:AAAA\x07",
		"",
	}
	r.render(ct, comp, nil, RenderContext{}, renderOptions{})

	out := ct.buf.String()
	if !strings.Contains(out, "/new/path") {
		t.Fatalf("expected updated middle row in output, got %q", out)
	}
	if !strings.Contains(out, "\x1b]1337;File=") {
		t.Fatalf("expected iTerm2 anchor row to be re-emitted on partial redraw of middle row, got %q", out)
	}
}

func TestFullscreenPartialRedrawReemitsKittyDirectAnchor(t *testing.T) {
	var r fullscreenRenderer
	ct := &captureTerminal{size: term.Size{Width: 80, Height: 10}}
	comp := &staticLinesComponent{
		lines: []string{
			"",
			"  \x1b_Ga=T,f=100,i=1,c=8,r=3;AAAA\x1b\\",
			"\x1b[13C/old/path",
			"",
			"",
		},
	}

	r.render(ct, comp, nil, RenderContext{}, renderOptions{})
	ct.buf.Reset()

	comp.lines = []string{
		"",
		"  \x1b_Ga=T,f=100,i=1,c=8,r=3;AAAA\x1b\\",
		"\x1b[13C/new/path",
		"",
		"",
	}
	r.render(ct, comp, nil, RenderContext{}, renderOptions{})

	out := ct.buf.String()
	pathIdx := strings.Index(out, "/new/path")
	kittyIdx := strings.Index(out, "\x1b_Ga=T")
	if pathIdx < 0 {
		t.Fatalf("expected updated middle row in output, got %q", out)
	}
	if kittyIdx < 0 {
		t.Fatalf("expected Kitty direct anchor row to be re-emitted on partial redraw of middle row, got %q", out)
	}
	if kittyIdx < pathIdx {
		t.Fatalf("expected Kitty direct anchor to be emitted after middle-row clear/update, got %q", out)
	}
}
