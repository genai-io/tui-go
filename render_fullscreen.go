package tui

import (
	"fmt"
	"strings"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
)

// fullscreenRenderer implements ModeFullscreen (?1049h) with line-based
// differential rendering, synchronized output (DEC 2026), and O(viewport)
// scroll-only FrameCache reuse.
type fullscreenRenderer struct {
	prevScreen   []string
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

	// 1. Resolve fake cursors before search/overlay/selection compositing.
	screen := ansi.ResolveFakeCursors(frame.Lines, opts.hardwareCursor)

	// 2. Apply fullscreen in-page search highlights and floating search bar.
	screen = applySearchHighlights(screen, frame, opts.search, ctx.ThemeOrDefault())
	if opts.search != nil && opts.search.active {
		screen = ansi.ResolveFakeCursors(screen, opts.hardwareCursor)
	}

	// 3. Composite overlays on top of the viewport rows.
	screen, overlayLayouts := compositeOverlays(screen, overlays, ctx, w, h)
	if len(screen) > h {
		screen = screen[len(screen)-h:]
	}
	for len(screen) < h {
		screen = append(screen, "")
	}

	// 4. Apply fullscreen text selection highlight.
	screen = applySelection(screen, frame, opts.selection, ctx.ThemeOrDefault())

	// 5. Locate and strip CursorMarker for hardware cursor / IME positioning.
	screen, cursorPos := ansi.ExtractCursor(screen, h)

	// 4. Enforce width clamp & append SegmentReset to each finalized row.
	finalLines := make([]string, h)
	for i := 0; i < h; i++ {
		line := screen[i]
		if ansi.Width(line) > w {
			line = ansi.Slice(line, 0, w)
		}
		finalLines[i] = line + ansi.SegmentReset
	}

	fullRedraw := len(r.prevScreen) == 0 || r.prevWidth != w || r.prevHeight != h

	var out strings.Builder
	out.WriteString(seqBeginSyncOutput)
	if fullRedraw {
		r.fullRedraws++
		out.WriteString("\x1b[2J")
	}

	// Line-based differential emit: unchanged rows are skipped in O(1).
	for row := 0; row < h; row++ {
		if !fullRedraw && row < len(r.prevScreen) && finalLines[row] == r.prevScreen[row] {
			continue
		}
		fmt.Fprintf(&out, "\x1b[%d;1H\x1b[2K%s", row+1, finalLines[row])
	}

	if cursorPos != nil {
		fmt.Fprintf(&out, "\x1b[%d;%dH", cursorPos.Row+1, min(w, cursorPos.Col+1))
		if opts.hardwareCursor {
			out.WriteString(seqShowCursor)
		} else {
			out.WriteString(seqHideCursor)
		}
	} else {
		out.WriteString(seqHideCursor)
	}
	out.WriteString(seqEndSyncOutput)

	_, _ = t.Write([]byte(out.String()))

	r.prevScreen = finalLines
	r.prevWidth = w
	r.prevHeight = h
	r.lastFrame = frame

	return renderResult{frame: frame, overlays: overlayLayouts}
}
