package tui

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
)

// fullscreenRenderer implements ModeFullscreen (?1049h) with line-based
// differential rendering, synchronized output (DEC 2026), reusable frame write
// buffers, and O(viewport) virtualized List rendering.
type fullscreenRenderer struct {
	prevScreen   []string
	nextScreen   []string // double-buffered row slice reused across frames
	frameBuf     bytes.Buffer
	scratch      frameScratch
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
	if size.Width == w && size.Height == h {
		ctx.Viewport.PixelWidth = size.PixelWidth
		ctx.Viewport.PixelHeight = size.PixelHeight
	}

	frame := renderLayoutFrame(ctx, root, w, h, &r.scratch)

	// 1. Strip OSC 133 prompt markers (zero-alloc when absent) & resolve soft cursors.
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
	// 2. Apply fullscreen in-page search highlights and text selection BEFORE overlays.
	hasPost := (opts.search != nil && opts.search.active) || (opts.selection != nil && opts.selection.active)
	if hasPost {
		screen = ansi.ResolveSoftCursors(screen, opts.hardwareCursor)
		screen = applySearchHighlights(screen, frame, opts.search, ctx.ThemeOrDefault())
		screen = applySelection(screen, frame, opts.selection, ctx.ThemeOrDefault())
	}

	// 3. Composite overlays on top of the viewport rows.
	screen, overlayLayouts := compositeOverlays(screen, overlays, ctx, w, h)
	if len(screen) > h {
		screen = screen[len(screen)-h:]
	}
	for len(screen) < h {
		screen = append(screen, "")
	}

	// 4. Resolve software cursors across base content and overlays, then extract IME cursor.
	screen = ansi.ResolveSoftCursors(screen, opts.hardwareCursor)
	screen, cursorPos := ansi.ExtractCursor(screen, h)

	// 5. Enforce width clamp into double-buffered slice without per-row SegmentReset concat.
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
		r.nextScreen[i] = line
	}

	fullRedraw := len(r.prevScreen) == 0 || r.prevWidth != w || r.prevHeight != h

	dirty := make([]bool, h)
	for row := 0; row < h; row++ {
		dirty[row] = fullRedraw || row >= len(r.prevScreen) || r.nextScreen[row] != r.prevScreen[row]
	}

	clearDirectKitty := false
	for row := 0; row < len(r.prevScreen); row++ {
		if strings.Contains(r.prevScreen[row], "\x1b_G") {
			if fullRedraw || row >= h || r.nextScreen[row] != r.prevScreen[row] {
				clearDirectKitty = true
				break
			}
		}
	}
	for row := 0; row < h; row++ {
		top, bottom, isKitty, ok := directImageSpan(r.nextScreen[row], row, h)
		if !ok {
			continue
		}
		for r2 := top; r2 <= bottom; r2++ {
			if dirty[r2] {
				dirty[row] = true
				if isKitty {
					clearDirectKitty = true
				}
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

	var numBuf [32]byte
	var deferredKitty []int
	for row := 0; row < h; row++ {
		line := r.nextScreen[row]
		isKittyAnchor := strings.Contains(line, "\x1b_G")
		forceKitty := clearDirectKitty && isKittyAnchor
		if !dirty[row] && !forceKitty {
			continue
		}
		if isKittyAnchor {
			deferredKitty = append(deferredKitty, row)
			continue
		}
		r.frameBuf.WriteString("\x1b[")
		r.frameBuf.Write(strconv.AppendInt(numBuf[:0], int64(row+1), 10))
		r.frameBuf.WriteString(";1H\x1b[2K")
		r.frameBuf.WriteString(line)
		r.frameBuf.WriteString(ansi.SegmentReset)
	}
	for _, row := range deferredKitty {
		r.frameBuf.WriteString("\x1b[")
		r.frameBuf.Write(strconv.AppendInt(numBuf[:0], int64(row+1), 10))
		r.frameBuf.WriteString(";1H\x1b[2K")
		r.frameBuf.WriteString(r.nextScreen[row])
		r.frameBuf.WriteString(ansi.SegmentReset)
	}

	if cursorPos != nil {
		r.frameBuf.WriteString("\x1b[")
		r.frameBuf.Write(strconv.AppendInt(numBuf[:0], int64(cursorPos.Row+1), 10))
		r.frameBuf.WriteByte(';')
		r.frameBuf.Write(strconv.AppendInt(numBuf[:0], int64(min(w, cursorPos.Col+1)), 10))
		r.frameBuf.WriteByte('H')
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

func directImageSpan(line string, row, height int) (top, bottom int, isKitty bool, ok bool) {
	if idx := strings.Index(line, "\x1b_G"); idx >= 0 {
		rows := 1
		if rIdx := strings.Index(line[idx:], ",r="); rIdx >= 0 {
			j := idx + rIdx + 3
			n := 0
			for j < len(line) && line[j] >= '0' && line[j] <= '9' {
				n = n*10 + int(line[j]-'0')
				j++
			}
			if n > 0 {
				rows = n
			}
		}
		return row, min(height-1, row+rows-1), true, true
	}
	if idx := strings.Index(line, "\x1b]1337;File="); idx >= 0 {
		up := 0
		if strings.HasPrefix(line, "\x1b[") {
			j := 2
			n := 0
			for j < idx && line[j] >= '0' && line[j] <= '9' {
				n = n*10 + int(line[j]-'0')
				j++
			}
			if j < idx && line[j] == 'A' && n > 0 {
				up = n
			}
		}
		return max(0, row-up), row, false, true
	}
	return 0, 0, false, false
}

func expandDirectImageRange(lines []string, firstChanged, lastChanged int) (int, int) {
	for row, line := range lines {
		top, bottom, _, ok := directImageSpan(line, row, len(lines))
		if !ok {
			continue
		}
		if top <= lastChanged && bottom >= firstChanged {
			if top < firstChanged {
				firstChanged = top
			}
			if bottom > lastChanged {
				lastChanged = bottom
			}
		}
	}
	return firstChanged, lastChanged
}
