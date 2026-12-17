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

func TestMarkdownInlineFormattingInsideLinks(t *testing.T) {
	th := theme.DefaultLight().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 120, Height: 24}}
	codeColor := theme.Hex("#0C5A78")
	md := NewMarkdown(MarkdownOptions{
		InlineCodeStyle: func(t *theme.Theme) theme.Style {
			return t.Style().Fg(codeColor)
		},
	})

	const prURL = "https://example.com/pull/149"
	const wikiURL = "https://en.wikipedia.org/wiki/Go_(programming_language)"
	md.SetText(strings.Join([]string{
		"- PR 已提交：[**#149 — ETIVAI-22826: Upgrade httpx to 0.29.0**](" + prURL + ")",
		"- Mixed [PR **#149** `httpx` *beta* ~~old~~](" + prURL + ")",
		"- Brackets [`items[0]`](" + prURL + ") and [Go](" + wikiURL + ")",
		"- Outer **[#149](" + prURL + ")**",
	}, "\n"))

	rows := md.Render(ctx, 120)
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows, got %d: %#v", len(rows), rows)
	}

	wantPlain := []string{
		"• PR 已提交：#149 — ETIVAI-22826: Upgrade httpx to 0.29.0",
		"• Mixed PR #149 httpx beta old",
		"• Brackets items[0] and Go",
		"• Outer #149",
	}
	for i, want := range wantPlain {
		if got := ansi.Strip(rows[i]); got != want {
			t.Fatalf("row %d plain = %q, want %q", i, got, want)
		}
	}

	wantBoldLink := th.Style().Fg(th.Accent).Bold().Underline().Render("#149 — ETIVAI-22826: Upgrade httpx to 0.29.0")
	if !strings.Contains(rows[0], ansi.Hyperlink(wantBoldLink, prURL)) {
		t.Fatalf("expected bold underlined hyperlink in row 0: %q", rows[0])
	}
	if url := ansi.LinkAt(rows[0], ansi.Width("• PR 已提交：")); url != prURL {
		t.Fatalf("LinkAt row 0 = %q, want %q", url, prURL)
	}

	if !strings.Contains(rows[1], th.Style().Fg(th.Accent).Underline().Render("PR ")) {
		t.Fatalf("expected plain link segment in row 1: %q", rows[1])
	}
	if !strings.Contains(rows[1], th.Style().Fg(th.Accent).Bold().Underline().Render("#149")) {
		t.Fatalf("expected bold link segment in row 1: %q", rows[1])
	}
	if !strings.Contains(rows[1], th.Style().Fg(codeColor).Underline().Render("httpx")) {
		t.Fatalf("expected underlined code segment in row 1: %q", rows[1])
	}
	if !strings.Contains(rows[1], th.Style().Fg(th.Accent).Italic().Underline().Render("beta")) {
		t.Fatalf("expected italic link segment in row 1: %q", rows[1])
	}
	if !strings.Contains(rows[1], th.Style().Fg(th.Accent).Faint().Underline().Render("old")) {
		t.Fatalf("expected faint link segment in row 1: %q", rows[1])
	}
	for _, token := range []string{"PR", "#149", "httpx", "beta", "old"} {
		col := ansi.Width(ansi.Strip(rows[1])[:strings.Index(ansi.Strip(rows[1]), token)])
		if url := ansi.LinkAt(rows[1], col); url != prURL {
			t.Fatalf("LinkAt(%q) = %q, want %q", token, url, prURL)
		}
	}

	if col := ansi.Width("• Brackets "); ansi.LinkAt(rows[2], col) != prURL {
		t.Fatalf("expected code-with-brackets link in row 2: %q", rows[2])
	}
	if col := ansi.Width("• Brackets items[0] and "); ansi.LinkAt(rows[2], col) != wikiURL {
		t.Fatalf("expected balanced-parens URL in row 2, got %q", ansi.LinkAt(rows[2], col))
	}

	wantOuterBoldLink := ansi.Hyperlink(th.Style().Fg(th.Accent).Bold().Underline().Render("#149"), prURL)
	if !strings.Contains(rows[3], wantOuterBoldLink) {
		t.Fatalf("expected outer bold link to keep identical styling: %q", rows[3])
	}
}

