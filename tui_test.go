package tui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/widget"
)

type countingComp struct {
	tui.Node
	renders int
	lines   []string
}

func (c *countingComp) Render(ctx tui.RenderContext, width int) []string {
	return c.Cache(ctx, width, func(_ int) []string {
		c.renders++
		return c.lines
	})
}

func TestListSkipsUnchangedSubtreesInO1(t *testing.T) {
	a := &countingComp{lines: []string{"alpha"}}
	b := &countingComp{lines: []string{"beta"}}
	list := tui.NewList(a, b)
	ctx := tui.RenderContext{Theme: tui.DefaultDark(), Viewport: tui.Size{Width: 40, Height: 10}}

	if got := list.RowCount(ctx, 40); got != 2 {
		t.Fatalf("RowCount = %d, want 2", got)
	}
	if got := list.RowAt(ctx, 40, 1); got != "beta" {
		t.Fatalf("RowAt(1) = %q, want beta", got)
	}
	if a.renders != 1 || b.renders != 1 {
		t.Fatalf("expected 1 render each, got a=%d b=%d", a.renders, b.renders)
	}

	// Second query without changes does zero re-renders.
	if got := list.SliceRows(ctx, 40, 0, 2, nil); len(got) != 2 {
		t.Fatalf("SliceRows len = %d, want 2", len(got))
	}
	if a.renders != 1 || b.renders != 1 {
		t.Fatalf("expected 0 extra renders, got a=%d b=%d", a.renders, b.renders)
	}

	// Mutating only b via Changed() re-renders ONLY b (not a).
	b.lines = []string{"beta-1", "beta-2"}
	b.Changed()
	if got := list.RowCount(ctx, 40); got != 3 {
		t.Fatalf("RowCount after growth = %d, want 3", got)
	}
	if got := list.RowAt(ctx, 40, 2); got != "beta-2" {
		t.Fatalf("RowAt(2) = %q, want beta-2", got)
	}
	if a.renders != 1 || b.renders != 2 {
		t.Fatalf("expected only b to re-render, got a=%d b=%d", a.renders, b.renders)
	}
}

func TestBoxForwardsFocusKeysAndSwapsCleanly(t *testing.T) {
	ht := term.NewHeadless(40, 6)
	ed1 := widget.NewEditor(widget.EditorOptions{Prompt: "1> "})
	ed2 := widget.NewEditor(widget.EditorOptions{Prompt: "2> "})
	slot := tui.Box(ed1)

	app := tui.New(tui.Options{Terminal: ht})
	app.SetRoot(tui.VStack(tui.Text("header"), slot))
	app.SetFocus(slot)
	app.RenderNow()

	if !ed1.Focused() || ed2.Focused() {
		t.Fatalf("expected ed1 focused via box")
	}
	app.DispatchEvent(tui.KeyEvent{Code: tui.KeyRune, Rune: 'a'})
	if ed1.Text() != "a" {
		t.Fatalf("ed1 text = %q, want a", ed1.Text())
	}

	// Swap to ed2 -> focus transfers cleanly without changing App.Focused().
	slot.Set(ed2)
	app.RenderNow()
	if ed1.Focused() || !ed2.Focused() {
		t.Fatalf("expected focus transferred from ed1 to ed2")
	}
	app.DispatchEvent(tui.KeyEvent{Code: tui.KeyRune, Rune: 'b'})
	if ed2.Text() != "b" {
		t.Fatalf("ed2 text = %q, want b", ed2.Text())
	}

	// Clearing box collapses to 0 rows cleanly.
	slot.Clear()
	app.RenderNow()
	if strings.Contains(strings.Join(ht.ScreenLines(), "\n"), "2>") {
		t.Fatalf("expected cleared box to render 0 rows")
	}
}

