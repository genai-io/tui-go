// Package ansi provides terminal-column-aware string operations: visible width,
// truncation, wrapping, ANSI-preserving column slicing, overlay line compositing,
// and inline cursor-marker extraction.
package ansi

import (
	"encoding/base64"
	"strconv"
	"strings"

	xansi "github.com/charmbracelet/x/ansi"
)

const (
	// SegmentReset closes active SGR attributes and OSC 8 hyperlinks at the end
	// of every rendered line so styles never leak across rows or overlay edges.
	SegmentReset = "\x1b[0m\x1b]8;;\x07"

	// CursorMarker is a zero-width APC sequence emitted by focused input
	// components immediately before their visual cursor. The renderer locates
	// and strips it to position the terminal's hardware cursor (critical for IME).
	CursorMarker = "\x1b_tui:c\x07"

	// SoftCursorStart and SoftCursorEnd wrap a cursor cell so the renderer can
	// either draw it in reverse video or hide it when the hardware cursor is active.
	SoftCursorStart = "\x1b_tui:sc\x07"
	SoftCursorEnd   = "\x1b_tui:/sc\x07"

	// PromptStartMarker is an OSC 133;A marker components may prepend to the
	// first line of a user prompt so fullscreen prompt navigation can jump
	// between prompts. The renderer strips it before writing to the terminal.
	PromptStartMarker = "\x1b]133;A\x07"
)

// isPlainASCII reports whether s contains only printable 1-column ASCII bytes
// (0x20..0x7e), allowing zero-allocation fast paths for width and slicing.
func isPlainASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// CursorPosition is a zero-based viewport coordinate extracted from CursorMarker.
type CursorPosition struct {
	Row int
	Col int
}

// SoftCursor wraps text in software-cursor markers so the renderer draws it in
// reverse video unless the terminal's hardware cursor is active on that cell.
func SoftCursor(text string) string {
	return SoftCursorStart + text + SoftCursorEnd
}

// StripMarkers removes internal cursor and software-cursor APC markers.
func StripMarkers(s string) string {
	if !strings.Contains(s, "\x1b_tui:") {
		return s
	}
	s = strings.ReplaceAll(s, CursorMarker, "")
	s = strings.ReplaceAll(s, SoftCursorStart, "")
	s = strings.ReplaceAll(s, SoftCursorEnd, "")
	return s
}

