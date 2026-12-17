package tui

import (
	"math"
	"strings"

	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
)

// Align controls cross-axis alignment inside VStack / HStack.
type Align uint8

const (
	AlignStretch Align = iota
	AlignStart
	AlignCenter
	AlignEnd
)

type layoutProps struct {
	basis     int
	hasBasis  bool
	grow      int
	shrink    int
	hasShrink bool
	minSize   int
	maxSize   int
	visible   func(Size) bool
}

func (p *layoutProps) setFill(weight int) {
	p.basis = 0
	p.hasBasis = true
	p.grow = max(1, weight)
	if !p.hasShrink {
		p.shrink = 1
		p.hasShrink = true
	}
	if p.minSize == 0 {
		p.minSize = 1
	}
}

func (p *layoutProps) setFixed(n int) {
	sz := max(0, n)
	p.basis = sz
	p.hasBasis = true
	p.grow = 0
	p.shrink = 0
	p.hasShrink = true
	p.minSize = sz
	p.maxSize = sz
}

func (p *layoutProps) setMin(n int) {
	p.minSize = max(0, n)
}

func (p *layoutProps) setMax(n int) {
	p.maxSize = max(0, n)
}

func (p *layoutProps) setShrink(weight int) {
	p.shrink = max(0, weight)
	p.hasShrink = true
}

func (p *layoutProps) addVisible(cond func(Size) bool) {
	if cond == nil {
		return
	}
	if p.visible == nil {
		p.visible = cond
		return
	}
	prev := p.visible
	p.visible = func(vp Size) bool { return prev(vp) && cond(vp) }
}

type layoutItemProvider interface {
	layoutItem() layoutProps
}

type flexItem struct {
	comp Component
	layoutProps
}

func (f flexItem) effectiveShrink() int {
	if !f.hasShrink {
		return 1
	}
	return f.shrink
}

func (f flexItem) effectiveMax() int {
	if f.maxSize <= 0 {
		return math.MaxInt32
	}
	return max(f.minSize, f.maxSize)
}

func resolveFlexItem(c Component) flexItem {
	item := flexItem{comp: c}
	if p, ok := c.(layoutItemProvider); ok {
		item.layoutProps = p.layoutItem()
	}
	return item
}

type layoutKind uint8

const (
	layoutVStack layoutKind = iota + 1
	layoutHStack
	layoutScroll
)

// LayoutNode describes a layout container to the Flex layout solver.
type LayoutNode struct {
	kind     layoutKind
	children []Component
	gap      int
	align    Align
	scroll   *ScrollView
}

// LayoutProvider is implemented by layout containers (Stack, ScrollView).
type LayoutProvider interface {
	LayoutNode() LayoutNode
}

// Stack lays out child components vertically (VStack) or horizontally (HStack)
// using natural content sizing by default and container constraints (.Fill,
// .Fixed, .Min, .Max, .Shrink, .When, .WhenSize) where needed.
type Stack struct {
	vertical bool
	children []Component
	gap      int
	align    Align
	layout   layoutProps
}

// VStack creates a vertical Stack.
func VStack(children ...Component) *Stack {
	s := &Stack{vertical: true, align: AlignStretch}
	s.Add(children...)
	return s
}

// HStack creates a horizontal Stack.
func HStack(children ...Component) *Stack {
	s := &Stack{vertical: false, align: AlignStretch}
	s.Add(children...)
	return s
}

func (s *Stack) Gap(gap int) *Stack   { s.gap = max(0, gap); return s }
func (s *Stack) Align(a Align) *Stack { s.align = a; return s }
func (s *Stack) Clear()               { s.children = s.children[:0] }
func (s *Stack) Add(items ...Component) {
	for _, c := range items {
		if c != nil {
			s.children = append(s.children, c)
		}
	}
}

// Fill marks this Stack to fill remaining space along its parent Stack's main axis.
func (s *Stack) Fill() *Stack { s.layout.setFill(1); return s }

// FillWeight marks this Stack to fill remaining space with the given relative weight.
func (s *Stack) FillWeight(weight int) *Stack { s.layout.setFill(weight); return s }

// Fixed locks this Stack to an exact main-axis size of n rows (VStack) or columns (HStack).
func (s *Stack) Fixed(n int) *Stack { s.layout.setFixed(n); return s }

// Min sets this Stack's minimum main-axis size.
func (s *Stack) Min(n int) *Stack { s.layout.setMin(n); return s }

// Max sets this Stack's maximum main-axis size.
func (s *Stack) Max(n int) *Stack { s.layout.setMax(n); return s }

// Shrink sets this Stack's shrink weight when its parent runs out of space.
func (s *Stack) Shrink(weight int) *Stack { s.layout.setShrink(weight); return s }

