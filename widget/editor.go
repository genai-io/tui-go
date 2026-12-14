package widget

import (
	"strings"
	"unicode"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
)

// Completion represents a replacement proposed by an Editor Completer.
type Completion struct {
	Text   string // replacement text inserted for [ReplaceStart, cursor)
	Offset int    // number of runes before cursor to replace
}

// Completer computes a completion for the current line and cursor rune index.
type Completer func(text string, row, col int) (Completion, bool)

// EditorOptions configures a multi-line Editor.
type EditorOptions struct {
	Prompt          string
	Placeholder     string
	MaxVisibleLines int // 0 means unbounded; positive values window around the cursor line
	OnSubmit        func(text string)
	OnChange        func(text string)
	Completer       Completer
}

type editorSnapshot struct {
	lines [][]rune
	row   int
	col   int
}

// Editor is a multi-line, CJK-safe text editor with Undo/Redo, KillRing,
// word navigation, input history, completion hook, and ansi.CursorMarker IME
// alignment.
type Editor struct {
	tui.Cache
	prompt          string
	placeholder     string
	maxVisibleLines int
	onSubmit        func(string)
	onChange        func(string)
	completer       Completer

	lines     [][]rune
	row       int
	col       int
	scrollTop int
	focused   bool

	history  []string
	histIdx  int
	draft    string
	undo     []editorSnapshot
	redo     []editorSnapshot
	killRing []string
}

// NewEditor creates a new multi-line Editor.
func NewEditor(opts EditorOptions) *Editor {
	prompt := opts.Prompt
	if prompt == "" {
		prompt = "❯ "
	}
	return &Editor{
		prompt:          prompt,
		placeholder:     opts.Placeholder,
		maxVisibleLines: opts.MaxVisibleLines,
		onSubmit:        opts.OnSubmit,
		onChange:        opts.OnChange,
		completer:       opts.Completer,
		lines:           [][]rune{{}},
		histIdx:         -1,
	}
}

// SetCompleter attaches or replaces the Tab completion provider.
func (e *Editor) SetCompleter(fn Completer) { e.completer = fn }

func (e *Editor) snapshot() editorSnapshot {
	cp := make([][]rune, len(e.lines))
	for i, l := range e.lines {
		cp[i] = append([]rune(nil), l...)
	}
	return editorSnapshot{lines: cp, row: e.row, col: e.col}
}

func (e *Editor) pushUndo() {
	const maxUndo = 128
	e.undo = append(e.undo, e.snapshot())
	if len(e.undo) > maxUndo {
		e.undo = e.undo[len(e.undo)-maxUndo:]
	}
	e.redo = e.redo[:0]
}

// Undo reverts the last edit if one is recorded.
func (e *Editor) Undo() bool {
	if len(e.undo) == 0 {
		return false
	}
	e.redo = append(e.redo, e.snapshot())
	prev := e.undo[len(e.undo)-1]
	e.undo = e.undo[:len(e.undo)-1]
	e.lines, e.row, e.col = prev.lines, prev.row, prev.col
	e.notifyChanged()
	return true
}

// Redo re-applies the last undone edit if available.
func (e *Editor) Redo() bool {
	if len(e.redo) == 0 {
		return false
	}
	e.undo = append(e.undo, e.snapshot())
	next := e.redo[len(e.redo)-1]
	e.redo = e.redo[:len(e.redo)-1]
	e.lines, e.row, e.col = next.lines, next.row, next.col
	e.notifyChanged()
	return true
}

func (e *Editor) pushKill(text string) {
	if text == "" {
		return
	}
	const maxKill = 32
	e.killRing = append(e.killRing, text)
	if len(e.killRing) > maxKill {
		e.killRing = e.killRing[len(e.killRing)-maxKill:]
	}
}

func (e *Editor) Focused() bool { return e.focused }

func (e *Editor) SetFocused(focused bool) {
	if e.focused == focused {
		return
	}
	e.focused = focused
	e.Invalidate()
}

// Text returns the editor's current plain text content.
func (e *Editor) Text() string {
	parts := make([]string, len(e.lines))
	for i, line := range e.lines {
		parts[i] = string(line)
	}
	return strings.Join(parts, "\n")
}

func normalizeEditorNewlines(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)
}