// fastASCIIWidth computes the visible width of strings containing printable
// ASCII (0x20..0x7e) and 1-cell Box Drawing glyphs (U+2500..U+257F: ─│┃╭╮╰╯ etc.)
// interleaved with CSI (\x1b[...final), OSC (\x1b]...\x07 or ST), and APC
// (\x1b_...\x07 or ST) sequences. Returns (w, true) on hit, or (0, false) if any
// other multi-byte UTF-8 or unrecognized control sequence is encountered.
// parseCUF parses a CSI Cursor Forward sequence (\x1b[C or \x1b[<n>C).
func parseCUF(seq string) (int, bool) {
	if len(seq) < 3 || seq[0] != 0x1b || seq[1] != '[' || seq[len(seq)-1] != 'C' {
		return 0, false
	}
	if len(seq) == 3 {
		return 1, true
	}
	n := 0
	for i := 2; i < len(seq)-1; i++ {
		c := seq[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > 1<<20 {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if n == 0 {
		return 1, true
	}
	return n, true
}

// StripExpanded removes all ANSI escape sequences and internal markers from s
// while expanding CSI CUF (\x1b[<n>C) advances into spaces so byte/column
// offsets match visual terminal columns.
func StripExpanded(s string) string {
	if s == "" || isPlainASCII(s) {
		return s
	}
	if !strings.Contains(s, "\x1b[") || sumCUF(s) == 0 {
		return Strip(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	var state byte
	rest := s
	for len(rest) > 0 {
		seq, w, n, nextState := xansi.DecodeSequence(rest, state, nil)
		state = nextState
		rest = rest[n:]
		if w == 0 {
			if cuf, ok := parseCUF(seq); ok {
				b.WriteString(strings.Repeat(" ", cuf))
			}
			continue
		}
		b.WriteString(seq)
	}
	return b.String()
}

func sumCUF(s string) int {
	total := 0
	for i := 0; i < len(s); {
		idx := strings.Index(s[i:], "\x1b[")
		if idx < 0 {
			break
		}
		start := i + idx
		j := start + 2
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j < len(s) && s[j] == 'C' {
			if n, ok := parseCUF(s[start : j+1]); ok {
				total += n
			}
			i = j + 1
		} else {
			i = start + 2
		}
	}
	return total
}

func fastASCIIWidth(s string) (int, bool) {
	w := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c <= 0x7e {
			w++
			i++
			continue
		}
		if c == 0xe2 && i+2 < len(s) && (s[i+1] == 0x94 || s[i+1] == 0x95) && (s[i+2]&0xc0) == 0x80 {
			w++
			i += 3
			continue
		}
		if c == 0x1b && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case '[': // CSI
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j >= len(s) {
					return 0, false
				}
				if s[j] == 'C' {
					if cuf, ok := parseCUF(s[i : j+1]); ok {
						w += cuf
					}
				}
				i = j + 1
				continue
			case ']', '_': // OSC or APC
				j := i + 2
				for j < len(s) {
					if s[j] == 0x07 {
						i = j + 1
						goto nextByte
					}
					if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
						i = j + 2
						goto nextByte
					}
					j++
				}
				return 0, false
			}
		}
		return 0, false
	nextByte:
	}
	return w, true
}

// Width returns the terminal cell width of s, ignoring ANSI sequences
// and internal cursor markers.
func Width(s string) int {
	if s == "" {
		return 0
	}
	if w, ok := fastASCIIWidth(s); ok {
		return w
	}
	return xansi.StringWidth(StripMarkers(s)) + sumCUF(s)
}

// Strip removes all ANSI escape sequences and internal markers from s.
func Strip(s string) string {
	if s == "" || isPlainASCII(s) {
		return s
	}
	return xansi.Strip(StripMarkers(s))
}

// Truncate truncates s to at most maxWidth visible columns, appending tail when
// truncation occurs.
func Truncate(s string, maxWidth int, tail string) string {
	if maxWidth <= 0 {
		return ""
	}
	if isPlainASCII(s) {
		if len(s) <= maxWidth {
			return s
		}
		tailW := Width(tail)
		if tailW >= maxWidth {
			return Slice(tail, 0, maxWidth)
		}
		return s[:maxWidth-tailW] + tail
	}
	if Width(s) <= maxWidth {
		return s
	}
	if sumCUF(s) > 0 {
		tailW := Width(tail)
		if tailW >= maxWidth {
			return Slice(tail, 0, maxWidth)
		}
		return Slice(s, 0, maxWidth-tailW) + SegmentReset + tail
	}
	return xansi.Truncate(s, maxWidth, tail)
}

// Slice extracts the visible column range [startCol, endCol) from s while
// preserving active ANSI SGR/hyperlink sequences and replacing split wide
// graphemes at startCol with spaces so column alignment never shifts.
func Slice(s string, startCol, endCol int) string {
	if endCol <= startCol || s == "" {
		return ""
	}
	if startCol < 0 {
		startCol = 0
	}
	if isPlainASCII(s) {
		if startCol >= len(s) {
			return ""
		}
		if endCol > len(s) {
			endCol = len(s)
		}
		return s[startCol:endCol]
	}

	var b strings.Builder
	var activeSGR []string
	var state byte
	col := 0
	emitted := false
	rest := s

	for len(rest) > 0 {
		seq, w, n, nextState := xansi.DecodeSequence(rest, state, nil)
		state = nextState
		rest = rest[n:]

		if w == 0 {
			if cuf, ok := parseCUF(seq); ok {
				nextCol := col + cuf
				lo := max(col, startCol)
				hi := min(nextCol, endCol)
				if lo < hi {
					if !emitted && len(activeSGR) > 0 {
						for _, st := range activeSGR {
							b.WriteString(st)
						}
						activeSGR = activeSGR[:0]
					}
					emitted = true
					b.WriteString("\x1b[")
					b.WriteString(strconv.Itoa(hi - lo))
					b.WriteByte('C')
				}
				col = nextCol
				continue
			}
			// Preserve CursorMarker within [startCol, endCol] so overlays and
			// boxes keep IME cursor positions intact until ExtractCursor runs.
			if seq == CursorMarker || seq == SoftCursorStart || seq == SoftCursorEnd {
				if col >= startCol && col <= endCol {
					b.WriteString(seq)
				}
				continue
			}
			// Track active SGR/OSC sequences before startCol so styles carry in.
			if col < startCol {
				if isSGRReset(seq) {
					activeSGR = activeSGR[:0]
				} else if isStyleSeq(seq) {
					activeSGR = append(activeSGR, seq)
				}
			} else if col < endCol {
				if !emitted && len(activeSGR) > 0 {
					for _, st := range activeSGR {
						b.WriteString(st)
					}
					activeSGR = activeSGR[:0]
				}
				b.WriteString(seq)
			}
			continue
		}

		nextCol := col + w
		// Completely before startCol.
		if nextCol <= startCol {
			col = nextCol
			continue
		}
		// Starts at or after endCol: done.
		if col >= endCol {
			break
		}

		if !emitted && len(activeSGR) > 0 {
			for _, st := range activeSGR {
				b.WriteString(st)
			}
			activeSGR = activeSGR[:0]
		}
		emitted = true

		// Wide grapheme straddling startCol: pad its visible right portion with spaces.
		if col < startCol {
			pad := min(nextCol, endCol) - startCol
			if pad > 0 {
				b.WriteString(strings.Repeat(" ", pad))
			}
			col = nextCol
			continue
		}

		// Wide grapheme straddling endCol: omit it so we never exceed endCol.
		if nextCol > endCol {
			break
		}

		b.WriteString(seq)
		col = nextCol
	}

	return b.String()
}

func isSGRReset(seq string) bool {
	return seq == "\x1b[0m" || seq == "\x1b[m"
}

func isStyleSeq(seq string) bool {
	if len(seq) < 3 || seq[0] != '\x1b' {
		return false
	}
	if seq[1] == '[' && seq[len(seq)-1] == 'm' {
		return true
	}
	return strings.HasPrefix(seq, "\x1b]8;")
}

// Wrap wraps s into lines of at most width visible columns, preserving ANSI styles
// across wrapped lines.
func Wrap(s string, width int) []string {
	if width <= 0 {
		return []string{""}
	}
	if s == "" {
		return []string{""}
	}
	if w, ok := fastASCIIWidth(s); ok && w <= width {
		return []string{s}
	}
	wrapped := xansi.Wrap(s, width, "")
	lines := strings.Split(wrapped, "\n")
	for i, line := range lines {
		if Width(line) > width {
			lines[i] = xansi.Hardwrap(line, width, true)
		}
	}
	if len(lines) == 1 && !strings.Contains(lines[0], "\n") {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, strings.Split(l, "\n")...)
	}
	return out
}

