package widget

import (
	"fmt"
	"strings"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
)

// SelectItem is one selectable choice in a SelectList.
type SelectItem struct {
	Label       string
	Value       string
	Description string
}

// SelectListOptions configures a searchable SelectList.
type SelectListOptions struct {
	Items      []SelectItem
	MaxVisible int
	Searchable bool
	OnSelect   func(SelectItem)
	OnCancel   func()
}

// SelectList is a keyboard & mouse navigable, optionally filterable list.
type SelectList struct {
	tui.RenderCache
	items      []SelectItem
	filtered   []SelectItem
	query      []rune
	searchable bool
	maxVisible int
	selected   int
	scrollTop  int
	focused    bool
	onSelect   func(SelectItem)
	onCancel   func()
}

// NewSelectList creates a SelectList.
func NewSelectList(opts SelectListOptions) *SelectList {
	maxVis := opts.MaxVisible
	if maxVis <= 0 {
		maxVis = 8
	}
	s := &SelectList{
		items:      opts.Items,
		searchable: opts.Searchable,
		maxVisible: maxVis,
		onSelect:   opts.OnSelect,
		onCancel:   opts.OnCancel,
	}
	s.applyFilter()
	return s
}

func (s *SelectList) Focused() bool { return s.focused }

func (s *SelectList) SetFocused(focused bool) {
	if s.focused == focused {
		return
	}
	s.focused = focused
	s.Invalidate()
}

func (s *SelectList) Selected() (SelectItem, bool) {
	if s.selected < 0 || s.selected >= len(s.filtered) {
		return SelectItem{}, false
	}
	return s.filtered[s.selected], true
}

func (s *SelectList) applyFilter() {
	q := strings.ToLower(strings.TrimSpace(string(s.query)))
	if q == "" {
		s.filtered = s.items
	} else {
		out := make([]SelectItem, 0, len(s.items))
		for _, it := range s.items {
			hay := strings.ToLower(it.Label + " " + it.Description)
			if fuzzyMatch(hay, q) {
				out = append(out, it)
			}
		}
		s.filtered = out
	}
	if s.selected >= len(s.filtered) {
		s.selected = max(0, len(s.filtered)-1)
	}
	s.ensureVisible()
	s.Invalidate()
}

func (s *SelectList) ensureVisible() {
	if s.selected < s.scrollTop {
		s.scrollTop = s.selected
	}
	if s.selected >= s.scrollTop+s.maxVisible {
		s.scrollTop = s.selected - s.maxVisible + 1
	}
	maxTop := max(0, len(s.filtered)-s.maxVisible)
	if s.scrollTop > maxTop {
		s.scrollTop = maxTop
	}
}

func (s *SelectList) HandleKey(k term.KeyEvent) tui.KeyResult {
	switch k.Code {
	case term.KeyUp:
		if len(s.filtered) > 0 {
			s.selected = (s.selected - 1 + len(s.filtered)) % len(s.filtered)
			s.ensureVisible()
			s.Invalidate()
		}
		return tui.KeyResult{Handled: true, Render: true}
	case term.KeyDown:
		if len(s.filtered) > 0 {
			s.selected = (s.selected + 1) % len(s.filtered)
			s.ensureVisible()
			s.Invalidate()
		}
		return tui.KeyResult{Handled: true, Render: true}
	case term.KeyEnter:
		if item, ok := s.Selected(); ok && s.onSelect != nil {
			s.onSelect(item)
		}
		return tui.KeyResult{Handled: true, Render: true}
	case term.KeyEscape:
		if s.onCancel != nil {
			s.onCancel()
		}
		return tui.KeyResult{Handled: true, Render: true}
	case term.KeyBackspace:
		if s.searchable && len(s.query) > 0 {
			s.query = s.query[:len(s.query)-1]
			s.applyFilter()
			return tui.KeyResult{Handled: true, Render: true}
		}
		return tui.KeyResult{Handled: true}
	case term.KeyRune:
		if s.searchable && !k.Mod.Has(term.ModCtrl) && !k.Mod.Has(term.ModAlt) {
			s.query = append(s.query, k.Rune)
			s.applyFilter()
			return tui.KeyResult{Handled: true, Render: true}
		}
	}
	return tui.KeyResult{}
}

