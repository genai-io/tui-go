# tui-go

A lightweight, line-based differential Terminal User Interface library for Go, built for streaming AI Agent CLIs such as [`san`](https://github.com/genai-io/san).

- **Two direct dependencies**: `golang.org/x/term` and `github.com/charmbracelet/x/ansi` (zero external test dependencies).
- **Line-based diff + DEC 2026**: Components return read-only `[]string` rows; no 2D cell buffer.
- **O(viewport) streaming**: `tui.List` tracks prefix-sum row offsets with O(1) `Node.Changed()` updates — 50,000-line transcripts stream at **~14 µs/frame**.
- **One tree, two screen modes**: `ModeFullscreen` (`?1049h`, default, with mouse selection, `Ctrl+F` search, scrollbar, OSC 8/52/133, and `ExitDumpTranscript`) and `ModeInline` (primary screen) switch at runtime.

## Architecture

```text
  Goroutines ──app.Update()──▶ App (single UI thread, ~60fps coalesce)
                                │
                                ▼
             Containers (Box · VStack/HStack · Scroll · List)
             · O(1) Node.Changed() · O(viewport) List slicing
                                │
                                ▼
             Pipeline (Search · Selection · Overlays · IME Cursor)
                                │
                                ▼  line diff + DEC 2026
                  ModeFullscreen (?1049h) │ ModeInline
```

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
- **Platform support**: Full TTY support on Unix (macOS, Linux); headless in-memory terminal (`term.Headless`) works on all platforms.

## Packages

| Package | Responsibility |
|---|---|
| `github.com/genai-io/tui-go` | `App`, `Component`, `Node`, containers (`Box`, `VStack`/`HStack`, `ScrollView`, `List`), `Text`/`Rule`/`Spacer`, `Overlay`, Selection, Search, Fullscreen & Inline renderers |
| `github.com/genai-io/tui-go/widget` | `Editor`, block-cached streaming `Markdown`, fuzzy `Select`, `StatusBar`, `Spinner`, Kitty/iTerm2 `Image` |
| `github.com/genai-io/tui-go/ansi` | Grapheme-safe `Width`, `Strip`, `Truncate`, `Slice`, `Wrap`, `Composite`, `Highlight`, OSC 52/8/133, `CursorMarker`, image encoders |
| `github.com/genai-io/tui-go/term` | `Terminal`, Unix `TTY`, `InputDecoder` (Kitty/xterm keys, SGR mouse, paste, focus, OSC 11, Mode 2031), signals/suspend, `Headless` |
| `github.com/genai-io/tui-go/theme` | Immutable `Theme` snapshots, `Style`, `DetectProfile`, `ContrastRatio`, OKLab ANSI-256 fallback |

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