const spaces256 = "                                                                                                                                                                                                                                                                "

// Spaces returns a string of n ASCII spaces with zero allocations for n <= 256.
func Spaces(n int) string {
	if n <= 0 {
		return ""
	}
	if n <= len(spaces256) {
		return spaces256[:n]
	}
	return strings.Repeat(" ", n)
}

// PadRight pads s with spaces on the right so its visible width equals width.
// If s is already wider than width, it is truncated to width.
func PadRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	w := Width(s)
	if w > width {
		s = Slice(s, 0, width)
		w = Width(s)
	}
	if w < width {
		return s + Spaces(width-w)
	}
	return s
}

// Composite splices overlayLine onto baseLine starting at startCol with
// width overlayWidth inside a totalWidth-column row.
//
// Styles and hyperlinks are reset on both boundaries of the overlay so neither
// layer bleeds attributes into the other. Wide CJK/emoji cells split at either
// edge are padded with spaces so column alignment stays exact.
func Composite(baseLine, overlayLine string, startCol, overlayWidth, totalWidth int) string {
	if totalWidth <= 0 {
		return ""
	}
	if overlayWidth <= 0 || startCol >= totalWidth {
		return PadRight(baseLine, totalWidth)
	}
	if startCol < 0 {
		// Clip the left portion of the overlay that sits off-screen.
		clipLeft := -startCol
		overlayLine = Slice(overlayLine, clipLeft, overlayWidth)
		overlayWidth -= clipLeft
		startCol = 0
	}
	if startCol+overlayWidth > totalWidth {
		overlayWidth = totalWidth - startCol
	}
	if overlayWidth <= 0 {
		return PadRight(baseLine, totalWidth)
	}

	before := Slice(baseLine, 0, startCol)
	beforeW := Width(before)
	beforePad := max(0, startCol-beforeW)

	overlay := Slice(overlayLine, 0, overlayWidth)
	overlayW := Width(overlay)
	overlayPad := max(0, overlayWidth-overlayW)

	afterStart := startCol + overlayWidth
	after := Slice(baseLine, afterStart, totalWidth)
	afterW := Width(after)
	afterTarget := max(0, totalWidth-afterStart)
	afterPad := max(0, afterTarget-afterW)

	var b strings.Builder
	b.Grow(len(before) + len(overlay) + len(after) + beforePad + overlayPad + afterPad + 2*len(SegmentReset))
	b.WriteString(before)
	if beforePad > 0 {
		b.WriteString(strings.Repeat(" ", beforePad))
	}
	b.WriteString(SegmentReset)
	b.WriteString(overlay)
	if overlayPad > 0 {
		b.WriteString(strings.Repeat(" ", overlayPad))
	}
	b.WriteString(SegmentReset)
	b.WriteString(after)
	if afterPad > 0 {
		b.WriteString(strings.Repeat(" ", afterPad))
	}
	res := b.String()
	if Width(res) > totalWidth {
		return Slice(res, 0, totalWidth)
	}
	return res
}

