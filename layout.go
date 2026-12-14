package tui

import (
	"math"
	"strings"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
)

// Align controls cross-axis alignment inside HStack / VStack.
type Align uint8

const (
	AlignStretch Align = iota
	AlignStart
	AlignCenter
	AlignEnd
)

// FlexItem configures a single child inside a VStack or HStack.
type FlexItem struct {
	Component Component
	Basis     int // explicit main-axis size when HasBasis is true
	HasBasis  bool
	Grow      int // flex grow weight (default 0)
	Shrink    int // flex shrink weight (default 1 when HasShrink is false)
	HasShrink bool
	Min       int                  // minimum main-axis size (default 0)
	Max       int                  // maximum main-axis size (0 means unbounded)
	Visible   func(term.Size) bool // optional responsive visibility predicate
}

// FlexOption configures a FlexItem.
type FlexOption func(*FlexItem)

// Flex wraps a Component into a FlexItem with functional options.
func Flex(comp Component, opts ...FlexOption) FlexItem {
	item := FlexItem{Component: comp}
	for _, opt := range opts {
		if opt != nil {
			opt(&item)
		}
	}
	return item
}

func Basis(n int) FlexOption   { return func(f *FlexItem) { f.Basis = max(0, n); f.HasBasis = true } }
func BasisAuto() FlexOption    { return func(f *FlexItem) { f.HasBasis = false } }
func Grow(n int) FlexOption    { return func(f *FlexItem) { f.Grow = max(0, n) } }
func Shrink(n int) FlexOption  { return func(f *FlexItem) { f.Shrink = max(0, n); f.HasShrink = true } }
func MinSize(n int) FlexOption { return func(f *FlexItem) { f.Min = max(0, n) } }
func MaxSize(n int) FlexOption { return func(f *FlexItem) { f.Max = max(0, n) } }
func Visible(fn func(term.Size) bool) FlexOption {
	return func(f *FlexItem) { f.Visible = fn }
}

func (f FlexItem) effectiveShrink() int {
	if !f.HasShrink {
		return 1
	}
	return f.Shrink
}

func (f FlexItem) effectiveMax() int {
	if f.Max <= 0 {
		return math.MaxInt32
	}
	return max(f.Min, f.Max)
}

type layoutKind uint8

const (
	layoutVStack layoutKind = iota + 1
	layoutHStack
	layoutScroll
)

// LayoutNode describes a layout container to the Flex layout engine.
type LayoutNode struct {
	kind   layoutKind
	items  []FlexItem
	gap    int
	align  Align
	scroll *ScrollView
}

// LayoutProvider is implemented by layout containers (VStack, HStack, ScrollView).
type LayoutProvider interface {
	LayoutNode() LayoutNode
}

// VStack lays out children vertically with Flex grow/shrink/min/max constraints.
type VStack struct {
	items []FlexItem
	gap   int
	align Align
}

// NewVStack creates a vertical Flex stack.
func NewVStack(items ...FlexItem) *VStack {
	return &VStack{items: items, align: AlignStretch}
}

func (v *VStack) SetGap(gap int) *VStack     { v.gap = max(0, gap); return v }
func (v *VStack) SetAlign(a Align) *VStack   { v.align = a; return v }
func (v *VStack) Add(item FlexItem)          { v.items = append(v.items, item) }
func (v *VStack) Clear()                     { v.items = v.items[:0] }
func (v *VStack) LayoutNode() LayoutNode     { return LayoutNode{kind: layoutVStack, items: v.items, gap: v.gap, align: v.align} }

func (v *VStack) Children() []Component {
	out := make([]Component, 0, len(v.items))
	for _, it := range v.items {
		if it.Component != nil {
			out = append(out, it.Component)
		}
	}
	return out
}

// Render renders the VStack standalone (e.g. in inline mode where height is
// unconstrained).
func (v *VStack) Render(ctx RenderContext, width int) Lines {
	entries := visibleFlexItems(v.items, ctx.Viewport)
	var out []string
	var version uint64
	for i, entry := range entries {
		if i > 0 && v.gap > 0 {
			for g := 0; g < v.gap; g++ {
				out = append(out, "")
			}
		}
		child := entry.Component.Render(ctx, width)
		out = append(out, child.Rows...)
		version = version*31 + child.Version + uint64(len(child.Rows))
	}
	if out == nil {
		out = []string{}
	}
	return Lines{Rows: out, Width: width, Version: version}
}

