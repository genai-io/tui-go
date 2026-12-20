package tui

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
)

// inlineRenderer implements ModeInline: renders into the terminal's primary
// screen with line-based differential updates, reusing unchanged rows above
// the viewport (pureRows) and performing a synchronized full redraw whenever
// width/height changes or an off-screen historical row mutates.
type inlineRenderer struct {
	prevLines       []string
	prevRawLines    []string
	frameBuf        bytes.Buffer
	prevPureRows    int
	prevWidth       int
	prevHeight      int
	prevViewportTop int
	hardwareCurRow  int
	maxLinesDrawn   int
	fullRedraws     int
}

func (r *inlineRenderer) mode() Mode { return ModeInline }

func (r *inlineRenderer) reset() {
	r.prevLines = nil
	r.prevRawLines = nil
	r.prevPureRows = 0
	r.prevWidth = 0
	r.prevHeight = 0
	r.prevViewportTop = 0
	r.hardwareCurRow = 0
	r.maxLinesDrawn = 0
}

func (r *inlineRenderer) enter(t term.Terminal, _ bool) {
	r.reset()
	var seq strings.Builder
	seq.WriteString(seqHideCursor)
	seq.WriteString(seqEnablePaste)
	seq.WriteString(seqEnableFocus)
	seq.WriteString(seqEnableScheme)
	seq.WriteString(seqQueryBgColor)
	_, _ = t.Write([]byte(seq.String()))
}

func (r *inlineRenderer) leave(t term.Terminal, _ []string) {
	var seq strings.Builder
	if len(r.prevLines) > 0 {
		targetRow := len(r.prevLines)
		diff := targetRow - r.hardwareCurRow
		if diff > 0 {
			fmt.Fprintf(&seq, "\x1b[%dB", diff)
		} else if diff < 0 {
			fmt.Fprintf(&seq, "\x1b[%dA", -diff)
		}
		seq.WriteString("\r\n")
	}
	seq.WriteString(seqDisableScheme)
	seq.WriteString(seqDisableFocus)
	seq.WriteString(seqDisablePaste)
	seq.WriteString(seqShowCursor)
	_, _ = t.Write([]byte(seq.String()))
	r.reset()
}

