package ansi

import (
	"strings"
	"testing"
)

func TestCUFWidthSliceCompositeHighlightExtract(t *testing.T) {
	line := "\x1b[13C/workspace/genai-io/san"
	if got := Width(line); got != 13+len("/workspace/genai-io/san") {
		t.Fatalf("Width = %d, want %d", got, 13+len("/workspace/genai-io/san"))
	}

	// Non-ASCII + CUF fallback path.
	cjk := "\x1b[5C你好"
	if got := Width(cjk); got != 9 {
		t.Fatalf("CJK+CUF Width = %d, want 9", got)
	}

	// Slice within CUF region.
	if got := Slice(line, 0, 10); got != "\x1b[10C" {
		t.Fatalf("Slice(0, 10) = %q, want %q", got, "\x1b[10C")
	}
	if got := Slice(line, 10, 18); got != "\x1b[3C/work" {
		t.Fatalf("Slice(10, 18) = %q, want %q", got, "\x1b[3C/work")
	}
	if got := Slice(line, 19, 80); got != "pace/genai-io/san" {
		t.Fatalf("Slice(19, 80) = %q, want %q", got, "pace/genai-io/san")
	}

	// Composite overlay starting inside CUF region (col 10, width 9).
	comp := Composite(line, "[overlay]", 10, 9, 80)
	if got := Width(comp); got != 80 {
		t.Fatalf("Composite Width = %d, want 80", got)
	}
	if !strings.HasPrefix(comp, "\x1b[10C") {
		t.Fatalf("Composite should start with \\x1b[10C so overlay lands at col 10, got %q", comp)
	}

	// ExtractRange aligns to visual columns.
	if got := ExtractRange(line, 0, 13); got != "" {
		t.Fatalf("ExtractRange(0, 13) = %q, want empty", got)
	}
	if got := ExtractRange(line, 13, 23); got != "/workspace" {
		t.Fatalf("ExtractRange(13, 23) = %q, want %q", got, "/workspace")
	}

	// Highlight skips CUF and highlights visual columns 13..23.
	hl := Highlight(line, 13, 23, "\x1b[7m")
	if !strings.HasPrefix(hl, "\x1b[13C") {
		t.Fatalf("Highlight should preserve leading CUF, got %q", hl)
	}
	if !strings.Contains(hl, "\x1b[7m/workspace\x1b[0m") {
		t.Fatalf("Highlight did not wrap visual range: %q", hl)
	}
}
