package term

import "testing"

func TestInputDecoderKeysMousePasteScheme(t *testing.T) {
	var dec InputDecoder

	// Plain UTF-8 + arrow + Shift+Tab + Kitty Shift+Enter + SGR wheel + Mode 2031 light.
	raw := []byte("你\x1b[A\x1b[Z\x1b[13;2u\x1b[<64;10;5M\x1b[?997;2n\x1b[200~hello\nworld\x1b[201~")
	evs := dec.Feed(raw)
	if len(evs) != 7 {
		t.Fatalf("got %d events: %#v", len(evs), evs)
	}
	if k, ok := evs[0].(KeyEvent); !ok || k.Code != KeyRune || k.Rune != '你' {
		t.Fatalf("ev[0] = %#v", evs[0])
	}
	if k, ok := evs[1].(KeyEvent); !ok || k.Code != KeyUp {
		t.Fatalf("ev[1] = %#v", evs[1])
	}
	if k, ok := evs[2].(KeyEvent); !ok || k.String() != "shift+tab" {
		t.Fatalf("ev[2] = %#v (%v)", evs[2], k.String())
	}
	if k, ok := evs[3].(KeyEvent); !ok || k.String() != "shift+enter" {
		t.Fatalf("ev[3] = %#v (%v)", evs[3], k.String())
	}
	if m, ok := evs[4].(MouseEvent); !ok || m.Type != MouseWheel || m.WheelDelta >= 0 || m.ScreenX != 9 || m.ScreenY != 4 {
		t.Fatalf("ev[4] = %#v", evs[4])
	}
	if cs, ok := evs[5].(ColorSchemeEvent); !ok || cs.Dark {
		t.Fatalf("ev[5] = %#v", evs[5])
	}
	if p, ok := evs[6].(PasteEvent); !ok || p.Text != "hello\nworld" {
		t.Fatalf("ev[6] = %#v", evs[6])
	}

	// OSC 11 background color replies: dark (#111111) and light (#f0f0f0).
	osc := dec.Feed([]byte("\x1b]11;rgb:1111/1111/1111\x07\x1b]11;rgb:f0f0/f0f0/f0f0\x1b\\"))
	if len(osc) != 2 {
		t.Fatalf("expected 2 OSC 11 color scheme events, got %d: %#v", len(osc), osc)
	}
	if cs, ok := osc[0].(ColorSchemeEvent); !ok || !cs.Dark {
		t.Fatalf("osc[0] = %#v, want dark", osc[0])
	}
	if cs, ok := osc[1].(ColorSchemeEvent); !ok || cs.Dark {
		t.Fatalf("osc[1] = %#v, want light", osc[1])
	}

	// Bracketed paste carrying macOS/TTY standalone CR and CRLF normalizes to LF.
	pasted := dec.Feed([]byte("\x1b[200~line1\rline2\r\nline3\x1b[201~"))
	if len(pasted) != 1 {
		t.Fatalf("expected 1 paste event, got %d: %#v", len(pasted), pasted)
	}
	if p, ok := pasted[0].(PasteEvent); !ok || p.Text != "line1\nline2\nline3" {
		t.Fatalf("paste = %#v, want normalized LF", pasted[0])
	}
}
