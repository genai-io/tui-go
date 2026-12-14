// Package tui implements a lightweight, line-based differential Terminal User
// Interface engine inspired by pi-tui, designed around Go idioms: small
// orthogonal interfaces, versioned immutable line caches, declarative Flex
// layout, composable overlays, and dual rendering backends (AltScreen & MainScreen).
package tui

import (
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
)

// Lines holds a component's rendered rows for a specific width.
//
// Callers must treat Rows as read-only: components return cached slices across
// frames, and parent containers use (Width, Version) to skip rebuilding
// unchanged subtrees in O(1).
type Lines struct {
	Rows    []string
	Width   int
	Version uint64
}

// RenderContext carries immutable frame-wide state down the component tree.
type RenderContext struct {
	Theme         *theme.Theme
	Viewport      term.Size
	ImageProtocol ansi.ImageProtocol
	// EmitRaw queues raw terminal control sequences (such as Kitty virtual image
	// uploads) to be flushed inside the current frame's synchronized update header
	// before rows are drawn. Nil in standalone unit renders without an Engine.
	EmitRaw func(seq string)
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

// Cache can be embedded in any component to cache rendered Lines by
// (width, theme.Version) and automatically bump Version when rebuilt.
type Cache struct {
	last         Lines
	themeVersion uint64
	dirty        bool
	version      uint64
}

// Invalidate marks the cached output stale so the next Render call recomputes it.
func (c *Cache) Invalidate() {
	c.dirty = true
}

// Render returns the cached Lines if width and theme.Version match and the
// cache has not been invalidated; otherwise it invokes build(width) and bumps
// Version.
func (c *Cache) Render(ctx RenderContext, width int, build func(width int) []string) Lines {
	tVer := ctx.ThemeOrDefault().Version
	if !c.dirty && c.last.Rows != nil && c.last.Width == width && c.themeVersion == tVer {
		return c.last
	}
	c.version++
	rows := build(width)
	if rows == nil {
		rows = []string{}
	}
	c.last = Lines{Rows: rows, Width: width, Version: c.version}
	c.themeVersion = tVer
	c.dirty = false
	return c.last
}

// childKey records a child's last rendered identity for O(1) subtree reuse.
type childKey struct {
	comp    Component
	version uint64
	width   int
	count   int
}

// Container stacks child components vertically and reuses its concatenated line
// slice whenever all children return unchanged (Width, Version) pairs.
type Container struct {
	children []Component
	prevKeys []childKey
	parts    []Lines // reused across Render calls to avoid per-frame slice allocs
	cached   Lines
	version  uint64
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
		if !c.dirty && c.cached.Width == width && len(c.cached.Rows) == 0 && c.cached.Rows != nil {
			return c.cached
		}
		c.version++
		c.cached = Lines{Rows: []string{}, Width: width, Version: c.version}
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
		total += len(part.Rows)
		if unchanged {
			k := c.prevKeys[i]
			if k.comp != ch || k.version != part.Version || k.width != part.Width || k.count != len(part.Rows) {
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
		out = append(out, part.Rows...)
		c.prevKeys[i] = childKey{
			comp:    c.children[i],
			version: part.Version,
			width:   part.Width,
			count:   len(part.Rows),
		}
	}
	c.version++
	c.cached = Lines{Rows: out, Width: width, Version: c.version}
	c.dirty = false
	return c.cached
}