// HStack lays out children horizontally with Flex grow/shrink/min/max constraints.
type HStack struct {
	items []FlexItem
	gap   int
	align Align
}

// NewHStack creates a horizontal Flex stack.
func NewHStack(items ...FlexItem) *HStack {
	return &HStack{items: items, align: AlignStretch}
}

func (h *HStack) SetGap(gap int) *HStack   { h.gap = max(0, gap); return h }
func (h *HStack) SetAlign(a Align) *HStack { h.align = a; return h }
func (h *HStack) Add(item FlexItem)        { h.items = append(h.items, item) }
func (h *HStack) Clear()                   { h.items = h.items[:0] }
func (h *HStack) LayoutNode() LayoutNode   { return LayoutNode{kind: layoutHStack, items: h.items, gap: h.gap, align: h.align} }

func (h *HStack) Children() []Component {
	out := make([]Component, 0, len(h.items))
	for _, it := range h.items {
		if it.Component != nil {
			out = append(out, it.Component)
		}
	}
	return out
}

// Render renders the HStack standalone into a horizontal composition of rows.
func (h *HStack) Render(ctx RenderContext, width int) Lines {
	frame := RenderLayoutFrame(ctx, h, width, 0, nil)
	return Lines{Rows: frame.Lines, Width: width, Version: frame.Version}
}

// Rect is an axis-aligned rectangle in zero-based terminal cell coordinates.
type Rect struct {
	X, Y          int
	Width, Height int
}

func (r Rect) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.Width && y >= r.Y && y < r.Y+r.Height
}

func intersectRect(a, b Rect) Rect {
	x := max(a.X, b.X)
	y := max(a.Y, b.Y)
	right := min(a.X+a.Width, b.X+b.Width)
	bottom := min(a.Y+a.Height, b.Y+b.Height)
	return Rect{X: x, Y: y, Width: max(0, right-x), Height: max(0, bottom-y)}
}

// LayoutBox records a laid-out component's screen rectangle, clip rect, and lines.
type LayoutBox struct {
	Component    Component
	Rect         Rect
	Clip         Rect
	Children     []*LayoutBox
	Lines        []string
	LineOffset   int
	ScrollView   *ScrollView
	ScrollLines  []string // full rendered content rows of ScrollView.Child()
}

// FrameCache stores component outputs by (Component, width) for one frame.
// Passing the previous frame's cache when only scroll position changed makes a
// scroll frame O(viewport) instead of re-rendering the entire document.
type FrameCache map[Component]map[int]Lines

// LayoutFrame is the resolved geometry and painted rows of a single frame.
type LayoutFrame struct {
	Root              *LayoutBox
	Width             int
	Height            int
	Lines             []string
	PrimaryScrollView *ScrollView
	Cache             FrameCache
	Version           uint64
}

// HitTest returns the chain of LayoutBoxes covering (x, y), deepest first.
func (f *LayoutFrame) HitTest(x, y int) []*LayoutBox {
	if f == nil || f.Root == nil {
		return nil
	}
	var path []*LayoutBox
	var walk func(b *LayoutBox)
	walk = func(b *LayoutBox) {
		if !b.Clip.Contains(x, y) {
			return
		}
		for i := len(b.Children) - 1; i >= 0; i-- {
			walk(b.Children[i])
		}
		path = append(path, b)
	}
	walk(f.Root)
	return path
}

type layoutContext struct {
	renderCtx         RenderContext
	cache             FrameCache
	reusable          FrameCache
	primaryScrollView *ScrollView
	version           uint64
}

func (lc *layoutContext) renderCached(comp Component, width int) Lines {
	safeW := max(1, width)
	byW, ok := lc.cache[comp]
	if !ok {
		byW = make(map[int]Lines, 1)
		lc.cache[comp] = byW
	}
	if lines, ok := byW[safeW]; ok {
		return lines
	}
	var lines Lines
	if lc.reusable != nil {
		if prevW, ok := lc.reusable[comp]; ok {
			if prev, ok := prevW[safeW]; ok {
				lines = prev
			}
		}
	}
	if lines.Rows == nil {
		lines = comp.Render(lc.renderCtx, safeW)
	}
	byW[safeW] = lines
	lc.version = lc.version*31 + lines.Version + uint64(len(lines.Rows))
	return lines
}

