package term

import (
	"bytes"
	"strconv"
	"strings"
	"sync"

	"github.com/genai-io/tui-go/ansi"
)

// Headless is a zero-dependency in-memory virtual terminal for deterministic
// rendering, resize, overlay, alt-screen, scrollback, and cursor tests.
type Headless struct {
	mu       sync.Mutex
	size     Size
	onInput  func([]byte)
	onResize func(Size)

	// Main screen & alt screen buffers.
	mainBuf   []string
	altBuf    []string
	inAlt     bool
	curRow    int
	curCol    int
	curVis    bool
	syncDepth int
	scrollLog []string

	rawWrites bytes.Buffer
	writes    int
}

// NewHeadless creates a virtual terminal with the given initial cell dimensions.
func NewHeadless(width, height int) *Headless {
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}
	h := &Headless{
		size:    Size{Width: width, Height: height},
		mainBuf: make([]string, height),
		altBuf:  make([]string, height),
		curVis:  true,
	}
	return h
}

func (h *Headless) Start(onInput func([]byte), onResize func(Size)) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onInput = onInput
	h.onResize = onResize
	return nil
}

func (h *Headless) Stop() error { return nil }

func (h *Headless) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writes++
	h.rawWrites.Write(p)
	h.apply(string(p))
	return len(p), nil
}

func (h *Headless) Size() Size {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.size
}

func (h *Headless) Multiplexer() bool { return false }

// Resize updates the terminal size and notifies the registered handler.
func (h *Headless) Resize(width, height int) {
	h.mu.Lock()
	h.size = Size{Width: width, Height: height}
	h.mainBuf = resizeBuf(h.mainBuf, height)
	h.altBuf = resizeBuf(h.altBuf, height)
	if h.curRow >= height {
		h.curRow = max(0, height-1)
	}
	cb := h.onResize
	h.mu.Unlock()
	if cb != nil {
		cb(Size{Width: width, Height: height})
	}
}

func resizeBuf(buf []string, height int) []string {
	out := make([]string, height)
	copy(out, buf)
	return out
}

// SendInput injects raw stdin bytes as if typed by the user.
func (h *Headless) SendInput(data []byte) {
	h.mu.Lock()
	cb := h.onInput
	h.mu.Unlock()
	if cb != nil {
		cb(data)
	}
}

// ScreenLines returns the active screen's plain text rows (ANSI stripped, right-trimmed).
func (h *Headless) ScreenLines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	src := h.activeBuf()
	out := make([]string, len(src))
	for i, l := range src {
		out[i] = strings.TrimRight(ansi.Strip(l), " ")
	}
	return out
}

// RawScreenLines returns the active screen's rows with ANSI sequences preserved.
func (h *Headless) RawScreenLines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	src := h.activeBuf()
	out := make([]string, len(src))
	copy(out, src)
	return out
}

// Fullscreen reports whether the terminal is currently in alternate screen mode (?1049h).
func (h *Headless) Fullscreen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inAlt
}

// SyncBalanced reports whether every DEC 2026 begin had a matching end.
func (h *Headless) SyncBalanced() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.syncDepth == 0
}

// Cursor returns the terminal's current hardware cursor (row, col) and visibility.
func (h *Headless) Cursor() (row, col int, visible bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.curRow, h.curCol, h.curVis
}

// WriteCount returns how many Write calls the engine emitted.
func (h *Headless) WriteCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.writes
}

// RawOutput returns every raw byte written to the virtual terminal.
func (h *Headless) RawOutput() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.rawWrites.String()
}

func (h *Headless) activeBuf() []string {
	if h.inAlt {
		return h.altBuf
	}
	return h.mainBuf
}

func (h *Headless) setActiveBuf(b []string) {
	if h.inAlt {
		h.altBuf = b
	} else {
		h.mainBuf = b
	}
}

