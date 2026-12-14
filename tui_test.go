package tui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
	"github.com/genai-io/tui-go/widget"
)

type countingComp struct {
	tui.Cache
	renders int
	lines   []string
}

func (c *countingComp) Render(ctx tui.RenderContext, width int) tui.Lines {
	return c.Cache.Render(ctx, width, func(_ int) []string {
		c.renders++
		return c.lines
	})
}

func TestContainerSkipsUnchangedSubtrees(t *testing.T) {
	a := &countingComp{lines: []string{"alpha"}}
	b := &countingComp{lines: []string{"beta"}}
	c := tui.NewContainer(a, b)
	ctx := tui.RenderContext{Theme: theme.DefaultDark(), Viewport: term.Size{Width: 40, Height: 10}}

	l1 := c.Render(ctx, 40)
	l2 := c.Render(ctx, 40)
	if l1.Version != l2.Version {
		t.Fatalf("expected unchanged Container version, got %d vs %d", l1.Version, l2.Version)
	}
	if a.renders != 1 || b.renders != 1 {
		t.Fatalf("expected 1 render each, got a=%d b=%d", a.renders, b.renders)
	}

	b.lines = []string{"beta-updated"}
	b.Invalidate()
	l3 := c.Render(ctx, 40)
	if l3.Version == l2.Version {
		t.Fatalf("expected Container version to bump after child invalidation")
	}
	if a.renders != 1 || b.renders != 2 {
		t.Fatalf("expected only b to re-render, got a=%d b=%d", a.renders, b.renders)
	}
}

func TestAltScreenFlexLayoutScrollReuseAndNarrowScreen(t *testing.T) {
	ht := term.NewHeadless(40, 10)
	doc := tui.NewContainer()
	nodes := make([]*countingComp, 20)
	for i := range nodes {
		nodes[i] = &countingComp{lines: []string{fmt.Sprintf("msg-%02d: hello world", i)}}
		doc.Add(nodes[i])
	}

	sv := tui.NewScrollView(doc, tui.ScrollViewOptions{
		Follow:    tui.FollowEnd,
		Primary:   true,
		Scrollbar: tui.ScrollbarAuto,
	})
	editor := widget.NewEditor(widget.EditorOptions{Placeholder: "Ask…"})
	footer := widget.NewStatusBar()
	footer.SetLeft(func(th *theme.Theme) string { return th.Fg(th.Accent, "FULL") })
	footer.SetSegments(
		widget.StatusSegment{Priority: 1, Text: func(th *theme.Theme) string { return "model-x" }},
		widget.StatusSegment{Priority: 2, Text: func(th *theme.Theme) string { return "12k/200k" }},
		widget.StatusSegment{Priority: 3, Text: func(th *theme.Theme) string { return "$0.12" }},
	)

	// Responsive optional banner hidden when height < 12.
	banner := widget.NewText("WIDE BANNER", 0, 0)
	dock := tui.NewVStack(
		tui.Flex(widget.NewRule(), tui.Shrink(0), tui.MinSize(1)),
		tui.Flex(editor, tui.Shrink(1), tui.MinSize(1)),
		tui.Flex(footer, tui.Shrink(1), tui.MinSize(1)),
	)
	root := tui.NewVStack(
		tui.Flex(banner, tui.Visible(func(vp term.Size) bool { return vp.Height >= 12 })),
		tui.Flex(sv, tui.Basis(0), tui.Grow(1), tui.Shrink(1), tui.MinSize(1)),
		tui.Flex(dock, tui.BasisAuto(), tui.Shrink(1), tui.MinSize(1)),
	)

	eng := tui.New(tui.Options{Terminal: ht, Mode: tui.ModeFullscreen})
	eng.SetRoot(root)
	eng.SetFocus(editor)
	eng.RenderNow()

	if !ht.SyncBalanced() {
		t.Fatalf("DEC 2026 synchronized output unbalanced")
	}

	screen := ht.ScreenLines()
	if strings.Contains(strings.Join(screen, "\n"), "WIDE BANNER") {
		t.Fatalf("banner should be hidden at height=10, got:\n%s", strings.Join(screen, "\n"))
	}
	// FollowEnd should show the newest message (msg-19).
	if !strings.Contains(strings.Join(screen, "\n"), "msg-19") {
		t.Fatalf("expected newest message msg-19 visible, got:\n%s", strings.Join(screen, "\n"))
	}

	// Scroll up via mouse wheel -> RequestViewRender reuses LayoutRenderCache without re-rendering nodes!
	beforeRenders := nodes[0].renders
	eng.DispatchEvent(term.MouseEvent{
		Type:       term.MouseWheel,
		ScreenX:    5,
		ScreenY:    2,
		WheelDelta: -5,
	})
	eng.RenderNow()
	if nodes[0].renders != beforeRenders {
		t.Fatalf("scroll-only render should reuse LayoutRenderCache, renders=%d want %d", nodes[0].renders, beforeRenders)
	}
	if sv.FollowingEnd() {
		t.Fatalf("scrolling up should disengage follow-end")
	}

	// Narrow + tall resize: banner appears, footer drops lower-priority segments cleanly, nothing exceeds width.
	ht.Resize(24, 14)
	eng.RequestRender()
	eng.RenderNow()
	narrow := ht.ScreenLines()
	if !strings.Contains(narrow[0], "WIDE BANNER") {
		t.Fatalf("expected banner visible at height=14, row 0 = %q", narrow[0])
	}
	for i, row := range narrow {
		if w := ansi.Width(row); w > 24 {
			t.Fatalf("row %d overflowed width 24: w=%d %q", i, w, row)
		}
	}
}

