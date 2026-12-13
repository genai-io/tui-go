# tui-go

A lightweight, line-based differential Terminal User Interface library for Go, inspired by [`@earendil-works/pi-tui`](https://github.com/earendil-works/pi) and designed for streaming agent CLIs.

## Design Principles

- **Minimal dependencies**: Only `golang.org/x/term` and `github.com/charmbracelet/x/ansi`. No 2D cell buffer engine, no external UI framework, zero test dependencies (includes a pure-Go `term.Headless` virtual terminal).
- **Line-based differential rendering + Synchronized Output (`DEC 2026`)**: Every component renders `Lines{Items []string, Width, Rev}`. Both backends diff by row and flush inside `\x1b[?2026h ... \x1b[?2026l` for tear-free updates without ANSI re-parsing or cell matrices.
- **One component tree, two screen modes**:
  - `ModeFullscreen` (default, `?1049h`): Application-owned `ScrollView`, scrollbar, mouse wheel/click routing, O(viewport) scroll cache reuse (`FrameCache`), and optional `ExitDumpTranscript` on exit.
  - `ModeInline`: Primary-screen differential rendering with `pureRows` reuse above the viewport and synchronized full redraws on resize or off-screen history edits. Switchable at runtime via `Engine.SetMode()`.
- **Idiomatic Go component model**: Small orthogonal interfaces (`Component`, `Invalidator`, `KeyHandler`, `PasteHandler`, `MouseHandler`, `Focusable`, `LayoutProvider`), struct embedding via `tui.RenderCache`, and single-goroutine UI ownership with `Engine.Post(func())` for concurrent workers.
- **Declarative Flex layout**: `VStack`, `HStack`, and `ScrollView` with `Basis`, `Grow`, `Shrink`, `MinSize`, `MaxSize`, and responsive `Visible(term.Size) bool`.
- **True overlay compositing**: `ShowOverlay` stacks anchored, percentage-sized, responsive modals directly on top of rendered lines using CJK-safe ANSI column slicing (`ansi.Composite`).
- **Universal IME / hardware cursor alignment**: Focused input components emit a zero-width APC `ansi.CursorMarker`; the engine locates and strips it after layout and overlay compositing to position the hardware cursor accurately everywhere.

## Packages

| Package | Responsibility |
|---|---|
| `github.com/genai-io/tui-go` | Core `Engine`, `Component`, `RenderCache`, `Container`, Flex `VStack`/`HStack`/`ScrollView`, `OverlayStack`, `Fullscreen` & `Inline` screens |
| `github.com/genai-io/tui-go/ansi` | Grapheme-safe `Width`, `Truncate`, `Slice`, `Wrap`, `Composite`, cursor marker extraction |
| `github.com/genai-io/tui-go/term` | `Terminal` interface, Unix/fallback `TTY`, `InputDecoder` (Kitty/xterm keys, SGR mouse, paste, focus, Mode 2031), and zero-dep `Headless` test terminal |
| `github.com/genai-io/tui-go/theme` | Immutable `Theme` snapshots, lightweight `Style` builder, OKLab grayscale-preserving ANSI-256 downsampling |
| `github.com/genai-io/tui-go/widget` | `Text`, `TruncatedText`, `Spacer`, `Rule`, `Box`, multi-line `Editor`, searchable `SelectList`, priority-dropping `StatusBar`, `Spinner` |

## Quick Start

```bash
go test ./...
go run ./examples/chat
```