func (r *inlineRenderer) render(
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
	if size.Width == w && size.Height == h {
		ctx.Viewport.PixelWidth = size.PixelWidth
		ctx.Viewport.PixelHeight = size.PixelHeight
	}

	rawLines := root.Render(ctx, w)

	// Rows above the bottom viewport only depend on their own component line.
	pureRows := max(0, len(rawLines)-h)
	reuseEnd := min(r.prevPureRows, pureRows)
	lines := make([]string, len(rawLines))
	for i := 0; i < len(rawLines); i++ {
		if i < reuseEnd && i < len(r.prevRawLines) && rawLines[i] == r.prevRawLines[i] {
			lines[i] = r.prevLines[i]
			continue
		}
		clean, _ := ansi.StripPromptMarkers(rawLines[i])
		lines[i] = ansi.ResolveSoftCursorLine(clean, opts.hardwareCursor)
	}

	var overlayLayouts []overlayLayout
	if len(overlays) > 0 {
		lines, overlayLayouts = compositeOverlays(lines, overlays, ctx, w, h)
		lines = ansi.ResolveSoftCursors(lines, opts.hardwareCursor)
	}

	lines, cursorPos := ansi.ExtractCursor(lines, h)

	// Clamp every line strictly within terminal width so auto-wrap cannot break
	// relative row math in inline mode. Raw image lines are preserved intact.
	for i := pureRows; i < len(lines); i++ {
		if !ansi.IsImageLine(lines[i]) {
			lines[i] = sanitizeRenderedLine(lines[i])
			if ansi.Width(lines[i]) > w {
				lines[i] = ansi.Slice(lines[i], 0, w)
			}
		}
	}
	for i := 0; i < pureRows; i++ {
		if i < reuseEnd && i < len(r.prevRawLines) && rawLines[i] == r.prevRawLines[i] {
			continue
		}
		if !ansi.IsImageLine(lines[i]) {
			lines[i] = sanitizeRenderedLine(lines[i])
			if ansi.Width(lines[i]) > w {
				lines[i] = ansi.Slice(lines[i], 0, w)
			}
		}
	}

	widthChanged := r.prevWidth != 0 && r.prevWidth != w
	heightChanged := r.prevHeight != 0 && r.prevHeight != h

	fullRender := func(clear bool) {
		r.fullRedraws++
		r.frameBuf.Reset()
		r.frameBuf.WriteString(seqBeginSyncOutput)
		if opts.rawPreamble != nil && opts.rawPreamble.Len() > 0 {
			r.frameBuf.WriteString(opts.rawPreamble.String())
		}
		if clear {
			r.frameBuf.WriteString("\x1b[2J\x1b[H\x1b[3J")
		} else {
			r.frameBuf.WriteString("\r\x1b[2K")
		}
		for i, line := range lines {
			if i > 0 {
				r.frameBuf.WriteString("\r\n")
			}
			r.frameBuf.WriteString(line)
			r.frameBuf.WriteString(ansi.SegmentReset)
		}
		r.positionCursor(&r.frameBuf, cursorPos, len(lines), max(0, len(lines)-1), h, w, opts.hardwareCursor)
		r.frameBuf.WriteString(seqEndSyncOutput)
		_, _ = t.Write(r.frameBuf.Bytes())

		if clear {
			r.maxLinesDrawn = len(lines)
		} else {
			r.maxLinesDrawn = max(r.maxLinesDrawn, len(lines))
		}
		bufLen := max(h, len(lines))
		r.prevViewportTop = max(0, bufLen-h)
		r.commit(lines, rawLines, pureRows, w, h)
	}

	// First render or terminal resize -> full synchronized redraw.
	if len(r.prevLines) == 0 && !widthChanged && !heightChanged {
		fullRender(false)
		return renderResult{overlays: overlayLayouts}
	}
	if widthChanged || heightChanged {
		fullRender(true)
		return renderResult{overlays: overlayLayouts}
	}
	if opts.clearOnShrink && len(lines) < r.maxLinesDrawn && len(overlays) == 0 {
		fullRender(true)
		return renderResult{overlays: overlayLayouts}
	}

	// Locate [firstChanged, lastChanged].
	firstChanged, lastChanged := -1, -1
	maxLen := max(len(lines), len(r.prevLines))
	for i := 0; i < maxLen; i++ {
		var oldL, newL string
		hasOld := i < len(r.prevLines)
		hasNew := i < len(lines)
		if hasOld {
			oldL = r.prevLines[i]
		}
		if hasNew {
			newL = lines[i]
		}
		if hasOld != hasNew || oldL != newL {
			if firstChanged < 0 {
				firstChanged = i
			}
			lastChanged = i
		}
	}

	if firstChanged < 0 {
		// Content identical; still flush any raw preamble and reposition cursor.
		r.frameBuf.Reset()
		r.frameBuf.WriteString(seqBeginSyncOutput)
		if opts.rawPreamble != nil && opts.rawPreamble.Len() > 0 {
			r.frameBuf.WriteString(opts.rawPreamble.String())
		}
		r.positionCursor(&r.frameBuf, cursorPos, len(lines), r.hardwareCurRow, h, w, opts.hardwareCursor)
		r.frameBuf.WriteString(seqEndSyncOutput)
		_, _ = t.Write(r.frameBuf.Bytes())
		r.commit(lines, rawLines, pureRows, w, h)
		return renderResult{overlays: overlayLayouts}
	}

	// All changes are deleted trailing lines (nothing new to write, only clear).
	if firstChanged >= len(lines) {
		targetRow := max(0, len(lines)-1)
		extra := len(r.prevLines) - len(lines)
		if targetRow < r.prevViewportTop || extra > h {
			fullRender(true)
			return renderResult{overlays: overlayLayouts}
		}
		r.frameBuf.Reset()
		r.frameBuf.WriteString(seqBeginSyncOutput)
		if opts.rawPreamble != nil && opts.rawPreamble.Len() > 0 {
			r.frameBuf.WriteString(opts.rawPreamble.String())
		}
		if diff := targetRow - r.hardwareCurRow; diff > 0 {
			fmt.Fprintf(&r.frameBuf, "\x1b[%dB", diff)
		} else if diff < 0 {
			fmt.Fprintf(&r.frameBuf, "\x1b[%dA", -diff)
		}
		r.frameBuf.WriteString("\r")
		clearOffset := 1
		if len(lines) == 0 {
			clearOffset = 0
		}
		if extra > 0 && clearOffset > 0 {
			fmt.Fprintf(&r.frameBuf, "\x1b[%dB", clearOffset)
		}
		for i := 0; i < extra; i++ {
			r.frameBuf.WriteString("\r\x1b[2K")
			if i < extra-1 {
				r.frameBuf.WriteString("\x1b[1B")
			}
		}
		if moveBack := max(0, extra-1+clearOffset); moveBack > 0 {
			fmt.Fprintf(&r.frameBuf, "\x1b[%dA", moveBack)
		}
		r.positionCursor(&r.frameBuf, cursorPos, len(lines), targetRow, h, w, opts.hardwareCursor)
		r.frameBuf.WriteString(seqEndSyncOutput)
		_, _ = t.Write(r.frameBuf.Bytes())

		bufLen := max(h, len(lines))
		r.prevViewportTop = max(0, bufLen-h)
		r.commit(lines, rawLines, pureRows, w, h)
		return renderResult{overlays: overlayLayouts}
	}

	firstChanged, lastChanged = expandDirectImageRange(lines, firstChanged, lastChanged)

	// If any changed row sits above the current visible viewport, full redraw.
	if firstChanged < r.prevViewportTop {
		fullRender(true)
		return renderResult{overlays: overlayLayouts}
	}

	r.frameBuf.Reset()
	r.frameBuf.WriteString(seqBeginSyncOutput)
	if opts.rawPreamble != nil && opts.rawPreamble.Len() > 0 {
		r.frameBuf.WriteString(opts.rawPreamble.String())
	}

	appendStart := len(lines) > len(r.prevLines) && firstChanged == len(r.prevLines) && firstChanged > 0
	moveTarget := firstChanged
	if appendStart {
		moveTarget = firstChanged - 1
	}

	curRow := r.hardwareCurRow
	vpTop := r.prevViewportTop
	vpBottom := vpTop + h - 1

	if moveTarget > vpBottom {
		screenRow := clampInt(curRow-vpTop, 0, h-1)
		if down := h - 1 - screenRow; down > 0 {
			fmt.Fprintf(&r.frameBuf, "\x1b[%dB", down)
		}
		scroll := moveTarget - vpBottom
		r.frameBuf.WriteString(strings.Repeat("\r\n", scroll))
		vpTop += scroll
		curRow = moveTarget
	}

	if diff := moveTarget - curRow; diff > 0 {
		fmt.Fprintf(&r.frameBuf, "\x1b[%dB", diff)
	} else if diff < 0 {
		fmt.Fprintf(&r.frameBuf, "\x1b[%dA", -diff)
	}
	if appendStart {
		r.frameBuf.WriteString("\r\n")
	} else {
		r.frameBuf.WriteString("\r")
	}

	renderEnd := min(lastChanged, len(lines)-1)
	for i := firstChanged; i <= renderEnd; i++ {
		if i > firstChanged {
			r.frameBuf.WriteString("\r\n")
		}
		r.frameBuf.WriteString("\x1b[2K")
		r.frameBuf.WriteString(lines[i])
		r.frameBuf.WriteString(ansi.SegmentReset)
	}

	finalRow := max(0, renderEnd)
	if len(r.prevLines) > len(lines) {
		if renderEnd < len(lines)-1 {
			fmt.Fprintf(&r.frameBuf, "\x1b[%dB", (len(lines)-1)-renderEnd)
			finalRow = max(0, len(lines)-1)
		}
		extra := len(r.prevLines) - len(lines)
		for i := 0; i < extra; i++ {
			r.frameBuf.WriteString("\r\n\x1b[2K")
		}
		if extra > 0 {
			fmt.Fprintf(&r.frameBuf, "\x1b[%dA", extra)
		}
	}

	r.positionCursor(&r.frameBuf, cursorPos, len(lines), finalRow, h, w, opts.hardwareCursor)
	r.frameBuf.WriteString(seqEndSyncOutput)
	_, _ = t.Write(r.frameBuf.Bytes())

	bufLen := max(h, len(lines))
	r.prevViewportTop = max(0, bufLen-h)
	r.maxLinesDrawn = max(r.maxLinesDrawn, len(lines))
	r.commit(lines, rawLines, pureRows, w, h)

	return renderResult{overlays: overlayLayouts}
}