// Highlight applies an SGR prefix (such as reverse video or a selection
// background) to visible columns [startCol, endCol) of line in a single
// grapheme-atomic pass. Wide CJK/emoji graphemes overlapping the range are
// highlighted whole rather than split, so dragging a selection never drops or
// shifts characters horizontally.
func Highlight(line string, startCol, endCol int, stylePrefix string) string {
	if line == "" || endCol <= startCol || stylePrefix == "" {
		return line
	}
	if startCol < 0 {
		startCol = 0
	}
	if isPlainASCII(line) {
		if startCol >= len(line) {
			return line
		}
		if endCol > len(line) {
			endCol = len(line)
		}
		if endCol <= startCol {
			return line
		}
		var b strings.Builder
		b.Grow(len(line) + len(stylePrefix) + 2*len(SegmentReset))
		b.WriteString(line[:startCol])
		b.WriteString(stylePrefix)
		b.WriteString(line[startCol:endCol])
		b.WriteString(SegmentReset)
		b.WriteString(line[endCol:])
		return b.String()
	}

	var b strings.Builder
	b.Grow(len(line) + len(stylePrefix) + 2*len(SegmentReset))
	var activeStyles []string
	var state byte
	col := 0
	inHighlight := false
	rest := line

	for len(rest) > 0 {
		seq, w, n, nextState := xansi.DecodeSequence(rest, state, nil)
		state = nextState
		rest = rest[n:]

		if w == 0 {
			if cuf, ok := parseCUF(seq); ok {
				if inHighlight {
					b.WriteString(SegmentReset)
					for _, st := range activeStyles {
						b.WriteString(st)
					}
					inHighlight = false
				}
				b.WriteString(seq)
				col += cuf
				continue
			}
			if isSGRReset(seq) {
				activeStyles = activeStyles[:0]
			} else if isStyleSeq(seq) {
				activeStyles = append(activeStyles, seq)
			}
			if !inHighlight {
				b.WriteString(seq)
			}
			continue
		}

		overlaps := col+w > startCol && col < endCol
		if overlaps && !inHighlight {
			b.WriteString(SegmentReset)
			b.WriteString(stylePrefix)
			inHighlight = true
		} else if !overlaps && inHighlight {
			b.WriteString(SegmentReset)
			for _, st := range activeStyles {
				b.WriteString(st)
			}
			inHighlight = false
		}
		b.WriteString(seq)
		col += w
	}

	if inHighlight {
		b.WriteString(SegmentReset)
		for _, st := range activeStyles {
			b.WriteString(st)
		}
	}
	return b.String()
}

