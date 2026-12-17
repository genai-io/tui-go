package tui

import (
	"math"
	"strings"
	"time"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/theme"
)

// docView provides uniform random-access and range-slicing over either a
// virtualized rowSource (List) or a plain []string without flattening.
type docView struct {
	source rowSource
	ctx    RenderContext
	width  int
	lines  []string
}

func (d docView) Len() int {
	if d.source != nil {
		return d.source.RowCount(d.ctx, d.width)
	}
	return len(d.lines)
}

func (d docView) Row(i int) string {
	if d.source != nil {
		return d.source.RowAt(d.ctx, d.width, i)
	}
	if i < 0 || i >= len(d.lines) {
		return ""
	}
	return d.lines[i]
}

func (d docView) Slice(start, end int, dst []string) []string {
	if d.source != nil {
		return d.source.SliceRows(d.ctx, d.width, start, end, dst)
	}
	dst = dst[:0]
	if start < 0 {
		start = 0
	}
	if end > len(d.lines) {
		end = len(d.lines)
	}
	if start >= end {
		return dst
	}
	return append(dst, d.lines[start:end]...)
}

// ScrollbarMode controls scrollbar visibility on a ScrollView.
type ScrollbarMode uint8

const (
	ScrollbarAuto ScrollbarMode = iota
	ScrollbarAlways
	ScrollbarHidden
)

// ScrollbarGeometry describes a rendered scrollbar's screen geometry so both
// painting and mouse drag hit-testing share one exact calculation.
type ScrollbarGeometry struct {
	Column       int
	TrackTop     int
	TrackHeight  int
	ThumbTop     int
	ThumbHeight  int
	MaxScrollTop int
}

// ScrollView hosts a vertically scrollable child component within a bounded
// viewport, supporting pin-to-bottom mode, O(viewport) virtualized List
// rendering, an interactive right-edge scrollbar, and container layout constraints.
type ScrollView struct {
	child          Component
	pinBottom      bool
	primary        bool
	scrollbar      ScrollbarMode
	scrollTop      int
	contentHeight  int
	viewportHeight int
	pinnedBottom   bool
	layout         layoutProps
}

// Scroll wraps child in a vertically scrollable ScrollView.
func Scroll(child Component) *ScrollView {
	return &ScrollView{child: child}
}

// PinBottom keeps the ScrollView pinned to the bottom as content grows,
// releasing automatically when the user scrolls upward and re-pinning on return.
func (s *ScrollView) PinBottom() *ScrollView {
	s.pinBottom = true
	s.pinnedBottom = true
	return s
}

// Primary marks this ScrollView as the primary document for page-up/down,
// selection, search, and prompt-jumping when multiple ScrollViews exist.
func (s *ScrollView) Primary() *ScrollView {
	s.primary = true
	return s
}

// Scrollbar configures scrollbar visibility on this ScrollView.
func (s *ScrollView) Scrollbar(mode ScrollbarMode) *ScrollView {
	s.scrollbar = mode
	return s
}

// Fill marks this ScrollView to fill remaining space along its parent Stack's main axis.
func (s *ScrollView) Fill() *ScrollView { s.layout.setFill(1); return s }

// FillWeight marks this ScrollView to fill remaining space with the given relative weight.
func (s *ScrollView) FillWeight(weight int) *ScrollView { s.layout.setFill(weight); return s }

// Fixed locks this ScrollView to an exact main-axis size of n rows or columns.
func (s *ScrollView) Fixed(n int) *ScrollView { s.layout.setFixed(n); return s }

// Min sets this ScrollView's minimum main-axis size.
func (s *ScrollView) Min(n int) *ScrollView { s.layout.setMin(n); return s }

// Max sets this ScrollView's maximum main-axis size.
func (s *ScrollView) Max(n int) *ScrollView { s.layout.setMax(n); return s }

// Shrink sets this ScrollView's shrink weight when its parent runs out of space.
func (s *ScrollView) Shrink(weight int) *ScrollView { s.layout.setShrink(weight); return s }