func TestOverlayCompositingFocusRestoreAndIMECursor(t *testing.T) {
	ht := term.NewHeadless(40, 12)
	bg := widget.NewText(strings.Repeat("背景文字测试一二三四五六七八九十\n", 12), 0, 0)
	mainEditor := widget.NewEditor(widget.EditorOptions{Prompt: "❭ "})

	root := tui.NewVStack(
		tui.Flex(bg, tui.Basis(0), tui.Grow(1), tui.Shrink(1), tui.MinSize(1)),
		tui.Flex(mainEditor, tui.BasisAuto(), tui.MinSize(1)),
	)

	eng := tui.New(tui.Options{Terminal: ht, Mode: tui.ModeFullscreen})
	eng.SetRoot(root)
	eng.SetFocus(mainEditor)
	eng.RenderNow()

	// Hardware cursor should sit on the bottom row right after "❭ " (col 2).
	row, col, vis := ht.Cursor()
	if !vis || row != 11 || col != 2 {
		t.Fatalf("main editor cursor = (row=%d, col=%d, vis=%v), want (11, 2, true)", row, col, vis)
	}

	// Show a centered overlay containing a Box-wrapped SelectList (with search cursor!).
	var picked string
	var handle *tui.OverlayHandle
	list := widget.NewSelectList(widget.SelectListOptions{
		Searchable: true,
		Items: []widget.SelectItem{
			{Label: "Switch Theme", Value: "theme"},
			{Label: "Toggle Mode", Value: "mode"},
		},
		OnSelect: func(it widget.SelectItem) {
			picked = it.Value
			handle.Hide()
		},
	})
	modal := widget.NewBox(list, widget.BoxOptions{Title: "Commands", Border: widget.BorderRounded, PadX: 1})
	handle = eng.ShowOverlay(modal, tui.OverlayOptions{
		Anchor:    tui.AnchorCenter,
		Width:     tui.Percent(70),
		MinWidth:  20,
		MaxHeight: tui.Percent(70),
	})
	eng.RenderNow()

	// Focus must have moved into the overlay modal and its search cursor must move the hardware cursor!
	if eng.Focused() != modal {
		t.Fatalf("expected focus on modal overlay")
	}
	ovRow, _, ovVis := ht.Cursor()
	if !ovVis || ovRow == 11 {
		t.Fatalf("expected hardware cursor inside overlay (not bottom row 11), got row=%d vis=%v", ovRow, ovVis)
	}

	screen := strings.Join(ht.ScreenLines(), "\n")
	if strings.Contains(screen, "tui:sc") || strings.Contains(screen, "tui:c") {
		t.Fatalf("internal cursor marker leaked onto screen:\n%s", screen)
	}
	if !strings.Contains(screen, "Commands") || !strings.Contains(screen, "Switch Theme") {
		t.Fatalf("overlay missing from screen:\n%s", screen)
	}
	// Background CJK should still peek out around the centered overlay.
	if !strings.Contains(screen, "背景") {
		t.Fatalf("background should remain visible around centered overlay:\n%s", screen)
	}

	// Type filter "mode" + Enter -> selects "mode" and hides overlay, restoring focus to mainEditor!
	for _, r := range "mode" {
		eng.DispatchEvent(term.KeyEvent{Code: term.KeyRune, Rune: r})
	}
	eng.DispatchEvent(term.KeyEvent{Code: term.KeyEnter})
	eng.RenderNow()

	if picked != "mode" {
		t.Fatalf("picked = %q, want %q", picked, "mode")
	}
	if eng.Focused() != mainEditor {
		t.Fatalf("expected focus restored to mainEditor after overlay Hide()")
	}
}