// ExtractRange returns the plain text of graphemes overlapping visible columns
// [startCol, endCol) without splitting wide characters or inserting pad spaces.
func ExtractRange(line string, startCol, endCol int) string {
	if line == "" || endCol <= startCol {
		return ""
	}
	if startCol < 0 {
		startCol = 0
	}
	if isPlainASCII(line) {
		if startCol >= len(line) {
			return ""
		}
		if endCol > len(line) {
			endCol = len(line)
		}
		return line[startCol:endCol]
	}
	var b strings.Builder
	var state byte
	col := 0
	rest := line
	for len(rest) > 0 {
		seq, w, n, nextState := xansi.DecodeSequence(rest, state, nil)
		state = nextState
		rest = rest[n:]
		if w == 0 {
			if cuf, ok := parseCUF(seq); ok {
				col += cuf
			}
			continue
		}
		if col+w > startCol && col < endCol {
			b.WriteString(seq)
		}
		col += w
		if col >= endCol {
			break
		}
	}
	return b.String()
}

// DimLine applies SGR faint/dim (\x1b[2m) across the entire line (re-applying
// after internal SGR resets) so underlying content softly recedes behind modal
// overlays. Raw image lines are returned unchanged.
func DimLine(line string) string {
	if line == "" || IsImageLine(line) {
		return line
	}
	if !strings.Contains(line, "\x1b[") {
		return "\x1b[2m" + line
	}
	s := strings.ReplaceAll(line, "\x1b[0m", "\x1b[0;2m")
	s = strings.ReplaceAll(s, "\x1b[m", "\x1b[0;2m")
	return "\x1b[2m" + s
}

// OSC52 encodes text into an OSC 52 terminal clipboard write sequence.
func OSC52(text string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	return "\x1b]52;c;" + encoded + "\x07"
}

// Hyperlink wraps text in an OSC 8 clickable terminal hyperlink sequence.
func Hyperlink(text, url string) string {
	if url == "" {
		return text
	}
	return "\x1b]8;;" + url + "\x07" + text + "\x1b]8;;\x07"
}

// LinkAt returns the active OSC 8 hyperlink URL covering visible column col on
// line, or "" if no hyperlink covers that column.
func LinkAt(line string, col int) string {
	if col < 0 || !strings.Contains(line, "\x1b]8;") {
		return ""
	}
	var state byte
	curCol := 0
	activeURL := ""
	rest := line
	for len(rest) > 0 {
		seq, w, n, nextState := xansi.DecodeSequence(rest, state, nil)
		state = nextState
		rest = rest[n:]
		if w == 0 {
			if cuf, ok := parseCUF(seq); ok {
				curCol += cuf
				if curCol > col {
					break
				}
				continue
			}
			if strings.HasPrefix(seq, "\x1b]8;") {
				activeURL = parseOSC8URL(seq)
			}
			continue
		}
		if col >= curCol && col < curCol+w {
			return activeURL
		}
		curCol += w
		if curCol > col {
			break
		}
	}
	return ""
}

