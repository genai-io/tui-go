# tui-go

A lightweight, line-based differential Terminal User Interface library for Go, inspired by [`pi-tui`](https://github.com/earendil-works/pi) and built for streaming AI Agent CLIs such as [`san`](https://github.com/genai-io/san).

- **Two direct dependencies**: `golang.org/x/term` and `github.com/charmbracelet/x/ansi` (zero external test dependencies).
- **No 2D cell buffer**: Components render read-only `[]string` rows; renderers diff whole lines and flush inside Synchronized Output (`DEC 2026`).
- **O(viewport) streaming**: `tui.List` maintains prefix-sum row offsets with O(1) `Node.Changed()` dirty propagation, rendering 50,000-line transcripts at **~13 µs/frame** without copying the full document.
- **One tree, two screen modes**: `ModeFullscreen` (`?1049h`, default, with mouse selection + OSC 52 copy, `Ctrl+F` search, scrollbar, OSC 8/133, and `ExitDumpTranscript`) and `ModeInline` (primary screen) share the same component tree and switch at runtime.

---

## Rendering Architecture

```text
  Background goroutines (LLM stream, tools, timers, SIGWINCH, stdin)
                                │
                                │  app.Update(func() { ... })
                                ▼
  ┌──────────────────────────────────────────────────────────────┐
  │                 App (single-owner UI goroutine)              │
  │  · ~60fps frame coalescing · Focus & Box · Bind / Mouse/Key  │
  └─────────────────────────────┬────────────────────────────────┘
                                │
                                ▼
  ┌──────────────────────────────────────────────────────────────┐
  │        Layout Tree  (VStack / HStack / ScrollView / List)    │
  │  · Top-down width on every Render(ctx, width) []string       │
  │  · Node.Changed() marks only the mutated List slot in O(1)   │
  │  · ScrollView slices [scrollTop, scrollTop+H) in O(log N+H)  │
  └─────────────────────────────┬────────────────────────────────┘
                                │
                                ▼
  ┌──────────────────────────────────────────────────────────────┐
  │                Viewport Post-Processing Pipeline             │
  │  1. Strip OSC 133 markers & resolve software cursors         │
  │  2. Apply in-page search highlights & text selection         │
  │  3. Composite Z-ordered Overlays (CJK-safe column splice)    │
  │  4. Extract ansi.CursorMarker -> hardware IME cursor         │
  │  5. Clamp width & emit SegmentReset only on changed rows     │
  └──────────────┬───────────────────────────────┬───────────────┘
                 │                               │
                 ▼                               ▼
  ┌──────────────────────────┐    ┌──────────────────────────────┐
  │  ModeFullscreen (?1049h) │    │  ModeInline (Primary Screen) │
  │  · Line diff (\x1b[r;1H) │    │  · Line diff (relative CUD)  │
  │  · Scrollbar / Select    │    │  · pureRows reuse off-screen │
  │  · Search / OSC 8 & 133  │    │  · Full redraw on resize     │
  │  · ExitDumpTranscript    │    │                              │
  └──────────────┬───────────┘    └──────────────┬───────────────┘
                 └──────────────┬────────────────┘
                                ▼  DEC 2026 (\x1b[?2026h ... \x1b[?2026l)
                          term.Terminal (TTY / Headless)
```

---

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
go run ./examples/agent    # Streaming Markdown, collapsible tool cards, Box approval, Command Palette, mode/theme switch
go run ./examples/stress   # 50,000-line high-frequency streaming monitor
```

---

## Core API

- **Components & Caching**: Implement `Render(ctx RenderContext, width int) []string` (or wrap a function with `tui.Func`). Embed zero-value `tui.Node`, call `Changed()` on state updates, and wrap rendering with `Cache(ctx, width, build)` for automatic `(width, theme.Version)` memoization and O(1) `List` dirty tracking.
- **Four Orthogonal Containers**: `Box` (universal single-child container for layout constraints `.Fill`/`.Fixed`/`.Min`/`.Max`/`.Shrink`/`.When`/`.WhenSize`, dynamic `.Set`/`.Clear` swapping, and optional `.Border`/`.Title`/`.Pad`), `VStack`/`HStack` (multi-child linear layout), `Scroll` (`.PinBottom()`, `.Primary()`, `.Scrollbar(...)`), and `List` (virtualized O(viewport) document). All containers expose the same chainable layout methods directly.
- **Concurrency & Input**: Background goroutines mutate UI state via `app.Update(func())` (auto-coalesced). Components handle keys with `HandleKey(tui.KeyEvent) bool`; global shortcuts use `app.Bind("ctrl+p", fn)` or `app.OnKey(fn)`.
- **Themes & Ergonomics**: WCAG-verified `DefaultDark()` / `DefaultLight()`, OSC 11 + Mode 2031 dark/light detection, OKLab ANSI-256 fallback, `ExitDumpTranscript`, `Suspend()`, and panic-safe terminal restoration.

---

## Package Map

| Package | Responsibility |
|---|---|
| `github.com/genai-io/tui-go` | `App`, `Component`, `Node`, four containers (`Box`, `VStack`/`HStack`, `ScrollView`, virtualized `List`), `Text`/`Rule`/`Spacer`, `Overlay`, Selection, Search, Fullscreen & Inline renderers, plus `KeyEvent`/`MouseEvent`/`Size`/`Theme`/`Style` aliases |
| `github.com/genai-io/tui-go/widget` | `Editor` (multi-line, Undo/KillRing/History/Completer/IME), block-cached streaming `Markdown`, fuzzy `Select`, priority-dropping `StatusBar`, `Spinner`, Kitty/iTerm2 `Image` |
| `github.com/genai-io/tui-go/ansi` | Grapheme-safe `Width`, `Strip`, `Truncate`, `Slice`, `Wrap`, `Composite`, `Highlight`, `OSC52`, `Hyperlink`/`LinkAt`, `PromptStartMarker`, `CursorMarker`, image encoders |
| `github.com/genai-io/tui-go/term` | `Terminal`, Unix/fallback `TTY`, `InputDecoder` (Kitty/xterm keys, SGR mouse, paste, focus, OSC 11, Mode 2031), signals/suspend, in-memory `Headless` terminal |
| `github.com/genai-io/tui-go/theme` | Immutable `Theme` snapshots, `Style`, `DetectProfile`, `ContrastRatio`, OKLab ANSI-256 mapping |

---

## Benchmarks & Testing

Measured on Apple M5 (`go test -bench=. -benchmem .`, end-to-end via `term.Headless`):

| Benchmark | Time | Memory |
|---|---|---|
| 5,000-line Fullscreen live streaming | ~13.3 µs/op (~75,000 FPS) | 11.7 KB / 80 allocs |
| 50,000-line Fullscreen live streaming | ~13.3 µs/op (~75,000 FPS) | 11.7 KB / 79 allocs |
| 5,000-line Fullscreen scroll | ~60.8 µs/op (~16,400 FPS) | 82.4 KB / 576 allocs |
| 50,000-line Fullscreen scroll | ~61.0 µs/op (~16,400 FPS) | 83.1 KB / 576 allocs |
| 40-section Markdown streaming append | ~7.4 µs/op | 37.6 KB / 109 allocs |
| CJK Overlay line compositing | ~2.3 µs/op | 360 B / 11 allocs |
| Pure ASCII `ansi.Slice` | ~34 ns/op | 0 B / 0 allocs |

```bash
go vet ./...
go test -race ./...
go test -bench=. -benchmem ./...
```
