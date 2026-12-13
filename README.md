# tui-go

A lightweight, line-based differential Terminal User Interface library for Go, inspired by [`@earendil-works/pi-tui`](https://github.com/earendil-works/pi) and designed for streaming agent CLIs.

## Design Principles

- **Minimal dependencies**: Only `golang.org/x/term` and `github.com/charmbracelet/x/ansi`. No 2D cell buffer engine, no external UI framework, zero test dependencies (includes a pure-Go `term.Headless` virtual terminal).
- **Line-based differential rendering + Synchronized Output (`DEC 2026`)**: Every component renders `Lines{Items []string, Width, Rev}`. Both backends diff by row and flush inside `\x1b[?2026h ... \x1b[?2026l` for tear-free updates without ANSI re-parsing or cell matrices.
- **One component tree, two screen modes**:
  - `ModeFullscreen` (default, `?1049h`): Application-owned `ScrollView`, draggable scrollbar, wheel acceleration, mouse text selection (drag/word/line + edge auto-scroll + OSC 52 copy), in-page search, OSC 8 hyperlink clicks, OSC 133 prompt jumps, O(viewport) scroll cache reuse (`FrameCache`), and optional `ExitDumpTranscript` on exit.
  - `ModeInline`: Primary-screen differential rendering with `pureRows` reuse above the viewport and synchronized full redraws on resize or off-screen history edits. Switchable at runtime via `Engine.SetMode()`.
- **Idiomatic Go component model & performance**: Small orthogonal interfaces (`Component`, `Invalidator`, `KeyHandler`, `PasteHandler`, `MouseHandler`, `Focusable`, `LayoutProvider`), struct embedding via `tui.RenderCache`, single-goroutine UI ownership with `Engine.Post(func())`, pure-ASCII zero-allocation fast paths, reusable frame write buffers, and panic/signal terminal restoration.
- **Declarative Flex layout**: `VStack`, `HStack`, and `ScrollView` with `Basis`, `Grow`, `Shrink`, `MinSize`, `MaxSize`, and responsive `Visible(term.Size) bool`.
- **True overlay compositing**: `ShowOverlay` stacks anchored, percentage-sized, responsive modals directly on top of rendered lines using CJK-safe ANSI column slicing (`ansi.Composite`).
- **Universal IME / hardware cursor alignment**: Focused input components emit a zero-width APC `ansi.CursorMarker`; the engine locates and strips it after layout and overlay compositing to position the hardware cursor accurately everywhere.

## Packages

| Package | Responsibility |
|---|---|
| `github.com/genai-io/tui-go` | Core `Engine`, `Component`, `RenderCache`, `Container`, Flex `VStack`/`HStack`/`ScrollView`, `OverlayStack`, `Selection`, `Search`, `Fullscreen` & `Inline` renderers |
| `github.com/genai-io/tui-go/ansi` | Grapheme-safe `Width`, `Truncate`, `Slice`, `Wrap`, `Composite`, `Highlight`, `OSC52`, `Hyperlink`/`LinkAt`, `PromptStartMarker`, cursor marker extraction |
| `github.com/genai-io/tui-go/term` | `Terminal` interface, Unix/fallback `TTY`, `InputDecoder` (Kitty/xterm keys, SGR mouse, paste, focus, OSC 11 & Mode 2031), signal/suspend helpers, and zero-dep `Headless` test terminal |
| `github.com/genai-io/tui-go/theme` | Immutable `Theme` snapshots, lightweight `Style` builder, OKLab grayscale-preserving ANSI-256 downsampling |
| `github.com/genai-io/tui-go/widget` | `Text`, `TruncatedText`, `Spacer`, `Rule`, `Box`, streaming block-cached `Markdown`, multi-line `Editor` (Undo/KillRing/WordNav/Completer), searchable `SelectList`, priority-dropping `StatusBar`, `Spinner` |

## Quick Start

```bash
go test -race ./...
go test -bench=. -benchmem ./...
go run ./examples/chat
```
