package widget

import (
	"strings"
	"testing"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
)

func TestMarkdownBlocksTablesLinksAndStreamingCache(t *testing.T) {
	md := NewMarkdown(MarkdownOptions{})
	md.SetText(strings.Join([]string{
		"# Title",
		"",
		"See **bold** and [docs](https://example.com) with `code`.",
		"",
		"- first item",
		"- second item",
		"",
		"| Name | Description |",
		"| --- | --- |",
		"| tui-go | Lightweight Go TUI with width-adaptive tables |",
		"",
		"```go",
		"fmt.Println(\"hi\")",
		"```",
	}, "\n"))

	ctx := tui.RenderContext{Theme: theme.DefaultDark(), Viewport: term.Size{Width: 36, Height: 30}}
	lines := md.Render(ctx, 36)
	joined := strings.Join(lines.Items, "\n")

	// Table and every line must fit strictly inside 36 columns!
	for i, l := range lines.Items {
		if w := ansi.Width(l); w > 36 {
			t.Fatalf("line %d exceeded width 36 (w=%d): %q", i, w, ansi.Strip(l))
		}
	}

	// OSC 8 hyperlink must be embedded and queryable via ansi.LinkAt.
	foundLink := false
	for _, l := range lines.Items {
		if strings.Contains(ansi.Strip(l), "docs") {
			col := strings.Index(ansi.Strip(l), "docs")
			if url := ansi.LinkAt(l, col); url == "https://example.com" {
				foundLink = true
			}
		}
	}
	if !foundLink {
		t.Fatalf("expected OSC 8 link for 'docs' in:\n%s", joined)
	}

	// Streaming Append only re-renders the trailing block; previous blocks stay cached.
	prevEntries := len(md.blockCache)
	md.Append("\n\nTrailing paragraph")
	lines2 := md.Render(ctx, 36)
	if !strings.Contains(strings.Join(lines2.Items, "\n"), "Trailing paragraph") {
		t.Fatalf("appended paragraph missing")
	}
	if len(md.blockCache) <= prevEntries {
		t.Fatalf("expected new block cache entry for trailing block")
	}
}
