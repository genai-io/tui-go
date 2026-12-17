# tui-go Agent Guide

This repository is a lightweight, line-based differential TUI engine for Go AI
Agent CLIs, inspired by `pi-tui`. Every name, file, package, and dependency is
chosen deliberately as part of one coherent system.

## 1. Naming Discipline (Global Coherence)

Use one canonical term per concept everywhere:

| Concept | Canonical Term | Avoid Mixing |
|---|---|---|
| Application runtime | `App` (`tui.New(...)`, `app.Run`, `app.Quit`) | `Engine`, `Program` |
| Screen mode | `ModeFullscreen`, `ModeInline` | `Alt`/`Main` in public APIs |
| Viewport / box geometry | `Rect{X, Y, Width, Height}`, `Size{Width, Height}` | `W`/`H`, `Row`/`Col` alongside `X`/`Y` |
| Render output | `[]string` (read-only rows) | `Lines`, `Items`, `Buffer` |
| Per-component cache & dirty | `Node` (`n.Cache(...)`, `n.Changed()`) | `Cache`, `Dirty()`, `Touch()` |
| Virtualized vertical list | `List` (`NewList`, `Append`, `Remove`, `Clear`) | `Container`, `Document` |
| Universal single-child container | `Box` (`tui.Box(child...)`, `.Fill`/`.Fixed`/`.Min`/`.Max`/`.When`, `.Set`/`.Clear`, `.Border`/`.Title`/`.Pad`) | `Slot`, `Item`, `Holder`, `BoxOptions` |
| Multi-child linear container | `VStack`, `HStack` (`.Gap`, `.Align`, `.Fill`, `.Fixed`, `.Min`, `.Max`, `.Shrink`, `.When`, `.WhenSize`) | `Flex`, `Basis`, `Grow`, `Expand`, `Clamp` |
| Scroll container | `ScrollView` (`tui.Scroll(child).PinBottom().Primary().Scrollbar(...)`) | `Viewport`, `Scroller`, `FollowEnd`, `PrimaryScroll` |
| Responsive overlay length | `Length` (`Cells`, `Percent`) | `Fixed` (reserved for layout) |
| Config structs / option funcs | `<Type>Options`, `<Type>Option` | `Cfg`, `Params`, `Opt` |
| UI-thread cross-goroutine call | `App.Update(func())` | `Post`, `Send`, `Invoke` |
| Focus / visibility getters | `Focused()`, `Hidden()`, `PinnedBottom()`, `Active()` | `IsFocused()`, `GetHidden()`, `FollowingEnd()` |
| Selector widget | `widget.Select` (`NewSelect`, `SelectOptions`) | `SelectList`, `Picker` |

### Rules by Level

1. **Directories & Packages**
   - Short, lowercase, singular nouns (`ansi`, `term`, `theme`, `widget`).
   - Acyclic dependencies: `ansi` -> `term` / `theme` -> root `tui` -> `widget` -> `examples`.
   - Root `tui` re-exports high-frequency type aliases (`KeyEvent`, `MouseEvent`, `Size`, `Theme`, `Style`) and basic layout/typography primitives (`Text`, `Rule`, `Spacer`, `Box`) so apps normally import only `tui` and `tui/widget`.
2. **Types & Interfaces**
   - Small, orthogonal interfaces: `Component`, `Invalidator`, `KeyHandler`, `PasteHandler`, `MouseHandler`, `Focusable`, `ChildHolder`, `LayoutProvider`.
   - Zero-value-safe `Options` structs (no `*bool` pointer fields).
3. **Minimal Dependency Rule**
   - Direct dependencies are strictly `golang.org/x/term` and `github.com/charmbracelet/x/ansi` (zero external test dependencies).

## 2. Core Architectural Invariants

- **Line-based differential rendering**: Components return read-only `[]string`. Do not introduce a 2D cell buffer.
- **O(viewport) virtualized `List`**: `List` tracks per-child row counts via prefix sums and O(1) `Node.Changed()` dirty hooks. `ScrollView`, selection, and search operate through `rowSource` / `docView` without flattening the full document on every frame.
- **Top-down width**: Every `Component.Render(ctx, width)` receives its column budget directly.
- **Single-owner UI goroutine**: All state mutations, layout, and terminal writes execute on `App.Run`'s goroutine; background goroutines use `App.Update`.
- **Dual backends, one tree**: `ModeFullscreen` and `ModeInline` share the exact same component tree and switch at runtime.
- **Universal IME cursor**: Focused inputs emit `ansi.CursorMarker`; the renderer extracts and positions the hardware cursor after overlay compositing.
- **Synchronized output**: Every frame write is wrapped in DEC 2026 (`\x1b[?2026h` ... `\x1b[?2026l`).

## 3. Verification

```bash
go vet ./...
go test -race ./...
go build ./...
```
