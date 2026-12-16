# tui-go

**Zero cell-buffer. O(viewport) streaming. Built for Go AI Agent CLIs.**

`tui-go` is a lightweight, line-based differential Terminal User Interface engine for Go, inspired by [`pi-tui`](https://github.com/earendil-works/pi) and battle-tested as the rendering engine of [`san`](https://github.com/genai-io/san).

- **Two direct dependencies**: `golang.org/x/term` and `github.com/charmbracelet/x/ansi` (zero external test dependencies).
- **O(viewport) streaming at any transcript length**: `tui.List` uses segmented prefix-sum indexing + O(1) dirty propagation, so appending a token at the tail of a **50,000-line** session renders in **~13 µs/frame (~75,000 FPS)** with zero full-document copies.
- **First-principles API**: Components return `[]string`. Stateful nodes embed `tui.Node` and call `Changed()`. Layouts express intent (`VStack`, `HStack`, `Expand`, `Clamp`, `Fixed`, `When`, `Slot`) instead of CSS Flexbox boilerplate. Most apps import only `tui` and `tui/widget`.
- **One tree, two screen modes**: `ModeFullscreen` (`?1049h`, default, with built-in mouse selection + OSC 52 copy, `Ctrl+F` search, scrollbar, OSC 8 links, OSC 133 prompt jumps, and `ExitDumpTranscript`) and `ModeInline` (primary screen) share the exact same tree and switch at runtime.

---

## Quick Start (~40 lines)

```bash
go get github.com/genai-io/tui-go
```

```go
package main

import (
	"context"
	"strings"
	"time"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/widget"
)

func main() {
	doc := tui.NewList(tui.Text("Welcome to tui-go (Ctrl+F search · Ctrl+C quit)").Pad(1, 0))
	view := tui.Scroll(doc, tui.FollowEnd)
	app := tui.New(tui.Options{ExitOutput: tui.ExitDumpTranscript})

	var ed *widget.Editor
	ed = widget.NewEditor(widget.EditorOptions{
		Prompt:      "❯ ",
		Placeholder: "Ask anything…",
		OnSubmit: func(text string) {
			prompt := strings.TrimSpace(text)
			if prompt == "" {
				return
			}
			ed.AddHistory(prompt)
			ed.SetText("")
			doc.Append(tui.Text("❯ "+prompt).Pad(1, 0), tui.Spacer(1))

			reply := widget.NewMarkdown(widget.MarkdownOptions{PadX: 1})
			doc.Append(reply, tui.Spacer(1))
			view.ScrollToEnd()

			go func() {
				for _, chunk := range []string{"Received **", prompt, "**.\n\nFast, clean, zero boilerplate."} {
					time.Sleep(80 * time.Millisecond)
					app.Update(func() { reply.Append(chunk) })
				}
			}()
		},
	})

	app.SetRoot(tui.VStack(
		tui.Expand(view),
		tui.Fixed(1, tui.Rule()),
		tui.Clamp(1, 6, ed),
		tui.Fixed(1, tui.Rule()),
	))
	app.SetFocus(ed)
	app.Bind("ctrl+c", app.Quit)
	app.Bind("ctrl+f", app.StartSearch)
	_ = app.Run(context.Background())
}
```

---

## Runnable Prototypes

Try the three-tier example suite directly:

```bash
go run ./examples/minimal  # ~40 lines: first-principles streaming chat
go run ./examples/agent    # Full Agent CLI: Markdown, collapsible tool cards, docked Slot approval, Command Palette, mode/theme switch
go run ./examples/stress   # 50,000-line live streaming stress monitor (µs/update, heap, +10k bursts)
```

---

## First-Principles Mental Model

Terminal UIs boil down to four mechanics: **Component Tree → Column-Bounded `[]string` → Viewport Slice → Line Diff (`DEC 2026`)**.

### 1. Minimal Component + Zero-Boilerplate `Node`
Stateless views only implement `Render(ctx, width) []string` (or wrap a closure with `tui.Func`). Stateful or expensive views embed `tui.Node`, call `Changed()` on mutation, and memoize via `Cache(...)`:

```go
type ToolCard struct {
	tui.Node
	title    string
	expanded bool
}

func (c *ToolCard) Toggle() {
	c.expanded = !c.expanded
	c.Changed() // invalidates this node & marks its parent List slot dirty in O(1)
}

func (c *ToolCard) Render(ctx tui.RenderContext, width int) []string {
	return c.Cache(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		return []string{th.Fg(th.Accent, "● "+c.title)}
	})
}
```

### 2. Intent-Based Layout + `Slot`
`VStack` and `HStack` accept any `Component` directly (sized to natural content by default). Use five composable intent wrappers where needed:

- `tui.Expand(c)` / `tui.ExpandWeight(c, w)` — fill remaining space
- `tui.Fixed(n, c)` — lock exact row/column size
- `tui.Clamp(min, max, c)` — bound size within `[min, max]`
- `tui.When(cond, c)` / `tui.WhenSize(cond, c)` — conditional visibility
- `tui.NewSlot(initial...)` — dynamically swap mounted child (e.g., Editor ↔ inline Approval bar) with automatic Focus / Key / Paste / Mouse forwarding

### 3. Single-Owner Concurrency + Declarative Bindings
- Background goroutines mutate UI state safely via `app.Update(func() { ... })`, which runs on `App.Run`'s goroutine and automatically schedules a coalesced frame (~60fps).
- Components implement `HandleKey(e tui.KeyEvent) bool` (returning `true` consumes the key and schedules a render).
- Global shortcuts use `app.Bind("ctrl+p", openPalette)` or `app.OnKey(func(e tui.KeyEvent) bool { ... })`.

### 4. Built-in Fullscreen Terminal Ergonomics
In `ModeFullscreen`, `App` provides native-grade terminal behavior out of the box:
- **Mouse scrolling & scrollbar**: Accelerated wheel + clickable/draggable right-edge scrollbar.
- **Selection & clipboard**: Click-drag (with edge auto-scroll), double-click word/path selection, triple-click line selection, and **OSC 52** copy (or `Options.OnCopy`).
- **In-page search**: `app.StartSearch()` highlights matches, scrolls to active match, and renders a floating counter.
- **Links, prompt jumps & clean exit**: Clickable **OSC 8** links (`Options.OnOpenURL`), **OSC 133** prompt navigation (`JumpPrevPrompt` / `JumpNextPrompt`), `ExitDumpTranscript`, `Suspend()` (`SIGTSTP`/`SIGCONT`), and panic-safe terminal restoration.
- **Adaptive Dark/Light themes**: WCAG-verified `DefaultDark()` / `DefaultLight()`, OKLab ANSI-256 grayscale preservation, **OSC 11** startup detection, and live **Mode 2031** color-scheme updates.

---

## Package Map

| Package | Responsibility |
|---|---|
| `github.com/genai-io/tui-go` | `App`, `Component`, `Node`, O(viewport) `List`, `ScrollView`, `Slot`, `VStack`/`HStack`, `Expand`/`Clamp`/`Fixed`/`When`, `Text`/`Rule`/`Spacer`/`Box`, `Overlay`, Selection, Search, Fullscreen & Inline renderers, plus re-exported `KeyEvent`/`MouseEvent`/`Size`/`Theme`/`Style` aliases |
| `github.com/genai-io/tui-go/widget` | High-value Agent CLI widgets: streaming block-cached `Markdown` (pluggable `CodeHighlighter`), multi-line `Editor` (Undo/Redo/KillRing/History/Completer/IME), searchable `Select`, priority-dropping `StatusBar`, `Spinner`, native Kitty/iTerm2 `Image` |
| `github.com/genai-io/tui-go/ansi` | Grapheme-safe `Width` (zero-alloc ASCII+CSI+box-drawing fast path), `Strip`, `Truncate`, `Slice`, `Wrap`, `Composite`, `Highlight`, `OSC52`, `Hyperlink`/`LinkAt`, `PromptStartMarker`, `CursorMarker`, Kitty/iTerm2 image encoders |
| `github.com/genai-io/tui-go/term` | `Terminal` interface, Unix/fallback `TTY`, `InputDecoder` (Kitty/xterm keys, SGR mouse, paste, focus, OSC 11, Mode 2031), signal/suspend helpers, zero-dep `Headless` virtual terminal |
| `github.com/genai-io/tui-go/theme` | Immutable `Theme` snapshots, `Style` builder, `DetectProfile`, `ContrastRatio`, OKLab ANSI-256 mapping |

---

## Benchmarks & Testing

Measured on Apple M5 (`go test -bench=. -benchmem .`, end-to-end through `term.Headless`):

| Benchmark | Time | Memory |
|---|---|---|
| 5,000-line Fullscreen live streaming frame | **~13.3 µs/op** (~75,000 FPS) | 11.5 KB / 80 allocs |
| **50,000-line Fullscreen live streaming frame** | **~13.2 µs/op** (~75,800 FPS) | 11.8 KB / 79 allocs |
| 5,000-line Fullscreen scroll | ~60.4 µs/op (~16,500 FPS) | 85.7 KB / 576 allocs |
| **50,000-line Fullscreen scroll** | **~60.1 µs/op** (~16,600 FPS) | 85.7 KB / 576 allocs |
| 40-section Markdown streaming append | ~7.3 µs/op | 37.6 KB / 109 allocs |
| CJK Overlay line compositing | ~2.3 µs/op | 360 B / 11 allocs |
| Pure ASCII `ansi.Slice` | ~34 ns/op | 0 B / 0 allocs |

Notice that **5,000 and 50,000 lines take the exact same time** — rendering cost is strictly O(viewport), independent of transcript length.

```bash
go vet ./...
go test -race ./...
go test -bench=. -benchmem ./...
```