// RenderLayoutFrame solves the Flex layout tree rooted at root for (width, height)
// and paints it into a slice of height rows. When height <= 0, the root's natural
// height is used.
func RenderLayoutFrame(ctx RenderContext, root Component, width, height int, reusable FrameCache) *LayoutFrame {
	safeW := max(1, width)
	if ctx.Viewport.Width == 0 {
		ctx.Viewport = term.Size{Width: safeW, Height: max(1, height)}
	}
	lc := &layoutContext{
		renderCtx: ctx,
		cache:     make(FrameCache),
		reusable:  reusable,
	}
	boundedH := height > 0
	clipH := height
	if !boundedH {
		clipH = math.MaxInt32
	}
	clip := Rect{X: 0, Y: 0, Width: safeW, Height: clipH}
	rootBox := layoutComponent(lc, root, 0, 0, safeW, height, boundedH, clip)

	outH := rootBox.Rect.Height
	if boundedH {
		outH = height
	}
	canvas := make([]string, outH)
	paintBox(canvas, rootBox, safeW, ctx)

	return &LayoutFrame{
		Root:              rootBox,
		Width:             safeW,
		Height:            outH,
		Lines:             canvas,
		PrimaryScrollView: lc.primaryScrollView,
		Cache:             lc.cache,
		Version:           lc.version,
	}
}

func layoutComponent(lc *layoutContext, comp Component, x, y, width, height int, boundedH bool, clip Rect) *LayoutBox {
	safeW := max(1, width)
	provider, isLayout := comp.(LayoutProvider)
	if !isLayout {
		lines := lc.renderCached(comp, safeW).Rows
		allocH := len(lines)
		if boundedH {
			allocH = max(0, height)
		}
		lineOffset := 0
		if len(lines) > allocH && allocH > 0 {
			for i, l := range lines {
				if strings.Contains(l, ansi.CursorMarker) {
					if i >= allocH {
						lineOffset = i - allocH + 1
					}
					break
				}
			}
		}
		rect := Rect{X: x, Y: y, Width: safeW, Height: allocH}
		return &LayoutBox{
			Component:  comp,
			Rect:       rect,
			Clip:       intersectRect(clip, rect),
			Lines:      lines,
			LineOffset: lineOffset,
		}
	}

	node := provider.LayoutNode()
	switch node.kind {
	case layoutScroll:
		sv := node.scroll
		if sv.primary || lc.primaryScrollView == nil {
			lc.primaryScrollView = sv
		}
		// Two-pass content width check so ScrollbarAuto accurately reserves 1 col.
		cw := sv.contentWidth(safeW)
		childBox := layoutComponent(lc, sv.child, x, y, cw, 0, false, Rect{X: x, Y: y, Width: cw, Height: math.MaxInt32})
		vpH := childBox.Rect.Height
		if boundedH {
			vpH = max(0, height)
		}
		sv.updateGeometry(childBox.Rect.Height, vpH)
		if newCW := sv.contentWidth(safeW); newCW != cw {
			cw = newCW
			childBox = layoutComponent(lc, sv.child, x, y, cw, 0, false, Rect{X: x, Y: y, Width: cw, Height: math.MaxInt32})
			sv.updateGeometry(childBox.Rect.Height, vpH)
		}

		rect := Rect{X: x, Y: y, Width: safeW, Height: vpH}
		boxClip := intersectRect(clip, rect)
		translateBox(childBox, -sv.scrollTop)
		updateClips(childBox, intersectRect(boxClip, Rect{X: x, Y: y, Width: cw, Height: vpH}))
		scrollLines := lc.renderCached(sv.child, cw).Rows
		return &LayoutBox{
			Component:   comp,
			Rect:        rect,
			Clip:        boxClip,
			Children:    []*LayoutBox{childBox},
			ScrollView:  sv,
			ScrollLines: scrollLines,
		}

	case layoutVStack:
		entries := visibleFlexItems(node.items, lc.renderCtx.Viewport)
		intrinsic := make([]int, len(entries))
		for i, entry := range entries {
			if entry.HasBasis {
				intrinsic[i] = entry.Basis
			} else {
				intrinsic[i] = measureHeight(lc, entry.Component, safeW)
			}
		}
		var sizes []int
		if boundedH {
			sizes = allocateStackSizes(entries, intrinsic, height, node.gap, true)
		} else {
			sizes = allocateStackSizes(entries, intrinsic, 0, node.gap, false)
		}
		naturalH := sumInts(sizes) + max(0, len(entries)-1)*node.gap
		allocH := naturalH
		if boundedH {
			allocH = max(0, height)
		}
		rect := Rect{X: x, Y: y, Width: safeW, Height: allocH}
		boxClip := intersectRect(clip, rect)
		box := &LayoutBox{Component: comp, Rect: rect, Clip: boxClip}
		curY := y
		for i, entry := range entries {
			childBox := layoutComponent(lc, entry.Component, x, curY, safeW, sizes[i], true, boxClip)
			box.Children = append(box.Children, childBox)
			curY += sizes[i] + node.gap
		}
		return box

	case layoutHStack:
		entries := visibleFlexItems(node.items, lc.renderCtx.Viewport)
		intrinsicW := make([]int, len(entries))
		for i, entry := range entries {
			if entry.HasBasis {
				intrinsicW[i] = entry.Basis
			} else {
				intrinsicW[i] = measureWidth(lc, entry.Component, safeW)
			}
		}
		widths := allocateStackSizes(entries, intrinsicW, safeW, node.gap, true)
		intrinsicH := make([]int, len(entries))
		maxH := 0
		for i, entry := range entries {
			if widths[i] > 0 {
				intrinsicH[i] = measureHeight(lc, entry.Component, widths[i])
				if intrinsicH[i] > maxH {
					maxH = intrinsicH[i]
				}
			}
		}
		allocH := maxH
		if boundedH {
			allocH = max(0, height)
		}
		rect := Rect{X: x, Y: y, Width: safeW, Height: allocH}
		boxClip := intersectRect(clip, rect)
		box := &LayoutBox{Component: comp, Rect: rect, Clip: boxClip}
		curX := x
		for i, entry := range entries {
			cw := widths[i]
			ch := min(allocH, intrinsicH[i])
			if node.align == AlignStretch {
				ch = allocH
			}
			cy := y
			switch node.align {
			case AlignCenter:
				cy += (allocH - ch) / 2
			case AlignEnd:
				cy += allocH - ch
			}
			if cw <= 0 {
				box.Children = append(box.Children, &LayoutBox{
					Component: entry.Component,
					Rect:      Rect{X: curX, Y: cy, Width: 0, Height: ch},
				})
			} else {
				childBox := layoutComponent(lc, entry.Component, curX, cy, cw, ch, true, boxClip)
				box.Children = append(box.Children, childBox)
			}
			curX += cw + node.gap
		}
		return box
	}
	return &LayoutBox{Component: comp}
}

