package tui

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
)

const defaultMinFrameInterval = 16 * time.Millisecond // ~60fps coalescing

// KeyListener intercepts keyboard events before they reach the focused
// component. Returning Handled=true consumes the event.
type KeyListener func(e term.KeyEvent) KeyResult

// Options configures an Engine instance.
type Options struct {
	Terminal         term.Terminal
	Mode             Mode
	ExitOutput       ExitOutput
	Theme            *theme.Theme
	ImageProtocol    *ansi.ImageProtocol // nil auto-detects on TTY (ImageProtocolNone on Headless)
	HardwareCursor   *bool               // defaults to true
	Mouse            *bool // defaults to true in ModeFullscreen
	CopyOnSelect     *bool // defaults to true in ModeFullscreen
	ClearOnShrink    bool
	MinFrameInterval time.Duration
	OnColorScheme    func(dark bool)
	OnCopy           func(text string) // optional host clipboard hook; OSC 52 is always emitted when nil
	OnOpenURL        func(url string)  // optional handler invoked when clicking an OSC 8 hyperlink
}

// Engine is the single-owner TUI runtime. All component state mutations, layout,
// and terminal writes occur on the Engine's Run goroutine; external goroutines
// update UI state safely via Update().
type Engine struct {
	terminal       term.Terminal
	renderer       renderer
	exitOutput     ExitOutput
	theme          *theme.Theme
	imageProtocol  ansi.ImageProtocol
	pendingRaw     strings.Builder
	hardwareCursor bool
	mouseEnabled   bool
	copyOnSelect   bool
	clearOnShrink  bool
	minInterval    time.Duration
	onColorScheme  func(dark bool)
	onCopy         func(string)
	onOpenURL      func(string)

	root             Component
	focused          Component
	overlays         []*overlayEntry
	focusOrderSeq    uint64
	keyListeners     []KeyListener
	mouseCapture     Component
	mouseCaptureRect Rect
	scrollbarDrag    *scrollbarDragState
	wheel            wheelAccelerator
	selection        selectionState
	search           searchState
	pressedURL       string

	lastFrame    *LayoutFrame
	lastOverlays []overlayLayout

	decoder        term.InputDecoder
	renderDirty    bool
	contentChanged bool
	lastRenderAt   time.Time

	mailbox chan func()
	stopCh  chan struct{}
	stopOnce sync.Once
	running bool
	mu      sync.Mutex
}

// New creates a new TUI Engine.
func New(opts Options) *Engine {
	t := opts.Terminal
	if t == nil {
		t = term.NewTTY()
	}
	th := opts.Theme
	if th == nil {
		th = theme.DefaultDark()
	}
	hwCursor := true
	if opts.HardwareCursor != nil {
		hwCursor = *opts.HardwareCursor
	}
	mouse := true
	if opts.Mouse != nil {
		mouse = *opts.Mouse
	}
	copyOnSelect := true
	if opts.CopyOnSelect != nil {
		copyOnSelect = *opts.CopyOnSelect
	}
	interval := opts.MinFrameInterval
	if interval <= 0 {
		interval = defaultMinFrameInterval
	}

	var r renderer
	if opts.Mode == ModeInline {
		r = &inlineRenderer{}
	} else {
		r = &fullscreenRenderer{}
	}

	var imgProto ansi.ImageProtocol
	if opts.ImageProtocol != nil {
		imgProto = *opts.ImageProtocol
	} else if _, isHeadless := t.(*term.Headless); !isHeadless {
		imgProto = ansi.DetectImageProtocol(os.Getenv)
	}

	return &Engine{
		terminal:       t,
		renderer:       r,
		exitOutput:     opts.ExitOutput,
		theme:          th,
		imageProtocol:  imgProto,
		hardwareCursor: hwCursor,
		mouseEnabled:   mouse,
		copyOnSelect:   copyOnSelect,
		clearOnShrink:  opts.ClearOnShrink,
		minInterval:    interval,
		onColorScheme:  opts.OnColorScheme,
		onCopy:         opts.OnCopy,
		onOpenURL:      opts.OnOpenURL,
		mailbox:        make(chan func(), 256),
		stopCh:         make(chan struct{}),
	}
}

// Mode returns the currently active screen mode.
func (e *Engine) Mode() Mode { return e.renderer.mode() }