// When conditionally includes this ScrollView in its parent only while cond() returns true.
func (s *ScrollView) When(cond func() bool) *ScrollView {
	if cond != nil {
		s.layout.addVisible(func(Size) bool { return cond() })
	}
	return s
}

// WhenSize conditionally includes this ScrollView in its parent based on viewport Size.
func (s *ScrollView) WhenSize(cond func(Size) bool) *ScrollView {
	s.layout.addVisible(cond)
	return s
}

func (s *ScrollView) layoutItem() layoutProps { return s.layout }

func (s *ScrollView) Child() Component      { return s.child }
func (s *ScrollView) Children() []Component { return []Component{s.child} }
func (s *ScrollView) LayoutNode() LayoutNode {
	return LayoutNode{kind: layoutScroll, scroll: s}
}

func (s *ScrollView) ScrollTop() int      { return s.scrollTop }
func (s *ScrollView) ViewportHeight() int { return s.viewportHeight }
func (s *ScrollView) ContentHeight() int  { return s.contentHeight }
func (s *ScrollView) PinnedBottom() bool  { return s.pinnedBottom }

func (s *ScrollView) MaxScrollTop() int {
	return max(0, s.contentHeight-s.viewportHeight)
}

func (s *ScrollView) showScrollbar() bool {
	switch s.scrollbar {
	case ScrollbarAlways:
		return true
	case ScrollbarHidden:
		return false
	default:
		return s.contentHeight > s.viewportHeight && s.viewportHeight > 0
	}
}

func (s *ScrollView) contentWidth(width int) int {
	if s.scrollbar == ScrollbarAlways && width > 1 {
		return width - 1
	}
	if s.scrollbar == ScrollbarAuto && s.contentHeight > s.viewportHeight && width > 1 {
		return width - 1
	}
	return max(1, width)
}

// ScrollTo moves scrollTop to an absolute line offset.
func (s *ScrollView) ScrollTo(top int) {
	maxTop := s.MaxScrollTop()
	clamped := clampInt(top, 0, maxTop)
	s.scrollTop = clamped
	if s.pinBottom {
		s.pinnedBottom = clamped >= maxTop
	}
}

// ScrollBy moves scrollTop by delta lines (negative = up, positive = down).
// Returns the actual delta applied.
func (s *ScrollView) ScrollBy(delta int) int {
	before := s.scrollTop
	s.ScrollTo(before + delta)
	return s.scrollTop - before
}

// ScrollToTop jumps to the top of the ScrollView.
func (s *ScrollView) ScrollToTop() {
	s.scrollTop = 0
	s.pinnedBottom = false
}

// ScrollToBottom jumps to the bottom of the ScrollView and re-engages PinBottom if enabled.
func (s *ScrollView) ScrollToBottom() {
	s.scrollTop = s.MaxScrollTop()
	if s.pinBottom {
		s.pinnedBottom = true
	}
}

func (s *ScrollView) updateGeometry(contentHeight, viewportHeight int) {
	s.contentHeight = max(0, contentHeight)
	s.viewportHeight = max(0, viewportHeight)
	maxTop := s.MaxScrollTop()
	if s.pinBottom && s.pinnedBottom {
		s.scrollTop = maxTop
	} else {
		s.scrollTop = clampInt(s.scrollTop, 0, maxTop)
	}
}

// Render renders the ScrollView standalone (in ModeInline and ExitDumpTranscript
// it renders the full child document so terminal scrollback owns scrolling).
func (s *ScrollView) Render(ctx RenderContext, width int) []string {
	if s.child == nil {
		return nil
	}
	return s.child.Render(ctx, width)
}