// SetText replaces the editor content and places the cursor at the end.
func (e *Editor) SetText(text string) {
	raw := strings.Split(normalizeEditorNewlines(text), "\n")
	e.lines = make([][]rune, len(raw))
	for i, l := range raw {
		e.lines[i] = []rune(l)
	}
	e.row = len(e.lines) - 1
	e.col = len(e.lines[e.row])
	e.histIdx = -1
	e.Invalidate()
}

// AddHistory records a submitted prompt for Up/Down history recall.
func (e *Editor) AddHistory(entry string) {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return
	}
	if len(e.history) > 0 && e.history[len(e.history)-1] == entry {
		return
	}
	e.history = append(e.history, entry)
	e.histIdx = -1
}

func (e *Editor) HandlePaste(p term.PasteEvent) tui.KeyResult {
	if p.Text == "" {
		return tui.KeyResult{}
	}
	e.pushUndo()
	e.insertString(normalizeEditorNewlines(p.Text))
	return tui.KeyResult{Handled: true, Render: true}
}

func (e *Editor) HandleKey(k term.KeyEvent) tui.KeyResult {
	switch k.Code {
	case term.KeyTab:
		if e.completer != nil {
			if comp, ok := e.completer(e.Text(), e.row, e.col); ok {
				e.pushUndo()
				for i := 0; i < comp.Offset && e.col > 0; i++ {
					e.backspaceRaw()
				}
				e.insertString(comp.Text)
				return tui.KeyResult{Handled: true, Render: true}
			}
		}
		return tui.KeyResult{}

	case term.KeyEnter:
		if k.Mod.Has(term.ModShift) || k.Mod.Has(term.ModAlt) {
			e.pushUndo()
			e.insertNewline()
			return tui.KeyResult{Handled: true, Render: true}
		}
		text := e.Text()
		if e.onSubmit != nil {
			e.onSubmit(text)
		}
		return tui.KeyResult{Handled: true, Render: true}

	case term.KeyBackspace:
		if k.Mod.Has(term.ModAlt) {
			e.killWordBackward()
			return tui.KeyResult{Handled: true, Render: true}
		}
		e.pushUndo()
		e.backspaceRaw()
		return tui.KeyResult{Handled: true, Render: true}

	case term.KeyDelete:
		e.pushUndo()
		e.deleteForward()
		return tui.KeyResult{Handled: true, Render: true}

	case term.KeyLeft:
		if k.Mod.Has(term.ModAlt) || k.Mod.Has(term.ModCtrl) {
			e.moveWordBackward()
			return tui.KeyResult{Handled: true, Render: true}
		}
		if e.col > 0 {
			e.col--
		} else if e.row > 0 {
			e.row--
			e.col = len(e.lines[e.row])
		}
		e.Invalidate()
		return tui.KeyResult{Handled: true, Render: true}

	case term.KeyRight:
		if k.Mod.Has(term.ModAlt) || k.Mod.Has(term.ModCtrl) {
			e.moveWordForward()
			return tui.KeyResult{Handled: true, Render: true}
		}
		if e.col < len(e.lines[e.row]) {
			e.col++
		} else if e.row+1 < len(e.lines) {
			e.row++
			e.col = 0
		}
		e.Invalidate()
		return tui.KeyResult{Handled: true, Render: true}

	case term.KeyUp:
		if e.row > 0 {
			e.row--
			e.col = min(e.col, len(e.lines[e.row]))
			e.Invalidate()
			return tui.KeyResult{Handled: true, Render: true}
		}
		if e.historyUp() {
			return tui.KeyResult{Handled: true, Render: true}
		}
		return tui.KeyResult{Handled: true}

	case term.KeyDown:
		if e.row+1 < len(e.lines) {
			e.row++
			e.col = min(e.col, len(e.lines[e.row]))
			e.Invalidate()
			return tui.KeyResult{Handled: true, Render: true}
		}
		if e.historyDown() {
			return tui.KeyResult{Handled: true, Render: true}
		}
		return tui.KeyResult{Handled: true}

	case term.KeyHome:
		e.col = 0
		e.Invalidate()
		return tui.KeyResult{Handled: true, Render: true}

	case term.KeyEnd:
		e.col = len(e.lines[e.row])
		e.Invalidate()
		return tui.KeyResult{Handled: true, Render: true}

	case term.KeyRune:
		if k.Mod.Has(term.ModCtrl) {
			switch k.Rune {
			case 'a':
				e.col = 0
				e.Invalidate()
				return tui.KeyResult{Handled: true, Render: true}
			case 'e':
				e.col = len(e.lines[e.row])
				e.Invalidate()
				return tui.KeyResult{Handled: true, Render: true}
			case 'u':
				if e.col > 0 {
					e.pushUndo()
					e.pushKill(string(e.lines[e.row][:e.col]))
					e.lines[e.row] = e.lines[e.row][e.col:]
					e.col = 0
					e.notifyChanged()
				}
				return tui.KeyResult{Handled: true, Render: true}
			case 'k':
				if e.col < len(e.lines[e.row]) {
					e.pushUndo()
					e.pushKill(string(e.lines[e.row][e.col:]))
					e.lines[e.row] = e.lines[e.row][:e.col]
					e.notifyChanged()
				}
				return tui.KeyResult{Handled: true, Render: true}
			case 'w':
				e.killWordBackward()
				return tui.KeyResult{Handled: true, Render: true}
			case 'y':
				if len(e.killRing) > 0 {
					e.pushUndo()
					e.insertString(e.killRing[len(e.killRing)-1])
				}
				return tui.KeyResult{Handled: true, Render: true}
			case 'z':
				e.Undo()
				return tui.KeyResult{Handled: true, Render: true}
			case 'j':
				e.pushUndo()
				e.insertNewline()
				return tui.KeyResult{Handled: true, Render: true}
			}
			return tui.KeyResult{}
		}
		if k.Mod.Has(term.ModAlt) {
			switch unicode.ToLower(k.Rune) {
			case 'b':
				e.moveWordBackward()
				return tui.KeyResult{Handled: true, Render: true}
			case 'f':
				e.moveWordForward()
				return tui.KeyResult{Handled: true, Render: true}
			case 'z':
				e.Redo()
				return tui.KeyResult{Handled: true, Render: true}
			}
			return tui.KeyResult{}
		}
		e.pushUndo()
		e.insertRune(k.Rune)
		return tui.KeyResult{Handled: true, Render: true}
	}
	return tui.KeyResult{}
}