func measureHeight(lc *layoutContext, comp Component, width int) int {
	if p, ok := comp.(LayoutProvider); ok {
		node := p.LayoutNode()
		switch node.kind {
		case layoutVStack:
			entries := visibleFlexItems(node.items, lc.renderCtx.Viewport)
			total := max(0, len(entries)-1) * node.gap
			for _, e := range entries {
				if e.HasBasis {
					total += clampInt(e.Basis, e.Min, e.effectiveMax())
				} else {
					total += clampInt(measureHeight(lc, e.Component, width), e.Min, e.effectiveMax())
				}
			}
			return total
		case layoutHStack:
			entries := visibleFlexItems(node.items, lc.renderCtx.Viewport)
			intrinsicW := make([]int, len(entries))
			for i, e := range entries {
				if e.HasBasis {
					intrinsicW[i] = e.Basis
				} else {
					intrinsicW[i] = measureWidth(lc, e.Component, width)
				}
			}
			widths := allocateStackSizes(entries, intrinsicW, width, node.gap, true)
			maxH := 0
			for i, e := range entries {
				if widths[i] > 0 {
					maxH = max(maxH, measureHeight(lc, e.Component, widths[i]))
				}
			}
			return maxH
		case layoutScroll:
			return measureHeight(lc, node.scroll.child, width)
		}
	}
	return len(lc.renderCached(comp, width).Rows)
}

func measureWidth(lc *layoutContext, comp Component, width int) int {
	lines := lc.renderCached(comp, width).Rows
	maxW := 0
	for _, l := range lines {
		if w := ansi.Width(l); w > maxW {
			maxW = w
		}
	}
	return maxW
}