func TestMarkdownEscapesUnderscoresImagesAutolinksAndFlanking(t *testing.T) {
	th := theme.DefaultDark().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 120, Height: 30}}
	md := NewMarkdown(MarkdownOptions{})

	const docURL = "https://example.com/docs?a=1&b=2"
	const imgURL = "https://example.com/arch.png"
	md.SetText(strings.Join([]string{
		`Escaped \*italic\* \*\*bold\*\* \[link\](url) \` + "`code`" + ` \<br> and C:\Users\name`,
		"",
		"Underscores: __bold__ _italic_ ___both___ _foo_bar_ vs snake_case_var and my__id__1",
		"",
		"Math: 2 ** 3 ** 4 and ~ 1 ~~ 2 ~~ and **a *b***",
		"",
		"Image ![diagram](" + imgURL + ") and ![](" + imgURL + ") and <" + docURL + "> and Vector<int>",
	}, "\n"))

	rows := md.Render(ctx, 120)
	plain := make([]string, len(rows))
	for i, r := range rows {
		plain[i] = ansi.Strip(r)
	}
	joined := strings.Join(rows, "\n")

	if got := plain[0]; got != `Escaped *italic* **bold** [link](url) `+"`code`"+` <br> and C:\Users\name` {
		t.Fatalf("escapes row = %q", got)
	}
	if strings.Contains(rows[0], "\x1b[") {
		t.Fatalf("escaped markers must not apply ANSI styling: %q", rows[0])
	}

	if got := plain[2]; got != "Underscores: bold italic both foo_bar vs snake_case_var and my__id__1" {
		t.Fatalf("underscores row = %q", got)
	}
	if !strings.Contains(rows[2], th.Style().Fg(th.TextBright).Bold().Render("bold")) {
		t.Fatalf("expected __bold__ styling: %q", rows[2])
	}
	if !strings.Contains(rows[2], th.Style().Fg(th.Text).Italic().Render("italic")) {
		t.Fatalf("expected _italic_ styling: %q", rows[2])
	}
	if !strings.Contains(rows[2], th.Style().Fg(th.TextBright).Bold().Italic().Render("both")) {
		t.Fatalf("expected ___both___ styling: %q", rows[2])
	}
	if !strings.Contains(rows[2], th.Style().Fg(th.Text).Italic().Render("foo_bar")) {
		t.Fatalf("expected _foo_bar_ italic styling: %q", rows[2])
	}

	if got := plain[4]; got != "Math: 2 ** 3 ** 4 and ~ 1 ~~ 2 ~~ and a b" {
		t.Fatalf("flanking row = %q", got)
	}
	if !strings.Contains(rows[4], th.Style().Fg(th.TextBright).Bold().Italic().Render("b")) {
		t.Fatalf("expected nested bold+italic in **a *b***: %q", rows[4])
	}

	if got := plain[6]; got != "Image diagram and "+imgURL+" and "+docURL+" and Vector<int>" {
		t.Fatalf("image/autolink row = %q", got)
	}
	if col := ansi.Width("Image "); ansi.LinkAt(rows[6], col) != imgURL {
		t.Fatalf("expected image alt link at col %d: %q", col, rows[6])
	}
	if col := strings.Index(plain[6], docURL); ansi.LinkAt(rows[6], col) != docURL {
		t.Fatalf("expected autolink at col %d: %q", col, rows[6])
	}
	if strings.Contains(joined, "!diagram") {
		t.Fatalf("stray '!' leaked from image syntax")
	}
}

func TestMarkdownHeadingsBlockquotesListsFencesAndTables(t *testing.T) {
	th := theme.DefaultLight().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 80, Height: 50}}
	md := NewMarkdown(MarkdownOptions{})

	const prURL = "https://example.com/pull/149"
	md.SetText(strings.Join([]string{
		"## Fix [PR #149](" + prURL + ") ##",
		"",
		"### C#",
		"",
		"> **Note:** See [docs](" + prURL + ") and `flag`",
		">",
		"> - quoted item",
		"",
		"- [x] Done task",
		"- [ ] Open task",
		"\t- Tab nested",
		"1) Paren ordered",
		"",
		"````markdown",
		"```go",
		"fmt.Println(1)",
		"```",
		"````",
		"",
		"```inline``` stays paragraph",
		"",
		"Summary table without blank line:",
		"| [Name](" + prURL + ") | Expr | Count |",
		"| :--- | :---: | ---: |",
		"| Union | `a | b` | 7 |",
		`| Escaped | a \| b | 123 |`,
		"",
		"| not | a | table |",
		"| --- | : | --- |",
	}, "\n"))

	rows := md.Render(ctx, 80)
	plain := make([]string, len(rows))
	for i, r := range rows {
		plain[i] = ansi.Strip(r)
		if w := ansi.Width(r); w > 80 {
			t.Fatalf("row %d exceeded width 80 (w=%d): %q", i, w, plain[i])
		}
	}
	joinedPlain := strings.Join(plain, "\n")

	rowContaining := func(sub string) int {
		for i, p := range plain {
			if strings.Contains(p, sub) {
				return i
			}
		}
		return -1
	}

	// Heading strips trailing ## and preserves OSC 8 hyperlink.
	headingRow := rowContaining("Fix PR #149")
	if headingRow < 0 || strings.Contains(plain[headingRow], "##") {
		t.Fatalf("heading failed to strip trailing hashes:\n%s", joinedPlain)
	}
	if col := ansi.Width("Fix "); ansi.LinkAt(rows[headingRow], col) != prURL {
		t.Fatalf("heading lost OSC 8 hyperlink: %q", rows[headingRow])
	}
	if rowContaining("C#") < 0 {
		t.Fatalf("heading 'C#' should keep non-space trailing #: \n%s", joinedPlain)
	}

	// Blockquote preserves bold, hyperlink, paragraph separation, and nested list.
	quoteRow := rowContaining("Note: See docs and flag")
	if quoteRow < 0 {
		t.Fatalf("missing blockquote row:\n%s", joinedPlain)
	}
	if !strings.Contains(rows[quoteRow], th.Style().Fg(th.Muted).Bold().Render("Note:")) {
		t.Fatalf("blockquote lost bold styling: %q", rows[quoteRow])
	}
	if col := strings.Index(plain[quoteRow], "docs"); ansi.LinkAt(rows[quoteRow], col) != prURL {
		t.Fatalf("blockquote lost OSC 8 hyperlink: %q", rows[quoteRow])
	}
	if plain[quoteRow+1] != "│ " || plain[quoteRow+2] != "│ • quoted item" {
		t.Fatalf("blockquote multi-block layout wrong: %q / %q", plain[quoteRow+1], plain[quoteRow+2])
	}

	// Task lists, tab-indented nested item, and 1) ordered list.
	if rowContaining("☑ Done task") < 0 || rowContaining("☐ Open task") < 0 {
		t.Fatalf("task list markers missing:\n%s", joinedPlain)
	}
	if rowContaining("  • Tab nested") < 0 || rowContaining("1) Paren ordered") < 0 {
		t.Fatalf("tab-indented or paren-ordered list missing:\n%s", joinedPlain)
	}

	// 4-backtick fence keeps inner ```go intact, inline triple-backtick stays paragraph.
	if rowContaining("fmt.Println(1)") < 0 || rowContaining("inline stays paragraph") < 0 {
		t.Fatalf("fence/inline triple-backtick handling broken:\n%s", joinedPlain)
	}

	// Table header preserves OSC 8 hyperlink; body handles code/escaped pipes and alignment.
	headerRow := rowContaining("│ Name")
	if headerRow < 0 {
		t.Fatalf("table header missing:\n%s", joinedPlain)
	}
	if col := strings.Index(plain[headerRow], "Name"); ansi.LinkAt(rows[headerRow], col) != prURL {
		t.Fatalf("table header lost OSC 8 hyperlink: %q", rows[headerRow])
	}
	unionRow := rowContaining("Union")
	if unionRow < 0 || !strings.Contains(plain[unionRow], "│ Union   │ a | b │     7 │") {
		t.Fatalf("table pipe-in-code or right-alignment wrong:\n%s", joinedPlain)
	}
	escapedRow := rowContaining("Escaped")
	if escapedRow < 0 || !strings.Contains(plain[escapedRow], "│ Escaped │ a | b │   123 │") {
		t.Fatalf("table escaped pipe or alignment wrong:\n%s", joinedPlain)
	}
	if rowContaining("| not | a | table | | --- | : | --- |") < 0 {
		t.Fatalf("bogus separator row should stay a paragraph:\n%s", joinedPlain)
	}
}