func (h *Headless) apply(s string) {
	i := 0
	for i < len(s) {
		switch s[i] {
		case '\x1b':
			if i+1 >= len(s) {
				return
			}
			switch s[i+1] {
			case '[':
				// CSI sequence.
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j >= len(s) {
					return
				}
				params := s[i+2 : j]
				final := s[j]
				h.applyCSI(params, final, s[i:j+1])
				i = j + 1
			case ']':
				// OSC sequence (terminated by BEL or ST).
				j := i + 2
				for j < len(s) {
					if s[j] == '\x07' {
						j++
						break
					}
					if s[j] == '\x1b' && j+1 < len(s) && s[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				h.appendRawText(s[i:j])
				i = j
			default:
				i += 2
			}
		case '\r':
			h.curCol = 0
			i++
		case '\n':
			h.curRow++
			if h.curRow >= h.size.Height {
				buf := h.activeBuf()
				if !h.inAlt && len(buf) > 0 {
					h.scrollLog = append(h.scrollLog, buf[0])
				}
				copy(buf, buf[1:])
				buf[len(buf)-1] = ""
				h.curRow = h.size.Height - 1
			}
			i++
		default:
			// Scan text chunk until next control byte.
			j := i + 1
			for j < len(s) && s[j] != '\x1b' && s[j] != '\r' && s[j] != '\n' {
				j++
			}
			chunk := s[i:j]
			h.appendRawText(chunk)
			h.curCol += ansi.Width(chunk)
			i = j
		}
	}
}

func (h *Headless) appendRawText(text string) {
	buf := h.activeBuf()
	if h.curRow < 0 || h.curRow >= len(buf) {
		return
	}
	cur := buf[h.curRow]
	if h.curCol == 0 {
		// Overwrite from column 0, keeping any surviving tail beyond the new text.
		tw := ansi.Width(text)
		cw := ansi.Width(cur)
		if tw >= cw {
			buf[h.curRow] = text
		} else {
			buf[h.curRow] = text + ansi.Slice(cur, tw, cw)
		}
		return
	}
	tw := ansi.Width(text)
	if tw == 0 {
		buf[h.curRow] = cur + text
		return
	}
	buf[h.curRow] = ansi.Composite(cur, text, h.curCol, tw, max(h.size.Width, h.curCol+tw))
}

func (h *Headless) applyCSI(params string, final byte, full string) {
	switch final {
	case 'm':
		// SGR attribute: keep inline with the current row text.
		h.appendRawText(full)
	case 'H', 'f':
		row, col := 1, 1
		if params != "" {
			rStr, cStr, hasCol := strings.Cut(params, ";")
			if v, err := strconv.Atoi(rStr); err == nil && v > 0 {
				row = v
			}
			if hasCol {
				if v, err := strconv.Atoi(cStr); err == nil && v > 0 {
					col = v
				}
			}
		}
		h.curRow = clamp(row-1, 0, max(0, h.size.Height-1))
		h.curCol = clamp(col-1, 0, max(0, h.size.Width-1))
	case 'A':
		n := parseCSIArg(params, 1)
		h.curRow = max(0, h.curRow-n)
	case 'B':
		n := parseCSIArg(params, 1)
		h.curRow = min(max(0, h.size.Height-1), h.curRow+n)
	case 'K':
		buf := h.activeBuf()
		if h.curRow >= 0 && h.curRow < len(buf) {
			switch params {
			case "2":
				buf[h.curRow] = ""
			case "", "0":
				buf[h.curRow] = ansi.Slice(buf[h.curRow], 0, h.curCol)
			}
		}
	case 'J':
		switch params {
		case "2":
			h.setActiveBuf(make([]string, h.size.Height))
		case "3":
			h.scrollLog = nil
		}
	case 'h':
		switch params {
		case "?1049":
			h.inAlt = true
			h.altBuf = make([]string, h.size.Height)
			h.curRow, h.curCol = 0, 0
		case "?25":
			h.curVis = true
		case "?2026":
			h.syncDepth++
		}
	case 'l':
		switch params {
		case "?1049":
			h.inAlt = false
		case "?25":
			h.curVis = false
		case "?2026":
			h.syncDepth--
		}
	}
}

func parseCSIArg(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
