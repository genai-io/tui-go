package tui

import (
	"slices"

	"github.com/genai-io/tui-go/ansi"
)

// Anchor controls where an overlay attaches inside the terminal viewport.
type Anchor uint8

const (
	AnchorCenter Anchor = iota
	AnchorTopLeft
	AnchorTopCenter
	AnchorTopRight
	AnchorLeftCenter
	AnchorRightCenter
	AnchorBottomLeft
	AnchorBottomCenter
	AnchorBottomRight
)

// Length is either an absolute cell count or a percentage of the terminal dimension.
type Length struct {
	Value     int
	IsPercent bool
	Set       bool
}

// Fixed returns an absolute column/row Length.
func Fixed(n int) Length { return Length{Value: max(0, n), Set: true} }

// Percent returns a percentage Length (0..100).
func Percent(p int) Length { return Length{Value: clampInt(p, 0, 100), IsPercent: true, Set: true} }

func (l Length) resolve(ref int) int {
	if !l.Set {
		return 0
	}
	if l.IsPercent {
		return (ref * l.Value) / 100
	}
	return l.Value
}

// Margin sets minimum spacing from each terminal edge.
type Margin struct {
	Top, Right, Bottom, Left int
}

// UniformMargin returns equal margins on all four sides.
func UniformMargin(n int) Margin {
	return Margin{Top: n, Right: n, Bottom: n, Left: n}
}

// OverlayOptions configures positioning, sizing, focus, and responsive visibility.
type OverlayOptions struct {
	Width           Length
	MinWidth        int
	MaxWidth        int
	MaxHeight       Length
	Anchor          Anchor
	OffsetX         int
	OffsetY         int
	Margin          Margin
	Visible         func(termWidth, termHeight int) bool
	NonCapturing    bool   // if true, showing the overlay does not steal keyboard focus
	BackdropDim     bool   // if true, dims underlying viewport rows outside the overlay
	OnBackdropClick func() // optional callback when left-clicking outside the overlay
}

// OverlayHandle controls a live overlay on the Engine's overlay stack.
type OverlayHandle struct {
	engine *Engine
	entry  *overlayEntry
}

// Hide permanently removes the overlay and restores focus if it owned focus.
func (h *OverlayHandle) Hide() {
	if h == nil || h.engine == nil || h.entry == nil {
		return
	}
	h.engine.removeOverlay(h.entry)
}

// SetHidden temporarily hides or shows the overlay without removing it.
func (h *OverlayHandle) SetHidden(hidden bool) {
	if h == nil || h.engine == nil || h.entry == nil {
		return
	}
	if h.entry.hidden == hidden {
		return
	}
	h.entry.hidden = hidden
	h.engine.reconcileOverlayFocus()
	h.engine.RequestRender()
}

// Hidden reports whether the overlay is currently temporarily hidden.
func (h *OverlayHandle) Hidden() bool {
	return h == nil || h.entry == nil || h.entry.hidden
}

// Focus brings this overlay to the visual front and gives it keyboard focus.
func (h *OverlayHandle) Focus() {
	if h == nil || h.engine == nil || h.entry == nil {
		return
	}
	h.engine.focusOverlay(h.entry)
}

// Bounds returns the overlay's last rendered screen rectangle, if visible.
func (h *OverlayHandle) Bounds() (Rect, bool) {
	if h == nil || h.entry == nil || !h.entry.hasBounds {
		return Rect{}, false
	}
	return h.entry.bounds, true
}

type overlayEntry struct {
	comp       Component
	opts       OverlayOptions
	hidden     bool
	focusOrder uint64
	preFocus   Component
	bounds     Rect
	hasBounds  bool
}

func (e *overlayEntry) isVisible(w, h int) bool {
	if e.hidden {
		return false
	}
	if e.opts.Visible != nil && !e.opts.Visible(w, h) {
		return false
	}
	return true
}

type overlayLayout struct {
	entry *overlayEntry
	lines []string
	rect  Rect
}