func TestRuntimeModeSwitchAndThemeInvalidation(t *testing.T) {
	ht := term.NewHeadless(40, 8)
	themed := widget.NewThemedText(func(th *theme.Theme) string {
		return th.Fg(th.Accent, "hello-"+th.Name)
	}, 0, 0)
	root := tui.NewContainer(themed)

	eng := tui.New(tui.Options{
		Terminal: ht,
		Mode:     tui.ModeFullscreen,
		Theme:    theme.DefaultDark(),
	})
	eng.SetRoot(root)
	eng.RenderNow()

	if got := ht.ScreenLines()[0]; got != "hello-dark" {
		t.Fatalf("fullscreen dark = %q, want hello-dark", got)
	}

	// Switch theme dynamically -> cached themed text must re-render automatically.
	eng.SetTheme(theme.DefaultLight())
	eng.RenderNow()
	if got := ht.ScreenLines()[0]; got != "hello-light" {
		t.Fatalf("after SetTheme(light) = %q, want hello-light", got)
	}

	// Switch to Inline (MainScreen) mode at runtime on the exact same tree!
	eng.SetMode(tui.ModeInline)
	eng.RenderNow()
	if eng.Mode() != tui.ModeInline {
		t.Fatalf("expected ModeInline")
	}
	if got := ht.ScreenLines()[0]; got != "hello-light" {
		t.Fatalf("inline mode = %q, want hello-light", got)
	}
}

func TestFullscreenSelectionCopyScrollbarDragAndSearch(t *testing.T) {
	ht := term.NewHeadless(40, 8)
	doc := tui.NewContainer()
	for i := 0; i < 20; i++ {
		if i == 3 {
			doc.Add(widget.NewText("open internal/app/tui.go target-match", 0, 0))
		} else {
			doc.Add(widget.NewText(fmt.Sprintf("line-%02d ordinary content", i), 0, 0))
		}
	}
	sv := tui.NewScrollView(doc, tui.ScrollViewOptions{
		Follow:    tui.FollowNone,
		Primary:   true,
		Scrollbar: tui.ScrollbarAlways,
	})
	root := tui.NewVStack(
		tui.Flex(sv, tui.Basis(0), tui.Grow(1), tui.Shrink(1), tui.MinSize(1)),
	)

	var copied string
	eng := tui.New(tui.Options{
		Terminal: ht,
		Mode:     tui.ModeFullscreen,
		OnCopy:   func(s string) { copied = s },
	})
	eng.SetRoot(root)
	eng.RenderNow()

	// 1. Double-click on "internal/app/tui.go" (row 3, col 10) selects whole path word and auto-copies!
	eng.DispatchEvent(term.MouseEvent{Type: term.MousePress, Button: term.MouseLeft, ScreenX: 10, ScreenY: 3})
	eng.DispatchEvent(term.MouseEvent{Type: term.MouseRelease, Button: term.MouseLeft, ScreenX: 10, ScreenY: 3})
	eng.DispatchEvent(term.MouseEvent{Type: term.MousePress, Button: term.MouseLeft, ScreenX: 10, ScreenY: 3})
	eng.DispatchEvent(term.MouseEvent{Type: term.MouseRelease, Button: term.MouseLeft, ScreenX: 10, ScreenY: 3})
	eng.RenderNow()
	if copied != "internal/app/tui.go" {
		t.Fatalf("double-click copied = %q, want %q", copied, "internal/app/tui.go")
	}

	// Esc clears selection.
	eng.DispatchEvent(term.KeyEvent{Code: term.KeyEscape})
	eng.RenderNow()
	if eng.Selection() != "" {
		t.Fatalf("expected Esc to clear selection, got %q", eng.Selection())
	}

	// 2. Scrollbar drag on column 39 from top to bottom scrolls toward end.
	eng.DispatchEvent(term.MouseEvent{Type: term.MousePress, Button: term.MouseLeft, ScreenX: 39, ScreenY: 0})
	eng.DispatchEvent(term.MouseEvent{Type: term.MouseDrag, Button: term.MouseLeft, ScreenX: 39, ScreenY: 7})
	eng.DispatchEvent(term.MouseEvent{Type: term.MouseRelease, Button: term.MouseLeft, ScreenX: 39, ScreenY: 7})
	eng.RenderNow()
	if sv.ScrollTop() == 0 {
		t.Fatalf("expected scrollbar drag to move scrollTop > 0")
	}

	// 3. In-page search jumps back up to row 3 ("target-match") and displays search bar.
	eng.StartSearch()
	for _, r := range "target-match" {
		eng.DispatchEvent(term.KeyEvent{Code: term.KeyRune, Rune: r})
	}
	eng.RenderNow()
	if !eng.SearchActive() {
		t.Fatalf("expected SearchActive() == true")
	}
	if sv.ScrollTop() > 3 {
		t.Fatalf("expected search to scroll up to row 3, scrollTop=%d", sv.ScrollTop())
	}
	screen := strings.Join(ht.ScreenLines(), "\n")
	if !strings.Contains(screen, "1/1") || !strings.Contains(screen, "target-match") {
		t.Fatalf("expected search bar '1/1' and matched line on screen:\n%s", screen)
	}
	eng.DispatchEvent(term.KeyEvent{Code: term.KeyEscape})
	if eng.SearchActive() {
		t.Fatalf("expected Esc to close search")
	}
}

