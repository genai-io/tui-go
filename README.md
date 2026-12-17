# tui-go

[![Go Reference](https://pkg.go.dev/badge/github.com/genai-io/tui-go.svg)](https://pkg.go.dev/github.com/genai-io/tui-go)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

A lightweight, line-based differential Terminal User Interface engine for Go, engineered for high-frequency streaming AI agent CLIs such as [`san`](https://github.com/genai-io/san).

Instead of maintaining a 2D cell grid or re-rendering full documents on every token, `tui-go` composes four orthogonal layout containers over cached leaf components (`tui.Node`) and flushes only the changed terminal rows inside a DEC 2026 synchronized update.

- **Two direct dependencies**: `golang.org/x/term` and `github.com/charmbracelet/x/ansi` (zero external test dependencies).
- **Line-based diff + DEC 2026**: Components return read-only `[]string` rows; no 2D cell buffer, no tearing, and zero writes for unchanged rows.
- **O(viewport) streaming**: `List` tracks per-child row offsets with prefix sums and O(1) `Node.Changed()` dirty notifications — 50,000-line transcripts stream at **~14 µs/frame**.
- **One tree, two screen modes**: `ModeFullscreen` (`?1049h`, default, with mouse selection, `Ctrl+F` search, scrollbar, OSC 8/52/133, and `ExitDumpTranscript`) and `ModeInline` (primary screen) share one component tree and switch at runtime.

## Architecture

```text
  Goroutines (streams, timers, TTY input)
        │  app.Update(func() { ... })
        ▼
 ┌─────────────────── Single UI Goroutine (App.Run) ────────────────────┐
 │                                                                      │
 │  Root (VStack)                                                       │
 │   ├── ScrollView.PinBottom().Primary().Fill()                        │
 │   │     └── List (virtualized O(viewport))                           │
 │   │           ├── Item 0   [tui.Node: cached]                        │
 │   │           ├── Item N   [tui.Node: Changed() → rebuild]           │
 │   │           └── ...      (off-screen items skipped)                │
 │   └── Dock (VStack).Min(1)                                           │
 │         ├── Box (When/WhenSize) ──▶ Editor / Status / Prompt         │
 │         └── Box (Fixed/Min/Max) ──▶ Rules / Footer                   │
 │                                                                      │
 │  Pipeline: Search · Selection · Overlays · IME Cursor                │
 └───────────────────────────────┬──────────────────────────────────────┘
                                 │  nextScreen vs prevScreen (line diff)
                                 ▼
        DEC 2026 sync write: only changed rows → ESC[row;1H ESC[2K ...
                   ModeFullscreen (?1049h) │ ModeInline
```

1. **Single-owner UI goroutine**: All component mutations, layout, and terminal writes run on `App.Run`'s goroutine. Background goroutines marshal updates via `app.Update(func())`, coalescing renders under `App`'s frame throttle without locking UI state.
2. **Containers on top, cached `Node` leaves underneath**: Four containers (`Box`, `VStack`/`HStack`, `ScrollView`, `List`) own layout, sizing, conditional visibility, and viewport virtualization. Stateful leaf components embed `tui.Node` — mutating state calls `Changed()` (notifying any enclosing `List` in O(1)), while unchanged leaves hit `Node.Cache` keyed by `(width, theme.Version)`.
3. **Line-level differential flush**: Each frame assembles `nextScreen` rows and compares them row-by-row against `prevScreen`. Identical rows emit zero bytes; differing rows write `ESC[<row>;1H` + `ESC[2K` + row content inside a single DEC 2026 synchronized output envelope. When a node grows or shrinks, only shifted terminal rows repaint while unchanged nodes stay cached in memory.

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

### Examples

```bash
go run ./examples/minimal  # ~40-line streaming chat
go run ./examples/agent    # Markdown, collapsible tools, docked Box approval, Command Palette
go run ./examples/stress   # 50,000-line high-frequency streaming monitor
```

## Core Concepts

- **Four containers** (all sharing `.Fill` / `.Fixed` / `.Min` / `.Max` / `.Shrink` / `.When` / `.WhenSize`):
  - `Box` — universal single-child container (layout constraints, dynamic `.Set`/`.Clear` swapping, optional `.Border`/`.Title`/`.Pad`).
  - `VStack` / `HStack` — vertical and horizontal linear layout (`.Gap`, `.Align`).
  - `Scroll` — vertically scrollable viewport (`.PinBottom`, `.Primary`, `.Scrollbar`, `.ScrollToTop`, `.ScrollToBottom`).
  - `List` — virtualized O(viewport) document list (`Append`, `Remove`, `Clear`).
- **Primitives & caching**: `Text` / `ThemedText`, `Rule`, `Spacer`. Custom components implement `Render(ctx, width) []string` and embed `tui.Node` (`Cache` + `Changed`) for automatic `(width, theme.Version)` memoization and O(1) `List` dirty tracking.
- **Concurrency & input**: Background goroutines mutate UI state via `app.Update(func())`. Components handle keys with `HandleKey(tui.KeyEvent) bool`; global shortcuts use `app.Bind("ctrl+p", fn)`.
- **Platform support**: Full TTY support on Unix (macOS, Linux); headless in-memory terminal (`term.Headless`) works on all platforms. See [Go Reference](https://pkg.go.dev/github.com/genai-io/tui-go) for full package documentation (`tui-go`, `widget`, `ansi`, `term`, `theme`).

## Benchmarks & Testing

Measured via `go test -bench=. -benchmem .` (end-to-end through `term.Headless` on Apple Silicon):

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
