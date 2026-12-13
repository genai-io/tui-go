package widget

import (
	"strings"
	"testing"

	"github.com/genai-io/tui-go/term"
)

func TestEditorUndoKillRingWordNavAndCompleter(t *testing.T) {
	ed := NewEditor(EditorOptions{
		Completer: func(text string, _, _ int) (Completion, bool) {
			if strings.HasSuffix(text, "/mo") {
				return Completion{Text: "/model", Offset: 3}, true
			}
			return Completion{}, false
		},
	})

	// Type "hello world"
	for _, r := range "hello world" {
		ed.HandleKey(term.KeyEvent{Code: term.KeyRune, Rune: r})
	}
	if got := ed.Text(); got != "hello world" {
		t.Fatalf("text = %q", got)
	}

	// Ctrl+W kills "world", Ctrl+Y yanks it back.
	ed.HandleKey(term.KeyEvent{Code: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	if got := ed.Text(); got != "hello " {
		t.Fatalf("after Ctrl+W = %q, want %q", got, "hello ")
	}
	ed.HandleKey(term.KeyEvent{Code: term.KeyRune, Rune: 'y', Mod: term.ModCtrl})
	if got := ed.Text(); got != "hello world" {
		t.Fatalf("after Ctrl+Y = %q, want %q", got, "hello world")
	}

	// Undo / Redo.
	ed.Undo()
	if got := ed.Text(); got != "hello " {
		t.Fatalf("after Undo = %q, want %q", got, "hello ")
	}
	ed.Redo()
	if got := ed.Text(); got != "hello world" {
		t.Fatalf("after Redo = %q, want %q", got, "hello world")
	}

	// Word navigation: Alt+B jumps before "world", insert "go ".
	ed.HandleKey(term.KeyEvent{Code: term.KeyRune, Rune: 'b', Mod: term.ModAlt})
	for _, r := range "go " {
		ed.HandleKey(term.KeyEvent{Code: term.KeyRune, Rune: r})
	}
	if got := ed.Text(); got != "hello go world" {
		t.Fatalf("after Alt+B insert = %q, want %q", got, "hello go world")
	}

	// Tab completion.
	ed.SetText("/mo")
	ed.HandleKey(term.KeyEvent{Code: term.KeyTab})
	if got := ed.Text(); got != "/model" {
		t.Fatalf("after Tab completion = %q, want %q", got, "/model")
	}
}