func TestAppBindShortcut(t *testing.T) {
	ht := term.NewHeadless(40, 6)
	app := tui.New(tui.Options{Terminal: ht})
	app.SetRoot(tui.Text("ok"))

	fired := false
	app.Bind("ctrl+p", func() { fired = true })
	app.DispatchEvent(tui.KeyEvent{Code: tui.KeyRune, Rune: 'p', Mod: tui.ModCtrl})
	if !fired {
		t.Fatalf("expected ctrl+p binding to fire")
	}
}

func TestFullscreenLayoutScrollReuseAndNarrowScreen(t *testing.T) {
	ht := term.NewHeadless(40, 10)
	doc := tui.NewList()
	nodes := make([]*countingComp, 20)
	for i := range nodes {
		nodes[i] = &countingComp{lines: []string{fmt.Sprintf("msg-%02d: hello world", i)}}
		doc.Append(nodes[i])
	}

	sv := tui.Scroll(doc).PinBottom().Primary()
	editor := widget.NewEditor(widget.EditorOptions{Placeholder: "Ask…"})
	footer := widget.NewStatusBar()
	footer.SetLeft(func(th *tui.Theme) string { return th.Fg(th.Accent, "FULL") })
	footer.SetSegments(
		widget.StatusSegment{Priority: 1, Text: func(th *tui.Theme) string { return "model-x" }},
		widget.StatusSegment{Priority: 2, Text: func(th *tui.Theme) string { return "12k/200k" }},
		widget.StatusSegment{Priority: 3, Text: func(th *tui.Theme) string { return "$0.12" }},
	)

	banner := tui.Text("WIDE BANNER")
	dock := tui.VStack(
		tui.Box(tui.Rule()).Fixed(1),
		tui.Box(editor).Min(1).Max(6),
		footer,
	)
	root := tui.VStack(
		tui.Box(banner).WhenSize(func(vp tui.Size) bool { return vp.Height >= 12 }),
		sv.Fill(),
		dock,
	)

	app := tui.New(tui.Options{Terminal: ht})
	app.SetRoot(root)
	app.SetFocus(editor)
	app.RenderNow()

	if !ht.SyncBalanced() {
		t.Fatalf("DEC 2026 synchronized output unbalanced")
	}

	screen := ht.ScreenLines()
	if strings.Contains(strings.Join(screen, "\n"), "WIDE BANNER") {
		t.Fatalf("banner should be hidden at height=10, got:\n%s", strings.Join(screen, "\n"))
	}
	if !strings.Contains(strings.Join(screen, "\n"), "msg-19") {
		t.Fatalf("expected newest message msg-19 visible, got:\n%s", strings.Join(screen, "\n"))
	}

	// Scroll up via mouse wheel -> zero node re-renders!
	beforeRenders := nodes[0].renders
	app.DispatchEvent(tui.MouseEvent{
		Type:       tui.MouseWheel,
		ScreenX:    5,
		ScreenY:    2,
		WheelDelta: -5,
	})
	app.RenderNow()
	if nodes[0].renders != beforeRenders {
		t.Fatalf("scroll-only render should not re-render nodes, renders=%d want %d", nodes[0].renders, beforeRenders)
	}
	if sv.PinnedBottom() {
		t.Fatalf("scrolling up should disengage pin-bottom")
	}

	// Narrow + tall resize: banner appears, footer drops lower-priority segments cleanly.
	ht.Resize(24, 14)
	app.RequestRender()
	app.RenderNow()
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
	bg := tui.Text(strings.Repeat("背景文字测试一二三四五六七八九十\n", 12))
	mainEditor := widget.NewEditor(widget.EditorOptions{Prompt: "❭ "})

	root := tui.VStack(
		tui.Box(bg).Fill(),
		mainEditor,
	)

	app := tui.New(tui.Options{Terminal: ht})
	app.SetRoot(root)
	app.SetFocus(mainEditor)
	app.RenderNow()

	row, col, vis := ht.Cursor()
	if !vis || row != 11 || col != 2 {
		t.Fatalf("main editor cursor = (row=%d, col=%d, vis=%v), want (11, 2, true)", row, col, vis)
	}

	var picked string
	var handle *tui.OverlayHandle
	sel := widget.NewSelect(widget.SelectOptions{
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
	modal := tui.Box(sel).Title("Commands").Border(tui.BorderRounded).Pad(1, 0)
	handle = app.ShowOverlay(modal, tui.OverlayOptions{
		Anchor:    tui.AnchorCenter,
		Width:     tui.Percent(70),
		MinWidth:  20,
		MaxHeight: tui.Percent(70),
	})
	app.RenderNow()

	if app.Focused() != modal {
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
	if !strings.Contains(screen, "背景") {
		t.Fatalf("background should remain visible around centered overlay:\n%s", screen)
	}

	for _, r := range "mode" {
		app.DispatchEvent(tui.KeyEvent{Code: tui.KeyRune, Rune: r})
	}
	app.DispatchEvent(tui.KeyEvent{Code: tui.KeyEnter})
	app.RenderNow()

	if picked != "mode" {
		t.Fatalf("picked = %q, want %q", picked, "mode")
	}
	if app.Focused() != mainEditor {
		t.Fatalf("expected focus restored to mainEditor after overlay Hide()")
	}
}

func TestRuntimeModeSwitchAndThemeInvalidation(t *testing.T) {
	ht := term.NewHeadless(40, 8)
	themed := tui.ThemedText(func(th *tui.Theme) string {
		return th.Fg(th.Accent, "hello-"+th.Name)
	})
	root := tui.NewList(themed)

	app := tui.New(tui.Options{
		Terminal: ht,
		Mode:     tui.ModeFullscreen,
		Theme:    tui.DefaultDark(),
	})
	app.SetRoot(root)
	app.RenderNow()

	if got := ht.ScreenLines()[0]; got != "hello-dark" {
		t.Fatalf("fullscreen dark = %q, want hello-dark", got)
	}

	app.SetTheme(tui.DefaultLight())
	app.RenderNow()
	if got := ht.ScreenLines()[0]; got != "hello-light" {
		t.Fatalf("after SetTheme(light) = %q, want hello-light", got)
	}

	app.SetMode(tui.ModeInline)
	app.RenderNow()
	if app.Mode() != tui.ModeInline {
		t.Fatalf("expected ModeInline")
	}
	if got := ht.ScreenLines()[0]; got != "hello-light" {
		t.Fatalf("inline mode = %q, want hello-light", got)
	}
}

func TestFullscreenSelectionCopyScrollbarDragAndSearch(t *testing.T) {
	ht := term.NewHeadless(40, 8)
	doc := tui.NewList()
	for i := 0; i < 20; i++ {
		if i == 3 {
			doc.Append(tui.Text("open internal/app/tui.go target-match"))
		} else {
			doc.Append(tui.Text(fmt.Sprintf("line-%02d ordinary content", i)))
		}
	}
	sv := tui.Scroll(doc).Primary().Scrollbar(tui.ScrollbarAlways)
	root := tui.VStack(sv.Fill())

	var copied string
	app := tui.New(tui.Options{
		Terminal: ht,
		OnCopy:   func(s string) { copied = s },
	})
	app.SetRoot(root)
	app.RenderNow()

	// 1. Double-click on "internal/app/tui.go" (row 3, col 10) selects whole path word and auto-copies.
	app.DispatchEvent(tui.MouseEvent{Type: tui.MousePress, Button: tui.MouseLeft, ScreenX: 10, ScreenY: 3})
	app.DispatchEvent(tui.MouseEvent{Type: tui.MouseRelease, Button: tui.MouseLeft, ScreenX: 10, ScreenY: 3})
	app.DispatchEvent(tui.MouseEvent{Type: tui.MousePress, Button: tui.MouseLeft, ScreenX: 10, ScreenY: 3})
	app.DispatchEvent(tui.MouseEvent{Type: tui.MouseRelease, Button: tui.MouseLeft, ScreenX: 10, ScreenY: 3})
	app.RenderNow()
	if copied != "internal/app/tui.go" {
		t.Fatalf("double-click copied = %q, want %q", copied, "internal/app/tui.go")
	}

	// Esc clears selection.
	app.DispatchEvent(tui.KeyEvent{Code: tui.KeyEscape})
	app.RenderNow()
	if app.Selection() != "" {
		t.Fatalf("expected Esc to clear selection, got %q", app.Selection())
	}

	// 2. Scrollbar drag on column 39 from top to bottom scrolls toward end.
	app.DispatchEvent(tui.MouseEvent{Type: tui.MousePress, Button: tui.MouseLeft, ScreenX: 39, ScreenY: 0})
	app.DispatchEvent(tui.MouseEvent{Type: tui.MouseDrag, Button: tui.MouseLeft, ScreenX: 39, ScreenY: 7})
	app.DispatchEvent(tui.MouseEvent{Type: tui.MouseRelease, Button: tui.MouseLeft, ScreenX: 39, ScreenY: 7})
	app.RenderNow()
	if sv.ScrollTop() == 0 {
		t.Fatalf("expected scrollbar drag to move scrollTop > 0")
	}

	// 3. In-page search jumps back up to row 3 ("target-match") and displays search bar.
	app.StartSearch()
	for _, r := range "target-match" {
		app.DispatchEvent(tui.KeyEvent{Code: tui.KeyRune, Rune: r})
	}
	app.RenderNow()
	if !app.SearchActive() {
		t.Fatalf("expected SearchActive() == true")
	}
	if sv.ScrollTop() > 3 {
		t.Fatalf("expected search to scroll up to row 3, scrollTop=%d", sv.ScrollTop())
	}
	screen := strings.Join(ht.ScreenLines(), "\n")
	if !strings.Contains(screen, "1/1") || !strings.Contains(screen, "target-match") {
		t.Fatalf("expected search bar '1/1' and matched line on screen:\n%s", screen)
	}
	app.DispatchEvent(tui.KeyEvent{Code: tui.KeyEscape})
	if app.SearchActive() {
		t.Fatalf("expected Esc to close search")
	}
}

func TestOSC8ClickPromptJumpAndSelectionEdgeScroll(t *testing.T) {
	ht := term.NewHeadless(40, 6)
	doc := tui.NewList()
	for i := 0; i < 18; i++ {
		switch i {
		case 0:
			doc.Append(tui.Text(ansi.PromptStartMarker + "❯ first prompt"))
		case 2:
			doc.Append(tui.Text("visit " + ansi.Hyperlink("example", "https://example.org") + " now"))
		case 10:
			doc.Append(tui.Text(ansi.PromptStartMarker + "❯ second prompt"))
		default:
			doc.Append(tui.Text(fmt.Sprintf("body row %02d", i)))
		}
	}
	sv := tui.Scroll(doc).Primary().Scrollbar(tui.ScrollbarHidden)
	root := tui.VStack(sv.Fill())

	var openedURL string
	app := tui.New(tui.Options{
		Terminal:  ht,
		OnOpenURL: func(u string) { openedURL = u },
	})
	app.SetRoot(root)
	app.RenderNow()

	app.DispatchEvent(tui.MouseEvent{Type: tui.MousePress, Button: tui.MouseLeft, ScreenX: 7, ScreenY: 2})
	app.DispatchEvent(tui.MouseEvent{Type: tui.MouseRelease, Button: tui.MouseLeft, ScreenX: 7, ScreenY: 2})
	if openedURL != "https://example.org" {
		t.Fatalf("openedURL = %q, want https://example.org", openedURL)
	}

	if !app.JumpNextPrompt() || sv.ScrollTop() != 10 {
		t.Fatalf("JumpNextPrompt scrollTop = %d, want 10", sv.ScrollTop())
	}
	if !app.JumpPrevPrompt() || sv.ScrollTop() != 0 {
		t.Fatalf("JumpPrevPrompt scrollTop = %d, want 0", sv.ScrollTop())
	}

	app.DispatchEvent(tui.MouseEvent{Type: tui.MousePress, Button: tui.MouseLeft, ScreenX: 0, ScreenY: 1})
	app.DispatchEvent(tui.MouseEvent{Type: tui.MouseDrag, Button: tui.MouseLeft, ScreenX: 5, ScreenY: 7})
	app.DispatchEvent(tui.MouseEvent{Type: tui.MouseRelease, Button: tui.MouseLeft, ScreenX: 5, ScreenY: 7})
	if sv.ScrollTop() == 0 {
		t.Fatalf("expected selection edge drag to auto-scroll ScrollView")
	}
	if app.Selection() == "" {
		t.Fatalf("expected non-empty selection after edge drag")
	}
}

func TestInlineTrailingShrinkLeavesNoGhostRows(t *testing.T) {
	ht := term.NewHeadless(40, 10)
	txt := tui.Text("line-0\nline-1\nline-2\nline-3\nline-4")
	app := tui.New(tui.Options{Terminal: ht, Mode: tui.ModeInline})
	app.SetRoot(txt)
	app.RenderNow()

	txt.Set("line-0\nline-1")
	app.RequestRender()
	app.RenderNow()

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
	app := tui.New(tui.Options{Terminal: ht})
	app.SetRoot(tui.Text("background transcript line"))

	dismissed := false
	modal := tui.Box(tui.Text("Modal")).Border(tui.BorderRounded)
	handle := app.ShowOverlay(modal, tui.OverlayOptions{
		Anchor:          tui.AnchorCenter,
		Width:           tui.Percent(80),
		MaxWidth:        72,
		BackdropDim:     true,
		OnBackdropClick: func() { dismissed = true },
	})
	app.RenderNow()

	bounds, ok := handle.Bounds()
	if !ok || bounds.Width != 72 {
		t.Fatalf("expected MaxWidth clamp to 72 on 160-col screen, got %+v (ok=%v)", bounds, ok)
	}
	if !strings.Contains(ht.RawOutput(), "\x1b[2m") {
		t.Fatalf("expected BackdropDim to emit SGR dim on underlying rows")
	}

	app.DispatchEvent(tui.MouseEvent{Type: tui.MousePress, Button: tui.MouseLeft, ScreenX: 1, ScreenY: 1})
	if !dismissed {
		t.Fatalf("expected OnBackdropClick on left click outside overlay")
	}
}

func TestEditorNormalizesStandaloneCRPasteAndWindowsVisibleLines(t *testing.T) {
	ht := term.NewHeadless(140, 12)
	app := tui.New(tui.Options{Terminal: ht})
	ed := widget.NewEditor(widget.EditorOptions{
		Prompt:          "❭ ",
		MaxVisibleLines: 3,
	})
	app.SetRoot(ed)
	app.SetFocus(ed)

	app.DispatchEvent(tui.PasteEvent{Text: "请调用 AskUserQuestion 工具向我提 2 个问题\r  题为多选（multiSelect: true）"})
	app.RenderNow()

	if got := ed.Text(); strings.ContainsRune(got, '\r') {
		t.Fatalf("editor retained literal CR in text: %q", got)
	}
	screen := strings.Join(ht.ScreenLines(), "\n")
	if !strings.Contains(screen, "请调用 AskUserQuestion") || !strings.Contains(screen, "题为多选（multiSelect: true）") {
		t.Fatalf("CR paste overwrote line start on screen:\n%s", screen)
	}

	ed.SetText("line-1\rline-2\rline-3\rline-4\rline-5")
	app.RequestRender()
	app.RenderNow()
	windowed := strings.Join(ht.ScreenLines(), "\n")
	if !strings.Contains(windowed, "line-5") || strings.Contains(windowed, "line-1") {
		t.Fatalf("expected MaxVisibleLines=3 to window onto active tail line-5:\n%s", windowed)
	}
}

func TestRenderersStripStrayCarriageReturnFromLines(t *testing.T) {
	leaker := tui.Func(func(_ tui.RenderContext, _ int) []string {
		return []string{"prefix-kept\rOVERWRITE"}
	})
	for _, mode := range []tui.Mode{tui.ModeFullscreen, tui.ModeInline} {
		ht := term.NewHeadless(60, 6)
		app := tui.New(tui.Options{Terminal: ht, Mode: mode})
		app.SetRoot(leaker)
		app.RenderNow()
		if !strings.Contains(ht.ScreenLines()[0], "prefix-keptOVERWRITE") {
			t.Fatalf("mode %v failed to strip stray CR from rendered line: %q", mode, ht.ScreenLines()[0])
		}
	}
}

func TestUnifiedContainerLayoutConstraints(t *testing.T) {
	ht := term.NewHeadless(40, 8)
	doc := tui.NewList()
	for i := 0; i < 12; i++ {
		doc.Append(tui.Text(fmt.Sprintf("row-%02d", i)))
	}

	view := tui.Scroll(doc).PinBottom().Primary()
	prompt := tui.Box()
	footer := tui.Text("FOOTER")
	dock := tui.VStack(
		prompt.When(prompt.Active),
		tui.Box(tui.Rule()).Fixed(1),
		tui.Box(footer).Min(1),
	).Min(1)

	app := tui.New(tui.Options{Terminal: ht})
	app.SetRoot(tui.VStack(view.Fill(), dock))
	app.RenderNow()

	if !view.PinnedBottom() {
		t.Fatalf("expected ScrollView pinned to bottom")
	}
	screen := strings.Join(ht.ScreenLines(), "\n")
	if !strings.Contains(screen, "row-11") || !strings.Contains(screen, "FOOTER") {
		t.Fatalf("expected pinned tail and footer on screen:\n%s", screen)
	}

	// Dynamic swap via Box.Set + border styling.
	prompt.Set(tui.Box(tui.Text("APPROVE?")).Border(tui.BorderRounded).Title("Confirm"))
	app.RequestRender()
	app.RenderNow()
	withPrompt := strings.Join(ht.ScreenLines(), "\n")
	if !strings.Contains(withPrompt, "Confirm") || !strings.Contains(withPrompt, "APPROVE?") {
		t.Fatalf("expected bordered prompt mounted via Box.Set:\n%s", withPrompt)
	}

	// ScrollToTop / ScrollToBottom round-trip.
	view.ScrollToTop()
	app.RequestRender()
	app.RenderNow()
	if view.PinnedBottom() || view.ScrollTop() != 0 {
		t.Fatalf("ScrollToTop failed: top=%d pinned=%v", view.ScrollTop(), view.PinnedBottom())
	}
	view.ScrollToBottom()
	app.RequestRender()
	app.RenderNow()
	if !view.PinnedBottom() {
		t.Fatalf("ScrollToBottom should re-engage PinBottom")
	}
}

func TestOverlaySetHiddenAndFocusRestore(t *testing.T) {
	ht := term.NewHeadless(40, 10)
	ed := widget.NewEditor(widget.EditorOptions{Prompt: "> "})
	app := tui.New(tui.Options{Terminal: ht})
	app.SetRoot(ed)
	app.SetFocus(ed)

	ov := tui.Box(tui.Text("Overlay")).Border(tui.BorderRounded)
	h := app.ShowOverlay(ov, tui.OverlayOptions{Anchor: tui.AnchorCenter, Width: tui.Cells(20)})
	app.RenderNow()
	if app.Focused() != ov || h.Hidden() {
		t.Fatalf("expected overlay focused and visible")
	}

	h.SetHidden(true)
	app.RenderNow()
	if !h.Hidden() || app.Focused() != ed {
		t.Fatalf("expected hiding overlay to restore focus to editor, hidden=%v focused=%T", h.Hidden(), app.Focused())
	}

	h.Focus()
	app.RenderNow()
	if h.Hidden() || app.Focused() != ov {
		t.Fatalf("expected Focus() to unhide and re-focus overlay")
	}
}