func parseOSC8URL(seq string) string {
	// Format: ESC ] 8 ; params ; URI (BEL | ESC \)
	body := strings.TrimPrefix(seq, "\x1b]8;")
	body = strings.TrimSuffix(body, "\x07")
	body = strings.TrimSuffix(body, "\x1b\\")
	_, url, ok := strings.Cut(body, ";")
	if !ok {
		return ""
	}
	return url
}

// StripPromptMarkers strips leading OSC 133;A/B/C semantic prompt markers and
// reports whether the line began with an OSC 133;A prompt-start marker.
func StripPromptMarkers(line string) (clean string, promptStart bool) {
	if !strings.HasPrefix(line, "\x1b]133;") {
		return line, false
	}
	rest := line
	for strings.HasPrefix(rest, "\x1b]133;") {
		if len(rest) < 8 {
			break
		}
		kind := rest[6]
		if kind != 'A' && kind != 'B' && kind != 'C' {
			break
		}
		end := -1
		if rest[7] == '\x07' {
			end = 8
		} else if len(rest) >= 9 && rest[7] == '\x1b' && rest[8] == '\\' {
			end = 9
		}
		if end < 0 {
			break
		}
		if kind == 'A' {
			promptStart = true
		}
		rest = rest[end:]
	}
	return rest, promptStart
}

// ResolveSoftCursors replaces SoftCursorStart..SoftCursorEnd markers with
// reverse video, or strips reverse video directly after CursorMarker when
// hardwareCursor is enabled (since the terminal itself draws the cursor there).
func ResolveSoftCursors(lines []string, hardwareCursor bool) []string {
	changed := false
	for _, l := range lines {
		if strings.Contains(l, SoftCursorStart) {
			changed = true
			break
		}
	}
	if !changed {
		return lines
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = ResolveSoftCursorLine(l, hardwareCursor)
	}
	return out
}

// ResolveSoftCursorLine resolves software-cursor markers on a single line.
func ResolveSoftCursorLine(line string, hardwareCursor bool) string {
	if !strings.Contains(line, SoftCursorStart) {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	rest := line
	for {
		idx := strings.Index(rest, SoftCursorStart)
		if idx < 0 {
			b.WriteString(rest)
			break
		}
		prefix := rest[:idx]
		b.WriteString(prefix)
		afterStart := rest[idx+len(SoftCursorStart):]
		endIdx := strings.Index(afterStart, SoftCursorEnd)
		if endIdx < 0 {
			b.WriteString(afterStart)
			break
		}
		cell := afterStart[:endIdx]
		if hardwareCursor && strings.HasSuffix(prefix, CursorMarker) {
			b.WriteString(cell)
		} else {
			b.WriteString("\x1b[7m")
			b.WriteString(cell)
			b.WriteString("\x1b[27m")
		}
		rest = afterStart[endIdx+len(SoftCursorEnd):]
	}
	return b.String()
}

// ExtractCursor scans the bottom viewportHeight lines for CursorMarker, strips
// every occurrence from the returned lines, and reports the viewport-relative
// position of the last marker found (or nil if none).
func ExtractCursor(lines []string, viewportHeight int) ([]string, *CursorPosition) {
	if len(lines) == 0 {
		return lines, nil
	}
	start := 0
	if viewportHeight > 0 && len(lines) > viewportHeight {
		start = len(lines) - viewportHeight
	}
	var pos *CursorPosition
	var out []string
	for i := start; i < len(lines); i++ {
		idx := strings.Index(lines[i], CursorMarker)
		if idx < 0 {
			continue
		}
		if out == nil {
			out = make([]string, len(lines))
			copy(out, lines)
		}
		col := Width(lines[i][:idx])
		pos = &CursorPosition{Row: i - start, Col: col}
		out[i] = strings.ReplaceAll(lines[i], CursorMarker, "")
	}
	if out == nil {
		return lines, nil
	}
	return out, pos
}