func (e *Editor) moveWordBackward() {
	line := e.lines[e.row]
	if e.col == 0 {
		if e.row > 0 {
			e.row--
			e.col = len(e.lines[e.row])
			e.Invalidate()
		}
		return
	}
	i := e.col
	for i > 0 && unicode.IsSpace(line[i-1]) {
		i--
	}
	for i > 0 && isEditorWordRune(line[i-1]) {
		i--
	}
	if i == e.col && i > 0 {
		i--
	}
	e.col = i
	e.Invalidate()
}

func (e *Editor) moveWordForward() {
	line := e.lines[e.row]
	if e.col >= len(line) {
		if e.row+1 < len(e.lines) {
			e.row++
			e.col = 0
			e.Invalidate()
		}
		return
	}
	i := e.col
	for i < len(line) && unicode.IsSpace(line[i]) {
		i++
	}
	for i < len(line) && isEditorWordRune(line[i]) {
		i++
	}
	if i == e.col && i < len(line) {
		i++
	}
	e.col = i
	e.Invalidate()
}

func (e *Editor) killWordBackward() {
	if e.col == 0 {
		return
	}
	line := e.lines[e.row]
	start := e.col
	for start > 0 && unicode.IsSpace(line[start-1]) {
		start--
	}
	for start > 0 && isEditorWordRune(line[start-1]) {
		start--
	}
	if start == e.col && start > 0 {
		start--
	}
	e.pushUndo()
	e.pushKill(string(line[start:e.col]))
	e.lines[e.row] = append(line[:start], line[e.col:]...)
	e.col = start
	e.notifyChanged()
}

func isEditorWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func (e *Editor) insertRune(r rune) {
	line := e.lines[e.row]
	line = append(line, 0)
	copy(line[e.col+1:], line[e.col:])
	line[e.col] = r
	e.lines[e.row] = line
	e.col++
	e.notifyChanged()
}

