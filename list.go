package tui

import "github.com/genai-io/tui-go/ansi"

// rowSource is implemented by virtualized containers (List) so ScrollView,
// selection, search, and prompt-jump operate directly on the visible viewport
// in O(log N + viewport) without flattening the full document into one slice.
type rowSource interface {
	Component
	RowCount(ctx RenderContext, width int) int
	RowAt(ctx RenderContext, width, row int) string
	SliceRows(ctx RenderContext, width, start, end int, dst []string) []string
}

// List is a mutable vertical sequence of components with segmented prefix-sum
// row indexing. Combined with ScrollView, streaming updates at the tail of a
// 50,000-line transcript run in O(1) sync + O(log N + viewport) slice with
// near-zero allocations.
type List struct {
	children   []Component
	childRows  [][]string
	offsets    []int
	dirtyFlags []bool
	dirtyList  []int
	untracked  []int

	width        int
	themeVersion uint64
	imageProto   ansi.ImageProtocol
	cellSize     ansi.CellSize
	allDirty     bool
}

// NewList creates a List initialized with the given child components.
func NewList(items ...Component) *List {
	l := &List{
		offsets:  []int{0},
		allDirty: true,
	}
	for _, item := range items {
		l.Append(item)
	}
	return l
}

// Len returns the number of child components in the List.
func (l *List) Len() int { return len(l.children) }

// Children returns the child components in order.
func (l *List) Children() []Component { return l.children }

// Append adds one or more components to the end of the List in O(1).
func (l *List) Append(items ...Component) {
	for _, comp := range items {
		if comp == nil {
			continue
		}
		idx := len(l.children)
		l.children = append(l.children, comp)
		if lc, ok := comp.(listChild); ok {
			lc.setParent(l, idx)
		} else {
			l.untracked = append(l.untracked, idx)
		}
		if !l.allDirty {
			l.childRows = append(l.childRows, nil)
			lastOff := 0
			if len(l.offsets) > 0 {
				lastOff = l.offsets[len(l.offsets)-1]
			}
			l.offsets = append(l.offsets, lastOff)
			l.dirtyFlags = append(l.dirtyFlags, true)
			l.dirtyList = append(l.dirtyList, idx)
		}
	}
}

// Remove removes the first occurrence of comp from the List.
func (l *List) Remove(comp Component) {
	for i, ch := range l.children {
		if ch == comp {
			if lc, ok := ch.(listChild); ok {
				lc.clearParent(l)
			}
			l.children = append(l.children[:i], l.children[i+1:]...)
			l.reindexParents()
			l.allDirty = true
			return
		}
	}
}

// Clear removes all children from the List.
func (l *List) Clear() {
	for _, ch := range l.children {
		if lc, ok := ch.(listChild); ok {
			lc.clearParent(l)
		}
	}
	l.children = l.children[:0]
	l.childRows = l.childRows[:0]
	l.offsets = append(l.offsets[:0], 0)
	l.dirtyFlags = l.dirtyFlags[:0]
	l.dirtyList = l.dirtyList[:0]
	l.untracked = l.untracked[:0]
	l.allDirty = true
}

// Invalidate marks the List and every child stale.
func (l *List) Invalidate() {
	l.allDirty = true
	for _, ch := range l.children {
		InvalidateTree(ch)
	}
}

func (l *List) reindexParents() {
	l.untracked = l.untracked[:0]
	for i, ch := range l.children {
		if lc, ok := ch.(listChild); ok {
			lc.setParent(l, i)
		} else {
			l.untracked = append(l.untracked, i)
		}
	}
}

func (l *List) markDirty(idx int) {
	if l.allDirty || idx < 0 || idx >= len(l.dirtyFlags) {
		return
	}
	if !l.dirtyFlags[idx] {
		l.dirtyFlags[idx] = true
		l.dirtyList = append(l.dirtyList, idx)
	}
}

