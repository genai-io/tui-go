package widget

import (
	"slices"
	"strings"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/theme"
)

// StatusSegment is one keep-or-drop unit on the right side of a StatusBar.
// Lower Priority numbers are more important (Priority 1 drops last).
type StatusSegment struct {
	Text     func(*theme.Theme) string
	Priority int
}

// StatusBar renders a single-line responsive footer with a left-aligned label
// and a right-aligned cluster of priority-ranked segments that drop cleanly
// under width pressure instead of truncating mid-word.
type StatusBar struct {
	tui.Cache
	left      func(*theme.Theme) string
	segments  []StatusSegment
	separator string
}

// NewStatusBar creates a responsive StatusBar.
func NewStatusBar() *StatusBar {
	return &StatusBar{separator: " · "}
}

func (s *StatusBar) SetLeft(fn func(*theme.Theme) string) {
	s.left = fn
	s.Invalidate()
}

func (s *StatusBar) SetSegments(segs ...StatusSegment) {
	s.segments = segs
	s.Invalidate()
}

func (s *StatusBar) Render(ctx tui.RenderContext, width int) tui.Lines {
	return s.Cache.Render(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		left := ""
		if s.left != nil {
			left = s.left(th)
		}
		leftW := ansi.Width(left)
		if leftW > w {
			return []string{ansi.Truncate(left, w, "…")}
		}

		sep := th.Fg(th.Dim, s.separator)
		sepW := ansi.Width(sep)
		availRight := max(0, w-leftW-2)

		right := fitSegments(th, s.segments, availRight, sep, sepW)
		if right == "" {
			return []string{left}
		}
		gap := max(2, w-leftW-ansi.Width(right))
		return []string{left + strings.Repeat(" ", gap) + right}
	})
}

func fitSegments(th *theme.Theme, segs []StatusSegment, maxW int, sep string, sepW int) string {
	if maxW <= 0 || len(segs) == 0 {
		return ""
	}
	rendered := make([]string, len(segs))
	order := make([]int, len(segs))
	for i, seg := range segs {
		if seg.Text != nil {
			rendered[i] = seg.Text(th)
		}
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		pa, pb := segs[a].Priority, segs[b].Priority
		if pa < pb {
			return -1
		}
		if pa > pb {
			return 1
		}
		return 0
	})

	keep := make([]bool, len(segs))
	remaining := maxW
	kept := 0
	for _, idx := range order {
		if rendered[idx] == "" {
			continue
		}
		need := ansi.Width(rendered[idx])
		if kept > 0 {
			need += sepW
		}
		if need > remaining {
			continue
		}
		keep[idx] = true
		remaining -= need
		kept++
	}

	out := make([]string, 0, kept)
	for i, text := range rendered {
		if keep[i] {
			out = append(out, text)
		}
	}
	return strings.Join(out, sep)
}