func (e *Editor) insertNewline() {
	line := e.lines[e.row]
	tail := append([]rune(nil), line[e.col:]...)
	e.lines[e.row] = line[:e.col]
	e.lines = append(e.lines, nil)
	copy(e.lines[e.row+2:], e.lines[e.row+1:])
	e.lines[e.row+1] = tail
	e.row++
	e.col = 0
	e.notifyChanged()
}

func (e *Editor) insertString(s string) {
	s = normalizeEditorNewlines(s)
	for _, r := range s {
		if r == '\n' {
			e.insertNewline()
		} else {
			e.insertRune(r)
		}
	}
}

func (e *Editor) backspaceRaw() {
	if e.col > 0 {
		line := e.lines[e.row]
		e.lines[e.row] = append(line[:e.col-1], line[e.col:]...)
		e.col--
		e.notifyChanged()
		return
	}
	if e.row > 0 {
		prevLen := len(e.lines[e.row-1])
		e.lines[e.row-1] = append(e.lines[e.row-1], e.lines[e.row]...)
		e.lines = append(e.lines[:e.row], e.lines[e.row+1:]...)
		e.row--
		e.col = prevLen
		e.notifyChanged()
	}
}

func (e *Editor) deleteForward() {
	line := e.lines[e.row]
	if e.col < len(line) {
		e.lines[e.row] = append(line[:e.col], line[e.col+1:]...)
		e.notifyChanged()
		return
	}
	if e.row+1 < len(e.lines) {
		e.lines[e.row] = append(line, e.lines[e.row+1]...)
		e.lines = append(e.lines[:e.row+1], e.lines[e.row+2:]...)
		e.notifyChanged()
	}
}

func (e *Editor) historyUp() bool {
	if len(e.history) == 0 {
		return false
	}
	if e.histIdx < 0 {
		e.draft = e.Text()
		e.histIdx = len(e.history) - 1
	} else if e.histIdx > 0 {
		e.histIdx--
	}
	e.applyHistoryText(e.history[e.histIdx])
	return true
}

func (e *Editor) historyDown() bool {
	if e.histIdx < 0 {
		return false
	}
	if e.histIdx+1 < len(e.history) {
		e.histIdx++
		e.applyHistoryText(e.history[e.histIdx])
	} else {
		e.histIdx = -1
		e.applyHistoryText(e.draft)
	}
	return true
}

func (e *Editor) applyHistoryText(text string) {
	raw := strings.Split(normalizeEditorNewlines(text), "\n")
	e.lines = make([][]rune, len(raw))
	for i, l := range raw {
		e.lines[i] = []rune(l)
	}
	e.row = len(e.lines) - 1
	e.col = len(e.lines[e.row])
	e.notifyChanged()
}

func (e *Editor) notifyChanged() {
	e.Invalidate()
	if e.onChange != nil {
		e.onChange(e.Text())
	}
}

