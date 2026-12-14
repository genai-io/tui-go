package tui

import (
	"strings"

	"github.com/genai-io/tui-go/term"
)

// Mode selects the screen rendering backend.
type Mode uint8

const (
	// ModeFullscreen renders in the terminal's alternate screen (?1049h) with
	// application-owned ScrollView, scrollbar, mouse routing, and overlays.
	ModeFullscreen Mode = iota

	// ModeInline renders directly on the terminal's primary screen with
	// line-based differential updates and native scrollback.
	ModeInline
)

// ExitOutput controls what happens when stopping ModeFullscreen.
type ExitOutput uint8

const (
	// ExitClean restores the previous terminal screen cleanly on exit.
	ExitClean ExitOutput = iota

	// ExitDumpTranscript writes the rendered root document to the primary screen
	// after leaving the alternate screen so history stays readable in the shell.
	ExitDumpTranscript
)

const (
	seqEnterAltScreen  = "\x1b[?1049h"
	seqExitAltScreen   = "\x1b[?1049l"
	seqBeginSyncOutput = "\x1b[?2026h"
	seqEndSyncOutput   = "\x1b[?2026l"
	seqHideCursor      = "\x1b[?25l"
	seqShowCursor      = "\x1b[?25h"
	seqEnablePaste     = "\x1b[?2004h"
	seqDisablePaste    = "\x1b[?2004l"
	seqEnableFocus     = "\x1b[?1004h"
	seqDisableFocus    = "\x1b[?1004l"
	seqEnableScheme    = "\x1b[?2031h"
	seqDisableScheme   = "\x1b[?2031l"
	seqQueryBgColor    = "\x1b]11;?\x07"
	seqMouseBtnMotion  = "\x1b[?1000h\x1b[?1002h\x1b[?1006h"
	seqMouseAllMotion  = "\x1b[?1000h\x1b[?1002h\x1b[?1003h\x1b[?1006h"
	seqDisableMouse    = "\x1b[?1006l\x1b[?1003l\x1b[?1002l\x1b[?1000l"
)

// renderer abstracts fullscreenRenderer vs inlineRenderer so Engine shares one
// component tree across both modes and can switch at runtime.
type renderer interface {
	mode() Mode
	enter(t term.Terminal, mouseEnabled bool)
	leave(t term.Terminal, dumpLines []string)
	render(t term.Terminal, root Component, overlays []*overlayEntry, ctx RenderContext, opts renderOptions) renderResult
	reset()
}

type renderOptions struct {
	contentChanged bool
	hardwareCursor bool
	clearOnShrink  bool
	rawPreamble    *strings.Builder
	selection      *selectionState
	search         *searchState
}

type renderResult struct {
	frame    *LayoutFrame
	overlays []overlayLayout
}

// sanitizeRenderedLine strips stray CR/LF control bytes from a single rendered
// row so no component can jump the terminal cursor back to column 0 mid-line
// or break inline relative row math.
func sanitizeRenderedLine(line string) string {
	if !strings.ContainsAny(line, "\r\n") {
		return line
	}
	return strings.NewReplacer("\r", "", "\n", "").Replace(line)
}
