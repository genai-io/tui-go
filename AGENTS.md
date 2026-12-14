# tui-go Agent Guide

This repository is a minimal, idiomatic Go TUI library inspired by `pi-tui`.
Every name, file, package, and dependency is chosen deliberately as part of one
coherent system — never ad-hoc or locally improvised.

## 1. Naming Discipline (Global Coherence)

Before introducing any directory, package, file, type, method, field, or
variable, inspect existing names across the repository so the new name fits the
shared vocabulary. Do not invent synonyms for the same concept in different
packages.

### Core Vocabulary

Use one canonical term per concept everywhere:

| Concept | Canonical Term | Avoid Mixing |
|---|---|---|
| Screen mode | `Fullscreen`, `Inline` | `Alt`/`Main` in public APIs |
| Viewport / box geometry | `Rect{X, Y, Width, Height}`, `Size{Width, Height}` | `W`/`H`, `Row`/`Col` alongside `X`/`Y` |
| Render output | `Lines{Rows, Width, Version}` | `Items`, `Rev`, `Buffer` |
| Responsive size spec | `Length` (`Fixed`, `Percent`) | `SizeValue`, `Pct` |
| Config structs / option funcs | `<Type>Options`, `<Type>Option` | `Cfg`, `Params`, `Opt` |
| Per-component line cache | `Cache` (`c.Cache.Render(...)`, `Invalidate()`) | `RenderCache`, `Cached`, `Dirty` |
| UI-thread cross-goroutine call | `Engine.Update(func())` | `Post`, `Send`, `Invoke` |
| Render vs viewport repaint | `RequestRender()`, `RequestRepaint()` | `RequestViewRender()` |
| Focus / visibility getters | `Focused()`, `Hidden()`, `FollowingEnd()` | `IsFocused()`, `GetHidden()` |
| Component reference field | `Component` | `Comp`, `ChildComp` |

### Rules by Level

1. **Directories & Packages**
   - Short, lowercase, singular nouns (`ansi`, `term`, `theme`, `widget`).
   - No grab-bag packages (`util`, `common`, `helpers`, `misc`, `types`).
   - Avoid package-name stutter at call sites: `ansi.Width`, `ansi.Slice`,
     `ansi.Composite`, `theme.Profile`, `term.Terminal`.
   - Maintain strict acyclic dependencies:
     `ansi` -> `term` / `theme` -> root `tui` -> `widget` -> `examples`.

2. **Files**
   - File names mirror the primary concept or exported type they own
     (`render.go`, `render_fullscreen.go`, `render_inline.go`, `widget/box.go`,
     `widget/spinner.go`).
   - Never hide an unrelated major type inside another type's file.
   - Use standard Go suffixes (`_unix.go`, `_other.go`, `_test.go`).

3. **Types & Interfaces**
   - Prefer small, orthogonal interfaces (`Component`, `Invalidator`,
     `KeyHandler`, `PasteHandler`, `MouseHandler`, `Focusable`, `LayoutProvider`).
   - Single-method interfaces follow Go `-er` naming where natural
     (`Invalidator`, `KeyHandler`).
   - Never repeat a word inside a compound identifier (e.g., use
     `fullscreenRenderer`, not `fullscreenScreen`; use `Margin`, not
     `OverlayMargin` inside `OverlayOptions`).
   - Use struct embedding (`Cache`) for shared mechanics instead of
     emulating class inheritance.
   - Exported struct fields and internal type names use full, clear words —
     never random abbreviations (`Width`, `Height`, `Component`, `Options`,
     `layoutContext`, `renderOptions`).

4. **Functions, Methods & Constants**
   - Verb-noun for actions (`RequestRender`, `ShowOverlay`, `ExtractCursor`);
     plain nouns for getters (`Mode()`, `Theme()`, `Focused()`, `Bounds()`).
   - Never prefix getters with `Get` or boolean queries with `Is` unless
     grammar genuinely requires it.
   - Constants share a clear type-aligned prefix (`ModeFullscreen`, `ModeInline`,
     `AnchorCenter`, `BorderRounded`, `ProfileTrueColor`).

5. **Local Variables**
   - Short idiomatic Go names (`w`, `h`, `i`, `ctx`, `th`, `sv`) are fine in
     small scopes (< 15 lines); use descriptive domain names whenever a variable
     lives across a longer function or carries subtle units (`startCol`,
     `viewportTop`, `contentWidth`).

## 2. Minimal Dependency Rule

Keep direct dependencies strictly minimal, like `pi-tui`:

- Core packages may depend only on the Go standard library, `golang.org/x/term`,
  and `github.com/charmbracelet/x/ansi`.
- Do not add test-only third-party frameworks or terminal emulators when
  `testing` + `term.Headless` suffice.
- Any heavy optional capability (such as Markdown parsing or syntax
  highlighting) must live in a separate subpackage or module so the core stays
  lean.

## 3. Core Architectural Invariants

- **Line-based differential rendering**: Components return read-only
  `Lines{Rows, Width, Version}`. Do not introduce a 2D cell buffer.
- **Top-down width**: Every `Component.Render(ctx, width)` receives its current
  column budget directly; components never cache stale terminal dimensions across
  resizes.
- **Single-owner UI goroutine**: All component state, layout, and terminal
  writes run on `Engine.Run`'s goroutine; background goroutines communicate via
  `Engine.Update`.
- **Dual backends, one tree**: `ModeFullscreen` and `ModeInline` share the exact
  same component tree and support runtime switching.
- **Universal IME cursor**: Focused inputs emit `ansi.CursorMarker`; the engine
  extracts and positions the hardware cursor after layout and overlay
  compositing.
- **Synchronized output**: Every terminal frame write is wrapped in
  DEC 2026 (`\x1b[?2026h` ... `\x1b[?2026l`).

## 4. Verification

Before finishing any change:

```bash
go vet ./...
go test -race ./...
go build ./...
```
