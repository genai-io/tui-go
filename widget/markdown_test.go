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
	rows := md.Render(ctx, 36)
	joined := strings.Join(rows, "\n")

	// Table and every line must fit strictly inside 36 columns!
	for i, l := range rows {
		if w := ansi.Width(l); w > 36 {
			t.Fatalf("line %d exceeded width 36 (w=%d): %q", i, w, ansi.Strip(l))
		}
	}

	// OSC 8 hyperlink must be embedded and queryable via ansi.LinkAt.
	foundLink := false
	for _, l := range rows {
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
	rows2 := md.Render(ctx, 36)
	if !strings.Contains(strings.Join(rows2, "\n"), "Trailing paragraph") {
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
	rows := md.Render(ctx, 60)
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

func TestMarkdownInlineCodeNoBackgroundOrPaddingAndCustomStyle(t *testing.T) {
	th := theme.DefaultLight().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 80, Height: 24}}

	md := NewMarkdown(MarkdownOptions{})
	md.SetText("- `server_id`: `mcp-github` (`ENABLED`, version `1.0.0`)")
	rows := md.Render(ctx, 80)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d: %#v", len(rows), rows)
	}
	if plain := ansi.Strip(rows[0]); plain != "• server_id: mcp-github (ENABLED, version 1.0.0)" {
		t.Fatalf("unexpected inline code spacing: %q", plain)
	}
	if strings.Contains(rows[0], "48;") {
		t.Fatalf("inline code must not paint a background fill: %q", rows[0])
	}
	if !strings.Contains(rows[0], th.Style().Fg(th.Accent).Render("server_id")) {
		t.Fatalf("expected default Accent foreground on inline code: %q", rows[0])
	}

	customColor := theme.Hex("#0C5A78")
	customMD := NewMarkdown(MarkdownOptions{
		InlineCodeStyle: func(t *theme.Theme) theme.Style {
			return t.Style().Fg(customColor)
		},
	})
	customMD.SetText("See `mcp-github` and **已完成 (`hk2-prod`)**.")
	customRows := customMD.Render(ctx, 80)
	joined := strings.Join(customRows, "\n")
	if plain := ansi.Strip(joined); plain != "See mcp-github and 已完成 (hk2-prod)." {
		t.Fatalf("unexpected plain output with nested bold code: %q", plain)
	}
	if !strings.Contains(joined, th.Style().Fg(customColor).Render("mcp-github")) {
		t.Fatalf("expected custom inline code foreground: %q", joined)
	}
	if !strings.Contains(joined, th.Style().Fg(customColor).Bold().Render("hk2-prod")) {
		t.Fatalf("expected bold custom inline code inside **...**: %q", joined)
	}
	if strings.Contains(joined, "48;") {
		t.Fatalf("custom inline code must not paint a background fill: %q", joined)
	}
}

func TestMarkdownNestedInlineAndMultiBacktickSpans(t *testing.T) {
	th := theme.DefaultDark().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 80, Height: 24}}

	md := NewMarkdown(MarkdownOptions{})
	md.SetText("**bold with `a**b` code** and `` nested `tick` `` and 2 * 3 * 4 and ***both***")
	rows := md.Render(ctx, 80)
	joined := strings.Join(rows, "\n")
	wantPlain := "bold with a**b code and nested `tick` and 2 * 3 * 4 and both"
	if got := ansi.Strip(joined); got != wantPlain {
		t.Fatalf("plain = %q, want %q", got, wantPlain)
	}
	if !strings.Contains(joined, th.Style().Fg(th.Accent).Bold().Render("a**b")) {
		t.Fatalf("expected code span with ** inside bold to stay intact: %q", joined)
	}
	if !strings.Contains(joined, th.Style().Fg(th.TextBright).Bold().Italic().Render("both")) {
		t.Fatalf("expected ***both*** to render bold+italic: %q", joined)
	}
}

func TestMarkdownListContinuationPreservesIndent(t *testing.T) {
	th := theme.DefaultLight().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 44, Height: 24}}

	md := NewMarkdown(MarkdownOptions{})
	md.SetText(strings.Join([]string{
		"- top item",
		"  - `description`:",
		"    `GitHub Enterprise personal access token with only the required scopes.`",
	}, "\n"))
	rows := md.Render(ctx, 44)
	if len(rows) < 4 {
		t.Fatalf("expected wrapped continuation lines, got %d: %#v", len(rows), rows)
	}
	for i, r := range rows {
		if w := ansi.Width(r); w > 44 {
			t.Fatalf("row %d exceeded width 44 (w=%d): %q", i, w, ansi.Strip(r))
		}
	}
	// Nested item "  • description:" starts text at col 4, so continuation lines
	// must hang at col 4 rather than snapping to col 0.
	for i := 2; i < len(rows); i++ {
		plain := ansi.Strip(rows[i])
		if !strings.HasPrefix(plain, "    ") {
			t.Fatalf("continuation row %d lost indent: %q", i, plain)
		}
	}
}
