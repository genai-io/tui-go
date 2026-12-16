package tui_test

import (
	"fmt"
	"testing"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/widget"
)

func benchmarkStreamingLines(b *testing.B, count int) {
	ht := term.NewHeadless(120, 40)
	doc := tui.NewList()
	for i := 0; i < count-1; i++ {
		doc.Append(tui.Text(fmt.Sprintf("line %05d: steady historical transcript row with code and text", i)))
	}
	live := tui.Text("streaming: ")
	doc.Append(live)

	sv := tui.Scroll(doc, tui.FollowEnd, tui.PrimaryScroll)
	editor := widget.NewEditor(widget.EditorOptions{Placeholder: "Ask…"})
	root := tui.VStack(tui.Expand(sv), editor)

	app := tui.New(tui.Options{Terminal: ht})
	app.SetRoot(root)
	app.SetFocus(editor)
	app.RenderNow()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		live.Set(fmt.Sprintf("streaming token #%d into final line", i))
		app.RenderNow()
	}
}

func benchmarkScrollLines(b *testing.B, count int) {
	ht := term.NewHeadless(120, 40)
	doc := tui.NewList()
	for i := 0; i < count; i++ {
		doc.Append(tui.Text(fmt.Sprintf("line %05d: steady historical transcript row", i)))
	}
	sv := tui.Scroll(doc, tui.FollowEnd, tui.PrimaryScroll)
	root := tui.VStack(tui.Expand(sv))

	app := tui.New(tui.Options{Terminal: ht})
	app.SetRoot(root)
	app.RenderNow()

	maxTop := max(1, count-100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sv.ScrollTo((i * 3) % maxTop)
		app.RenderNow()
	}
}

func BenchmarkFullscreenStreaming5000Lines(b *testing.B)  { benchmarkStreamingLines(b, 5000) }
func BenchmarkFullscreenStreaming50000Lines(b *testing.B) { benchmarkStreamingLines(b, 50000) }
func BenchmarkFullscreenScroll5000Lines(b *testing.B)     { benchmarkScrollLines(b, 5000) }
func BenchmarkFullscreenScroll50000Lines(b *testing.B)    { benchmarkScrollLines(b, 50000) }

func BenchmarkOverlayCompositeCJK(b *testing.B) {
	base := "这是一段包含中英文混合的终端底层背景文本 line 1234567890 abcdefghij"
	overlay := "\x1b[1;36m│ Command Palette 搜索命令 │\x1b[0m"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ansi.Composite(base, overlay, 12, 28, 80)
	}
}

func BenchmarkANSISliceASCII(b *testing.B) {
	line := "func RenderLayoutFrame(ctx RenderContext, root Component, width, height int) *LayoutFrame"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ansi.Slice(line, 10, 60)
	}
}

func BenchmarkMarkdownStreamingAppend(b *testing.B) {
	md := widget.NewMarkdown(widget.MarkdownOptions{})
	var seed string
	for i := 0; i < 40; i++ {
		seed += fmt.Sprintf("## Section %d\n\nParagraph with **bold** and `code` in section %d.\n\n", i, i)
	}
	md.SetText(seed)
	ctx := tui.RenderContext{Theme: tui.DefaultDark(), Viewport: tui.Size{Width: 100, Height: 40}}
	md.Render(ctx, 100)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		md.SetText(seed + fmt.Sprintf("streaming tail token %d", i))
		_ = md.Render(ctx, 100)
	}
}
