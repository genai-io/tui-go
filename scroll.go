package tui

import (
	"math"
	"time"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/theme"
)

// ScrollFollow controls ScrollView's auto-scroll behavior as content grows.
type ScrollFollow uint8

const (
	FollowNone ScrollFollow = iota
	FollowEnd
)

// ScrollbarMode controls scrollbar visibility on a ScrollView.
type ScrollbarMode uint8

const (
	ScrollbarAuto ScrollbarMode = iota
	ScrollbarAlways
	ScrollbarHidden
)

// ScrollViewOptions configures a ScrollView.
type ScrollViewOptions struct {
	Follow    ScrollFollow
	Primary   bool
	Scrollbar ScrollbarMode
}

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
// viewport, supporting follow-end mode and an interactive right-edge scrollbar.
type ScrollView struct {
	child          Component
	follow         ScrollFollow
	primary        bool
	scrollbar      ScrollbarMode
	scrollTop      int
	contentHeight  int
	viewportHeight int
	followingEnd   bool
}

// NewScrollView wraps child in a ScrollView.
func NewScrollView(child Component, opts ScrollViewOptions) *ScrollView {
	return &ScrollView{
		child:        child,
		follow:       opts.Follow,
		primary:      opts.Primary,
		scrollbar:    opts.Scrollbar,
		followingEnd: opts.Follow == FollowEnd,
	}
}

func (s *ScrollView) Child() Component      { return s.child }
func (s *ScrollView) Children() []Component { return []Component{s.child} }
func (s *ScrollView) LayoutNode() LayoutNode {
	return LayoutNode{kind: layoutScroll, scroll: s}
}

func (s *ScrollView) ScrollTop() int      { return s.scrollTop }
func (s *ScrollView) ViewportHeight() int { return s.viewportHeight }
func (s *ScrollView) ContentHeight() int  { return s.contentHeight }
func (s *ScrollView) FollowingEnd() bool  { return s.followingEnd }

func (s *ScrollView) MaxScrollTop() int {
	return max(0, s.contentHeight-s.viewportHeight)
}

func (s *ScrollView) SetScrollbar(mode ScrollbarMode) { s.scrollbar = mode }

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
	if s.follow == FollowEnd {
		s.followingEnd = clamped >= maxTop
	}
}

// ScrollBy moves scrollTop by delta lines (negative = up, positive = down).
// Returns the actual delta applied.
func (s *ScrollView) ScrollBy(delta int) int {
	before := s.scrollTop
	s.ScrollTo(before + delta)
	return s.scrollTop - before
}

func (s *ScrollView) ScrollToStart() {
	s.scrollTop = 0
	s.followingEnd = false
}

func (s *ScrollView) ScrollToEnd() {
	s.scrollTop = s.MaxScrollTop()
	if s.follow == FollowEnd {
		s.followingEnd = true
	}
}

func (s *ScrollView) updateGeometry(contentHeight, viewportHeight int) {
	s.contentHeight = max(0, contentHeight)
	s.viewportHeight = max(0, viewportHeight)
	maxTop := s.MaxScrollTop()
	if s.follow == FollowEnd && s.followingEnd {
		s.scrollTop = maxTop
	} else {
		s.scrollTop = clampInt(s.scrollTop, 0, maxTop)
	}
}

// Render renders the ScrollView standalone (in inline mode it renders the full
// child document so terminal scrollback owns scrolling).
func (s *ScrollView) Render(ctx RenderContext, width int) Lines {
	if s.child == nil {
		return Lines{Items: []string{}, Width: width}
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
			// Fast path: content is already clipped to [0, geo.Column), so pad and append.
			canvas[row] = ansi.PadRight(canvas[row], geo.Column) + ansi.SegmentReset + glyph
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
