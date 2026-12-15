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
	joined := strings.Join(lines.Rows, "\n")

	// Table and every line must fit strictly inside 36 columns!
	for i, l := range lines.Rows {
		if w := ansi.Width(l); w > 36 {
			t.Fatalf("line %d exceeded width 36 (w=%d): %q", i, w, ansi.Strip(l))
		}
	}

	// OSC 8 hyperlink must be embedded and queryable via ansi.LinkAt.
	foundLink := false
	for _, l := range lines.Rows {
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
	if !strings.Contains(strings.Join(lines2.Rows, "\n"), "Trailing paragraph") {
		t.Fatalf("appended paragraph missing")
	}
	if len(md.blockCache) <= prevEntries {
		t.Fatalf("expected new block cache entry for trailing block")
	}
}

// A <br> is a hard break wherever Markdown has no syntax for one: inside table
// cells, list items, and paragraphs. Code keeps the tag verbatim.
func TestMarkdownLineBreakTags(t *testing.T) {
	md := NewMarkdown(MarkdownOptions{})
	md.SetText(strings.Join([]string{
		"| Summary | Priority |",
		"| --- | --- |",
		"| install<br>Sprint: 未安排 | Major |",
		"| fix <BR/> ship | Blocker |",
		"",
		"- item one<br />more",
		"",
		"first<br>second and `a<br>b`",
	}, "\n"))
	ctx := tui.RenderContext{Theme: theme.DefaultDark(), Viewport: term.Size{Width: 60, Height: 30}}
	rows := md.Render(ctx, 60).Rows
	plain := make([]string, len(rows))
	for i, r := range rows {
		plain[i] = ansi.Strip(r)
		if w := ansi.Width(r); w > 60 {
			t.Fatalf("row %d exceeded width 60 (w=%d): %q", i, w, plain[i])
		}
	}
	joined := strings.Join(plain, "\n")
	if strings.Contains(strings.ToLower(strings.ReplaceAll(joined, "a<br>b", "")), "<br") {
		t.Fatalf("raw <br> tag rendered:\n%s", joined)
	}
	row := func(text string) int {
		for i, l := range plain {
			if strings.Contains(l, text) {
				return i
			}
		}
		return -1
	}
	for _, pair := range [][2]string{
		{"install", "Sprint: 未安排"},
		{"fix", "ship"},
		{"item one", "more"},
		{"first", "second"},
	} {
		if a, b := row(pair[0]), row(pair[1]); a < 0 || b != a+1 {
			t.Fatalf("%q should break onto the next row before %q (rows %d, %d):\n%s", pair[0], pair[1], a, b, joined)
		}
	}
	if l := plain[row("more")]; !strings.HasPrefix(l, "  more") {
		t.Fatalf("list continuation should hang under the item text: %q", l)
	}
	if !strings.Contains(joined, "a<br>b") {
		t.Fatalf("code span must keep <br> verbatim:\n%s", joined)
	}
	// The cell's widest line sets the column, not its unbroken length.
	if l := plain[row("install")]; strings.Contains(l, "Sprint") {
		t.Fatalf("cell did not break: %q", l)
	}
}

func TestLineBreakTagLen(t *testing.T) {
	for in, want := range map[string]int{
		"<br>": 4, "<BR>": 4, "<br/>": 5, "<br />": 6, "<br  >": 6,
		"<bra>": 0, "<b>": 0, "<br": 0, "x<br>": 0,
	} {
		if got := lineBreakTagLen(in); got != want {
			t.Errorf("lineBreakTagLen(%q) = %d, want %d", in, got, want)
		}
	}
}
