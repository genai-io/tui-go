package tui

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
)

// fullscreenRenderer implements ModeFullscreen (?1049h) with line-based
// differential rendering, synchronized output (DEC 2026), reusable frame write
// buffers, and O(viewport) scroll-only FrameCache reuse.
type fullscreenRenderer struct {
	prevScreen   []string
	nextScreen   []string // double-buffered row slice reused across frames
	frameBuf     bytes.Buffer
	prevWidth    int
	prevHeight   int
	lastFrame    *LayoutFrame
	mouseEnabled bool
	fullRedraws  int
}

func (r *fullscreenRenderer) mode() Mode { return ModeFullscreen }

func (r *fullscreenRenderer) reset() {
	r.prevScreen = nil
	r.prevWidth = 0
	r.prevHeight = 0
	r.lastFrame = nil
}

func (r *fullscreenRenderer) enter(t term.Terminal, mouseEnabled bool) {
	r.reset()
	r.mouseEnabled = mouseEnabled
	var seq strings.Builder
	seq.WriteString(seqEnterAltScreen)
	seq.WriteString(seqHideCursor)
	seq.WriteString(seqEnablePaste)
	seq.WriteString(seqEnableFocus)
	seq.WriteString(seqEnableScheme)
	seq.WriteString(seqQueryBgColor)
	if mouseEnabled {
		// Multiplexers (tmux/zellij/screen) can lag under all-motion tracking;
		// button-motion preserves clicks, wheel, and drags without flooding.
		if t.Multiplexer() {
			seq.WriteString(seqMouseBtnMotion)
		} else {
			seq.WriteString(seqMouseAllMotion)
		}
	}
	_, _ = t.Write([]byte(seq.String()))
}

func (r *fullscreenRenderer) leave(t term.Terminal, dumpLines []string) {
	var seq strings.Builder
	if r.mouseEnabled {
		seq.WriteString(seqDisableMouse)
	}
	seq.WriteString(seqDisableScheme)
	seq.WriteString(seqDisableFocus)
	seq.WriteString(seqDisablePaste)
	seq.WriteString(seqShowCursor)
	seq.WriteString(seqExitAltScreen)
	_, _ = t.Write([]byte(seq.String()))

	// Optionally write the rendered transcript into the primary screen on exit.
	if len(dumpLines) > 0 {
		var out strings.Builder
		for _, line := range dumpLines {
			out.WriteString(line)
			out.WriteString(ansi.SegmentReset)
			out.WriteString("\r\n")
		}
		_, _ = t.Write([]byte(out.String()))
	}
	r.reset()
}

