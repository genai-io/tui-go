# tui-go

[![Go Reference](https://pkg.go.dev/badge/github.com/genai-io/tui-go.svg)](https://pkg.go.dev/github.com/genai-io/tui-go)
[![CI](https://github.com/genai-io/tui-go/actions/workflows/ci.yml/badge.svg)](https://github.com/genai-io/tui-go/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**A fast, lightweight, line-based differential TUI engine for Go — built for streaming AI agent CLIs.**

Powering [`san`](https://github.com/genai-io/san). Engineered from first principles for high-frequency token streaming, massive transcripts, native mouse and IME input, and tear-free rendering in both fullscreen and inline terminal modes.

## Why tui-go?

- **Constant-time streaming at 50,000+ lines** — `List` virtualizes off-screen content with prefix-sum offsets and O(1) dirty tracking. Streaming stays at **~14 µs/frame** whether your transcript has 500 or 50,000 lines.
- **Line-based diffing, no 2D cell grid** — Components return plain, read-only `[]string` rows. Every frame compares against the previous frame row-by-row and flushes only changed rows inside a single DEC 2026 synchronized update — zero flicker, zero wasted terminal writes.
- **Four composable containers, one mental model** — Build any interface from `Box`, `VStack`/`HStack`, `Scroll`, and `List` with chainable sizing and visibility modifiers (`.Fill()`, `.Fixed()`, `.Min()`, `.Max()`, `.When()`).
- **One tree, two screen modes** — Run in `ModeFullscreen` (alternate screen with mouse selection, `Ctrl+F` search, scrollbars, and `ExitDumpTranscript` on exit) or `ModeInline` (primary screen), and switch live at runtime.
- **Built for modern terminals** — Includes block-cached streaming Markdown, multi-line `Editor` with hardware IME cursor placement, fuzzy `Select`, anchored overlays, Kitty/iTerm2 images, dark/light theme auto-detection, and a deterministic `term.Headless` backend for fast tests.
- **Near-zero dependencies** — Minimal external footprint and zero external test dependencies: fast builds, small binaries, easy to audit.

## Architecture

`tui-go` replaces heavy retained cell buffers and full-tree re-renders with a simple, three-stage pipeline running on a single UI goroutine:

```text
  Background Goroutines (LLM streams, timers, TTY input)
         │
         │  app.Update(func() { ... })
         ▼
 ┌───────────────────── 1. Single UI Goroutine (App.Run) ─────────────────────┐
 │  Coalesces incoming updates (~60fps) with zero locks around UI state.      │
 │                                                                            │
 │  2. Container Tree + Cached Leaf Nodes                                     │
 │  Root (VStack)                                                             │
 │   ├── ScrollView.PinBottom().Primary().Fill()                              │
 │   │     └── List (virtualized: renders only visible viewport rows)         │
 │   │           ├── Message 1   [tui.Node: cached ✓]                         │
 │   │           ├── Message 2   [tui.Node: cached ✓]                         │
 │   │           └── Streaming   [tui.Node: Changed() ↻ rebuilds itself]      │
 │   └── Dock (VStack).Min(1)                                                 │
 │         ├── Box (conditional) ──▶ Approval / Prompt                        │
 │         ├── Box (1..6 lines)  ──▶ Editor                                   │
 │         └── Box (fixed)       ──▶ StatusBar                                │
 │                                                                            │
 │  Post-pass: Search Highlights · Text Selection · Overlays · IME Cursor     │
 └─────────────────────────────────────┬──────────────────────────────────────┘
                                       │
                                       ▼  3. Row-Level Diff (nextScreen vs prevScreen)
        ┌───────────────────────────────────────────────────────────────────┐
        │  Unchanged rows  ──▶  skipped (0 bytes written)                   │
        │  Changed rows    ──▶  single DEC 2026 sync write to terminal      │
        │                       ModeFullscreen (?1049h)  │  ModeInline      │
        └───────────────────────────────────────────────────────────────────┘
```

1. **Single-owner event loop (`App.Run`)** — All component mutations, layout, and terminal output happen on one UI goroutine. Any background goroutine pushes state changes via `app.Update(func())`, eliminating UI mutexes and data races while automatically coalescing bursty streams.
2. **Containers above, cached `Node` leaves below** — Upper containers (`Box`, `VStack`/`HStack`, `ScrollView`, `List`) decide layout, conditional visibility, and which items intersect the viewport. Leaf components embed `tui.Node`: when a component mutates, it calls `Changed()` to rebuild *only itself* (notifying any parent `List` in O(1)), while untouched components hit `Node.Cache` keyed by `(width, theme.Version)`.
3. **Row-level differential flush** — Each frame compares `nextScreen` against `prevScreen` line-by-line. Identical rows emit zero bytes; differing rows update in place inside one DEC 2026 synchronized frame (`\x1b[?2026h ... \x1b[?2026l`). If a growing node shifts neighboring lines, only the shifted terminal rows repaint while unchanged nodes remain cached in memory.

## Quick Start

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
	view := tui.Scroll(doc).PinBottom()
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
			view.ScrollToBottom()

			go func() {
				for _, chunk := range []string{"Received **", prompt, "**.\n\nFast, clean, tear-free."} {
					time.Sleep(80 * time.Millisecond)
					app.Update(func() { reply.Append(chunk) })
				}
			}()
		},
	})

	app.SetRoot(tui.VStack(
		view.Fill(),
		tui.Box(tui.Rule()).Fixed(1),
		tui.Box(ed).Min(1).Max(6),
		tui.Box(tui.Rule()).Fixed(1),
	))
	app.SetFocus(ed)
	app.Bind("ctrl+c", app.Quit)
	app.Bind("ctrl+f", app.StartSearch)
	_ = app.Run(context.Background())
}
```

### Run the Examples

```bash
go run ./examples/minimal  # ~40-line streaming chat
go run ./examples/agent    # Markdown, collapsible tools, docked approval prompt, command palette
go run ./examples/stress   # 50,000-line high-frequency streaming monitor
```

## Core Building Blocks

### Four Containers

Every container shares the same chainable layout modifiers: `.Fill()`, `.FillWeight()`, `.Fixed()`, `.Min()`, `.Max()`, `.Shrink()`, `.When()`, and `.WhenSize()`.

| Container | Role |
|---|---|
| `Box` | Universal single-child container — sizing constraints, dynamic `.Set()`/`.Clear()` slots, optional `.Border()`, `.Title()`, and `.Pad()`. |
| `VStack` / `HStack` | Vertical and horizontal linear layout with `.Gap()` and `.Align()`. |
| `Scroll` (`ScrollView`) | Vertically scrollable viewport with `.PinBottom()`, `.Primary()`, `.Scrollbar()`, `.ScrollToTop()`, and `.ScrollToBottom()`. |
| `List` | Virtualized O(viewport) document list (`Append`, `Remove`, `Clear`). |

### Writing a Custom Cached Component

Implement `Render(ctx tui.RenderContext, width int) []string` and embed `tui.Node`:

```go
type StatusBadge struct {
	tui.Node
	label string
}

func (s *StatusBadge) SetLabel(label string) {
	s.label = label
	s.Changed() // marks only this node dirty & notifies any parent List in O(1)
}

func (s *StatusBadge) Render(ctx tui.RenderContext, width int) []string {
	return s.Cache(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		return []string{th.Style().Fg(th.Accent).Bold().Render(s.label)}
	})
}
```

### Input, Overlays & Platform Support

- **Concurrency & input**: Mutate UI state from background goroutines with `app.Update(func())`. Handle focused keys via `HandleKey(tui.KeyEvent) bool` and global shortcuts via `app.Bind("ctrl+p", fn)`.
- **Overlays**: Mount centered or anchored modals above the root layout with `app.ShowOverlay(...)` — focus automatically restores when an overlay closes.
- **Platforms & docs**: Full TTY support on Unix (macOS, Linux); `term.Headless` works on every platform for CI and unit testing. Browse full package APIs on [pkg.go.dev](https://pkg.go.dev/github.com/genai-io/tui-go).

## Performance

End-to-end benchmarks through `term.Headless` (`go test -bench=. -benchmem .`, Apple Silicon):

| Benchmark | Time | Memory |
|---|---|---|
| 5,000-line Fullscreen live streaming | ~14 µs/op | 11.9 KB / 81 allocs |
| 50,000-line Fullscreen live streaming | ~14 µs/op | 11.9 KB / 81 allocs |
| 50,000-line Fullscreen scroll | ~61 µs/op | 83 KB / 576 allocs |
| 40-section Markdown streaming append | ~7.4 µs/op | 37.6 KB / 109 allocs |
| Pure ASCII `ansi.Slice` | ~34 ns/op | 0 B / 0 allocs |

```bash
go vet ./...
go test -race ./...
```

## License

Apache License 2.0 — see [LICENSE](LICENSE).