func (l *List) sync(ctx RenderContext, width int) {
	safeW := max(1, width)
	tVer := ctx.ThemeOrDefault().Version
	cell := ctx.CellSizeOrDefault()
	n := len(l.children)

	if l.allDirty || l.width != safeW || l.themeVersion != tVer || l.imageProto != ctx.ImageProtocol || l.cellSize != cell || len(l.childRows) != n {
		if cap(l.childRows) < n {
			l.childRows = make([][]string, n)
		} else {
			l.childRows = l.childRows[:n]
		}
		if cap(l.offsets) < n+1 {
			l.offsets = make([]int, n+1)
		} else {
			l.offsets = l.offsets[:n+1]
		}
		if cap(l.dirtyFlags) < n {
			l.dirtyFlags = make([]bool, n)
		} else {
			l.dirtyFlags = l.dirtyFlags[:n]
		}
		l.dirtyList = l.dirtyList[:0]
		l.offsets[0] = 0
		for i, ch := range l.children {
			rows := ch.Render(ctx, safeW)
			l.childRows[i] = rows
			l.offsets[i+1] = l.offsets[i] + len(rows)
			l.dirtyFlags[i] = false
		}
		l.width = safeW
		l.themeVersion = tVer
		l.imageProto = ctx.ImageProtocol
		l.cellSize = cell
		l.allDirty = false
		return
	}

	if len(l.dirtyList) == 0 && len(l.untracked) == 0 {
		return
	}

	minChangedHeight := n
	for _, idx := range l.dirtyList {
		if idx < 0 || idx >= n {
			continue
		}
		l.dirtyFlags[idx] = false
		rows := l.children[idx].Render(ctx, safeW)
		if len(rows) != len(l.childRows[idx]) && idx < minChangedHeight {
			minChangedHeight = idx
		}
		l.childRows[idx] = rows
	}
	l.dirtyList = l.dirtyList[:0]

	for _, idx := range l.untracked {
		if idx < 0 || idx >= n {
			continue
		}
		rows := l.children[idx].Render(ctx, safeW)
		if len(rows) != len(l.childRows[idx]) && idx < minChangedHeight {
			minChangedHeight = idx
		}
		l.childRows[idx] = rows
	}

	for i := minChangedHeight; i < n; i++ {
		l.offsets[i+1] = l.offsets[i] + len(l.childRows[i])
	}
}

// RowCount returns the total number of rendered rows across all children.
func (l *List) RowCount(ctx RenderContext, width int) int {
	l.sync(ctx, width)
	if len(l.offsets) == 0 {
		return 0
	}
	return l.offsets[len(l.children)]
}

// findChildIndex returns the child index owning row (0 <= row < total).
func (l *List) findChildIndex(row int) int {
	lo, hi := 0, len(l.children)-1
	for lo < hi {
		mid := int(uint(lo+hi+1) >> 1)
		if l.offsets[mid] <= row {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	// Advance past zero-height children sharing the same offset.
	for lo < len(l.children) && len(l.childRows[lo]) == 0 {
		lo++
	}
	return lo
}

// RowAt returns a single rendered row by document index in O(log N).
func (l *List) RowAt(ctx RenderContext, width, row int) string {
	l.sync(ctx, width)
	total := l.offsets[len(l.children)]
	if row < 0 || row >= total {
		return ""
	}
	idx := l.findChildIndex(row)
	if idx >= len(l.children) {
		return ""
	}
	return l.childRows[idx][row-l.offsets[idx]]
}

// ChildAtRow returns the child component owning document row, together with the
// local row offset inside that child and its rendered row height.
func (l *List) ChildAtRow(ctx RenderContext, width, row int) (comp Component, localY, height int, ok bool) {
	l.sync(ctx, width)
	total := l.offsets[len(l.children)]
	if row < 0 || row >= total {
		return nil, 0, 0, false
	}
	idx := l.findChildIndex(row)
	if idx >= len(l.children) {
		return nil, 0, 0, false
	}
	return l.children[idx], row - l.offsets[idx], len(l.childRows[idx]), true
}

// SliceRows appends rendered rows in [start, end) into dst[:0] in O(log N + viewport).
func (l *List) SliceRows(ctx RenderContext, width, start, end int, dst []string) []string {
	l.sync(ctx, width)
	dst = dst[:0]
	total := l.offsets[len(l.children)]
	if start < 0 {
		start = 0
	}
	if end > total {
		end = total
	}
	if start >= end {
		return dst
	}

	idx := l.findChildIndex(start)
	cur := start
	for idx < len(l.children) && cur < end {
		rows := l.childRows[idx]
		if len(rows) == 0 {
			idx++
			continue
		}
		localStart := cur - l.offsets[idx]
		avail := len(rows) - localStart
		need := end - cur
		take := min(avail, need)
		dst = append(dst, rows[localStart:localStart+take]...)
		cur += take
		idx++
	}
	return dst
}

// Render returns all rows concatenated (used by ModeInline and ExitDumpTranscript).
func (l *List) Render(ctx RenderContext, width int) []string {
	l.sync(ctx, width)
	total := l.offsets[len(l.children)]
	if total == 0 {
		return []string{}
	}
	out := make([]string, 0, total)
	for _, rows := range l.childRows {
		out = append(out, rows...)
	}
	return out
}