// Theme returns the active immutable Theme snapshot.
func (e *Engine) Theme() *theme.Theme { return e.theme }

// ImageProtocol returns the active terminal inline image protocol.
func (e *Engine) ImageProtocol() ansi.ImageProtocol { return e.imageProtocol }

// SetImageProtocol overrides the active inline image protocol and re-renders.
func (e *Engine) SetImageProtocol(proto ansi.ImageProtocol) {
	if e.imageProtocol == proto {
		return
	}
	e.imageProtocol = proto
	InvalidateTree(e.root)
	for _, ov := range e.overlays {
		InvalidateTree(ov.comp)
	}
	e.RequestRender()
}

// ClearImages frees any uploaded terminal graphics (such as Kitty image buffers).
func (e *Engine) ClearImages() {
	if e.imageProtocol == ansi.ImageProtocolKitty || e.imageProtocol == ansi.ImageProtocolKittyPlaceholder {
		e.pendingRaw.WriteString(ansi.DeleteAllKittyImages())
		e.RequestRepaint()
	}
}

// SetRoot sets the root Component (typically a VStack or Container).
func (e *Engine) SetRoot(root Component) {
	e.root = root
	e.RequestRender()
}

// SetTheme swaps the active theme and recursively invalidates the entire tree
// and all overlays so every cached component re-renders with the new palette.
func (e *Engine) SetTheme(th *theme.Theme) {
	if th == nil {
		return
	}
	if e.theme != nil && th.Version <= e.theme.Version {
		th = th.WithVersion(e.theme.Version + 1)
	}
	e.theme = th
	InvalidateTree(e.root)
	for _, ov := range e.overlays {
		InvalidateTree(ov.comp)
	}
	e.RequestRender()
}

// SetMode switches between ModeFullscreen and ModeInline at runtime while
// preserving the exact same component tree and focus.
func (e *Engine) SetMode(mode Mode) {
	if e.renderer.mode() == mode {
		return
	}
	e.mu.Lock()
	running := e.running
	e.mu.Unlock()

	if running {
		e.renderer.leave(e.terminal, nil)
	}
	if mode == ModeInline {
		e.renderer = &inlineRenderer{}
	} else {
		e.renderer = &fullscreenRenderer{}
	}
	if running {
		e.renderer.enter(e.terminal, e.mouseEnabled)
	}
	e.RequestRender()
}

// AddKeyListener registers a global key interceptor invoked before focused components.
func (e *Engine) AddKeyListener(fn KeyListener) {
	e.keyListeners = append(e.keyListeners, fn)
}

// SetFocus transfers keyboard focus to comp (or clears focus when nil).
func (e *Engine) SetFocus(comp Component) {
	if e.focused == comp {
		return
	}
	if prev, ok := e.focused.(Focusable); ok {
		prev.SetFocused(false)
	}
	e.focused = comp
	if next, ok := comp.(Focusable); ok {
		next.SetFocused(true)
	}
	e.RequestRender()
}

// Focused returns the component that currently owns keyboard focus.
func (e *Engine) Focused() Component { return e.focused }

// ShowOverlay adds comp to the overlay stack and returns a handle to control it.
func (e *Engine) ShowOverlay(comp Component, opts OverlayOptions) *OverlayHandle {
	e.focusOrderSeq++
	entry := &overlayEntry{
		comp:       comp,
		opts:       opts,
		focusOrder: e.focusOrderSeq,
		preFocus:   e.focused,
	}
	e.overlays = append(e.overlays, entry)
	if !opts.NonCapturing {
		e.SetFocus(comp)
	}
	e.RequestRender()
	return &OverlayHandle{engine: e, entry: entry}
}