func (r *inlineRenderer) positionCursor(
	out *bytes.Buffer,
	cursorPos *ansi.CursorPosition,
	totalLines int,
	currentRow int,
	height int,
	width int,
	showHW bool,
) {
	if cursorPos == nil || totalLines == 0 {
		out.WriteString(seqHideCursor)
		r.hardwareCurRow = currentRow
		return
	}
	vpStart := max(0, totalLines-height)
	targetRow := vpStart + cursorPos.Row
	if diff := targetRow - currentRow; diff > 0 {
		fmt.Fprintf(out, "\x1b[%dB", diff)
	} else if diff < 0 {
		fmt.Fprintf(out, "\x1b[%dA", -diff)
	}
	if col := min(width, cursorPos.Col); col > 0 {
		fmt.Fprintf(out, "\r\x1b[%dC", col)
	} else {
		out.WriteString("\r")
	}
	if showHW {
		out.WriteString(seqShowCursor)
	} else {
		out.WriteString(seqHideCursor)
	}
	r.hardwareCurRow = targetRow
}

func (r *inlineRenderer) commit(lines, rawLines []string, pureRows, w, h int) {
	r.prevLines = lines
	r.prevRawLines = rawLines
	r.prevPureRows = pureRows
	r.prevWidth = w
	r.prevHeight = h
}
