package ansi

import (
	"strings"
	"testing"
)

func TestWidthAndMarkers(t *testing.T) {
	s := "\x1b[32m你好\x1b[0m" + CursorMarker + RenderFakeCursor("a")
	if got := Width(s); got != 5 {
		t.Fatalf("Width = %d, want 5", got)
	}
}

func TestCompositeASCIIAndCJK(t *testing.T) {
	// Base line has 10 columns of CJK (5 double-width runes).
	base := "一二三四五"
	overlay := "\x1b[31m[OK]\x1b[0m"
	// Splice a 4-col overlay at col 3 (splitting "二" which occupies cols 2..3).
	got := Composite(base, overlay, 3, 4, 10)
	if w := Width(got); w != 10 {
		t.Fatalf("Composite width = %d, want 10; stripped=%q", w, Strip(got))
	}
	plain := Strip(got)
	if !strings.Contains(plain, "[OK]") {
		t.Fatalf("overlay missing from %q", plain)
	}
	// Left side should keep "一" (2 cols) + 1 space padding where "二" was split,
	// overlay "[OK]" occupies cols 3..6, col 7 is right half of split "四" -> " ",
	// and cols 8..9 keep "五" in its original column!
	if plain != "一 [OK] 五" {
		t.Fatalf("unexpected composite result: %q, want %q", plain, "一 [OK] 五")
	}
}

func TestExtractCursorAndResolveFakeCursor(t *testing.T) {
	lines := []string{
		"header",
		"你好" + CursorMarker + RenderFakeCursor("世") + "界",
	}
	resolvedHW := ResolveFakeCursors(lines, true)
	if strings.Contains(resolvedHW[1], "\x1b[7m") {
		t.Fatalf("hardware cursor should suppress fake reverse video: %q", resolvedHW[1])
	}
	resolvedFake := ResolveFakeCursors(lines, false)
	if !strings.Contains(resolvedFake[1], "\x1b[7m世\x1b[27m") {
		t.Fatalf("expected reverse video fake cursor, got %q", resolvedFake[1])
	}

	clean, pos := ExtractCursor(resolvedHW, 2)
	if pos == nil || pos.Row != 1 || pos.Col != 4 {
		t.Fatalf("cursor pos = %+v, want {Row:1 Col:4}", pos)
	}
	if strings.Contains(clean[1], CursorMarker) {
		t.Fatalf("cursor marker was not stripped: %q", clean[1])
	}
}

func TestWrapPreservesWidth(t *testing.T) {
	text := "\x1b[36mhello world 你好世界 testing wrap\x1b[0m"
	lines := Wrap(text, 10)
	if len(lines) < 3 {
		t.Fatalf("expected multiple wrapped lines, got %d: %v", len(lines), lines)
	}
	for i, l := range lines {
		if w := Width(l); w > 10 {
			t.Fatalf("line %d width %d > 10: %q", i, w, l)
		}
	}
}

func TestHighlightAndOSC52(t *testing.T) {
	line := "\x1b[32m你好world\x1b[0m"
	hl := Highlight(line, 2, 6, "\x1b[7m")
	if got := Width(hl); got != 9 {
		t.Fatalf("Highlight width = %d, want 9; stripped=%q", got, Strip(hl))
	}
	if got := Strip(hl); got != "你好world" {
		t.Fatalf("Highlight text = %q, want %q", got, "你好world")
	}
	if !strings.Contains(hl, "\x1b[7m好wo") {
		t.Fatalf("expected highlighted span in %q", hl)
	}
	seq := OSC52("abc")
	if seq != "\x1b]52;c;YWJj\x07" {
		t.Fatalf("OSC52 = %q", seq)
	}
}
