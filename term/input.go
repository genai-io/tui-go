package term

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	pasteStartSeq = []byte("\x1b[200~")
	pasteEndSeq   = []byte("\x1b[201~")
)

// InputDecoder incrementally parses raw terminal stdin bytes into structured Events.
type InputDecoder struct {
	buf      []byte
	inPaste  bool
	pasteBuf bytes.Buffer
}

// Feed appends raw terminal bytes and returns all complete Events parsed so far.
func (d *InputDecoder) Feed(data []byte) []Event {
	if len(data) == 0 {
		return nil
	}
	d.buf = append(d.buf, data...)
	var events []Event

	for len(d.buf) > 0 {
		if d.inPaste {
			idx := bytes.Index(d.buf, pasteEndSeq)
			if idx < 0 {
				// Keep a small tail in case pasteEndSeq straddles reads.
				keep := min(len(d.buf), len(pasteEndSeq)-1)
				if cut := len(d.buf) - keep; cut > 0 {
					d.pasteBuf.Write(d.buf[:cut])
					d.buf = append(d.buf[:0], d.buf[cut:]...)
				}
				break
			}
			d.pasteBuf.Write(d.buf[:idx])
			d.buf = append(d.buf[:0], d.buf[idx+len(pasteEndSeq):]...)
			d.inPaste = false
			events = append(events, PasteEvent{Text: normalizePasteNewlines(d.pasteBuf.String())})
			d.pasteBuf.Reset()
			continue
		}

		if bytes.HasPrefix(d.buf, pasteStartSeq) {
			d.inPaste = true
			d.pasteBuf.Reset()
			d.buf = append(d.buf[:0], d.buf[len(pasteStartSeq):]...)
			continue
		}

		ev, consumed, needMore := parseOne(d.buf)
		if needMore {
			break
		}
		if consumed <= 0 {
			consumed = 1
		}
		d.buf = append(d.buf[:0], d.buf[consumed:]...)
		if ev != nil {
			events = append(events, ev)
		}
	}
	return events
}

// normalizePasteNewlines converts CRLF and standalone CR (commonly emitted by
// macOS terminals such as iTerm2, Ghostty, and Orca during bracketed paste)
// into LF so downstream editors never ingest literal carriage returns.
func normalizePasteNewlines(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)
}

// Flush emits a pending lone ESC byte when no follow-up bytes arrive.
func (d *InputDecoder) Flush() []Event {
	if len(d.buf) == 1 && d.buf[0] == 0x1b {
		d.buf = d.buf[:0]
		return []Event{KeyEvent{Code: KeyEscape}}
	}
	return nil
}

func parseOne(b []byte) (ev Event, consumed int, needMore bool) {
	if len(b) == 0 {
		return nil, 0, true
	}
	c := b[0]

	// Escape sequences.
	if c == 0x1b {
		if len(b) == 1 {
			// Single ESC: in interactive terminals, lone ESC arrives as a single read.
			return KeyEvent{Code: KeyEscape}, 1, false
		}
		switch b[1] {
		case '[':
			return parseCSI(b)
		case 'O':
			return parseSS3(b)
		case ']':
			// OSC reply: detect OSC 11 background color, skip other OSCs cleanly.
			return parseOSC(b)
		default:
			// Alt + key
			inner, n, more := parseOne(b[1:])
			if more {
				return nil, 0, true
			}
			if ke, ok := inner.(KeyEvent); ok {
				ke.Mod |= ModAlt
				return ke, 1 + n, false
			}
			return inner, 1 + n, false
		}
	}

	// Control characters.
	switch c {
	case '\r', '\n':
		return KeyEvent{Code: KeyEnter}, 1, false
	case '\t':
		return KeyEvent{Code: KeyTab}, 1, false
	case 0x7f, 0x08:
		return KeyEvent{Code: KeyBackspace}, 1, false
	}
	if c < 0x20 {
		// Ctrl+A .. Ctrl+Z (0x01 .. 0x1a), Ctrl+Space (0x00).
		if c == 0x00 {
			return KeyEvent{Code: KeyRune, Rune: ' ', Mod: ModCtrl}, 1, false
		}
		return KeyEvent{Code: KeyRune, Rune: rune('a' + c - 1), Mod: ModCtrl}, 1, false
	}

	// UTF-8 rune.
	if !utf8.FullRune(b) {
		if len(b) < utf8.UTFMax {
			return nil, 0, true
		}
		return nil, 1, false
	}
	r, size := utf8.DecodeRune(b)
	return KeyEvent{Code: KeyRune, Rune: r}, size, false
}

