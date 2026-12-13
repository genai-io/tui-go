package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/theme"
)

const multiClickWindow = 450 * time.Millisecond

type selectionGranularity uint8

const (
	selectChar selectionGranularity = iota
	selectWord
	selectLine
)

// docPoint is a coordinate inside the primary ScrollView's full document
// (Row = document line index, Col = visible column).
type docPoint struct {
	Row int
	Col int
}

func pointBefore(a, b docPoint) bool {
	if a.Row != b.Row {
		return a.Row < b.Row
	}
	return a.Col < b.Col
}

type selectionState struct {
	active      bool
	dragging    bool
	granularity selectionGranularity
	anchor      docPoint
	focus       docPoint

	lastClickAt    time.Time
	lastClickPoint docPoint
	clickCount     int
}

func (s *selectionState) clear() {
	s.active = false
	s.dragging = false
}

func (s *selectionState) ordered() (start, end docPoint) {
	if pointBefore(s.focus, s.anchor) {
		return s.focus, s.anchor
	}
	return s.anchor, s.focus
}

func (s *selectionState) startPress(pt docPoint, docLines []string, now time.Time) {
	if !s.lastClickAt.IsZero() && now.Sub(s.lastClickAt) <= multiClickWindow &&
		s.lastClickPoint.Row == pt.Row && absInt(s.lastClickPoint.Col-pt.Col) <= 1 {
		s.clickCount++
	} else {
		s.clickCount = 1
	}
	s.lastClickAt = now
	s.lastClickPoint = pt
	s.dragging = true

	switch s.clickCount % 3 {
	case 2:
		s.granularity = selectWord
		if pt.Row >= 0 && pt.Row < len(docLines) {
			lo, hi := wordBoundsAt(ansi.Strip(docLines[pt.Row]), pt.Col)
			s.anchor = docPoint{Row: pt.Row, Col: lo}
			s.focus = docPoint{Row: pt.Row, Col: hi}
			s.active = hi > lo
		}
	case 0:
		s.granularity = selectLine
		if pt.Row >= 0 && pt.Row < len(docLines) {
			w := ansi.Width(docLines[pt.Row])
			s.anchor = docPoint{Row: pt.Row, Col: 0}
			s.focus = docPoint{Row: pt.Row, Col: max(1, w)}
			s.active = true
		}
	default:
		s.granularity = selectChar
		s.anchor = pt
		s.focus = pt
		s.active = false
	}
}

func (s *selectionState) dragTo(pt docPoint, docLines []string) {
	if !s.dragging {
		return
	}
	switch s.granularity {
	case selectLine:
		if pt.Row >= s.anchor.Row {
			s.anchor.Col = 0
			w := 1
			if pt.Row >= 0 && pt.Row < len(docLines) {
				w = max(1, ansi.Width(docLines[pt.Row]))
			}
			s.focus = docPoint{Row: pt.Row, Col: w}
		} else {
			w := 1
			if s.anchor.Row >= 0 && s.anchor.Row < len(docLines) {
				w = max(1, ansi.Width(docLines[s.anchor.Row]))
			}
			s.anchor.Col = w
			s.focus = docPoint{Row: pt.Row, Col: 0}
		}
		s.active = true
	case selectWord:
		if pt.Row >= 0 && pt.Row < len(docLines) {
			lo, hi := wordBoundsAt(ansi.Strip(docLines[pt.Row]), pt.Col)
			if pointBefore(pt, s.anchor) {
				s.focus = docPoint{Row: pt.Row, Col: lo}
			} else {
				s.focus = docPoint{Row: pt.Row, Col: hi}
			}
			s.active = true
		}
	default:
		s.focus = pt
		s.active = s.anchor != s.focus
	}
}

func (s *selectionState) endDrag() {
	s.dragging = false
}