// ScrollbarGeometryFor computes the scrollbar's screen geometry for a laid-out
// ScrollView box.
func ScrollbarGeometryFor(box *LayoutBox) (ScrollbarGeometry, bool) {
	if box == nil || box.ScrollView == nil {
		return ScrollbarGeometry{}, false
	}
	sv := box.ScrollView
	if !sv.showScrollbar() || box.Clip.Width < 1 || box.Clip.Height < 1 {
		return ScrollbarGeometry{}, false
	}
	trackTop := box.Clip.Y
	trackH := box.Clip.Height
	col := box.Rect.X + box.Rect.Width - 1
	thumbH := trackH
	thumbTop := 0
	maxScroll := sv.MaxScrollTop()
	if sv.contentHeight > sv.viewportHeight && sv.viewportHeight > 0 {
		thumbH = max(1, int(math.Round(float64(trackH)*float64(sv.viewportHeight)/float64(sv.contentHeight))))
		if thumbH > trackH {
			thumbH = trackH
		}
		if maxScroll > 0 && trackH > thumbH {
			thumbTop = int(math.Round(float64(sv.scrollTop) / float64(maxScroll) * float64(trackH-thumbH)))
		}
	}
	return ScrollbarGeometry{
		Column:       col,
		TrackTop:     trackTop,
		TrackHeight:  trackH,
		ThumbTop:     trackTop + thumbTop,
		ThumbHeight:  thumbH,
		MaxScrollTop: maxScroll,
	}, true
}

func paintScrollbar(canvas []string, box *LayoutBox, totalWidth int, th *theme.Theme) {
	geo, ok := ScrollbarGeometryFor(box)
	if !ok || geo.Column < 0 || geo.Column >= totalWidth {
		return
	}
	trackGlyph := th.Fg(th.ScrollbarTrack, "│")
	thumbGlyph := th.Fg(th.ScrollbarThumb, "┃")
	atRightEdge := geo.Column == totalWidth-1
	for row := geo.TrackTop; row < geo.TrackTop+geo.TrackHeight; row++ {
		if row < 0 || row >= len(canvas) {
			continue
		}
		glyph := trackGlyph
		if row >= geo.ThumbTop && row < geo.ThumbTop+geo.ThumbHeight {
			glyph = thumbGlyph
		}
		if atRightEdge {
			line := canvas[row]
			lw := ansi.Width(line)
			if lw > geo.Column {
				line = ansi.Slice(line, 0, geo.Column)
				lw = ansi.Width(line)
			}
			pad := geo.Column - lw
			var sb strings.Builder
			sb.Grow(len(line) + pad + len(ansi.SegmentReset) + len(glyph))
			sb.WriteString(line)
			if pad > 0 {
				sb.WriteString(ansi.Spaces(pad))
			}
			sb.WriteString(ansi.SegmentReset)
			sb.WriteString(glyph)
			canvas[row] = sb.String()
		} else {
			canvas[row] = ansi.Composite(canvas[row], glyph, geo.Column, 1, totalWidth)
		}
	}
}

type scrollbarDragState struct {
	sv           *ScrollView
	trackTop     int
	trackHeight  int
	thumbHeight  int
	grabOffset   int
	maxScrollTop int
}

func (d *scrollbarDragState) scrollForRow(screenY int) int {
	span := d.trackHeight - d.thumbHeight
	if span <= 0 || d.maxScrollTop <= 0 {
		return 0
	}
	thumbRel := clampInt(screenY-d.grabOffset-d.trackTop, 0, span)
	return int(math.Round(float64(thumbRel) / float64(span) * float64(d.maxScrollTop)))
}

// wheelAccelerator smoothly scales consecutive rapid scroll-wheel events while
// keeping isolated slow ticks crisp and controllable.
type wheelAccelerator struct {
	lastAt  time.Time
	lastDir int
	streak  int
}

func (w *wheelAccelerator) step(delta int, now time.Time) int {
	if delta == 0 {
		return 0
	}
	dir := 1
	if delta < 0 {
		dir = -1
	}
	if dir == w.lastDir && !w.lastAt.IsZero() && now.Sub(w.lastAt) < 120*time.Millisecond {
		w.streak = min(w.streak+1, 8)
	} else {
		w.streak = 0
	}
	w.lastAt = now
	w.lastDir = dir

	mag := 1
	switch {
	case w.streak >= 6:
		mag = 6
	case w.streak >= 3:
		mag = 4
	case w.streak >= 1:
		mag = 2
	}
	return dir * mag
}