func parseSS3(b []byte) (Event, int, bool) {
	if len(b) < 3 {
		return nil, 0, true
	}
	switch b[2] {
	case 'A':
		return KeyEvent{Code: KeyUp}, 3, false
	case 'B':
		return KeyEvent{Code: KeyDown}, 3, false
	case 'C':
		return KeyEvent{Code: KeyRight}, 3, false
	case 'D':
		return KeyEvent{Code: KeyLeft}, 3, false
	case 'H':
		return KeyEvent{Code: KeyHome}, 3, false
	case 'F':
		return KeyEvent{Code: KeyEnd}, 3, false
	case 'P':
		return KeyEvent{Code: KeyF1}, 3, false
	case 'Q':
		return KeyEvent{Code: KeyF2}, 3, false
	case 'R':
		return KeyEvent{Code: KeyF3}, 3, false
	case 'S':
		return KeyEvent{Code: KeyF4}, 3, false
	default:
		return nil, 3, false
	}
}

func parseCSI(b []byte) (Event, int, bool) {
	// Find CSI final byte in 0x40..0x7e.
	end := -1
	for i := 2; i < len(b); i++ {
		if b[i] >= 0x40 && b[i] <= 0x7e {
			end = i
			break
		}
		if i > 64 {
			return nil, i, false
		}
	}
	if end < 0 {
		return nil, 0, true
	}

	params := string(b[2:end])
	final := b[end]
	consumed := end + 1

	// Focus reporting: CSI I / CSI O.
	if params == "" && final == 'I' {
		return FocusEvent{Focused: true}, consumed, false
	}
	if params == "" && final == 'O' {
		return FocusEvent{Focused: false}, consumed, false
	}

	// Mode 2031 terminal color scheme notification: CSI ? 997 ; 1 n (dark) / 2 n (light).
	if final == 'n' && strings.HasPrefix(params, "?997;") {
		mode := strings.TrimPrefix(params, "?997;")
		return ColorSchemeEvent{Dark: mode == "1"}, consumed, false
	}

	// SGR Mouse: CSI < Cb ; Cx ; Cy M / m
	if strings.HasPrefix(params, "<") && (final == 'M' || final == 'm') {
		return parseSGRMouse(params[1:], final == 'M'), consumed, false
	}

	// Kitty keyboard protocol: CSI codepoint ; modifiers u
	if final == 'u' {
		return parseKittyKey(params), consumed, false
	}

	// Standard CSI keys with optional ";mod".
	mod := parseCSIMod(params)
	switch final {
	case 'A':
		return KeyEvent{Code: KeyUp, Mod: mod}, consumed, false
	case 'B':
		return KeyEvent{Code: KeyDown, Mod: mod}, consumed, false
	case 'C':
		return KeyEvent{Code: KeyRight, Mod: mod}, consumed, false
	case 'D':
		return KeyEvent{Code: KeyLeft, Mod: mod}, consumed, false
	case 'H':
		return KeyEvent{Code: KeyHome, Mod: mod}, consumed, false
	case 'F':
		return KeyEvent{Code: KeyEnd, Mod: mod}, consumed, false
	case 'Z':
		return KeyEvent{Code: KeyTab, Mod: mod | ModShift}, consumed, false
	case '~':
		codeStr, _, _ := strings.Cut(params, ";")
		code, _ := strconv.Atoi(codeStr)
		switch code {
		case 1, 7:
			return KeyEvent{Code: KeyHome, Mod: mod}, consumed, false
		case 2:
			return KeyEvent{Code: KeyInsert, Mod: mod}, consumed, false
		case 3:
			return KeyEvent{Code: KeyDelete, Mod: mod}, consumed, false
		case 4, 8:
			return KeyEvent{Code: KeyEnd, Mod: mod}, consumed, false
		case 5:
			return KeyEvent{Code: KeyPgUp, Mod: mod}, consumed, false
		case 6:
			return KeyEvent{Code: KeyPgDown, Mod: mod}, consumed, false
		}
	}
	return nil, consumed, false
}

func parseCSIMod(params string) Modifiers {
	_, modPart, ok := strings.Cut(params, ";")
	if !ok {
		return 0
	}
	modPart, _, _ = strings.Cut(modPart, ":")
	n, err := strconv.Atoi(modPart)
	if err != nil || n <= 1 {
		return 0
	}
	bits := n - 1
	var m Modifiers
	if bits&1 != 0 {
		m |= ModShift
	}
	if bits&2 != 0 {
		m |= ModAlt
	}
	if bits&4 != 0 {
		m |= ModCtrl
	}
	return m
}

