package theme

import (
	"strings"
	"testing"
)

func TestStyleRenderAndNeutral256(t *testing.T) {
	dark := DefaultDark()
	s := dark.Style().Fg(dark.Accent).Bold().Render("hi")
	if !strings.HasPrefix(s, "\x1b[1;38;2;") || !strings.HasSuffix(s, "\x1b[0m") {
		t.Fatalf("unexpected truecolor output: %q", s)
	}

	// Slate gray should map into the grayscale ramp (232..255), not blue cube.
	c := Hex("#64748B")
	idx := rgbToANSI256(c.R, c.G, c.B)
	if idx < 232 || idx > 255 {
		t.Fatalf("expected grayscale 256 index for slate #64748B, got %d", idx)
	}
}
