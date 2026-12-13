// Package tui implements a lightweight, line-based differential Terminal User
// Interface engine inspired by pi-tui, designed around Go idioms: small
// orthogonal interfaces, versioned immutable line caches, declarative Flex
// layout, composable overlays, and dual rendering backends (AltScreen & MainScreen).
package tui

import (
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
)

// Lines holds a component's rendered rows for a specific width.
//
// Callers must treat Items as read-only: components return cached slices across
// frames, and parent containers use (Width, Rev) to skip rebuilding unchanged
// subtrees in O(1).
type Lines struct {
	Items []string
	Width int
	Rev   uint64
}

// RenderContext carries immutable frame-wide state down the component tree.
type RenderContext struct {
	Theme    *theme.Theme
	Viewport term.Size
}

// ThemeOrDefault returns ctx.Theme, falling back to theme.DefaultDark().
func (ctx RenderContext) ThemeOrDefault() *theme.Theme {
	if ctx.Theme != nil {
		return ctx.Theme
	}
	return theme.DefaultDark()
}

// Component is the minimal contract every UI element implements.
// Width is always passed top-down on render so resize never goes stale.
type Component interface {
	Render(ctx RenderContext, width int) Lines
}

// Invalidator clears any cached render output (e.g., on theme or state change).
type Invalidator interface {
	Invalidate()
}

// KeyResult reports how a component handled a keyboard or paste event.
type KeyResult struct {
	Handled bool
	Render  bool // request a frame render (defaults to true when Handled is true unless SuppressRender is set)
	Quit    bool
}

// KeyHandler is implemented by components that accept keyboard input when focused.
type KeyHandler interface {
	HandleKey(e term.KeyEvent) KeyResult
}

// PasteHandler is implemented by components that accept bracketed paste events.
type PasteHandler interface {
	HandlePaste(e term.PasteEvent) KeyResult
}

// MouseResult reports how a component handled a mouse event.
type MouseResult struct {
	Handled bool
	Capture bool // route subsequent drag/release events to this component
	Focus   bool // transfer keyboard focus to this component
	Render  bool // request a render
}

// MouseHandler is implemented by components that handle normalized mouse events.
type MouseHandler interface {
	HandleMouse(e term.MouseEvent) MouseResult
}

// Focusable is implemented by components that track focus and emit
// ansi.CursorMarker at their cursor position when focused.
type Focusable interface {
	SetFocused(focused bool)
	Focused() bool
}

// ChildHolder exposes children for recursive invalidation and focus/mount checks.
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

// RenderCache can be embedded in any component to get zero-boilerplate caching
// keyed by (width, theme.Rev) plus monotonic revision tracking for parent
// skip-copy.
type RenderCache struct {
	last     Lines
	themeRev uint64
	dirty    bool
	rev      uint64
}

// Invalidate marks the cached output stale so the next Cached call recomputes it.
func (c *RenderCache) Invalidate() {
	c.dirty = true
}

// Cached returns the cached Lines if width and themeRev match and the
// component has not been invalidated; otherwise it invokes build(width) and
// bumps Rev.
func (c *RenderCache) Cached(ctx RenderContext, width int, build func(width int) []string) Lines {
	tRev := ctx.ThemeOrDefault().Rev
	if !c.dirty && c.last.Items != nil && c.last.Width == width && c.themeRev == tRev {
		return c.last
	}
	c.rev++
	items := build(width)
	if items == nil {
		items = []string{}
	}
	c.last = Lines{Items: items, Width: width, Rev: c.rev}
	c.themeRev = tRev
	c.dirty = false
	return c.last
}

// childKey records a child's last rendered identity for O(1) subtree reuse.
type childKey struct {
	comp  Component
	rev   uint64
	width int
	count int
}

// Container stacks child components vertically and reuses its concatenated line
// slice whenever all children return unchanged (Width, Rev) pairs.
type Container struct {
	children []Component
	prevKeys []childKey
	parts    []Lines // reused across Render calls to avoid per-frame slice allocs
	cached   Lines
	rev      uint64
	dirty    bool
}

// NewContainer creates a vertical Container initialized with children.
func NewContainer(children ...Component) *Container {
	c := &Container{dirty: true}
	c.children = append(c.children, children...)
	return c
}

func (c *Container) Add(comp Component) {
	if comp == nil {
		return
	}
	c.children = append(c.children, comp)
	c.dirty = true
}

func (c *Container) Remove(comp Component) {
	for i, ch := range c.children {
		if ch == comp {
			c.children = append(c.children[:i], c.children[i+1:]...)
			c.dirty = true
			return
		}
	}
}

func (c *Container) Clear() {
	c.children = c.children[:0]
	c.prevKeys = c.prevKeys[:0]
	c.dirty = true
}

func (c *Container) Children() []Component { return c.children }

func (c *Container) Invalidate() {
	c.dirty = true
	for _, ch := range c.children {
		InvalidateTree(ch)
	}
}

func (c *Container) Render(ctx RenderContext, width int) Lines {
	if len(c.children) == 0 {
		if !c.dirty && c.cached.Width == width && len(c.cached.Items) == 0 && c.cached.Items != nil {
			return c.cached
		}
		c.rev++
		c.cached = Lines{Items: []string{}, Width: width, Rev: c.rev}
		c.prevKeys = c.prevKeys[:0]
		c.dirty = false
		return c.cached
	}

	if cap(c.parts) < len(c.children) {
		c.parts = make([]Lines, len(c.children))
	} else {
		c.parts = c.parts[:len(c.children)]
	}
	unchanged := !c.dirty && c.cached.Width == width && len(c.prevKeys) == len(c.children)
	total := 0

	for i, ch := range c.children {
		part := ch.Render(ctx, width)
		c.parts[i] = part
		total += len(part.Items)
		if unchanged {
			k := c.prevKeys[i]
			if k.comp != ch || k.rev != part.Rev || k.width != part.Width || k.count != len(part.Items) {
				unchanged = false
			}
		}
	}

	if unchanged {
		return c.cached
	}

	out := make([]string, 0, total)
	if cap(c.prevKeys) < len(c.children) {
		c.prevKeys = make([]childKey, len(c.children))
	} else {
		c.prevKeys = c.prevKeys[:len(c.children)]
	}
	for i, part := range c.parts {
		out = append(out, part.Items...)
		c.prevKeys[i] = childKey{
			comp:  c.children[i],
			rev:   part.Rev,
			width: part.Width,
			count: len(part.Items),
		}
	}
	c.rev++
	c.cached = Lines{Items: out, Width: width, Rev: c.rev}
	c.dirty = false
	return c.cached
}