func parseKittyKey(params string) Event {
	parts := strings.Split(params, ";")
	cpStr, _, _ := strings.Cut(parts[0], ":")
	cp, err := strconv.Atoi(cpStr)
	if err != nil {
		return nil
	}
	var mod Modifiers
	if len(parts) >= 2 {
		// Filter out key release events (event type 3 in "mod:3").
		modStr, evType, hasEv := strings.Cut(parts[1], ":")
		if hasEv && evType == "3" {
			return nil
		}
		if n, err := strconv.Atoi(modStr); err == nil && n > 1 {
			bits := n - 1
			if bits&1 != 0 {
				mod |= ModShift
			}
			if bits&2 != 0 {
				mod |= ModAlt
			}
			if bits&4 != 0 {
				mod |= ModCtrl
			}
		}
	}
	switch cp {
	case 13:
		return KeyEvent{Code: KeyEnter, Mod: mod}
	case 9:
		return KeyEvent{Code: KeyTab, Mod: mod}
	case 27:
		return KeyEvent{Code: KeyEscape, Mod: mod}
	case 127:
		return KeyEvent{Code: KeyBackspace, Mod: mod}
	default:
		if cp >= 32 {
			return KeyEvent{Code: KeyRune, Rune: rune(cp), Mod: mod}
		}
	}
	return nil
}

func parseSGRMouse(params string, pressed bool) Event {
	parts := strings.Split(params, ";")
	if len(parts) != 3 {
		return nil
	}
	cb, err1 := strconv.Atoi(parts[0])
	cx, err2 := strconv.Atoi(parts[1])
	cy, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil
	}

	var mod Modifiers
	if cb&4 != 0 {
		mod |= ModShift
	}
	if cb&8 != 0 {
		mod |= ModAlt
	}
	if cb&16 != 0 {
		mod |= ModCtrl
	}

	ev := MouseEvent{
		ScreenX: max(0, cx-1),
		ScreenY: max(0, cy-1),
		X:       max(0, cx-1),
		Y:       max(0, cy-1),
		Mod:     mod,
	}

	if cb&64 != 0 {
		ev.Type = MouseWheel
		if cb&1 == 0 {
			ev.WheelDelta = -3
		} else {
			ev.WheelDelta = 3
		}
		return ev
	}

	btnBits := cb & 3
	switch btnBits {
	case 0:
		ev.Button = MouseLeft
	case 1:
		ev.Button = MouseMiddle
	case 2:
		ev.Button = MouseRight
	default:
		ev.Button = MouseNone
	}

	if cb&32 != 0 {
		if ev.Button == MouseNone {
			ev.Type = MouseMove
		} else {
			ev.Type = MouseDrag
		}
		return ev
	}
	if pressed {
		ev.Type = MousePress
	} else {
		ev.Type = MouseRelease
	}
	return ev
}

func parseOSC(b []byte) (Event, int, bool) {
	bodyEnd := -1
	consumed := 0
	for i := 2; i < len(b); i++ {
		if b[i] == 0x07 {
			bodyEnd = i
			consumed = i + 1
			break
		}
		if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
			bodyEnd = i
			consumed = i + 2
			break
		}
		if i > 256 {
			return nil, i, false
		}
	}
	if bodyEnd < 0 {
		return nil, 0, true
	}
	// OSC 11 background color reply: "11;rgb:RRRR/GGGG/BBBB"
	body := string(b[2:bodyEnd])
	if rgbPart, ok := strings.CutPrefix(body, "11;rgb:"); ok {
		parts := strings.Split(rgbPart, "/")
		if len(parts) == 3 {
			r, err1 := parseOSCHexComponent(parts[0])
			g, err2 := parseOSCHexComponent(parts[1])
			bl, err3 := parseOSCHexComponent(parts[2])
			if err1 == nil && err2 == nil && err3 == nil {
				// Perceived luminance (Rec. 709): < 0.5 indicates dark background.
				lum := 0.2126*r + 0.7152*g + 0.0722*bl
				return ColorSchemeEvent{Dark: lum < 0.5}, consumed, false
			}
		}
	}
	return nil, consumed, false
}

func parseOSCHexComponent(s string) (float64, error) {
	if len(s) == 0 || len(s) > 4 {
		return 0, strconv.ErrSyntax
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, err
	}
	maxVal := float64((uint64(1) << (4 * len(s))) - 1)
	return float64(v) / maxVal, nil
}