// When conditionally includes this Stack in its parent only while cond() returns true.
func (s *Stack) When(cond func() bool) *Stack {
	if cond != nil {
		s.layout.addVisible(func(Size) bool { return cond() })
	}
	return s
}

// WhenSize conditionally includes this Stack in its parent based on viewport Size.
func (s *Stack) WhenSize(cond func(Size) bool) *Stack {
	s.layout.addVisible(cond)
	return s
}

func (s *Stack) layoutItem() layoutProps { return s.layout }

func (s *Stack) LayoutNode() LayoutNode {
	kind := layoutHStack
	if s.vertical {
		kind = layoutVStack
	}
	return LayoutNode{kind: kind, children: s.children, gap: s.gap, align: s.align}
}

func (s *Stack) Children() []Component {
	return s.children
}

// Render renders the Stack standalone (e.g. in ModeInline or ExitDumpTranscript).
func (s *Stack) Render(ctx RenderContext, width int) []string {
	if !s.vertical {
		frame := RenderLayoutFrame(ctx, s, width, 0)
		return frame.Lines
	}
	entries := visibleFlexItems(s.children, ctx.Viewport)
	var out []string
	for i, entry := range entries {
		if i > 0 && s.gap > 0 {
			for g := 0; g < s.gap; g++ {
				out = append(out, "")
			}
		}
		out = append(out, entry.comp.Render(ctx, width)...)
	}
	if out == nil {
		return []string{}
	}
	return out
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

// LayoutBox records a laid-out component's screen rectangle, clip rect, and content.
type LayoutBox struct {
	Component  Component
	Rect       Rect
	Clip       Rect
	Children   []*LayoutBox
	Lines      []string
	LineOffset int
	ScrollView *ScrollView
	doc        docView
	hasDoc     bool
}

type cachedRender struct {
	comp  Component
	width int
	rows  []string
}

type frameScratch struct {
	renders []cachedRender
	canvas  []string
	rowBuf  []string
}

// LayoutFrame is the resolved geometry and painted rows of a single frame.
type LayoutFrame struct {
	Root              *LayoutBox
	Width             int
	Height            int
	Lines             []string
	PrimaryScrollView *ScrollView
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
	renders           []cachedRender
	rowBuf            []string
	primaryScrollView *ScrollView
}

func (lc *layoutContext) renderCached(comp Component, width int) []string {
	safeW := max(1, width)
	for i := range lc.renders {
		if lc.renders[i].comp == comp && lc.renders[i].width == safeW {
			return lc.renders[i].rows
		}
	}
	rows := comp.Render(lc.renderCtx, safeW)
	lc.renders = append(lc.renders, cachedRender{comp: comp, width: safeW, rows: rows})
	return rows
}

// RenderLayoutFrame solves the Flex layout tree rooted at root for (width, height)
// and paints it into a slice of height rows. When height <= 0, the root's natural
// height is used.
func RenderLayoutFrame(ctx RenderContext, root Component, width, height int) *LayoutFrame {
	return renderLayoutFrame(ctx, root, width, height, nil)
}

func renderLayoutFrame(ctx RenderContext, root Component, width, height int, scratch *frameScratch) *LayoutFrame {
	safeW := max(1, width)
	if ctx.Viewport.Width == 0 {
		ctx.Viewport = term.Size{Width: safeW, Height: max(1, height)}
	}
	lc := layoutContext{renderCtx: ctx}
	if scratch != nil {
		lc.renders = scratch.renders[:0]
		lc.rowBuf = scratch.rowBuf[:0]
	}

	boundedH := height > 0
	clipH := height
	if !boundedH {
		clipH = math.MaxInt32
	}
	clip := Rect{X: 0, Y: 0, Width: safeW, Height: clipH}
	rootBox := layoutComponent(&lc, root, 0, 0, safeW, height, boundedH, clip)

	outH := rootBox.Rect.Height
	if boundedH {
		outH = height
	}
	var canvas []string
	if scratch != nil && cap(scratch.canvas) >= outH {
		canvas = scratch.canvas[:outH]
		clear(canvas)
	} else {
		canvas = make([]string, outH)
	}

	paintBox(&lc, canvas, rootBox, safeW, ctx)

	if scratch != nil {
		clear(lc.renders)
		scratch.renders = lc.renders[:0]
		scratch.canvas = canvas
		scratch.rowBuf = lc.rowBuf[:0]
	}

	return &LayoutFrame{
		Root:              rootBox,
		Width:             safeW,
		Height:            outH,
		Lines:             canvas,
		PrimaryScrollView: lc.primaryScrollView,
	}
}

func layoutComponent(lc *layoutContext, comp Component, x, y, width, height int, boundedH bool, clip Rect) *LayoutBox {
	safeW := max(1, width)
	if b, ok := comp.(*BoxView); ok && b.isTransparent() {
		if b.child == nil {
			allocH := 0
			if boundedH {
				allocH = max(0, height)
			}
			rect := Rect{X: x, Y: y, Width: safeW, Height: allocH}
			return &LayoutBox{Component: b, Rect: rect, Clip: intersectRect(clip, rect)}
		}
		if _, isLayout := b.child.(LayoutProvider); isLayout {
			return layoutComponent(lc, b.child, x, y, safeW, height, boundedH, clip)
		}
		if _, isRowSrc := b.child.(rowSource); isRowSrc {
			return layoutComponent(lc, b.child, x, y, safeW, height, boundedH, clip)
		}
	}
	provider, isLayout := comp.(LayoutProvider)
	if !isLayout {
		if src, ok := comp.(rowSource); ok {
			totalH := src.RowCount(lc.renderCtx, safeW)
			allocH := totalH
			if boundedH {
				allocH = max(0, height)
			}
			rect := Rect{X: x, Y: y, Width: safeW, Height: allocH}
			return &LayoutBox{
				Component: comp,
				Rect:      rect,
				Clip:      intersectRect(clip, rect),
				doc:       docView{source: src, ctx: lc.renderCtx, width: safeW},
				hasDoc:    true,
			}
		}

		lines := lc.renderCached(comp, safeW)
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
		cw := sv.contentWidth(safeW)
		if src, ok := sv.child.(rowSource); ok {
			contentH := src.RowCount(lc.renderCtx, cw)
			vpH := contentH
			if boundedH {
				vpH = max(0, height)
			}
			sv.updateGeometry(contentH, vpH)
			if newCW := sv.contentWidth(safeW); newCW != cw {
				cw = newCW
				contentH = src.RowCount(lc.renderCtx, cw)
				sv.updateGeometry(contentH, vpH)
			}

			rect := Rect{X: x, Y: y, Width: safeW, Height: vpH}
			boxClip := intersectRect(clip, rect)
			contentClip := intersectRect(boxClip, Rect{X: x, Y: y, Width: cw, Height: vpH})
			doc := docView{source: src, ctx: lc.renderCtx, width: cw}
			childRect := Rect{X: x, Y: y - sv.scrollTop, Width: cw, Height: contentH}
			childBox := &LayoutBox{
				Component: sv.child,
				Rect:      childRect,
				Clip:      intersectRect(contentClip, childRect),
				doc:       doc,
				hasDoc:    true,
			}
			return &LayoutBox{
				Component:  comp,
				Rect:       rect,
				Clip:       boxClip,
				Children:   []*LayoutBox{childBox},
				ScrollView: sv,
				doc:        doc,
				hasDoc:     true,
			}
		}

		// Non-virtualized child fallback.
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
		doc := docView{lines: lc.renderCached(sv.child, cw)}
		return &LayoutBox{
			Component:  comp,
			Rect:       rect,
			Clip:       boxClip,
			Children:   []*LayoutBox{childBox},
			ScrollView: sv,
			doc:        doc,
			hasDoc:     true,
		}

	case layoutVStack:
		entries := visibleFlexItems(node.children, lc.renderCtx.Viewport)
		intrinsic := make([]int, len(entries))
		for i, entry := range entries {
			if entry.hasBasis {
				intrinsic[i] = entry.basis
			} else {
				intrinsic[i] = measureHeight(lc, entry.comp, safeW)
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
		box := &LayoutBox{Component: comp, Rect: rect, Clip: boxClip, Children: make([]*LayoutBox, 0, len(entries))}
		curY := y
		for i, entry := range entries {
			childBox := layoutComponent(lc, entry.comp, x, curY, safeW, sizes[i], true, boxClip)
			box.Children = append(box.Children, childBox)
			curY += sizes[i] + node.gap
		}
		return box

	case layoutHStack:
		entries := visibleFlexItems(node.children, lc.renderCtx.Viewport)
		intrinsicW := make([]int, len(entries))
		for i, entry := range entries {
			if entry.hasBasis {
				intrinsicW[i] = entry.basis
			} else {
				intrinsicW[i] = measureWidth(lc, entry.comp, safeW)
			}
		}
		widths := allocateStackSizes(entries, intrinsicW, safeW, node.gap, true)
		intrinsicH := make([]int, len(entries))
		maxH := 0
		for i, entry := range entries {
			if widths[i] > 0 {
				intrinsicH[i] = measureHeight(lc, entry.comp, widths[i])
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
		box := &LayoutBox{Component: comp, Rect: rect, Clip: boxClip, Children: make([]*LayoutBox, 0, len(entries))}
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
					Component: entry.comp,
					Rect:      Rect{X: curX, Y: cy, Width: 0, Height: ch},
				})
			} else {
				childBox := layoutComponent(lc, entry.comp, curX, cy, cw, ch, true, boxClip)
				box.Children = append(box.Children, childBox)
			}
			curX += cw + node.gap
		}
		return box
	}
	return &LayoutBox{Component: comp}
}

func measureHeight(lc *layoutContext, comp Component, width int) int {
	if b, ok := comp.(*BoxView); ok && b.isTransparent() {
		if b.child == nil {
			return 0
		}
		return measureHeight(lc, b.child, width)
	}
	if p, ok := comp.(LayoutProvider); ok {
		node := p.LayoutNode()
		switch node.kind {
		case layoutVStack:
			entries := visibleFlexItems(node.children, lc.renderCtx.Viewport)
			total := max(0, len(entries)-1) * node.gap
			for _, e := range entries {
				if e.hasBasis {
					total += clampInt(e.basis, e.minSize, e.effectiveMax())
				} else {
					total += clampInt(measureHeight(lc, e.comp, width), e.minSize, e.effectiveMax())
				}
			}
			return total
		case layoutHStack:
			entries := visibleFlexItems(node.children, lc.renderCtx.Viewport)
			intrinsicW := make([]int, len(entries))
			for i, e := range entries {
				if e.hasBasis {
					intrinsicW[i] = e.basis
				} else {
					intrinsicW[i] = measureWidth(lc, e.comp, width)
				}
			}
			widths := allocateStackSizes(entries, intrinsicW, width, node.gap, true)
			maxH := 0
			for i, e := range entries {
				if widths[i] > 0 {
					maxH = max(maxH, measureHeight(lc, e.comp, widths[i]))
				}
			}
			return maxH
		case layoutScroll:
			return measureHeight(lc, node.scroll.child, width)
		}
	}
	if src, ok := comp.(rowSource); ok {
		return src.RowCount(lc.renderCtx, max(1, width))
	}
	return len(lc.renderCached(comp, width))
}

func measureWidth(lc *layoutContext, comp Component, width int) int {
	lines := lc.renderCached(comp, width)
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

func paintBox(lc *layoutContext, canvas []string, b *LayoutBox, totalWidth int, ctx RenderContext) {
	if b.Clip.Width <= 0 || b.Clip.Height <= 0 {
		return
	}
	if len(b.Children) == 0 && b.hasDoc {
		startRow := max(0, b.Clip.Y)
		endRow := min(len(canvas), b.Clip.Y+b.Clip.Height)
		if startRow >= endRow {
			return
		}
		srcStart := (startRow - b.Rect.Y) + b.LineOffset
		srcEnd := (endRow - b.Rect.Y) + b.LineOffset
		if srcStart < 0 {
			startRow -= srcStart
			srcStart = 0
		}
		slice := b.doc.Slice(srcStart, srcEnd, lc.rowBuf)
		lc.rowBuf = slice
		for i, line := range slice {
			row := startRow + i
			if row < 0 || row >= len(canvas) {
				continue
			}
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
		paintBox(lc, canvas, ch, totalWidth, ctx)
	}

	// Paint scrollbar on the right edge of a ScrollView when visible.
	if b.ScrollView != nil {
		paintScrollbar(canvas, b, totalWidth, ctx.ThemeOrDefault())
	}
}

func visibleFlexItems(children []Component, vp Size) []flexItem {
	out := make([]flexItem, 0, len(children))
	for _, c := range children {
		if c == nil {
			continue
		}
		item := resolveFlexItem(c)
		if item.visible != nil && !item.visible(vp) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// allocateStackSizes distributes main-axis space across Flex entries.
func allocateStackSizes(entries []flexItem, intrinsic []int, available, gap int, bounded bool) []int {
	sizes := make([]int, len(entries))
	for i, e := range entries {
		base := intrinsic[i]
		if e.hasBasis {
			base = e.basis
		}
		sizes[i] = clampInt(max(0, base), e.minSize, e.effectiveMax())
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

func distributeFlex(sizes []int, entries []flexItem, remaining int, grow bool) {
	for remaining > 0 {
		totalWeight := 0
		for i, e := range entries {
			if grow {
				if e.grow > 0 && sizes[i] < e.effectiveMax() {
					totalWeight += e.grow
				}
			} else {
				sh := e.effectiveShrink()
				if sh > 0 && sizes[i] > e.minSize {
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
				if e.grow <= 0 || sizes[i] >= e.effectiveMax() {
					continue
				}
				weight = e.grow
				capacity = e.effectiveMax() - sizes[i]
			} else {
				sh := e.effectiveShrink()
				if sh <= 0 || sizes[i] <= e.minSize {
					continue
				}
				weight = sh * max(1, sizes[i])
				capacity = sizes[i] - e.minSize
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
