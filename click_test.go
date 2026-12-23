package tui

import (
	"strings"
	"testing"

	"github.com/genai-io/tui-go/term"
)

type testFoldCard struct {
	Node
	title    string
	body     []string
	expanded bool
	lastY    int
}

func (c *testFoldCard) Render(ctx RenderContext, width int) []string {
	return c.Cache(ctx, width, func(int) []string {
		out := []string{c.title}
		if c.expanded {
			out = append(out, c.body...)
		} else {
			out = append(out, "  ... collapsed")
		}
		return append(out, "")
	})
}

func (c *testFoldCard) HandleClick(e MouseEvent) bool {
	c.lastY = e.Y
	if c.expanded && e.Y != 0 {
		return false
	}
	if !c.expanded && e.Y >= e.Height-1 {
		return false
	}
	c.expanded = !c.expanded
	c.Changed()
	return true
}

func TestDocumentListClickHandlerPreservesDragSelection(t *testing.T) {
	card1 := &testFoldCard{title: "Card 1", body: []string{"detail 1a", "detail 1b"}}
	card2 := &testFoldCard{title: "Card 2", body: []string{"detail 2a", "detail 2b"}}
	list := NewList(card1, card2)
	sv := Scroll(list).Primary()

	ht := term.NewHeadless(60, 20)
	app := New(Options{Terminal: ht, Mode: ModeFullscreen})
	app.SetRoot(VStack(sv.Fill()))
	app.RenderNow()

	// Single click on Card 2's collapsed preview (row 4) expands ONLY Card 2.
	app.DispatchEvent(MouseEvent{Type: MousePress, Button: MouseLeft, ScreenX: 4, ScreenY: 4})
	app.DispatchEvent(MouseEvent{Type: MouseRelease, Button: MouseLeft, ScreenX: 4, ScreenY: 4})
	app.RenderNow()
	if card1.expanded || !card2.expanded || card2.lastY != 1 {
		t.Fatalf("after click on card2: card1=%v card2=%v lastY=%d", card1.expanded, card2.expanded, card2.lastY)
	}

	// Dragging across Card 2's body selects text and does NOT collapse Card 2.
	app.DispatchEvent(MouseEvent{Type: MousePress, Button: MouseLeft, ScreenX: 0, ScreenY: 4})
	app.DispatchEvent(MouseEvent{Type: MouseDrag, Button: MouseLeft, ScreenX: 9, ScreenY: 4})
	app.DispatchEvent(MouseEvent{Type: MouseRelease, Button: MouseLeft, ScreenX: 9, ScreenY: 4})
	app.RenderNow()
	if !card2.expanded {
		t.Fatal("drag selection must not collapse card2")
	}
	if sel := app.Selection(); !strings.Contains(sel, "detail 2a") {
		t.Fatalf("expected drag selection text, got %q", sel)
	}

	// Quick second click on Card 2's header (row 3) collapses it cleanly (not hijacked by double-click).
	app.DispatchEvent(MouseEvent{Type: MousePress, Button: MouseLeft, ScreenX: 2, ScreenY: 3})
	app.DispatchEvent(MouseEvent{Type: MouseRelease, Button: MouseLeft, ScreenX: 2, ScreenY: 3})
	app.RenderNow()
	if card2.expanded {
		t.Fatal("expected click on card2 header to collapse it")
	}

	// Immediate click again within multiClickWindow expands again cleanly.
	app.DispatchEvent(MouseEvent{Type: MousePress, Button: MouseLeft, ScreenX: 2, ScreenY: 3})
	app.DispatchEvent(MouseEvent{Type: MouseRelease, Button: MouseLeft, ScreenX: 2, ScreenY: 3})
	app.RenderNow()
	if !card2.expanded {
		t.Fatal("expected rapid re-click on card2 header to expand again cleanly")
	}
}

func TestDocumentListClickHandlerWhenScrolled(t *testing.T) {
	cards := make([]*testFoldCard, 6)
	comps := make([]Component, len(cards))
	for i := range cards {
		cards[i] = &testFoldCard{title: "Card", body: []string{"line a", "line b"}}
		comps[i] = cards[i]
	}
	list := NewList(comps...)
	sv := Scroll(list).Primary()

	// Each collapsed card is 3 rows; 6 cards = 18 rows in a 9-row viewport.
	ht := term.NewHeadless(40, 9)
	app := New(Options{Terminal: ht, Mode: ModeFullscreen})
	app.SetRoot(VStack(sv.Fill()))
	app.RenderNow()

	// Scroll down 6 rows: screen row 0 is now card[2] header (doc row 6).
	sv.ScrollTo(6)
	app.RenderNow()

	app.DispatchEvent(MouseEvent{Type: MousePress, Button: MouseLeft, ScreenX: 1, ScreenY: 0})
	app.DispatchEvent(MouseEvent{Type: MouseRelease, Button: MouseLeft, ScreenX: 1, ScreenY: 0})
	app.RenderNow()
	if !cards[2].expanded {
		t.Fatalf("expected scrolled click at screen row 0 to expand cards[2]")
	}
	for i, c := range cards {
		if i != 2 && c.expanded {
			t.Fatalf("unexpected expansion of cards[%d]", i)
		}
	}
}