func (r *fullscreenRenderer) render(
	t term.Terminal,
	root Component,
	overlays []*overlayEntry,
	ctx RenderContext,
	opts renderOptions,
) renderResult {
	size := t.Size()
	w := max(1, size.Width)
	h := max(1, size.Height)
	ctx.Viewport = term.Size{Width: w, Height: h}

	// Reuse component output when only viewport/scroll state changed.
	var reusable FrameCache
	if !opts.contentChanged && r.lastFrame != nil && r.lastFrame.Width == w {
		reusable = r.lastFrame.Cache
	}

	frame := RenderLayoutFrame(ctx, root, w, h, reusable)

	// 1. Strip OSC 133 prompt markers (zero-alloc when absent) & resolve fake cursors.
	screen := frame.Lines
	for i, l := range screen {
		if strings.HasPrefix(l, "\x1b]133;") {
			cp := make([]string, len(screen))
			copy(cp, screen)
			for j := i; j < len(cp); j++ {
				cp[j], _ = ansi.StripPromptMarkers(cp[j])
			}
			screen = cp
			break
		}
	}
	screen = ansi.ResolveSoftCursors(screen, opts.hardwareCursor)

	// 2. Apply fullscreen in-page search highlights and text selection BEFORE overlays
	// so modal overlays cleanly cover underlying transcript highlights.
	screen = applySearchHighlights(screen, frame, opts.search, ctx.ThemeOrDefault())
	screen = applySelection(screen, frame, opts.selection, ctx.ThemeOrDefault())

	// 3. Composite overlays on top of the viewport rows.
	screen, overlayLayouts := compositeOverlays(screen, overlays, ctx, w, h)
	if len(screen) > h {
		screen = screen[len(screen)-h:]
	}
	for len(screen) < h {
		screen = append(screen, "")
	}

	// 4. Resolve software cursors across both base content and composited overlays,
	// then extract & strip CursorMarker for hardware cursor / IME positioning.
	screen = ansi.ResolveSoftCursors(screen, opts.hardwareCursor)
	screen, cursorPos := ansi.ExtractCursor(screen, h)

	// 6. Enforce width clamp & append SegmentReset into double-buffered slice.
	if cap(r.nextScreen) < h {
		r.nextScreen = make([]string, h)
	} else {
		r.nextScreen = r.nextScreen[:h]
	}
	for i := 0; i < h; i++ {
		line := screen[i]
		if ansi.IsImageLine(line) {
			line = clampITerm2Line(line, i)
		} else {
			line = sanitizeRenderedLine(line)
			if ansi.Width(line) > w {
				line = ansi.Slice(line, 0, w)
			}
		}
		r.nextScreen[i] = line + ansi.SegmentReset
	}

	fullRedraw := len(r.prevScreen) == 0 || r.prevWidth != w || r.prevHeight != h

	// When direct Kitty placements (\x1b_G) shift or vanish on scroll/resize,
	// clear active placements before redrawing surviving ones to avoid ghosts.
	clearDirectKitty := false
	for row := 0; row < len(r.prevScreen); row++ {
		if strings.Contains(r.prevScreen[row], "\x1b_G") {
			if fullRedraw || row >= h || r.nextScreen[row] != r.prevScreen[row] {
				clearDirectKitty = true
				break
			}
		}
	}

	r.frameBuf.Reset()
	r.frameBuf.WriteString(seqBeginSyncOutput)
	r.frameBuf.WriteString(seqHideCursor)
	if opts.rawPreamble != nil && opts.rawPreamble.Len() > 0 {
		r.frameBuf.WriteString(opts.rawPreamble.String())
	}
	if clearDirectKitty {
		r.frameBuf.WriteString(ansi.DeleteAllKittyPlacements())
	}
	if fullRedraw {
		r.fullRedraws++
		r.frameBuf.WriteString("\x1b[2J")
	}

	// Line-based differential emit: unchanged rows are skipped in O(1), except
	// surviving direct Kitty rows after a placement clear.
	for row := 0; row < h; row++ {
		forceKitty := clearDirectKitty && strings.Contains(r.nextScreen[row], "\x1b_G")
		if !fullRedraw && !forceKitty && row < len(r.prevScreen) && r.nextScreen[row] == r.prevScreen[row] {
			continue
		}
		fmt.Fprintf(&r.frameBuf, "\x1b[%d;1H\x1b[2K%s", row+1, r.nextScreen[row])
	}

	if cursorPos != nil {
		fmt.Fprintf(&r.frameBuf, "\x1b[%d;%dH", cursorPos.Row+1, min(w, cursorPos.Col+1))
		if opts.hardwareCursor {
			r.frameBuf.WriteString(seqShowCursor)
		} else {
			r.frameBuf.WriteString(seqHideCursor)
		}
	} else {
		r.frameBuf.WriteString(seqHideCursor)
	}
	r.frameBuf.WriteString(seqEndSyncOutput)

	_, _ = t.Write(r.frameBuf.Bytes())

	r.prevScreen, r.nextScreen = r.nextScreen, r.prevScreen
	r.prevWidth = w
	r.prevHeight = h
	r.lastFrame = frame

	return renderResult{frame: frame, overlays: overlayLayouts}
}

// clampITerm2Line suppresses a multi-row iTerm2 sequence whose upward cursor
// jump (\x1b[<n>A) would cross above viewport row 0 when partially scrolled out.
func clampITerm2Line(line string, row int) string {
	idx := strings.Index(line, "\x1b]1337;File=")
	if idx < 4 || line[idx-1] != 'A' {
		return line
	}
	i := idx - 2
	for i >= 0 && line[i] >= '0' && line[i] <= '9' {
		i--
	}
	if i < 1 || line[i] != '[' || line[i-1] != '\x1b' {
		return line
	}
	up := 0
	for _, ch := range line[i+1 : idx-1] {
		up = up*10 + int(ch-'0')
	}
	if up > row {
		return ansi.StripImageSequences(line)
	}
	return line
}
