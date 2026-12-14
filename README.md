# tui-go

A lightweight, line-based differential Terminal User Interface library for Go, inspired by [`@earendil-works/pi-tui`](https://github.com/earendil-works/pi) and designed for streaming agent CLIs.

- **Two direct dependencies**: `golang.org/x/term` and `github.com/charmbracelet/x/ansi` (zero external test dependencies).
- **No 2D cell buffer**: Components render read-only `[]string` rows; renderers diff by line and flush inside Synchronized Output (`DEC 2026`) for tear-free updates.
- **One component tree, two screen modes**: `ModeFullscreen` (`?1049h`, default, with optional `ExitDumpTranscript`) and `ModeInline` (primary screen) share the exact same tree and switch at runtime.
- **Idiomatic Go**: Small orthogonal interfaces, versioned immutable `Lines{Items, Width, Rev}` skip-copy caching, struct-embedded `RenderCache`, and single-goroutine UI ownership with `Engine.Post(func())`.

---

## Why `tui-go`?

Traditional terminal frameworks either model the screen as a 2D cell matrix (re-parsing ANSI into thousands of cells every frame) or push immutable lines into terminal scrollback (making historical output uneditable and fighting terminal reflow quirks).

| Dimension | 2D Cell-Buffer Frameworks | `tui-go` (Pi-inspired Line Diff) |
|---|---|---|
| Diff unit | Individual terminal cells (`W × H`) | Whole ANSI lines (`H` string comparisons) |
| Streaming performance | Full `View() string` → ANSI parse → cell diff | `RenderCache` + `Container` O(1) subtree skip → line diff |
| Scrolling long transcripts | Rebuilds visible viewport string | `FrameCache` reuses child output → **O(viewport)** |
| Layout | Manual height/newline arithmetic | Declarative Flex (`VStack`, `HStack`, `ScrollView`, `Visible`) |
| Modals / Pickers | Full-screen switch or docked hacks | ANSI-aware column-spliced `Overlay` stack (CJK-safe) |
| CJK / IME cursor | Manual `(X, Y)` offset math | Zero-width `ansi.CursorMarker` extracted after compositing |
| Dependencies | Heavy framework + renderer stack | `golang.org/x/term` + `github.com/charmbracelet/x/ansi` |

---

## Architecture

```text
  Background goroutines (LLM stream, tools, timers, SIGWINCH, stdin)
                                │
                                │  engine.Post(func() { ... })
                                ▼
  ┌──────────────────────────────────────────────────────────────┐
  │               Engine (single-owner UI goroutine)             │
  │  · 60fps frame coalescing · Focus & OverlayStack · Mouse/Key │
  └─────────────────────────────┬────────────────────────────────┘
                                │
                                ▼
  ┌──────────────────────────────────────────────────────────────┐
  │            Flex Layout Tree  (VStack / HStack / ScrollView)  │
  │  · Top-down width on every Render(ctx, width) -> Lines{Rev}  │
  │  · Container skips unchanged subtrees in O(1)                │
  │  · Scroll-only frames reuse FrameCache in O(viewport)        │
  └─────────────────────────────┬────────────────────────────────┘
                                │
                                ▼
  ┌──────────────────────────────────────────────────────────────┐
  │                 Viewport Post-Processing Pipeline            │
  │  1. Strip OSC 133 markers & resolve fake cursors             │
  │  2. Apply in-page search highlights & text selection         │
  │  3. Composite Z-ordered Overlays (CJK-safe column splice)    │
  │  4. Extract & strip ansi.CursorMarker -> hardware IME cursor │
  │  5. Clamp width & terminate every row with SegmentReset      │
  └──────────────┬────────────────────────────────┬──────────────┘
                 │                                │
                 ▼                                ▼
  ┌──────────────────────────┐     ┌─────────────────────────────┐
  │  ModeFullscreen (?1049h) │     │  ModeInline (Primary Screen)│
  │  · Line diff (\x1b[r;1H) │     │  · Line diff (relative CUD) │
  │  · Scrollbar drag/wheel  │     │  · pureRows reuse off-screen│
  │  · Select + OSC 52 copy  │     │  · Full redraw on resize    │
  │  · Search / OSC 8 / 133  │     │                             │
  │  · ExitDumpTranscript    │     │                             │
  └──────────────┬───────────┘     └──────────────┬──────────────┘
                 └──────────────┬─────────────────┘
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

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
	"github.com/genai-io/tui-go/widget"
)

func main() {
	doc := tui.NewContainer(
		widget.NewText("Welcome to tui-go (Ctrl+C to quit)", 1, 0),
	)
	transcript := tui.NewScrollView(doc, tui.ScrollViewOptions{
		Follow:    tui.FollowEnd,
		Primary:   true,
		Scrollbar: tui.ScrollbarAuto,
	})

	var engine *tui.Engine
	var editor *widget.Editor
	editor = widget.NewEditor(widget.EditorOptions{
		Prompt:      "❯ ",
		Placeholder: "Type a message…",
		OnSubmit: func(text string) {
			if text == "" {
				return
			}
			editor.AddHistory(text)
			editor.SetText("")
			doc.Add(widget.NewText("❯ "+text, 1, 0))
			transcript.ScrollToEnd()
			engine.RequestRender()
		},
	})

	status := widget.NewStatusBar()
	status.SetLeft(func(th *theme.Theme) string { return "  ready" })
	status.SetSegments(
		widget.StatusSegment{Priority: 1, Text: func(th *theme.Theme) string { return th.Fg(th.Muted, "Ctrl+F search") }},
		widget.StatusSegment{Priority: 2, Text: func(th *theme.Theme) string { return th.Fg(th.Dim, "Ctrl+C quit") }},
	)

	dock := tui.NewVStack(
		tui.Flex(widget.NewRule(), tui.Shrink(0), tui.MinSize(1)),
		tui.Flex(editor, tui.Shrink(1), tui.MinSize(1), tui.MaxSize(6)),
		tui.Flex(widget.NewRule(), tui.Shrink(0), tui.MinSize(1)),
		tui.Flex(status, tui.Shrink(1), tui.MinSize(1)),
	)
	root := tui.NewVStack(
		tui.Flex(transcript, tui.Basis(0), tui.Grow(1), tui.Shrink(1), tui.MinSize(1)),
		tui.Flex(dock, tui.BasisAuto(), tui.Shrink(1), tui.MinSize(1)),
	)

	engine = tui.New(tui.Options{
		Mode:       tui.ModeFullscreen,
		ExitOutput: tui.ExitDumpTranscript,
	})
	engine.SetRoot(root)
	engine.SetFocus(editor)
	engine.AddKeyListener(func(e term.KeyEvent) tui.KeyResult {
		switch e.String() {
		case "ctrl+c":
			return tui.KeyResult{Handled: true, Quit: true}
		case "ctrl+f":
			engine.StartSearch()
			return tui.KeyResult{Handled: true, Render: true}
		}
		return tui.KeyResult{}
	})

	_ = engine.Run(context.Background())
}
```

Run the full interactive example (streaming Markdown + tables + Command Palette overlay + runtime mode/theme switching):

```bash
go run ./examples/chat
```

---

## Core Concepts

### 1. Small Orthogonal Interfaces
Implement only the capabilities your component needs:

- `Component` — `Render(ctx RenderContext, width int) Lines` (width is always passed top-down)
- `Invalidator` — `Invalidate()` (recursively called on theme switches)
- `KeyHandler` / `PasteHandler` / `MouseHandler` — input routing
- `Focusable` — `SetFocused(bool)` / `Focused() bool` (emits `ansi.CursorMarker` for IME)
- `LayoutProvider` — implemented by `VStack`, `HStack`, and `ScrollView`

Embed `tui.RenderCache` in any component to cache output by `(width, theme.Rev)` with zero boilerplate:

```go
type Greeting struct {
	tui.RenderCache
	name string
}

func (g *Greeting) Render(ctx tui.RenderContext, width int) tui.Lines {
	return g.Cached(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		return []string{th.Fg(th.Accent, "Hello, "+g.name)}
	})
}
```

### 2. Fullscreen Built-ins
When running in `ModeFullscreen`, `Engine` provides native-grade terminal ergonomics out of the box:
- **Mouse scrolling**: Smooth wheel acceleration + clickable/draggable right-edge scrollbar.
- **Text selection & copy**: Single-click drag (with edge auto-scroll), double-click word selection (path/identifier joiners), triple-click line selection, and automatic **OSC 52** clipboard copy (or custom `Options.OnCopy`).
- **In-page search**: `Engine.StartSearch()` highlights all matches, jumps the viewport, and renders a floating match counter.
- **Hyperlinks & prompt jumps**: Clickable **OSC 8** links (`Options.OnOpenURL`) and **OSC 133** prompt jumping (`JumpPrevPrompt` / `JumpNextPrompt`).
- **Clean exit & suspend**: `ExitDumpTranscript` writes clean history back to the primary screen; `SIGTERM`/`SIGHUP`/panic recovery and `Engine.Suspend()` (`SIGTSTP`/`SIGCONT`) always restore terminal state.

### 3. Dark & Light Themes + Color Profiles
- `theme.DefaultDark()` and `theme.DefaultLight()` are WCAG-verified (`>= 4.5:1` foreground contrast, `>= 7.0:1` selection contrast).
- `theme.DetectProfile()` honors `NO_COLOR`, `COLORTERM=truecolor|24bit`, and `TERM=*256color*` (with OKLab neutral-gray preservation on 256-color terminals like Apple Terminal).
- Automatic dark/light background detection via **OSC 11** on startup and live **Mode 2031** updates.

---

## Package Map

| Package | Responsibility |
|---|---|
| `github.com/genai-io/tui-go` | `Engine`, `Component`, `RenderCache`, `Container`, Flex `VStack`/`HStack`/`ScrollView`, `Overlay`, `Selection`, `Search`, Fullscreen & Inline renderers |
| `github.com/genai-io/tui-go/ansi` | Grapheme-safe `Width`, `Strip`, `Truncate`, `Slice` (pure-ASCII zero-alloc fast path), `Wrap`, `Composite`, `Highlight`, `OSC52`, `Hyperlink`/`LinkAt`, `PromptStartMarker`, `CursorMarker` |
| `github.com/genai-io/tui-go/term` | `Terminal` interface, Unix/fallback `TTY`, `InputDecoder` (Kitty/xterm keys, SGR mouse, paste, focus, OSC 11, Mode 2031), signal/suspend helpers, zero-dep `Headless` test terminal |
| `github.com/genai-io/tui-go/theme` | Immutable `Theme` snapshots, `Style` builder, `DetectProfile`, `ContrastRatio`, OKLab ANSI-256 grayscale mapping |
| `github.com/genai-io/tui-go/widget` | `Text`, `TruncatedText`, `Spacer`, `Rule`, `Box`, streaming block-cached `Markdown` (pluggable `CodeHighlighter`), multi-line `Editor` (Undo/Redo/KillRing/WordNav/Completer), searchable `SelectList`, priority-dropping `StatusBar`, `Spinner` |

---

## Benchmarks & Testing

Measured on Apple M5 (`go test -bench=. -benchmem ./...`):

| Benchmark | Time | Memory |
|---|---|---|
| 5,000-line Fullscreen live streaming frame | ~116 µs/op (~8,500 FPS) | 107 KB / 173 allocs |
| 5,000-line Fullscreen scroll (`FrameCache`) | ~135 µs/op (~7,400 FPS) | 97 KB / 700 allocs |
| 40-section Markdown streaming append | ~7.8 µs/op | 37 KB / 113 allocs |
| CJK Overlay line compositing | ~2.3 µs/op | 360 B / 11 allocs |
| Pure ASCII `ansi.Slice` | ~34 ns/op | 0 B / 0 allocs |

Run tests and benchmarks locally (pure in-memory via `term.Headless`):

```bash
go vet ./...
go test -race ./...
go test -bench=. -benchmem ./...
```
