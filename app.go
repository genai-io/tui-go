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
// component. Returning true consumes the event and schedules a render.
type KeyListener func(e KeyEvent) bool

type keyBinding struct {
	key string
	fn  func()
}

// Options configures an App instance. Zero values select sensible defaults:
// ModeFullscreen, DefaultDark theme, hardware IME cursor, mouse & copy-on-select
// enabled, and ~60fps frame coalescing.
type Options struct {
	Terminal              term.Terminal
	Mode                  Mode
	ExitOutput            ExitOutput
	Theme                 *theme.Theme
	ImageProtocol         *ansi.ImageProtocol // nil auto-detects on TTY (ImageProtocolNone on Headless)
	DisableHardwareCursor bool
	DisableMouse          bool
	DisableCopyOnSelect   bool
	ClearOnShrink         bool
	MinFrameInterval      time.Duration
	OnColorScheme         func(dark bool)
	OnCopy                func(text string) // optional host clipboard hook; OSC 52 is emitted when nil
	OnOpenURL             func(url string)  // optional handler invoked when clicking an OSC 8 hyperlink
}

// App is the single-owner TUI runtime. All component state mutations, layout,
// and terminal writes occur on App.Run's goroutine; background goroutines
// update UI state safely via Update().
type App struct {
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

	root               Component
	focused            Component
	overlays           []*overlayEntry
	focusOrderSeq      uint64
	keyBindings        []keyBinding
	keyListeners       []KeyListener
	mouseCapture       Component
	mouseCaptureRect   Rect
	scrollbarDrag      *scrollbarDragState
	wheel              wheelAccelerator
	selection          selectionState
	search             searchState
	pressedURL         string
	pressedDocPoint    docPoint
	hasPressedDocPoint bool

	lastFrame    *LayoutFrame
	lastOverlays []overlayLayout

	decoder        term.InputDecoder
	renderDirty    bool
	contentChanged bool
	lastRenderAt   time.Time

	mailbox  chan func()
	stopCh   chan struct{}
	stopOnce sync.Once
	running  bool
	mu       sync.Mutex
}