func TestOSC8ClickPromptJumpAndSelectionEdgeScroll(t *testing.T) {
	ht := term.NewHeadless(40, 6)
	doc := tui.NewContainer()
	for i := 0; i < 18; i++ {
		switch i {
		case 0:
			doc.Add(widget.NewText(ansi.PromptStartMarker+"❯ first prompt", 0, 0))
		case 2:
			doc.Add(widget.NewText("visit "+ansi.Hyperlink("example", "https://example.org")+" now", 0, 0))
		case 10:
			doc.Add(widget.NewText(ansi.PromptStartMarker+"❯ second prompt", 0, 0))
		default:
			doc.Add(widget.NewText(fmt.Sprintf("body row %02d", i), 0, 0))
		}
	}
	sv := tui.NewScrollView(doc, tui.ScrollViewOptions{
		Follow:    tui.FollowNone,
		Primary:   true,
		Scrollbar: tui.ScrollbarHidden,
	})
	root := tui.NewVStack(tui.Flex(sv, tui.Basis(0), tui.Grow(1), tui.Shrink(1), tui.MinSize(1)))

	var openedURL string
	eng := tui.New(tui.Options{
		Terminal:  ht,
		Mode:      tui.ModeFullscreen,
		OnOpenURL: func(u string) { openedURL = u },
	})
	eng.SetRoot(root)
	eng.RenderNow()

	// 1. Clicking on "example" (row 2, col 7) opens the OSC 8 hyperlink.
	eng.DispatchEvent(term.MouseEvent{Type: term.MousePress, Button: term.MouseLeft, ScreenX: 7, ScreenY: 2})
	eng.DispatchEvent(term.MouseEvent{Type: term.MouseRelease, Button: term.MouseLeft, ScreenX: 7, ScreenY: 2})
	if openedURL != "https://example.org" {
		t.Fatalf("openedURL = %q, want https://example.org", openedURL)
	}

	// 2. JumpNextPrompt jumps to row 10, JumpPrevPrompt jumps back to row 0.
	if !eng.JumpNextPrompt() || sv.ScrollTop() != 10 {
		t.Fatalf("JumpNextPrompt scrollTop = %d, want 10", sv.ScrollTop())
	}
	if !eng.JumpPrevPrompt() || sv.ScrollTop() != 0 {
		t.Fatalf("JumpPrevPrompt scrollTop = %d, want 0", sv.ScrollTop())
	}

	// 3. Selection drag past bottom edge auto-scrolls the viewport.
	eng.DispatchEvent(term.MouseEvent{Type: term.MousePress, Button: term.MouseLeft, ScreenX: 0, ScreenY: 1})
	eng.DispatchEvent(term.MouseEvent{Type: term.MouseDrag, Button: term.MouseLeft, ScreenX: 5, ScreenY: 7})
	eng.DispatchEvent(term.MouseEvent{Type: term.MouseRelease, Button: term.MouseLeft, ScreenX: 5, ScreenY: 7})
	if sv.ScrollTop() == 0 {
		t.Fatalf("expected selection edge drag to auto-scroll ScrollView")
	}
	if eng.Selection() == "" {
		t.Fatalf("expected non-empty selection after edge drag")
	}
}