func (s *SelectList) HandleMouse(m term.MouseEvent) tui.MouseResult {
	switch m.Type {
	case term.MouseWheel:
		if len(s.filtered) == 0 {
			return tui.MouseResult{Handled: true}
		}
		if m.WheelDelta < 0 {
			s.selected = max(0, s.selected-1)
		} else {
			s.selected = min(len(s.filtered)-1, s.selected+1)
		}
		s.ensureVisible()
		s.Invalidate()
		return tui.MouseResult{Handled: true, Render: true}
	case term.MousePress:
		if m.Button != term.MouseLeft {
			return tui.MouseResult{Handled: true}
		}
		listStartY := 0
		if s.searchable {
			listStartY = 2
		}
		idx := s.scrollTop + (m.Y - listStartY)
		if idx >= 0 && idx < len(s.filtered) {
			s.selected = idx
			s.Invalidate()
			if s.onSelect != nil {
				s.onSelect(s.filtered[idx])
			}
			return tui.MouseResult{Handled: true, Render: true}
		}
	}
	return tui.MouseResult{Handled: true}
}

func (s *SelectList) Render(ctx tui.RenderContext, width int) tui.Lines {
	return s.Cached(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		var out []string

		if s.searchable {
			q := string(s.query)
			var searchLine string
			if q == "" {
				placeholder := th.Fg(th.Dim, "Type to filter…")
				if s.focused {
					searchLine = th.Fg(th.Accent, "⌕ ") + ansi.CursorMarker + ansi.RenderFakeCursor(" ") + placeholder
				} else {
					searchLine = th.Fg(th.Accent, "⌕ ") + placeholder
				}
			} else {
				count := th.Fg(th.Dim, fmt.Sprintf(" (%d/%d)", len(s.filtered), len(s.items)))
				if s.focused {
					searchLine = th.Fg(th.Accent, "⌕ ") + th.Fg(th.TextBright, q) + ansi.CursorMarker + ansi.RenderFakeCursor(" ") + count
				} else {
					searchLine = th.Fg(th.Accent, "⌕ ") + th.Fg(th.TextBright, q) + count
				}
			}
			out = append(out, ansi.Truncate(searchLine, w, "…"))
			out = append(out, th.Fg(th.Border, strings.Repeat("─", max(1, w))))
		}

		if len(s.filtered) == 0 {
			out = append(out, th.Fg(th.Dim, "  No matching items"))
			return out
		}

		end := min(len(s.filtered), s.scrollTop+s.maxVisible)
		for i := s.scrollTop; i < end; i++ {
			it := s.filtered[i]
			prefix := "  "
			if i == s.selected {
				prefix = "▸ "
			}
			line := prefix + it.Label
			if it.Description != "" && ansi.Width(line)+4 < w {
				line += "  " + th.Fg(th.Dim, it.Description)
			}
			line = ansi.Truncate(line, w, "…")
			if i == s.selected {
				line = th.Style().Fg(th.SelectionFg).Bg(th.SelectionBg).Bold().Render(ansi.PadRight(ansi.Strip(line), w))
			} else {
				line = th.Fg(th.Text, line)
			}
			out = append(out, line)
		}

		if s.scrollTop > 0 || end < len(s.filtered) {
			hint := fmt.Sprintf("  %d–%d of %d", s.scrollTop+1, end, len(s.filtered))
			out = append(out, th.Fg(th.Dim, ansi.Truncate(hint, w, "…")))
		}
		return out
	})
}

func fuzzyMatch(haystack, needle string) bool {
	if strings.Contains(haystack, needle) {
		return true
	}
	ni := 0
	nr := []rune(needle)
	for _, r := range haystack {
		if r == nr[ni] {
			ni++
			if ni == len(nr) {
				return true
			}
		}
	}
	return false
}