func (e *Editor) Render(ctx tui.RenderContext, width int) tui.Lines {
	return e.Cache.Render(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		promptW := ansi.Width(e.prompt)
		contentW := max(1, w-promptW)
		gutter := strings.Repeat(" ", promptW)
		styledPrompt := th.Style().Fg(th.Focus).Bold().Render(e.prompt)

		empty := len(e.lines) == 1 && len(e.lines[0]) == 0
		if empty && e.placeholder != "" {
			ph := ansi.Truncate(e.placeholder, contentW, "…")
			if e.focused {
				first := " "
				rest := ""
				if runes := []rune(ph); len(runes) > 0 {
					first = string(runes[0])
					rest = string(runes[1:])
				}
				return []string{styledPrompt + ansi.CursorMarker + ansi.SoftCursor(th.Fg(th.Dim, first)) + th.Fg(th.Dim, rest)}
			}
			return []string{styledPrompt + th.Fg(th.Dim, ph)}
		}

		var out []string
		cursorLine := -1
		for r, runes := range e.lines {
			prefix := gutter
			if r == 0 {
				prefix = styledPrompt
			}
			if r != e.row {
				wrapped := wrapRunes(runes, contentW)
				for i, seg := range wrapped {
					p := gutter
					if i == 0 {
						p = prefix
					}
					out = append(out, p+th.Fg(th.Text, seg))
				}
				continue
			}

			// Active line: wrap visually and insert CursorMarker + FakeCursor at e.col.
			segments := wrapRunesWithCursor(runes, e.col, contentW)
			for i, seg := range segments {
				p := gutter
				if i == 0 {
					p = prefix
				}
				if !seg.hasCursor {
					out = append(out, p+th.Fg(th.Text, seg.before))
					continue
				}
				cursorLine = len(out)
				cell := seg.cursorCell
				if cell == "" {
					cell = " "
				}
				var sb strings.Builder
				sb.WriteString(p)
				if seg.before != "" {
					sb.WriteString(th.Fg(th.Text, seg.before))
				}
				if e.focused {
					sb.WriteString(ansi.CursorMarker)
					sb.WriteString(ansi.SoftCursor(th.Fg(th.TextBright, cell)))
				} else {
					sb.WriteString(th.Fg(th.Text, cell))
				}
				if seg.after != "" {
					sb.WriteString(th.Fg(th.Text, seg.after))
				}
				out = append(out, sb.String())
			}
		}
		if e.maxVisibleLines > 0 && len(out) > e.maxVisibleLines {
			if cursorLine >= 0 {
				if cursorLine < e.scrollTop {
					e.scrollTop = cursorLine
				}
				if cursorLine >= e.scrollTop+e.maxVisibleLines {
					e.scrollTop = cursorLine - e.maxVisibleLines + 1
				}
			}
			maxTop := len(out) - e.maxVisibleLines
			if e.scrollTop > maxTop {
				e.scrollTop = maxTop
			}
			if e.scrollTop < 0 {
				e.scrollTop = 0
			}
			out = out[e.scrollTop : e.scrollTop+e.maxVisibleLines]
		} else {
			e.scrollTop = 0
		}
		return out
	})
}

func displayEditorRune(r rune) (string, int) {
	if r == '\t' {
		return "    ", 4
	}
	if r < 0x20 || r == 0x7f {
		return "", 0
	}
	s := string(r)
	return s, ansi.Width(s)
}

func wrapRunes(runes []rune, width int) []string {
	if len(runes) == 0 {
		return []string{""}
	}
	var lines []string
	var cur strings.Builder
	col := 0
	for _, r := range runes {
		disp, rw := displayEditorRune(r)
		if disp == "" {
			continue
		}
		if col > 0 && col+rw > width {
			lines = append(lines, cur.String())
			cur.Reset()
			col = 0
		}
		cur.WriteString(disp)
		col += rw
	}
	lines = append(lines, cur.String())
	return lines
}

type cursorSegment struct {
	before     string
	cursorCell string
	after      string
	hasCursor  bool
}

func wrapRunesWithCursor(runes []rune, cursorIdx, width int) []cursorSegment {
	type visualLine struct {
		start int
		runes []rune
	}
	var vlines []visualLine
	var cur []rune
	start := 0
	col := 0
	for i, r := range runes {
		_, rw := displayEditorRune(r)
		if col > 0 && col+rw > width {
			vlines = append(vlines, visualLine{start: start, runes: cur})
			cur = nil
			start = i
			col = 0
		}
		cur = append(cur, r)
		col += rw
	}
	vlines = append(vlines, visualLine{start: start, runes: cur})

	formatRunes := func(rs []rune) string {
		var sb strings.Builder
		for _, r := range rs {
			if disp, _ := displayEditorRune(r); disp != "" {
				sb.WriteString(disp)
			}
		}
		return sb.String()
	}

	segs := make([]cursorSegment, len(vlines))
	placed := false
	for i, vl := range vlines {
		end := vl.start + len(vl.runes)
		if !placed && (cursorIdx < end || (i == len(vlines)-1 && cursorIdx == end)) {
			local := cursorIdx - vl.start
			seg := cursorSegment{hasCursor: true}
			seg.before = formatRunes(vl.runes[:local])
			if local < len(vl.runes) {
				seg.cursorCell, _ = displayEditorRune(vl.runes[local])
				seg.after = formatRunes(vl.runes[local+1:])
			}
			segs[i] = seg
			placed = true
		} else {
			segs[i] = cursorSegment{before: formatRunes(vl.runes)}
		}
	}
	return segs
}
