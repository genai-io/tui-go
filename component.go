// Package tui implements a lightweight, line-based differential Terminal User
// Interface engine designed for streaming AI Agent CLIs: minimal component
// contracts, O(viewport) virtualized lists, intent-based layout primitives,
// composable overlays, and dual Fullscreen / Inline rendering backends.
package tui

import (
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
)

// RenderContext carries immutable frame-wide state down the component tree.
type RenderContext struct {
	Theme         *theme.Theme
	Viewport      term.Size
	ImageProtocol ansi.ImageProtocol
	CellSize      ansi.CellSize
	// EmitRaw queues raw terminal control sequences (such as Kitty virtual image
	// uploads) to be flushed inside the current frame's synchronized update header
	// before rows are drawn. Nil in standalone unit renders without an App.
	EmitRaw func(seq string)
}

// ThemeOrDefault returns ctx.Theme, falling back to theme.DefaultDark().
func (ctx RenderContext) ThemeOrDefault() *theme.Theme {
	if ctx.Theme != nil {
		return ctx.Theme
	}
	return theme.DefaultDark()
}

// CellSizeOrDefault returns ctx.CellSize when explicitly set, otherwise
// derives the cell aspect size from ctx.Viewport pixel dimensions, falling
// back to ansi.DefaultCellSize.
func (ctx RenderContext) CellSizeOrDefault() ansi.CellSize {
	if ctx.CellSize.Width > 0 && ctx.CellSize.Height > 0 {
		return ctx.CellSize
	}
	if sz, ok := ansi.CellSizeFromPixels(ctx.Viewport.Width, ctx.Viewport.Height, ctx.Viewport.PixelWidth, ctx.Viewport.PixelHeight); ok {
		return sz
	}
	return ansi.DefaultCellSize
}

// Component is the minimal contract every UI element implements.
// Width is always passed top-down on render so resize never goes stale.
// Returned slices must be treated as read-only by callers.
type Component interface {
	Render(ctx RenderContext, width int) []string
}

// Func adapts a plain render function into a Component.
type Func func(ctx RenderContext, width int) []string

func (f Func) Render(ctx RenderContext, width int) []string {
	if f == nil {
		return nil
	}
	return f(ctx, width)
}

// Invalidator clears any cached render output (e.g., on theme or protocol switch).
type Invalidator interface {
	Invalidate()
}

// KeyHandler is implemented by components that accept keyboard input when focused.
// Returning true consumes the event and signals that UI state may have changed.
type KeyHandler interface {
	HandleKey(e KeyEvent) bool
}

// PasteHandler is implemented by components that accept bracketed paste events.
// Returning true consumes the event and signals that UI state may have changed.
type PasteHandler interface {
	HandlePaste(e PasteEvent) bool
}

// MouseResult reports how a component handled a mouse event.
type MouseResult struct {
	Handled bool
	Capture bool // route subsequent drag/release events to this component
	Focus   bool // transfer keyboard focus to this component
}

// MouseHandler is implemented by components that handle normalized mouse events.
type MouseHandler interface {
	HandleMouse(e MouseEvent) MouseResult
}

// ClickHandler is implemented by components inside a scrollable List that react
// to clean non-drag left clicks on release without interfering with drag,
// double-click, or triple-click text selection. Returning true triggers a render.
type ClickHandler interface {
	HandleClick(e MouseEvent) bool
}

// Focusable is implemented by components that track focus and emit
// ansi.CursorMarker at their cursor position when focused.
type Focusable interface {
	SetFocused(focused bool)
	Focused() bool
}

// ChildHolder exposes children for recursive invalidation and traversal.
type ChildHolder interface {
	Children() []Component
}

// InvalidateTree recursively invalidates c and any nested children.
func InvalidateTree(c Component) {
	if c == nil {
		return
	}
	if inv, ok := c.(Invalidator); ok {
		inv.Invalidate()
	}
	if holder, ok := c.(ChildHolder); ok {
		for _, child := range holder.Children() {
			InvalidateTree(child)
		}
	}
}

type listChild interface {
	setParent(list *List, index int)
	clearParent(list *List)
}

// Node is a zero-value embeddable base for stateful or cached components.
//
// Embed tui.Node in a component struct, call Changed() whenever state mutates,
// and wrap Render with Cache(ctx, width, build) to automatically memoize rows
// by (width, theme.Version) and notify any enclosing List in O(1).
type Node struct {
	rows         []string
	width        int
	themeVersion uint64
	dirty        bool
	hasCache     bool
	parent       *List
	parentIndex  int
}

// Changed marks the node's state modified so its cache rebuilds on the next
// render and any enclosing List updates only this item in O(1).
func (n *Node) Changed() {
	n.dirty = true
	if n.parent != nil {
		n.parent.markDirty(n.parentIndex)
	}
}

// Invalidate implements Invalidator.
func (n *Node) Invalidate() {
	n.Changed()
}

// Cache returns the memoized rows when width and theme.Version match and
// Changed() has not been called; otherwise it invokes build(width), caches the
// result, and returns it.
func (n *Node) Cache(ctx RenderContext, width int, build func(width int) []string) []string {
	tVer := ctx.ThemeOrDefault().Version
	if n.hasCache && !n.dirty && n.width == width && n.themeVersion == tVer {
		return n.rows
	}
	rows := build(width)
	if rows == nil {
		rows = []string{}
	}
	n.rows = rows
	n.width = width
	n.themeVersion = tVer
	n.dirty = false
	n.hasCache = true
	return n.rows
}

func (n *Node) setParent(list *List, index int) {
	n.parent = list
	n.parentIndex = index
}

func (n *Node) clearParent(list *List) {
	if n.parent == list {
		n.parent = nil
		n.parentIndex = 0
	}
}