// New creates a new TUI App.
func New(opts Options) *App {
	t := opts.Terminal
	if t == nil {
		t = term.NewTTY()
	}
	th := opts.Theme
	if th == nil {
		th = theme.DefaultDark()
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

	return &App{
		terminal:       t,
		renderer:       r,
		exitOutput:     opts.ExitOutput,
		theme:          th,
		imageProtocol:  imgProto,
		hardwareCursor: !opts.DisableHardwareCursor,
		mouseEnabled:   !opts.DisableMouse,
		copyOnSelect:   !opts.DisableCopyOnSelect,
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
func (a *App) Mode() Mode { return a.renderer.mode() }

// Theme returns the active immutable Theme snapshot.
func (a *App) Theme() *theme.Theme { return a.theme }

// ImageProtocol returns the active terminal inline image protocol.
func (a *App) ImageProtocol() ansi.ImageProtocol { return a.imageProtocol }

// SetImageProtocol overrides the active inline image protocol and re-renders.
func (a *App) SetImageProtocol(proto ansi.ImageProtocol) {
	if a.imageProtocol == proto {
		return
	}
	a.imageProtocol = proto
	InvalidateTree(a.root)
	for _, ov := range a.overlays {
		InvalidateTree(ov.comp)
	}
	a.RequestRender()
}

// ClearImages frees any uploaded terminal graphics (such as Kitty image buffers).
func (a *App) ClearImages() {
	if a.imageProtocol == ansi.ImageProtocolKitty || a.imageProtocol == ansi.ImageProtocolKittyPlaceholder {
		a.pendingRaw.WriteString(ansi.DeleteAllKittyImages())
		a.RequestRepaint()
	}
}

// SetRoot sets the root Component (typically a VStack or List).
func (a *App) SetRoot(root Component) {
	a.root = root
	a.RequestRender()
}

// SetTheme swaps the active theme and recursively invalidates the entire tree
// and all overlays so every cached component re-renders with the new palette.
func (a *App) SetTheme(th *theme.Theme) {
	if th == nil {
		return
	}
	if a.theme != nil && th.Version <= a.theme.Version {
		th = th.WithVersion(a.theme.Version + 1)
	}
	a.theme = th
	InvalidateTree(a.root)
	for _, ov := range a.overlays {
		InvalidateTree(ov.comp)
	}
	a.RequestRender()
}

// SetMode switches between ModeFullscreen and ModeInline at runtime while
// preserving the exact same component tree and focus.
func (a *App) SetMode(mode Mode) {
	if a.renderer.mode() == mode {
		return
	}
	a.mu.Lock()
	running := a.running
	a.mu.Unlock()

	if running {
		a.renderer.leave(a.terminal, nil)
	}
	if mode == ModeInline {
		a.renderer = &inlineRenderer{}
	} else {
		a.renderer = &fullscreenRenderer{}
	}
	if running {
		a.renderer.enter(a.terminal, a.mouseEnabled)
	}
	a.RequestRender()
}

// Bind registers a global shortcut matching KeyEvent.String() (for example
// "ctrl+c", "ctrl+f", "ctrl+p"). Bound shortcuts run before focused components.
func (a *App) Bind(key string, fn func()) {
	if key == "" || fn == nil {
		return
	}
	a.keyBindings = append(a.keyBindings, keyBinding{key: key, fn: fn})
}

// OnKey registers a global key interceptor invoked before focused components.
// Returning true consumes the event and schedules a frame render.
func (a *App) OnKey(fn KeyListener) {
	if fn == nil {
		return
	}
	a.keyListeners = append(a.keyListeners, fn)
}

// SetFocus transfers keyboard focus to comp (or clears focus when nil).
func (a *App) SetFocus(comp Component) {
	if a.focused == comp {
		return
	}
	if prev, ok := a.focused.(Focusable); ok {
		prev.SetFocused(false)
	}
	a.focused = comp
	if next, ok := comp.(Focusable); ok {
		next.SetFocused(true)
	}
	a.RequestRender()
}

// Focused returns the component that currently owns keyboard focus.
func (a *App) Focused() Component { return a.focused }

// ShowOverlay adds comp to the overlay stack and returns a handle to control it.
func (a *App) ShowOverlay(comp Component, opts OverlayOptions) *OverlayHandle {
	a.focusOrderSeq++
	entry := &overlayEntry{
		comp:       comp,
		opts:       opts,
		focusOrder: a.focusOrderSeq,
		preFocus:   a.focused,
	}
	a.overlays = append(a.overlays, entry)
	if !opts.NonCapturing {
		a.SetFocus(comp)
	}
	a.RequestRender()
	return &OverlayHandle{app: a, entry: entry}
}

func (a *App) removeOverlay(target *overlayEntry) {
	idx := -1
	for i, ov := range a.overlays {
		if ov == target {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	a.overlays = append(a.overlays[:idx], a.overlays[idx+1:]...)
	if a.focused == target.comp {
		if top := a.topCapturingOverlay(); top != nil {
			a.SetFocus(top.comp)
		} else {
			a.SetFocus(target.preFocus)
		}
	}
	a.RequestRender()
}

func (a *App) focusOverlay(target *overlayEntry) {
	a.focusOrderSeq++
	target.focusOrder = a.focusOrderSeq
	target.hidden = false
	a.SetFocus(target.comp)
	a.RequestRender()
}

func (a *App) reconcileOverlayFocus(hiddenEntry *overlayEntry) {
	if top := a.topCapturingOverlay(); top != nil {
		if a.focused != top.comp {
			a.SetFocus(top.comp)
		}
		return
	}
	if hiddenEntry != nil && a.focused == hiddenEntry.comp {
		a.SetFocus(hiddenEntry.preFocus)
	}
}

func (a *App) topCapturingOverlay() *overlayEntry {
	size := a.terminal.Size()
	var best *overlayEntry
	for _, ov := range a.overlays {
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
func (a *App) RequestRender() {
	a.renderDirty = true
	a.contentChanged = true
}

// RequestRepaint schedules a frame where only viewport state changed (such as
// scroll offset, selection, or search).
func (a *App) RequestRepaint() {
	a.renderDirty = true
}

func (a *App) postInternal(fn func()) {
	if fn == nil {
		return
	}
	select {
	case a.mailbox <- fn:
	case <-a.stopCh:
	}
}

// Update safely schedules fn to run on App's single UI goroutine and schedules
// a coalesced frame render upon completion. Call this from background goroutines
// (LLM streams, timers, workers) to mutate component state without locks.
func (a *App) Update(fn func()) {
	if fn == nil {
		return
	}
	a.postInternal(func() {
		fn()
		a.RequestRender()
	})
}

// Quit signals Run() to exit cleanly. Safe to call from any goroutine.
func (a *App) Quit() {
	a.stopOnce.Do(func() {
		close(a.stopCh)
	})
}

// Stop is an alias for Quit.
func (a *App) Stop() { a.Quit() }

// Done returns a channel that is closed when Quit/Stop has been called.
func (a *App) Done() <-chan struct{} { return a.stopCh }

// Selection returns the currently selected plain text in ModeFullscreen.
func (a *App) Selection() string {
	return a.selection.extractText(a.primaryDoc())
}

// ClearSelection clears any active fullscreen text selection.
func (a *App) ClearSelection() {
	if !a.selection.active {
		return
	}
	a.selection.clear()
	a.RequestRepaint()
}

// CopySelection copies the active fullscreen text selection to the clipboard
// (via OnCopy if configured, otherwise via OSC 52).
func (a *App) CopySelection() bool {
	text := a.Selection()
	if text == "" {
		return false
	}
	if a.onCopy != nil {
		a.onCopy(text)
	} else {
		_, _ = a.terminal.Write([]byte(ansi.OSC52(text)))
	}
	return true
}

// StartSearch opens the fullscreen in-page search bar over the primary ScrollView.
func (a *App) StartSearch() {
	if a.renderer.mode() != ModeFullscreen {
		return
	}
	a.search.open()
	a.RequestRepaint()
}

// CloseSearch dismisses the fullscreen in-page search bar.
func (a *App) CloseSearch() {
	if !a.search.active {
		return
	}
	a.search.close()
	a.RequestRepaint()
}

// SearchActive reports whether fullscreen in-page search is currently open.
func (a *App) SearchActive() bool { return a.search.active }

// JumpPrevPrompt scrolls the primary ScrollView to the previous row marked with
// ansi.PromptStartMarker (OSC 133;A). Returns true if the viewport moved.
func (a *App) JumpPrevPrompt() bool { return a.jumpPrompt(-1) }

// JumpNextPrompt scrolls the primary ScrollView to the next row marked with
// ansi.PromptStartMarker (OSC 133;A). Returns true if the viewport moved.
func (a *App) JumpNextPrompt() bool { return a.jumpPrompt(1) }

func (a *App) jumpPrompt(dir int) bool {
	if a.lastFrame == nil || a.lastFrame.PrimaryScrollView == nil {
		return false
	}
	sv := a.lastFrame.PrimaryScrollView
	doc := a.primaryDoc()
	n := doc.Len()
	cur := sv.ScrollTop()
	target := -1
	if dir < 0 {
		for i := min(cur-1, n-1); i >= 0; i-- {
			if _, isPrompt := ansi.StripPromptMarkers(doc.Row(i)); isPrompt {
				target = i
				break
			}
		}
	} else {
		for i := max(0, cur+1); i < n; i++ {
			if _, isPrompt := ansi.StripPromptMarkers(doc.Row(i)); isPrompt {
				target = i
				break
			}
		}
	}
	if target < 0 {
		return false
	}
	sv.ScrollTo(target)
	a.RequestRepaint()
	return true
}

// Suspend restores the terminal, suspends the process with SIGTSTP, and
// re-enters the TUI with a full redraw on SIGCONT.
func (a *App) Suspend() {
	a.mu.Lock()
	running := a.running
	a.mu.Unlock()
	if !running {
		return
	}
	a.renderer.leave(a.terminal, nil)
	_ = a.terminal.Stop()
	term.SuspendProcess()
	_ = a.terminal.Start(
		func(data []byte) { a.postInternal(func() { a.handleRawInput(data) }) },
		func(_ term.Size) { a.postInternal(func() { a.RequestRender() }) },
	)
	a.renderer.enter(a.terminal, a.mouseEnabled)
	a.RequestRender()
	a.RenderNow()
}

func (a *App) primaryDoc() docView {
	if a.lastFrame == nil || a.lastFrame.PrimaryScrollView == nil {
		return docView{}
	}
	if box := findScrollViewBox(a.lastFrame.Root, a.lastFrame.PrimaryScrollView); box != nil {
		return box.doc
	}
	return docView{}
}

// RenderNow synchronously executes one render pass on the current goroutine.
// Useful in deterministic headless tests or immediate flushes.
func (a *App) RenderNow() {
	if a.root == nil {
		return
	}
	var raw strings.Builder
	if a.pendingRaw.Len() > 0 {
		raw.WriteString(a.pendingRaw.String())
		a.pendingRaw.Reset()
	}
	ctx := RenderContext{
		Theme:         a.theme,
		Viewport:      a.terminal.Size(),
		ImageProtocol: a.imageProtocol,
		EmitRaw: func(seq string) {
			raw.WriteString(seq)
		},
	}
	res := a.renderer.render(a.terminal, a.root, a.overlays, ctx, renderOptions{
		contentChanged: a.contentChanged,
		hardwareCursor: a.hardwareCursor,
		clearOnShrink:  a.clearOnShrink,
		rawPreamble:    &raw,
		selection:      &a.selection,
		search:         &a.search,
	})
	a.lastFrame = res.frame
	a.lastOverlays = res.overlays
	a.renderDirty = false
	a.contentChanged = false
	a.lastRenderAt = time.Now()
}

// Run starts the terminal and runs the single-owner event/render loop until
// ctx is canceled or Quit() is called. Always restores terminal state on exit,
// even if a panic occurs.
func (a *App) Run(ctx context.Context) error {
	if err := a.terminal.Start(
		func(data []byte) {
			a.postInternal(func() { a.handleRawInput(data) })
		},
		func(_ term.Size) {
			a.postInternal(func() { a.RequestRender() })
		},
	); err != nil {
		return err
	}

	a.mu.Lock()
	a.running = true
	a.mu.Unlock()

	termSig := make(chan os.Signal, 2)
	term.NotifyTermination(termSig)
	defer term.StopSignals(termSig)

	a.renderer.enter(a.terminal, a.mouseEnabled)

	defer func() {
		panicked := recover()
		var dump []string
		if panicked == nil && a.renderer.mode() == ModeFullscreen && a.exitOutput == ExitDumpTranscript && a.root != nil {
			size := a.terminal.Size()
			ctx := RenderContext{Theme: a.theme, Viewport: size}
			raw := a.root.Render(ctx, max(1, size.Width))
			dump = make([]string, len(raw))
			for i, l := range raw {
				clean, _ := ansi.StripPromptMarkers(l)
				dump[i] = ansi.StripMarkers(clean)
			}
		}
		if a.renderer.mode() == ModeFullscreen &&
			(a.imageProtocol == ansi.ImageProtocolKitty || a.imageProtocol == ansi.ImageProtocolKittyPlaceholder) {
			_, _ = a.terminal.Write([]byte(ansi.DeleteAllKittyImages()))
		}
		a.renderer.leave(a.terminal, dump)
		_ = a.terminal.Stop()
		a.mu.Lock()
		a.running = false
		a.mu.Unlock()
		if panicked != nil {
			panic(panicked)
		}
	}()

	// Initial paint.
	a.contentChanged = true
	a.RenderNow()

	var renderTimer *time.Timer
	var timerCh <-chan time.Time

	scheduleRender := func() {
		if !a.renderDirty {
			return
		}
		elapsed := time.Since(a.lastRenderAt)
		if elapsed >= a.minInterval {
			if renderTimer != nil {
				renderTimer.Stop()
				timerCh = nil
			}
			a.RenderNow()
			return
		}
		if timerCh == nil {
			wait := a.minInterval - elapsed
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
		case <-a.stopCh:
			return nil
		case fn := <-a.mailbox:
			fn()
			// Drain all immediately queued mailbox items before rendering (coalescing).
			for draining := true; draining; {
				select {
				case next := <-a.mailbox:
					next()
				default:
					draining = false
				}
			}
			scheduleRender()
		case <-timerCh:
			timerCh = nil
			if a.renderDirty {
				a.RenderNow()
			}
		}
	}
}

func (a *App) handleRawInput(data []byte) {
	events := a.decoder.Feed(data)
	for _, ev := range events {
		a.dispatchEvent(ev)
	}
}

// DispatchEvent delivers a single decoded terminal event on the UI goroutine.
// Exposed for deterministic headless tests.
func (a *App) DispatchEvent(ev Event) {
	a.dispatchEvent(ev)
}

func (a *App) dispatchEvent(ev Event) {
	switch msg := ev.(type) {
	case KeyEvent:
		if a.search.active {
			var sv *ScrollView
			if a.lastFrame != nil {
				sv = a.lastFrame.PrimaryScrollView
			}
			if handled, needRender := a.search.handleKey(msg, a.primaryDoc(), sv); handled {
				if needRender {
					a.RequestRepaint()
				}
				return
			}
		}
		if a.selection.active && msg.Code == KeyEscape {
			a.ClearSelection()
			return
		}
		if len(a.keyBindings) > 0 {
			keyStr := msg.String()
			for _, b := range a.keyBindings {
				if b.key == keyStr {
					b.fn()
					a.RequestRender()
					return
				}
			}
		}
		for _, listener := range a.keyListeners {
			if listener(msg) {
				a.RequestRender()
				return
			}
		}
		if a.focused != nil {
			if kh, ok := a.focused.(KeyHandler); ok {
				if kh.HandleKey(msg) {
					a.RequestRender()
					return
				}
			}
		}
		if a.renderer.mode() == ModeFullscreen && a.lastFrame != nil && a.lastFrame.PrimaryScrollView != nil {
			sv := a.lastFrame.PrimaryScrollView
			page := max(1, sv.ViewportHeight()-2)
			switch msg.Code {
			case KeyPgUp:
				if sv.ScrollBy(-page) != 0 {
					a.RequestRepaint()
				}
			case KeyPgDown:
				if sv.ScrollBy(page) != 0 {
					a.RequestRepaint()
				}
			}
		}

	case PasteEvent:
		if a.focused != nil {
			if ph, ok := a.focused.(PasteHandler); ok {
				if ph.HandlePaste(msg) {
					a.RequestRender()
				}
			}
		}

	case MouseEvent:
		a.dispatchMouse(msg)

	case ResizeEvent:
		a.RequestRender()

	case ColorSchemeEvent:
		if a.onColorScheme != nil {
			a.onColorScheme(msg.Dark)
		}
	}
}

func (a *App) dispatchMouse(ev MouseEvent) {
	if a.renderer.mode() != ModeFullscreen {
		return
	}

	if a.scrollbarDrag != nil {
		switch ev.Type {
		case MouseDrag, MouseMove:
			target := a.scrollbarDrag.scrollForRow(ev.ScreenY)
			if target != a.scrollbarDrag.sv.ScrollTop() {
				a.scrollbarDrag.sv.ScrollTo(target)
				a.RequestRepaint()
			}
		case MouseRelease:
			a.scrollbarDrag = nil
		}
		return
	}

	if a.selection.dragging {
		scrolled := false
		if a.lastFrame != nil && a.lastFrame.PrimaryScrollView != nil {
			sv := a.lastFrame.PrimaryScrollView
			if box := findScrollViewBox(a.lastFrame.Root, sv); box != nil {
				if ev.ScreenY < box.Clip.Y {
					scrolled = sv.ScrollBy(ev.ScreenY-box.Clip.Y) != 0
				} else if ev.ScreenY >= box.Clip.Y+box.Clip.Height {
					scrolled = sv.ScrollBy(ev.ScreenY-(box.Clip.Y+box.Clip.Height-1)) != 0
				}
			}
		}
		if pt, ok := a.screenToDocPointClamped(ev.ScreenX, ev.ScreenY); ok {
			prevAnchor, prevFocus, prevActive := a.selection.anchor, a.selection.focus, a.selection.active
			a.selection.dragTo(pt, a.primaryDoc())
			if scrolled || a.selection.anchor != prevAnchor || a.selection.focus != prevFocus || a.selection.active != prevActive {
				a.RequestRepaint()
			}
		} else if scrolled {
			a.RequestRepaint()
		}
		if ev.Type == MouseRelease {
			a.selection.endDrag()
			pressedPt, hadPressed := a.pressedDocPoint, a.hasPressedDocPoint
			a.hasPressedDocPoint = false
			if a.pressedURL != "" && !a.selection.active && a.onOpenURL != nil {
				url := a.pressedURL
				a.pressedURL = ""
				a.onOpenURL(url)
				return
			}
			a.pressedURL = ""
			if !a.selection.active && a.selection.granularity == selectChar && hadPressed {
				if relPt, ok := a.screenToDocPoint(ev.ScreenX, ev.ScreenY); ok && relPt == pressedPt {
					if a.dispatchDocumentClick(ev, relPt) {
						a.selection.lastClickAt = time.Time{}
						a.selection.clickCount = 0
						a.RequestRender()
						return
					}
				}
			}
			if a.copyOnSelect && a.selection.active {
				a.CopySelection()
			}
			a.RequestRepaint()
		}
		return
	}

	if a.mouseCapture != nil {
		local := ev
		local.X = ev.ScreenX - a.mouseCaptureRect.X
		local.Y = ev.ScreenY - a.mouseCaptureRect.Y
		local.Width = a.mouseCaptureRect.Width
		local.Height = a.mouseCaptureRect.Height
		if mh, ok := a.mouseCapture.(MouseHandler); ok {
			res := mh.HandleMouse(local)
			if res.Handled {
				a.RequestRender()
			}
		}
		if ev.Type == MouseRelease {
			a.mouseCapture = nil
		}
		return
	}

	for i := len(a.lastOverlays) - 1; i >= 0; i-- {
		ol := a.lastOverlays[i]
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
				a.focusOverlay(ol.entry)
			}
			if res.Capture && ev.Type == MousePress {
				a.mouseCapture = ol.entry.comp
				a.mouseCaptureRect = rect
			}
			if res.Handled || res.Focus || res.Capture {
				a.RequestRender()
			}
		}
		return
	}

	if ev.Type == MousePress && ev.Button == MouseLeft {
		if top := a.topCapturingOverlay(); top != nil {
			if top.opts.OnBackdropClick != nil {
				top.opts.OnBackdropClick()
				a.RequestRender()
				return
			}
			if top.opts.BackdropDim {
				return
			}
		}
	}

	if a.lastFrame == nil {
		return
	}
	path := a.lastFrame.HitTest(ev.ScreenX, ev.ScreenY)

	if ev.Type == MousePress && ev.Button == MouseLeft {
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
				a.scrollbarDrag = drag
				sv.ScrollTo(drag.scrollForRow(ev.ScreenY))
				a.RequestRepaint()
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
					a.SetFocus(box.Component)
				}
				if res.Capture && ev.Type == MousePress {
					a.mouseCapture = box.Component
					a.mouseCaptureRect = box.Rect
				}
				a.RequestRender()
				return
			}
		}
	}

	if ev.Type == MousePress && ev.Button == MouseLeft {
		if pt, ok := a.screenToDocPoint(ev.ScreenX, ev.ScreenY); ok {
			doc := a.primaryDoc()
			a.pressedURL = ""
			a.pressedDocPoint = pt
			a.hasPressedDocPoint = true
			if pt.Row >= 0 && pt.Row < doc.Len() {
				a.pressedURL = ansi.LinkAt(doc.Row(pt.Row), pt.Col)
			}
			a.selection.startPress(pt, doc, time.Now())
			a.RequestRepaint()
			return
		}
		a.hasPressedDocPoint = false
		if a.selection.active {
			a.ClearSelection()
		}
	}

	if ev.Type == MouseWheel {
		delta := a.wheel.step(ev.WheelDelta, time.Now())
		for _, box := range path {
			if box.ScrollView != nil {
				if box.ScrollView.ScrollBy(delta) != 0 {
					a.RequestRepaint()
				}
				return
			}
		}
	}
}

func (a *App) dispatchDocumentClick(ev MouseEvent, pt docPoint) bool {
	doc := a.primaryDoc()
	list, ok := doc.source.(*List)
	if !ok {
		return false
	}
	comp, localY, height, ok := list.ChildAtRow(doc.ctx, doc.width, pt.Row)
	if !ok {
		return false
	}
	ch, ok := comp.(ClickHandler)
	if !ok {
		return false
	}
	local := ev
	local.X = pt.Col
	local.Y = localY
	local.Width = doc.width
	local.Height = height
	return ch.HandleClick(local)
}

func (a *App) screenToDocPoint(screenX, screenY int) (docPoint, bool) {
	if a.lastFrame == nil || a.lastFrame.PrimaryScrollView == nil {
		return docPoint{}, false
	}
	sv := a.lastFrame.PrimaryScrollView
	box := findScrollViewBox(a.lastFrame.Root, sv)
	if box == nil || !box.Clip.Contains(screenX, screenY) {
		return docPoint{}, false
	}
	cw := sv.contentWidth(box.Rect.Width)
	localCol := clampInt(screenX-box.Rect.X, 0, max(0, cw))
	docRow := sv.ScrollTop() + (screenY - box.Rect.Y)
	if docRow < 0 || docRow >= box.doc.Len() {
		return docPoint{}, false
	}
	return docPoint{Row: docRow, Col: localCol}, true
}

func (a *App) screenToDocPointClamped(screenX, screenY int) (docPoint, bool) {
	if a.lastFrame == nil || a.lastFrame.PrimaryScrollView == nil {
		return docPoint{}, false
	}
	sv := a.lastFrame.PrimaryScrollView
	box := findScrollViewBox(a.lastFrame.Root, sv)
	if box == nil {
		return docPoint{}, false
	}
	docLen := box.doc.Len()
	if docLen == 0 {
		return docPoint{}, false
	}
	clampedY := clampInt(screenY, box.Clip.Y, box.Clip.Y+max(0, box.Clip.Height-1))
	cw := sv.contentWidth(box.Rect.Width)
	localCol := clampInt(screenX-box.Rect.X, 0, max(0, cw))
	docRow := clampInt(sv.ScrollTop()+(clampedY-box.Rect.Y), 0, docLen-1)
	return docPoint{Row: docRow, Col: localCol}, true
}