// extractText returns the plain text covered by the active selection.
func (s *selectionState) extractText(docLines []string) string {
	if !s.active || len(docLines) == 0 {
		return ""
	}
	start, end := s.ordered()
	startRow := clampInt(start.Row, 0, len(docLines)-1)
	endRow := clampInt(end.Row, 0, len(docLines)-1)
	if startRow > endRow {
		return ""
	}
	var out []string
	for row := startRow; row <= endRow; row++ {
		line := docLines[row]
		lineW := ansi.Width(line)
		lo := 0
		hi := lineW
		if row == startRow {
			lo = clampInt(start.Col, 0, lineW)
		}
		if row == endRow {
			hi = clampInt(end.Col, 0, lineW)
		}
		if hi < lo {
			lo, hi = hi, lo
		}
		part := ansi.Strip(ansi.Slice(line, lo, hi))
		out = append(out, strings.TrimRight(part, " "))
	}
	return strings.Join(out, "\n")
}

// applySelection highlights the visible intersection of the active selection
// inside the primary ScrollView box on screen.
func applySelection(screen []string, frame *LayoutFrame, sel *selectionState, th *theme.Theme) []string {
	if sel == nil || !sel.active || frame == nil || frame.PrimaryScrollView == nil {
		return screen
	}
	box := findScrollViewBox(frame.Root, frame.PrimaryScrollView)
	if box == nil {
		return screen
	}
	sv := frame.PrimaryScrollView
	start, end := sel.ordered()
	prefix := selectionStylePrefix(th)

	out := make([]string, len(screen))
	copy(out, screen)

	contentRight := box.Clip.X + sv.contentWidth(box.Rect.Width)
	for viewRow := box.Clip.Y; viewRow < box.Clip.Y+box.Clip.Height; viewRow++ {
		if viewRow < 0 || viewRow >= len(out) {
			continue
		}
		docRow := sv.ScrollTop() + (viewRow - box.Rect.Y)
		if docRow < start.Row || docRow > end.Row {
			continue
		}
		lo := box.Clip.X
		hi := contentRight
		if docRow == start.Row {
			lo = clampInt(box.Rect.X+start.Col, box.Clip.X, contentRight)
		}
		if docRow == end.Row {
			hi = clampInt(box.Rect.X+end.Col, box.Clip.X, contentRight)
		}
		if hi > lo {
			out[viewRow] = ansi.Highlight(out[viewRow], lo, hi, prefix)
		}
	}
	return out
}

func selectionStylePrefix(th *theme.Theme) string {
	if th == nil || th.Profile == theme.ProfileNone {
		return "\x1b[7m"
	}
	fg := th.SelectionFg.ANSI(true, th.Profile)
	bg := th.SelectionBg.ANSI(false, th.Profile)
	switch {
	case fg != "" && bg != "":
		return fmt.Sprintf("\x1b[%s;%sm", fg, bg)
	case bg != "":
		return fmt.Sprintf("\x1b[%sm", bg)
	default:
		return "\x1b[7m"
	}
}

func findScrollViewBox(root *LayoutBox, target *ScrollView) *LayoutBox {
	if root == nil || target == nil {
		return nil
	}
	if root.ScrollView == target {
		return root
	}
	for _, ch := range root.Children {
		if found := findScrollViewBox(ch, target); found != nil {
			return found
		}
	}
	return nil
}

// wordBoundsAt returns the visible column span [startCol, endCol) of the word
// containing col, treating terminal path/identifier joiners as word characters
// (matching iTerm2 and pi-tui).
func wordBoundsAt(plain string, col int) (int, int) {
	runes := []rune(plain)
	if len(runes) == 0 {
		return 0, 0
	}
	cols := make([]int, len(runes)+1)
	for i, r := range runes {
		cols[i+1] = cols[i] + ansi.Width(string(r))
	}
	idx := len(runes) - 1
	for i := 0; i < len(runes); i++ {
		if col < cols[i+1] {
			idx = i
			break
		}
	}
	kind := charWordKind(runes[idx])
	lo, hi := idx, idx+1
	for lo > 0 && charWordKind(runes[lo-1]) == kind {
		lo--
	}
	for hi < len(runes) && charWordKind(runes[hi]) == kind {
		hi++
	}
	return cols[lo], cols[hi]
}

func charWordKind(r rune) uint8 {
	if unicode.IsSpace(r) {
		return 0
	}
	if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("/-+\\~_.", r) {
		return 1
	}
	return 2
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
