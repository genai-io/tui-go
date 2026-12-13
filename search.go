package tui

import (
	"fmt"
	"strings"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
)

type searchMatch struct {
	Row      int
	StartCol int
	EndCol   int
}

type searchState struct {
	active  bool
	query   []rune
	matches []searchMatch
	current int
}

func (s *searchState) open() {
	s.active = true
	s.query = s.query[:0]
	s.matches = nil
	s.current = 0
}

func (s *searchState) close() {
	s.active = false
	s.matches = nil
	s.current = 0
}

func (s *searchState) handleKey(k term.KeyEvent, docLines []string, sv *ScrollView) (handled bool, needRender bool) {
	if !s.active {
		return false, false
	}
	switch k.Code {
	case term.KeyEscape:
		s.close()
		return true, true
	case term.KeyEnter:
		if len(s.matches) > 0 {
			if k.Mod.Has(term.ModShift) {
				s.current = (s.current - 1 + len(s.matches)) % len(s.matches)
			} else {
				s.current = (s.current + 1) % len(s.matches)
			}
			s.scrollToCurrent(sv)
		}
		return true, true
	case term.KeyBackspace:
		if len(s.query) > 0 {
			s.query = s.query[:len(s.query)-1]
			s.rebuild(docLines, sv)
		}
		return true, true
	case term.KeyRune:
		if !k.Mod.Has(term.ModCtrl) && !k.Mod.Has(term.ModAlt) {
			s.query = append(s.query, k.Rune)
			s.rebuild(docLines, sv)
			return true, true
		}
	}
	return true, false
}

func (s *searchState) rebuild(docLines []string, sv *ScrollView) {
	s.matches = nil
	s.current = 0
	q := strings.ToLower(string(s.query))
	if q == "" {
		return
	}
	for row, raw := range docLines {
		plain := ansi.Strip(raw)
		lower := strings.ToLower(plain)
		if !strings.Contains(lower, q) {
			continue
		}
		offset := 0
		for {
			idx := strings.Index(lower[offset:], q)
			if idx < 0 {
				break
			}
			byteStart := offset + idx
			byteEnd := byteStart + len(q)
			// Guard against rare Unicode case-folding length mismatches.
			if byteEnd > len(plain) {
				break
			}
			startCol := ansi.Width(plain[:byteStart])
			endCol := ansi.Width(plain[:byteEnd])
			s.matches = append(s.matches, searchMatch{Row: row, StartCol: startCol, EndCol: endCol})
			offset = byteEnd
		}
	}
	if len(s.matches) > 0 {
		s.scrollToCurrent(sv)
	}
}

func (s *searchState) scrollToCurrent(sv *ScrollView) {
	if sv == nil || s.current < 0 || s.current >= len(s.matches) {
		return
	}
	row := s.matches[s.current].Row
	vpH := sv.ViewportHeight()
	if vpH <= 0 {
		return
	}
	if row < sv.ScrollTop() || row >= sv.ScrollTop()+vpH {
		sv.ScrollTo(max(0, row-vpH/3))
	}
}

// applySearchHighlights highlights all visible search matches and composites a
// compact floating search bar at the top-right corner of the viewport.
func applySearchHighlights(screen []string, frame *LayoutFrame, search *searchState, th *theme.Theme) []string {
	if search == nil || !search.active || frame == nil {
		return screen
	}
	out := make([]string, len(screen))
	copy(out, screen)

	if frame.PrimaryScrollView != nil && len(search.matches) > 0 {
		if box := findScrollViewBox(frame.Root, frame.PrimaryScrollView); box != nil {
			sv := frame.PrimaryScrollView
			vpTop := sv.ScrollTop()
			vpEnd := vpTop + box.Clip.Height
			contentRight := box.Clip.X + sv.contentWidth(box.Rect.Width)

			for idx, m := range search.matches {
				if m.Row < vpTop || m.Row >= vpEnd {
					continue
				}
				viewRow := box.Rect.Y + (m.Row - vpTop)
				if viewRow < box.Clip.Y || viewRow >= box.Clip.Y+box.Clip.Height || viewRow >= len(out) {
					continue
				}
				lo := clampInt(box.Rect.X+m.StartCol, box.Clip.X, contentRight)
				hi := clampInt(box.Rect.X+m.EndCol, box.Clip.X, contentRight)
				if hi <= lo {
					continue
				}
				style := "\x1b[4m" // underline for ordinary matches
				if idx == search.current {
					style = "\x1b[1;7m" // bold reverse for active match
				}
				out[viewRow] = ansi.Highlight(out[viewRow], lo, hi, style)
			}
		}
	}

	// Composite a compact floating search bar at top-right (row 0).
	if len(out) > 0 && frame.Width >= 12 {
		count := "0/0"
		if len(search.matches) > 0 {
			count = fmt.Sprintf("%d/%d", search.current+1, len(search.matches))
		}
		barW := min(36, max(12, frame.Width-2))
		query := string(search.query)
		label := th.Style().Fg(th.Accent).Bold().Render(" / ") +
			th.Fg(th.TextBright, query) + ansi.CursorMarker + ansi.RenderFakeCursor(" ") +
			th.Fg(th.Dim, "  "+count+" ")
		bar := th.Style().Bg(th.SurfaceBg).Render(ansi.PadRight(label, barW))
		startCol := max(0, frame.Width-barW-1)
		out[0] = ansi.Composite(out[0], bar, startCol, barW, frame.Width)
	}
	return out
}