func TestMarkdownHeadingAndTableHeaderEmphasis(t *testing.T) {
	th := theme.DefaultDark().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 100, Height: 20}}
	md := NewMarkdown(MarkdownOptions{})

	const prURL = "https://example.com/pull/149"
	md.SetText(strings.Join([]string{
		"## **Important** [**#149**](" + prURL + ") and ***Both***",
		"",
		"| **Name** | __Count__ |",
		"| --- | ---: |",
		"| alpha | 1 |",
	}, "\n"))

	rows := md.Render(ctx, 100)
	heading := rows[0]
	headingPlain := ansi.Strip(heading)
	if headingPlain != "Important #149 and Both" {
		t.Fatalf("heading plain = %q, want %q", headingPlain, "Important #149 and Both")
	}
	if col := strings.Index(headingPlain, "#149"); ansi.LinkAt(heading, col) != prURL {
		t.Fatalf("heading bold link lost OSC 8 hyperlink: %q", heading)
	}
	if !strings.Contains(heading, th.Style().Fg(th.Accent).Bold().Italic().Render("Both")) {
		t.Fatalf("heading ***Both*** lost bold+italic styling: %q", heading)
	}

	tableHeader := ansi.Strip(rows[3])
	if !strings.Contains(tableHeader, "│ Name") || strings.Contains(tableHeader, "*") || strings.Contains(tableHeader, "_") {
		t.Fatalf("table header leaked bold delimiters: %q", tableHeader)
	}
}