func TestInlineTrailingShrinkLeavesNoGhostRows(t *testing.T) {
	ht := term.NewHeadless(40, 10)
	txt := widget.NewText("line-0\nline-1\nline-2\nline-3\nline-4", 0, 0)
	eng := tui.New(tui.Options{Terminal: ht, Mode: tui.ModeInline})
	eng.SetRoot(txt)
	eng.RenderNow()

	// Shrink from 5 lines to 2 lines (trailing lines 2..4 deleted, lines 0..1 unchanged).
	txt.SetText("line-0\nline-1")
	eng.RequestRender()
	eng.RenderNow()

	screen := ht.ScreenLines()
	if screen[0] != "line-0" || screen[1] != "line-1" {
		t.Fatalf("surviving lines corrupted: %q", screen[:2])
	}
	for row := 2; row < 5; row++ {
		if screen[row] != "" {
			t.Fatalf("ghost row %d survived shrink: %q", row, screen[row])
		}
	}
}

func TestOverlayMaxWidthBackdropDimAndOutsideClick(t *testing.T) {
	ht := term.NewHeadless(160, 30)
	eng := tui.New(tui.Options{Terminal: ht, Mode: tui.ModeFullscreen})
	eng.SetRoot(widget.NewText("background transcript line", 0, 0))

	dismissed := false
	modal := widget.NewBox(widget.NewText("Modal", 0, 0), widget.BoxOptions{Border: widget.BorderRounded})
	handle := eng.ShowOverlay(modal, tui.OverlayOptions{
		Anchor:          tui.AnchorCenter,
		Width:           tui.Percent(80),
		MaxWidth:        72,
		BackdropDim:     true,
		OnBackdropClick: func() { dismissed = true },
	})
	eng.RenderNow()

	bounds, ok := handle.Bounds()
	if !ok || bounds.Width != 72 {
		t.Fatalf("expected MaxWidth clamp to 72 on 160-col screen, got %+v (ok=%v)", bounds, ok)
	}
	if !strings.Contains(ht.RawOutput(), "\x1b[2m") {
		t.Fatalf("expected BackdropDim to emit SGR dim on underlying rows")
	}

	// Left click outside the centered modal invokes OnBackdropClick.
	eng.DispatchEvent(term.MouseEvent{Type: term.MousePress, Button: term.MouseLeft, ScreenX: 1, ScreenY: 1})
	if !dismissed {
		t.Fatalf("expected OnBackdropClick on left click outside overlay")
	}
}

func TestEditorNormalizesStandaloneCRPasteAndWindowsVisibleLines(t *testing.T) {
	ht := term.NewHeadless(140, 12)
	eng := tui.New(tui.Options{Terminal: ht, Mode: tui.ModeFullscreen})
	ed := widget.NewEditor(widget.EditorOptions{
		Prompt:          "❭ ",
		MaxVisibleLines: 3,
	})
	eng.SetRoot(ed)
	eng.SetFocus(ed)

	// Simulate a macOS terminal bracketed paste containing standalone CR (\r) + CJK.
	eng.DispatchEvent(term.PasteEvent{Text: "请调用 AskUserQuestion 工具向我提 2 个问题\r  题为多选（multiSelect: true）"})
	eng.RenderNow()

	if got := ed.Text(); strings.ContainsRune(got, '\r') {
		t.Fatalf("editor retained literal CR in text: %q", got)
	}
	screen := strings.Join(ht.ScreenLines(), "\n")
	if !strings.Contains(screen, "请调用 AskUserQuestion") || !strings.Contains(screen, "题为多选（multiSelect: true）") {
		t.Fatalf("CR paste overwrote line start on screen:\n%s", screen)
	}

	// Pasting more lines than MaxVisibleLines must window around the cursor line.
	ed.SetText("line-1\rline-2\rline-3\rline-4\rline-5")
	eng.RequestRender()
	eng.RenderNow()
	windowed := strings.Join(ht.ScreenLines(), "\n")
	if !strings.Contains(windowed, "line-5") || strings.Contains(windowed, "line-1") {
		t.Fatalf("expected MaxVisibleLines=3 to window onto active tail line-5:\n%s", windowed)
	}
}

type crLeakComponent struct{}

func (crLeakComponent) Render(_ tui.RenderContext, width int) tui.Lines {
	return tui.Lines{Rows: []string{"prefix-kept\rOVERWRITE"}, Width: width}
}

func TestRenderersStripStrayCarriageReturnFromLines(t *testing.T) {
	for _, mode := range []tui.Mode{tui.ModeFullscreen, tui.ModeInline} {
		ht := term.NewHeadless(60, 6)
		eng := tui.New(tui.Options{Terminal: ht, Mode: mode})
		eng.SetRoot(crLeakComponent{})
		eng.RenderNow()
		if !strings.Contains(ht.ScreenLines()[0], "prefix-keptOVERWRITE") {
			t.Fatalf("mode %v failed to strip stray CR from rendered line: %q", mode, ht.ScreenLines()[0])
		}
	}
}