func (e *Engine) removeOverlay(target *overlayEntry) {
	idx := -1
	for i, ov := range e.overlays {
		if ov == target {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	e.overlays = append(e.overlays[:idx], e.overlays[idx+1:]...)
	if e.focused == target.comp {
		if top := e.topCapturingOverlay(); top != nil {
			e.SetFocus(top.comp)
		} else {
			e.SetFocus(target.preFocus)
		}
	}
	e.RequestRender()
}

func (e *Engine) focusOverlay(target *overlayEntry) {
	e.focusOrderSeq++
	target.focusOrder = e.focusOrderSeq
	target.hidden = false
	e.SetFocus(target.comp)
	e.RequestRender()
}

func (e *Engine) reconcileOverlayFocus() {
	if top := e.topCapturingOverlay(); top != nil {
		if e.focused != top.comp {
			e.SetFocus(top.comp)
		}
	}
}

func (e *Engine) topCapturingOverlay() *overlayEntry {
	size := e.terminal.Size()
	var best *overlayEntry
	for _, ov := range e.overlays {
		if ov.opts.NonCapturing || !ov.isVisible(size.Width, size.Height) {
			continue
		}
		if best == nil || ov.focusOrder > best.focusOrder {
			best = ov
		}
	}
	return best
}

// RequestRender schedules a frame where component content may have changed.
func (e *Engine) RequestRender() {
	e.renderDirty = true
	e.contentChanged = true
}

// RequestRepaint schedules a frame where only viewport state changed (such as
// scroll offset, selection, or search), reusing cached component output in
// O(viewport).
func (e *Engine) RequestRepaint() {
	e.renderDirty = true
}

// Update safely schedules fn to run on the Engine's single UI goroutine.
// Call this from background goroutines (LLM streams, timers, workers) to mutate
// component state without locks.
func (e *Engine) Update(fn func()) {
	if fn == nil {
		return
	}
	select {
	case e.mailbox <- fn:
	case <-e.stopCh:
	}
}

// Stop signals Run() to exit cleanly. Safe to call from any goroutine.
func (e *Engine) Stop() {
	e.stopOnce.Do(func() {
		close(e.stopCh)
	})
}

// Selection returns the currently selected plain text in ModeFullscreen.
func (e *Engine) Selection() string {
	return e.selection.extractText(e.primaryDocLines())
}

// ClearSelection clears any active fullscreen text selection.
func (e *Engine) ClearSelection() {
	if !e.selection.active {
		return
	}
	e.selection.clear()
	e.RequestRepaint()
}

// CopySelection copies the active fullscreen text selection to the clipboard
// (via OnCopy if configured, otherwise via OSC 52).
func (e *Engine) CopySelection() bool {
	text := e.Selection()
	if text == "" {
		return false
	}
	if e.onCopy != nil {
		e.onCopy(text)
	} else {
		_, _ = e.terminal.Write([]byte(ansi.OSC52(text)))
	}
	return true
}

// StartSearch opens the fullscreen in-page search bar over the primary ScrollView.
func (e *Engine) StartSearch() {
	if e.renderer.mode() != ModeFullscreen {
		return
	}
	e.search.open()
	e.RequestRepaint()
}

// CloseSearch dismisses the fullscreen in-page search bar.
func (e *Engine) CloseSearch() {
	if !e.search.active {
		return
	}
	e.search.close()
	e.RequestRepaint()
}

// SearchActive reports whether fullscreen in-page search is currently open.
func (e *Engine) SearchActive() bool { return e.search.active }

// JumpPrevPrompt scrolls the primary ScrollView to the previous row marked with
// ansi.PromptStartMarker (OSC 133;A). Returns true if the viewport moved.
func (e *Engine) JumpPrevPrompt() bool {
	return e.jumpPrompt(-1)
}

// JumpNextPrompt scrolls the primary ScrollView to the next row marked with
// ansi.PromptStartMarker (OSC 133;A). Returns true if the viewport moved.
func (e *Engine) JumpNextPrompt() bool {
	return e.jumpPrompt(1)
}

func (e *Engine) jumpPrompt(dir int) bool {
	if e.lastFrame == nil || e.lastFrame.PrimaryScrollView == nil {
		return false
	}
	sv := e.lastFrame.PrimaryScrollView
	lines := e.primaryDocLines()
	var prompts []int
	for i, l := range lines {
		if _, isPrompt := ansi.StripPromptMarkers(l); isPrompt {
			prompts = append(prompts, i)
		}
	}
	if len(prompts) == 0 {
		return false
	}
	cur := sv.ScrollTop()
	target := -1
	if dir < 0 {
		for i := len(prompts) - 1; i >= 0; i-- {
			if prompts[i] < cur {
				target = prompts[i]
				break
			}
		}
	} else {
		for _, p := range prompts {
			if p > cur {
				target = p
				break
			}
		}
	}
	if target < 0 {
		return false
	}
	sv.ScrollTo(target)
	e.RequestRepaint()
	return true
}

// Suspend restores the terminal, suspends the process with SIGTSTP, and
// re-enters the TUI with a full redraw on SIGCONT.
func (e *Engine) Suspend() {
	e.mu.Lock()
	running := e.running
	e.mu.Unlock()
	if !running {
		return
	}
	e.renderer.leave(e.terminal, nil)
	_ = e.terminal.Stop()
	term.SuspendProcess()
	_ = e.terminal.Start(
		func(data []byte) { e.Update(func() { e.handleRawInput(data) }) },
		func(_ term.Size) { e.Update(func() { e.RequestRender() }) },
	)
	e.renderer.enter(e.terminal, e.mouseEnabled)
	e.RequestRender()
	e.RenderNow()
}

func (e *Engine) primaryDocLines() []string {
	if e.lastFrame == nil || e.lastFrame.PrimaryScrollView == nil {
		return nil
	}
	if box := findScrollViewBox(e.lastFrame.Root, e.lastFrame.PrimaryScrollView); box != nil {
		return box.ScrollLines
	}
	return nil
}

// RenderNow synchronously executes one render pass on the current goroutine.
// Useful in deterministic headless tests or immediate flushes.
func (e *Engine) RenderNow() {
	if e.root == nil {
		return
	}
	var raw strings.Builder
	if e.pendingRaw.Len() > 0 {
		raw.WriteString(e.pendingRaw.String())
		e.pendingRaw.Reset()
	}
	ctx := RenderContext{
		Theme:         e.theme,
		Viewport:      e.terminal.Size(),
		ImageProtocol: e.imageProtocol,
		EmitRaw: func(seq string) {
			raw.WriteString(seq)
		},
	}
	res := e.renderer.render(e.terminal, e.root, e.overlays, ctx, renderOptions{
		contentChanged: e.contentChanged,
		hardwareCursor: e.hardwareCursor,
		clearOnShrink:  e.clearOnShrink,
		rawPreamble:    &raw,
		selection:      &e.selection,
		search:         &e.search,
	})
	e.lastFrame = res.frame
	e.lastOverlays = res.overlays
	e.renderDirty = false
	e.contentChanged = false
	e.lastRenderAt = time.Now()
}

// Run starts the terminal and runs the single-owner event/render loop until
// ctx is canceled or Stop() is called. Always restores terminal state on exit,
// even if a panic occurs.
func (e *Engine) Run(ctx context.Context) error {
	if err := e.terminal.Start(
		func(data []byte) {
			e.Update(func() { e.handleRawInput(data) })
		},
		func(sz term.Size) {
			e.Update(func() {
				e.RequestRender()
			})
		},
	); err != nil {
		return err
	}

	e.mu.Lock()
	e.running = true
	e.mu.Unlock()

	termSig := make(chan os.Signal, 2)
	term.NotifyTermination(termSig)
	defer term.StopSignals(termSig)

	e.renderer.enter(e.terminal, e.mouseEnabled)

	defer func() {
		panicked := recover()
		var dump []string
		if panicked == nil && e.renderer.mode() == ModeFullscreen && e.exitOutput == ExitDumpTranscript && e.root != nil {
			size := e.terminal.Size()
			ctx := RenderContext{Theme: e.theme, Viewport: size}
			raw := e.root.Render(ctx, max(1, size.Width)).Rows
			dump = make([]string, len(raw))
			for i, l := range raw {
				clean, _ := ansi.StripPromptMarkers(l)
				dump[i] = ansi.StripMarkers(clean)
			}
		}
		if e.renderer.mode() == ModeFullscreen &&
			(e.imageProtocol == ansi.ImageProtocolKitty || e.imageProtocol == ansi.ImageProtocolKittyPlaceholder) {
			_, _ = e.terminal.Write([]byte(ansi.DeleteAllKittyImages()))
		}
		e.renderer.leave(e.terminal, dump)
		_ = e.terminal.Stop()
		e.mu.Lock()
		e.running = false
		e.mu.Unlock()
		if panicked != nil {
			panic(panicked)
		}
	}()

	// Initial paint.
	e.contentChanged = true
	e.RenderNow()

	var renderTimer *time.Timer
	var timerCh <-chan time.Time

	scheduleRender := func() {
		if !e.renderDirty {
			return
		}
		elapsed := time.Since(e.lastRenderAt)
		if elapsed >= e.minInterval {
			if renderTimer != nil {
				renderTimer.Stop()
				timerCh = nil
			}
			e.RenderNow()
			return
		}
		if timerCh == nil {
			wait := e.minInterval - elapsed
			if renderTimer == nil {
				renderTimer = time.NewTimer(wait)
			} else {
				renderTimer.Reset(wait)
			}
			timerCh = renderTimer.C
		}
	}

	defer func() {
		if renderTimer != nil {
			renderTimer.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-termSig:
			return nil
		case <-e.stopCh:
			return nil
		case fn := <-e.mailbox:
			fn()
			// Drain all immediately queued mailbox items before rendering (coalescing).
			for draining := true; draining; {
				select {
				case next := <-e.mailbox:
					next()
				default:
					draining = false
				}
			}
			scheduleRender()
		case <-timerCh:
			timerCh = nil
			if e.renderDirty {
				e.RenderNow()
			}
		}
	}
}

func (e *Engine) handleRawInput(data []byte) {
	events := e.decoder.Feed(data)
	for _, ev := range events {
		e.dispatchEvent(ev)
	}
}

// DispatchEvent delivers a single decoded terminal event on the UI goroutine.
// Exposed for deterministic headless tests.
func (e *Engine) DispatchEvent(ev term.Event) {
	e.dispatchEvent(ev)
}

func (e *Engine) dispatchEvent(ev term.Event) {
	switch msg := ev.(type) {
	case term.KeyEvent:
		if e.search.active {
			var sv *ScrollView
			if e.lastFrame != nil {
				sv = e.lastFrame.PrimaryScrollView
			}
			if handled, needRender := e.search.handleKey(msg, e.primaryDocLines(), sv); handled {
				if needRender {
					e.RequestRepaint()
				}
				return
			}
		}
		if e.selection.active && msg.Code == term.KeyEscape {
			e.ClearSelection()
			return
		}
		for _, listener := range e.keyListeners {
			res := listener(msg)
			if res.Quit {
				e.Stop()
				return
			}
			if res.Handled {
				if res.Render {
					e.RequestRender()
				}
				return
			}
		}
		// Fullscreen viewport PgUp/PgDn fallback when focused component doesn't handle them.
		if e.focused != nil {
			if kh, ok := e.focused.(KeyHandler); ok {
				res := kh.HandleKey(msg)
				if res.Quit {
					e.Stop()
					return
				}
				if res.Handled {
					if res.Render {
						e.RequestRender()
					}
					return
				}
			}
		}
		if e.renderer.mode() == ModeFullscreen && e.lastFrame != nil && e.lastFrame.PrimaryScrollView != nil {
			sv := e.lastFrame.PrimaryScrollView
			page := max(1, sv.ViewportHeight()-2)
			switch msg.Code {
			case term.KeyPgUp:
				if sv.ScrollBy(-page) != 0 {
					e.RequestRepaint()
				}
			case term.KeyPgDown:
				if sv.ScrollBy(page) != 0 {
					e.RequestRepaint()
				}
			}
		}

	case term.PasteEvent:
		if e.focused != nil {
			if ph, ok := e.focused.(PasteHandler); ok {
				res := ph.HandlePaste(msg)
				if res.Quit {
					e.Stop()
					return
				}
				if res.Handled && res.Render {
					e.RequestRender()
				}
			}
		}

	case term.MouseEvent:
		e.dispatchMouse(msg)

	case term.ResizeEvent:
		e.RequestRender()

	case term.ColorSchemeEvent:
		if e.onColorScheme != nil {
			e.onColorScheme(msg.Dark)
		}
	}
}

func (e *Engine) dispatchMouse(ev term.MouseEvent) {
	if e.renderer.mode() != ModeFullscreen {
		return
	}

	// Active scrollbar drag takes priority over all other mouse routing.
	if e.scrollbarDrag != nil {
		switch ev.Type {
		case term.MouseDrag, term.MouseMove:
			target := e.scrollbarDrag.scrollForRow(ev.ScreenY)
			if target != e.scrollbarDrag.sv.ScrollTop() {
				e.scrollbarDrag.sv.ScrollTo(target)
				e.RequestRepaint()
			}
		case term.MouseRelease:
			e.scrollbarDrag = nil
		}
		return
	}

	// Active fullscreen text selection drag (with automatic edge-scroll).
	if e.selection.dragging {
		scrolled := false
		if e.lastFrame != nil && e.lastFrame.PrimaryScrollView != nil {
			sv := e.lastFrame.PrimaryScrollView
			if box := findScrollViewBox(e.lastFrame.Root, sv); box != nil {
				if ev.ScreenY < box.Clip.Y {
					scrolled = sv.ScrollBy(ev.ScreenY-box.Clip.Y) != 0
				} else if ev.ScreenY >= box.Clip.Y+box.Clip.Height {
					scrolled = sv.ScrollBy(ev.ScreenY-(box.Clip.Y+box.Clip.Height-1)) != 0
				}
			}
		}
		if pt, ok := e.screenToDocPointClamped(ev.ScreenX, ev.ScreenY); ok {
			prevAnchor, prevFocus, prevActive := e.selection.anchor, e.selection.focus, e.selection.active
			e.selection.dragTo(pt, e.primaryDocLines())
			if scrolled || e.selection.anchor != prevAnchor || e.selection.focus != prevFocus || e.selection.active != prevActive {
				e.RequestRepaint()
			}
		} else if scrolled {
			e.RequestRepaint()
		}
		if ev.Type == term.MouseRelease {
			e.selection.endDrag()
			if e.pressedURL != "" && !e.selection.active && e.onOpenURL != nil {
				url := e.pressedURL
				e.pressedURL = ""
				e.onOpenURL(url)
				return
			}
			e.pressedURL = ""
			if e.copyOnSelect && e.selection.active {
				e.CopySelection()
			}
			e.RequestRepaint()
		}
		return
	}

	// Active drag capture routes directly to the capturing component.
	if e.mouseCapture != nil {
		local := ev
		local.X = ev.ScreenX - e.mouseCaptureRect.X
		local.Y = ev.ScreenY - e.mouseCaptureRect.Y
		local.Width = e.mouseCaptureRect.Width
		local.Height = e.mouseCaptureRect.Height
		if mh, ok := e.mouseCapture.(MouseHandler); ok {
			res := mh.HandleMouse(local)
			if res.Render {
				e.RequestRender()
			}
		}
		if ev.Type == term.MouseRelease {
			e.mouseCapture = nil
		}
		return
	}

	// Check overlays topmost-first.
	for i := len(e.lastOverlays) - 1; i >= 0; i-- {
		ol := e.lastOverlays[i]
		rect := ol.rect
		if !rect.Contains(ev.ScreenX, ev.ScreenY) {
			continue
		}
		local := ev
		local.X = ev.ScreenX - rect.X
		local.Y = ev.ScreenY - rect.Y
		local.Width = rect.Width
		local.Height = rect.Height
		if mh, ok := ol.entry.comp.(MouseHandler); ok {
			res := mh.HandleMouse(local)
			if res.Focus {
				e.focusOverlay(ol.entry)
			}
			if res.Capture && ev.Type == term.MousePress {
				e.mouseCapture = ol.entry.comp
				e.mouseCaptureRect = rect
			}
			if res.Render {
				e.RequestRender()
			}
		}
		return
	}

	// Click landed outside every visible overlay: if a capturing modal overlay
	// is open, invoke its OnBackdropClick (if set) and absorb the press so we
	// never accidentally start selecting text behind a modal dialog.
	if ev.Type == term.MousePress && ev.Button == term.MouseLeft {
		if top := e.topCapturingOverlay(); top != nil {
			if top.opts.OnBackdropClick != nil {
				top.opts.OnBackdropClick()
				e.RequestRender()
				return
			}
			if top.opts.BackdropDim {
				return
			}
		}
	}

	// Route through LayoutFrame hit boxes (deepest first).
	if e.lastFrame == nil {
		return
	}
	path := e.lastFrame.HitTest(ev.ScreenX, ev.ScreenY)

	// Scrollbar press/drag check on any ScrollView in the hit path.
	if ev.Type == term.MousePress && ev.Button == term.MouseLeft {
		for _, box := range path {
			if box.ScrollView == nil {
				continue
			}
			if geo, ok := ScrollbarGeometryFor(box); ok && ev.ScreenX == geo.Column &&
				ev.ScreenY >= geo.TrackTop && ev.ScreenY < geo.TrackTop+geo.TrackHeight {
				sv := box.ScrollView
				grab := geo.ThumbHeight / 2
				if ev.ScreenY >= geo.ThumbTop && ev.ScreenY < geo.ThumbTop+geo.ThumbHeight {
					grab = ev.ScreenY - geo.ThumbTop
				}
				drag := &scrollbarDragState{
					sv:           sv,
					trackTop:     geo.TrackTop,
					trackHeight:  geo.TrackHeight,
					thumbHeight:  geo.ThumbHeight,
					grabOffset:   grab,
					maxScrollTop: geo.MaxScrollTop,
				}
				e.scrollbarDrag = drag
				sv.ScrollTo(drag.scrollForRow(ev.ScreenY))
				e.RequestRepaint()
				return
			}
		}
	}

	for _, box := range path {
		if mh, ok := box.Component.(MouseHandler); ok {
			local := ev
			local.X = ev.ScreenX - box.Rect.X
			local.Y = ev.ScreenY - box.Rect.Y
			local.Width = box.Rect.Width
			local.Height = box.Rect.Height
			res := mh.HandleMouse(local)
			if res.Handled || res.Focus || res.Capture {
				if res.Focus {
					e.SetFocus(box.Component)
				}
				if res.Capture && ev.Type == term.MousePress {
					e.mouseCapture = box.Component
					e.mouseCaptureRect = box.Rect
				}
				if res.Render {
					e.RequestRender()
				}
				return
			}
		}
	}

	// Unhandled left press inside the primary ScrollView starts text selection
	// (and notes any OSC 8 hyperlink under the pointer for click-to-open).
	if ev.Type == term.MousePress && ev.Button == term.MouseLeft {
		if pt, ok := e.screenToDocPoint(ev.ScreenX, ev.ScreenY); ok {
			docLines := e.primaryDocLines()
			e.pressedURL = ""
			if pt.Row >= 0 && pt.Row < len(docLines) {
				e.pressedURL = ansi.LinkAt(docLines[pt.Row], pt.Col)
			}
			e.selection.startPress(pt, docLines, time.Now())
			e.RequestRepaint()
			return
		}
		if e.selection.active {
			e.ClearSelection()
		}
	}

	// Unhandled wheel scrolls the nearest ScrollView with smooth acceleration.
	if ev.Type == term.MouseWheel {
		delta := e.wheel.step(ev.WheelDelta, time.Now())
		for _, box := range path {
			if box.ScrollView != nil {
				if box.ScrollView.ScrollBy(delta) != 0 {
					e.RequestRepaint()
				}
				return
			}
		}
	}
}

func (e *Engine) screenToDocPoint(screenX, screenY int) (docPoint, bool) {
	if e.lastFrame == nil || e.lastFrame.PrimaryScrollView == nil {
		return docPoint{}, false
	}
	sv := e.lastFrame.PrimaryScrollView
	box := findScrollViewBox(e.lastFrame.Root, sv)
	if box == nil || !box.Clip.Contains(screenX, screenY) {
		return docPoint{}, false
	}
	cw := sv.contentWidth(box.Rect.Width)
	localCol := clampInt(screenX-box.Rect.X, 0, max(0, cw))
	docRow := sv.ScrollTop() + (screenY - box.Rect.Y)
	if docRow < 0 || docRow >= len(box.ScrollLines) {
		return docPoint{}, false
	}
	return docPoint{Row: docRow, Col: localCol}, true
}

func (e *Engine) screenToDocPointClamped(screenX, screenY int) (docPoint, bool) {
	if e.lastFrame == nil || e.lastFrame.PrimaryScrollView == nil {
		return docPoint{}, false
	}
	sv := e.lastFrame.PrimaryScrollView
	box := findScrollViewBox(e.lastFrame.Root, sv)
	if box == nil || len(box.ScrollLines) == 0 {
		return docPoint{}, false
	}
	clampedY := clampInt(screenY, box.Clip.Y, box.Clip.Y+max(0, box.Clip.Height-1))
	cw := sv.contentWidth(box.Rect.Width)
	localCol := clampInt(screenX-box.Rect.X, 0, max(0, cw))
	docRow := clampInt(sv.ScrollTop()+(clampedY-box.Rect.Y), 0, len(box.ScrollLines)-1)
	return docPoint{Row: docRow, Col: localCol}, true
}