func translateBox(b *LayoutBox, dy int) {
	if dy == 0 {
		return
	}
	b.Rect.Y += dy
	for _, ch := range b.Children {
		translateBox(ch, dy)
	}
}

func updateClips(b *LayoutBox, parentClip Rect) {
	b.Clip = intersectRect(parentClip, b.Rect)
	for _, ch := range b.Children {
		updateClips(ch, b.Clip)
	}
}

func paintBox(canvas []string, b *LayoutBox, totalWidth int, ctx RenderContext) {
	if b.Clip.Width <= 0 || b.Clip.Height <= 0 {
		return
	}
	if len(b.Children) == 0 && b.Lines != nil {
		for row := b.Clip.Y; row < b.Clip.Y+b.Clip.Height; row++ {
			if row < 0 || row >= len(canvas) {
				continue
			}
			srcIdx := (row - b.Rect.Y) + b.LineOffset
			if srcIdx < 0 || srcIdx >= len(b.Lines) {
				continue
			}
			line := b.Lines[srcIdx]
			if b.Clip.X == 0 && canvas[row] == "" {
				if ansi.Width(line) > b.Clip.Width {
					line = ansi.Slice(line, 0, b.Clip.Width)
				}
				canvas[row] = line
			} else {
				canvas[row] = ansi.Composite(canvas[row], line, b.Clip.X, b.Clip.Width, totalWidth)
			}
		}
		return
	}

	for _, ch := range b.Children {
		paintBox(canvas, ch, totalWidth, ctx)
	}

	// Paint scrollbar on the right edge of a ScrollView when visible.
	if b.ScrollView != nil {
		paintScrollbar(canvas, b, totalWidth, ctx.ThemeOrDefault())
	}
}

func visibleFlexItems(items []FlexItem, vp term.Size) []FlexItem {
	out := make([]FlexItem, 0, len(items))
	for _, it := range items {
		if it.Component == nil {
			continue
		}
		if it.Visible != nil && !it.Visible(vp) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// allocateStackSizes implements Pi's Flex grow/shrink/min/max distribution.
func allocateStackSizes(entries []FlexItem, intrinsic []int, available, gap int, bounded bool) []int {
	sizes := make([]int, len(entries))
	for i, e := range entries {
		base := intrinsic[i]
		if e.HasBasis {
			base = e.Basis
		}
		sizes[i] = clampInt(max(0, base), e.Min, e.effectiveMax())
	}
	if !bounded {
		return sizes
	}
	contentSize := max(0, available-max(0, len(entries)-1)*gap)
	total := sumInts(sizes)
	if total < contentSize {
		distributeFlex(sizes, entries, contentSize-total, true)
	} else if total > contentSize {
		distributeFlex(sizes, entries, total-contentSize, false)
	}
	return sizes
}

func distributeFlex(sizes []int, entries []FlexItem, remaining int, grow bool) {
	for remaining > 0 {
		totalWeight := 0
		for i, e := range entries {
			if grow {
				if e.Grow > 0 && sizes[i] < e.effectiveMax() {
					totalWeight += e.Grow
				}
			} else {
				sh := e.effectiveShrink()
				if sh > 0 && sizes[i] > e.Min {
					totalWeight += sh * max(1, sizes[i])
				}
			}
		}
		if totalWeight == 0 {
			return
		}
		distributed := 0
		for i, e := range entries {
			if remaining <= 0 {
				break
			}
			var weight, capacity int
			if grow {
				if e.Grow <= 0 || sizes[i] >= e.effectiveMax() {
					continue
				}
				weight = e.Grow
				capacity = e.effectiveMax() - sizes[i]
			} else {
				sh := e.effectiveShrink()
				if sh <= 0 || sizes[i] <= e.Min {
					continue
				}
				weight = sh * max(1, sizes[i])
				capacity = sizes[i] - e.Min
			}
			proposed := max(1, (remaining*weight)/totalWeight)
			delta := min(remaining, min(proposed, capacity))
			if delta <= 0 {
				continue
			}
			if grow {
				sizes[i] += delta
			} else {
				sizes[i] -= delta
			}
			remaining -= delta
			distributed += delta
		}
		if distributed == 0 {
			return
		}
	}
}

func sumInts(xs []int) int {
	total := 0
	for _, x := range xs {
		total += x
	}
	return total
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