func TestMarkdownLinkedImages(t *testing.T) {
	th := theme.DefaultDark().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 100, Height: 10}}
	md := NewMarkdown(MarkdownOptions{})

	const targetURL = "https://example.com/pull/149"
	const badgeURL = "https://img.shields.io/badge/ci-passing.svg"
	md.SetText("Badge [![CI](" + badgeURL + ")](" + targetURL + ") and [![](" + badgeURL + ")](" + targetURL + ")")

	rows := md.Render(ctx, 100)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d: %#v", len(rows), rows)
	}
	plain := ansi.Strip(rows[0])
	want := "Badge CI and " + badgeURL
	if plain != want {
		t.Fatalf("linked image plain = %q, want %q", plain, want)
	}
	if col := strings.Index(plain, "CI"); ansi.LinkAt(rows[0], col) != targetURL {
		t.Fatalf("linked image lost outer hyperlink: %q", rows[0])
	}
	if strings.Contains(rows[0], "\x1b]8;;"+badgeURL) {
		t.Fatalf("linked image must not emit nested OSC 8 hyperlink: %q", rows[0])
	}
}

func TestMarkdownUnderscoreBoundariesAndLinksInEmphasis(t *testing.T) {
	th := theme.DefaultDark().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 100, Height: 20}}
	md := NewMarkdown(MarkdownOptions{})

	const docURL = "https://example.com/foo_bar_"
	const initURL = "https://example.com/ref#__init__"
	const autoURL = "https://example.com/x_y_"
	md.SetText(strings.Join([]string{
		"Identifiers: foo__bar_ baz and foo___bar___",
		"",
		"_See [doc](" + docURL + ") and [init](" + initURL + ") and <" + autoURL + "> here_",
	}, "\n"))

	rows := md.Render(ctx, 100)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d: %#v", len(rows), rows)
	}

	if got := ansi.Strip(rows[0]); got != "Identifiers: foo__bar_ baz and foo___bar___" {
		t.Fatalf("intraword multi-underscore identifiers corrupted: %q", got)
	}
	if strings.Contains(rows[0], "\x1b[") {
		t.Fatalf("intraword multi-underscore identifiers should not be styled: %q", rows[0])
	}

	emphasisRow := rows[2]
	emphasisPlain := ansi.Strip(emphasisRow)
	want := "See doc and init and " + autoURL + " here"
	if emphasisPlain != want {
		t.Fatalf("emphasis row = %q, want %q", emphasisPlain, want)
	}
	for label, wantURL := range map[string]string{
		"doc":   docURL,
		"init":  initURL,
		autoURL: autoURL,
	} {
		col := strings.Index(emphasisPlain, label)
		if got := ansi.LinkAt(emphasisRow, col); got != wantURL {
			t.Fatalf("LinkAt(%q) = %q, want %q", label, got, wantURL)
		}
	}
	if !strings.Contains(emphasisRow, th.Style().Fg(th.Text).Italic().Render("See ")) {
		t.Fatalf("outer emphasis styling missing: %q", emphasisRow)
	}
}

func TestMarkdownControlBytesInURLs(t *testing.T) {
	th := theme.DefaultDark().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 100, Height: 10}}
	md := NewMarkdown(MarkdownOptions{})
	md.SetText("Control [bad](https://example.com/\x07injected) and <https://example.com/\x1b[31m>")

	rows := md.Render(ctx, 100)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d: %#v", len(rows), rows)
	}
	if !strings.Contains(ansi.Strip(rows[0]), "Control [bad]") {
		t.Fatalf("control-byte URLs should stay literal: %q", ansi.Strip(rows[0]))
	}
	if strings.Contains(rows[0], "\x1b]8;") {
		t.Fatalf("control-byte URL emitted OSC 8 sequence: %q", rows[0])
	}
}

func TestMarkdownNestedBlockquoteWidthLimit(t *testing.T) {
	th := theme.DefaultDark().WithProfile(theme.ProfileTrueColor)
	ctx := tui.RenderContext{Theme: th, Viewport: term.Size{Width: 10, Height: 20}}
	md := NewMarkdown(MarkdownOptions{})
	md.SetText("> > > > > > hello world")

	rows := md.Render(ctx, 10)
	if len(rows) == 0 {
		t.Fatalf("expected nested blockquote rows")
	}
	var content strings.Builder
	for i, r := range rows {
		if w := ansi.Width(r); w > 10 {
			t.Fatalf("nested blockquote row %d exceeded width 10 (w=%d): %q", i, w, ansi.Strip(r))
		}
		content.WriteString(strings.TrimLeft(ansi.Strip(r), "│ "))
	}
	if !strings.Contains(content.String(), "hello") || !strings.Contains(content.String(), "world") {
		t.Fatalf("nested blockquote lost content: %q", content.String())
	}
}
