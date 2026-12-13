package tui_test

import (
	"fmt"
	"testing"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
	"github.com/genai-io/tui-go/widget"
)

func BenchmarkFullscreenStreaming5000Lines(b *testing.B) {
	ht := term.NewHeadless(120, 40)
	doc := tui.NewContainer()
	for i := 0; i < 4999; i++ {
		doc.Add(widget.NewText(fmt.Sprintf("line %04d: steady historical transcript row with code and text", i), 0, 0))
	}
	live := widget.NewText("streaming: ", 0, 0)
	doc.Add(live)

	sv := tui.NewScrollView(doc, tui.ScrollViewOptions{Follow: tui.FollowEnd, Primary: true, Scrollbar: tui.ScrollbarAuto})
	editor := widget.NewEditor(widget.EditorOptions{Placeholder: "Ask…"})
	root := tui.NewVStack(
		tui.Flex(sv, tui.Basis(0), tui.Grow(1), tui.Shrink(1), tui.MinSize(1)),
		tui.Flex(editor, tui.BasisAuto(), tui.MinSize(1)),
	)

	eng := tui.New(tui.Options{Terminal: ht, Mode: tui.ModeFullscreen})
	eng.SetRoot(root)
	eng.SetFocus(editor)
	eng.RenderNow()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		live.SetText(fmt.Sprintf("streaming token #%d into final line", i))
		eng.RequestRender()
		eng.RenderNow()
	}
}

func BenchmarkFullscreenScroll5000Lines(b *testing.B) {
	ht := term.NewHeadless(120, 40)
	doc := tui.NewContainer()
	for i := 0; i < 5000; i++ {
		doc.Add(widget.NewText(fmt.Sprintf("line %04d: steady historical transcript row", i), 0, 0))
	}
	sv := tui.NewScrollView(doc, tui.ScrollViewOptions{Follow: tui.FollowEnd, Primary: true, Scrollbar: tui.ScrollbarAuto})
	root := tui.NewVStack(tui.Flex(sv, tui.Basis(0), tui.Grow(1), tui.Shrink(1), tui.MinSize(1)))

	eng := tui.New(tui.Options{Terminal: ht, Mode: tui.ModeFullscreen})
	eng.SetRoot(root)
	eng.RenderNow()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sv.ScrollTo((i * 3) % 4900)
		eng.RequestViewRender()
		eng.RenderNow()
	}
}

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
	ctx := tui.RenderContext{Theme: theme.DefaultDark(), Viewport: term.Size{Width: 100, Height: 40}}
	md.Render(ctx, 100)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		md.SetText(seed + fmt.Sprintf("streaming tail token %d", i))
		_ = md.Render(ctx, 100)
	}
}