func resolveOverlayGeometry(entry *overlayEntry, ctx RenderContext, termW, termH int) (overlayLayout, bool) {
	if !entry.isVisible(termW, termH) || termW <= 0 || termH <= 0 {
		entry.hasBounds = false
		return overlayLayout{}, false
	}

	m := entry.opts.Margin
	availW := max(1, termW-m.Left-m.Right)
	availH := max(1, termH-m.Top-m.Bottom)

	// Resolve target width.
	w := min(80, availW)
	if entry.opts.Width.Set {
		w = entry.opts.Width.resolve(termW)
	}
	if entry.opts.MinWidth > 0 && w < entry.opts.MinWidth {
		w = entry.opts.MinWidth
	}
	if entry.opts.MaxWidth > 0 && w > entry.opts.MaxWidth {
		w = entry.opts.MaxWidth
	}
	// Never exceed available terminal width — guarantees narrow terminals never wrap-corrupt.
	w = clampInt(w, 1, availW)

	// Render overlay at resolved width.
	lines := entry.comp.Render(ctx, w).Rows

	// Apply MaxHeight and viewport clamp.
	maxH := availH
	if entry.opts.MaxHeight.Set {
		if mh := entry.opts.MaxHeight.resolve(termH); mh > 0 && mh < maxH {
			maxH = mh
		}
	}
	h := min(len(lines), maxH)
	if h < len(lines) {
		lines = lines[:h]
	}

	// Anchor positioning.
	var row, col int
	switch entry.opts.Anchor {
	case AnchorTopLeft:
		row, col = m.Top, m.Left
	case AnchorTopCenter:
		row, col = m.Top, m.Left+(availW-w)/2
	case AnchorTopRight:
		row, col = m.Top, termW-m.Right-w
	case AnchorLeftCenter:
		row, col = m.Top+(availH-h)/2, m.Left
	case AnchorRightCenter:
		row, col = m.Top+(availH-h)/2, termW-m.Right-w
	case AnchorBottomLeft:
		row, col = termH-m.Bottom-h, m.Left
	case AnchorBottomCenter:
		row, col = termH-m.Bottom-h, m.Left+(availW-w)/2
	case AnchorBottomRight:
		row, col = termH-m.Bottom-h, termW-m.Right-w
	default: // AnchorCenter
		row, col = m.Top+(availH-h)/2, m.Left+(availW-w)/2
	}

	row = clampInt(row+entry.opts.OffsetY, 0, max(0, termH-h))
	col = clampInt(col+entry.opts.OffsetX, 0, max(0, termW-w))

	entry.bounds = Rect{X: col, Y: row, Width: w, Height: h}
	entry.hasBounds = true

	return overlayLayout{
		entry: entry,
		lines: lines,
		rect:  entry.bounds,
	}, true
}

// compositeOverlays composites all visible overlays (in focusOrder, lowest first)
// onto the bottom termH viewport rows of lines.
func compositeOverlays(lines []string, overlays []*overlayEntry, ctx RenderContext, termW, termH int) ([]string, []overlayLayout) {
	if len(overlays) == 0 {
		return lines, nil
	}

	// Copy & sort by focusOrder ascending so higher focusOrder paints on top.
	ordered := slices.Clone(overlays)
	slices.SortStableFunc(ordered, func(a, b *overlayEntry) int {
		if a.focusOrder < b.focusOrder {
			return -1
		}
		if a.focusOrder > b.focusOrder {
			return 1
		}
		return 0
	})

	var rendered []overlayLayout
	for _, entry := range ordered {
		if ol, ok := resolveOverlayGeometry(entry, ctx, termW, termH); ok {
			rendered = append(rendered, ol)
		}
	}
	if len(rendered) == 0 {
		return lines, nil
	}

	out := slices.Clone(lines)
	// Ensure enough rows for overlays anchored within the viewport.
	if len(out) < termH {
		needed := 0
		for _, ol := range rendered {
			if end := ol.rect.Y + ol.rect.Height; end > needed {
				needed = end
			}
		}
		for len(out) < min(termH, needed) {
			out = append(out, "")
		}
	}

	vpStart := max(0, len(out)-termH)
	dimBackdrop := false
	for _, ol := range rendered {
		if ol.entry.opts.BackdropDim {
			dimBackdrop = true
			break
		}
	}
	if dimBackdrop {
		for idx := vpStart; idx < len(out); idx++ {
			out[idx] = ansi.DimLine(out[idx])
		}
	}
	for _, ol := range rendered {
		for i, oLine := range ol.lines {
			idx := vpStart + ol.rect.Y + i
			if idx < 0 || idx >= len(out) {
				continue
			}
			base := out[idx]
			if ansi.IsImageLine(base) {
				base = ansi.StripImageSequences(base)
			}
			out[idx] = ansi.Composite(base, oLine, ol.rect.X, ol.rect.Width, termW)
		}
	}
	return out, rendered
}
