package ansi

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"
	"sync/atomic"

	"github.com/charmbracelet/x/ansi/kitty"
)

// ImageProtocol identifies the terminal inline graphics protocol.
type ImageProtocol uint8

const (
	// ImageProtocolNone disables inline graphics and renders text fallbacks.
	ImageProtocolNone ImageProtocol = iota

	// ImageProtocolKitty emits direct Kitty graphics placements (a=T,f=100,C=1)
	// supported by WezTerm, Warp, Konsole, and similar terminals.
	ImageProtocolKitty

	// ImageProtocolKittyPlaceholder uploads virtual Kitty placements (U=1) and
	// renders U+10EEEE cell grids supported by Kitty and Ghostty, allowing native
	// row clipping, overlay compositing, and scrollback preservation.
	ImageProtocolKittyPlaceholder

	// ImageProtocolITerm2 emits OSC 1337 inline images supported by iTerm2.
	ImageProtocolITerm2
)

// String returns the canonical lowercase protocol name.
func (p ImageProtocol) String() string {
	switch p {
	case ImageProtocolKitty:
		return "kitty"
	case ImageProtocolKittyPlaceholder:
		return "kitty-placeholder"
	case ImageProtocolITerm2:
		return "iterm2"
	default:
		return "none"
	}
}

// ParseImageProtocol parses a protocol override string (such as "kitty",
// "kitty-placeholder", "iterm2", or "none").
func ParseImageProtocol(s string) (ImageProtocol, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "none", "off", "0", "false":
		return ImageProtocolNone, true
	case "kitty":
		return ImageProtocolKitty, true
	case "kitty-placeholder", "kitty-unicode", "placeholder":
		return ImageProtocolKittyPlaceholder, true
	case "iterm2", "iterm":
		return ImageProtocolITerm2, true
	default:
		return ImageProtocolNone, false
	}
}

// DetectImageProtocol inspects environment variables via getenv and selects the
// best inline image protocol supported by the current terminal.
func DetectImageProtocol(getenv func(string) string) ImageProtocol {
	if getenv == nil {
		return ImageProtocolNone
	}
	if getenv("NO_COLOR") != "" || strings.EqualFold(getenv("TERM"), "dumb") {
		return ImageProtocolNone
	}
	if override := getenv("TUI_IMAGE_PROTOCOL"); override != "" {
		if proto, ok := ParseImageProtocol(override); ok {
			return proto
		}
	}

	termName := strings.ToLower(getenv("TERM"))
	termProg := strings.ToLower(getenv("TERM_PROGRAM"))

	// Multiplexers break or swallow inline graphics protocols.
	if getenv("TMUX") != "" || getenv("STY") != "" ||
		strings.HasPrefix(termName, "tmux") || strings.HasPrefix(termName, "screen") {
		return ImageProtocolNone
	}

	// Terminals known to support Kitty Unicode placeholders (U=1 + U+10EEEE).
	if getenv("KITTY_WINDOW_ID") != "" || termProg == "kitty" || termName == "xterm-kitty" ||
		termProg == "ghostty" || strings.Contains(termName, "ghostty") || getenv("GHOSTTY_RESOURCES_DIR") != "" {
		return ImageProtocolKittyPlaceholder
	}

	// Terminals supporting standard Kitty graphics placements (C=1).
	if termProg == "herdr" || termProg == "rex" ||
		(termProg == "orca" && strings.EqualFold(getenv("ORCA_IMAGE_PROTOCOL"), "kitty")) ||
		getenv("WEZTERM_PANE") != "" || termProg == "wezterm" ||
		termProg == "warpterminal" || getenv("WARP_SESSION_ID") != "" || getenv("WARP_TERMINAL_SESSION_UUID") != "" {
		return ImageProtocolKitty
	}

	// iTerm2 inline images protocol (OSC 1337).
	if getenv("ITERM_SESSION_ID") != "" || termProg == "iterm.app" || strings.EqualFold(getenv("LC_TERMINAL"), "iterm2") {
		return ImageProtocolITerm2
	}

	return ImageProtocolNone
}

// ImageSize holds pixel dimensions of an image.
type ImageSize struct {
	Width  int
	Height int
}

// CellSize holds estimated terminal cell dimensions in pixels.
type CellSize struct {
	Width  int
	Height int
}

// DefaultCellSize is the standard 1:2 terminal cell pixel aspect ratio (9x18).
var DefaultCellSize = CellSize{Width: 9, Height: 18}

// CellSizeFromPixels derives a normalized cell pixel aspect size from terminal
// cell and pixel dimensions (such as TIOCGWINSZ metrics). Width is normalized
// to DefaultCellSize.Width so FitImageCells sizing remains stable across HiDPI
// scales while preserving cell aspect ratio. Returns false when pixel metrics
// are missing or outside reasonable monospace bounds.
func CellSizeFromPixels(cols, rows, pixelW, pixelH int) (CellSize, bool) {
	if cols <= 0 || rows <= 0 || pixelW <= 0 || pixelH <= 0 {
		return CellSize{}, false
	}
	cellW := float64(pixelW) / float64(cols)
	cellH := float64(pixelH) / float64(rows)
	if cellW <= 0 || cellH <= 0 {
		return CellSize{}, false
	}
	ratio := cellH / cellW
	if ratio < 1.2 || ratio > 3.5 {
		return CellSize{}, false
	}
	baseW := DefaultCellSize.Width
	return CellSize{
		Width:  baseW,
		Height: max(1, int(math.Round(float64(baseW)*ratio))),
	}, true
}

// ImageDimensions extracts pixel dimensions and format ("png", "jpeg", "gif",
// or "webp") from encoded image bytes without decoding full pixel buffers.
func ImageDimensions(data []byte) (ImageSize, string, bool) {
	if len(data) < 8 {
		return ImageSize{}, "", false
	}
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return ImageSize{Width: cfg.Width, Height: cfg.Height}, format, true
	}
	if size, ok := parseWebPDimensions(data); ok {
		return size, "webp", true
	}
	return ImageSize{}, "", false
}

// parseWebPDimensions parses VP8, VP8L, and VP8X WebP RIFF headers without extra dependencies.
func parseWebPDimensions(b []byte) (ImageSize, bool) {
	if len(b) < 30 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return ImageSize{}, false
	}
	chunk := string(b[12:16])
	switch chunk {
	case "VP8 ":
		if len(b) >= 30 && b[23] == 0x9d && b[24] == 0x01 && b[25] == 0x2a {
			w := int(binary.LittleEndian.Uint16(b[26:28]) & 0x3fff)
			h := int(binary.LittleEndian.Uint16(b[28:30]) & 0x3fff)
			if w > 0 && h > 0 {
				return ImageSize{Width: w, Height: h}, true
			}
		}
	case "VP8L":
		if len(b) >= 25 && b[20] == 0x2f {
			bits := binary.LittleEndian.Uint32(b[21:25])
			w := int(bits&0x3fff) + 1
			h := int((bits>>14)&0x3fff) + 1
			if w > 0 && h > 0 {
				return ImageSize{Width: w, Height: h}, true
			}
		}
	case "VP8X":
		if len(b) >= 30 {
			w := int(b[24]) | int(b[25])<<8 | int(b[26])<<16 + 1
			h := int(b[27]) | int(b[28])<<8 | int(b[29])<<16 + 1
			if w > 0 && h > 0 {
				return ImageSize{Width: w, Height: h}, true
			}
		}
	}
	return ImageSize{}, false
}

// FitImageCells computes aspect-ratio-preserving terminal cell dimensions for
// img within (maxCols, maxRows).
func FitImageCells(img ImageSize, maxCols, maxRows int, cell CellSize) (cols, rows int) {
	if maxCols <= 0 || maxRows <= 0 {
		return 0, 0
	}
	if img.Width <= 0 || img.Height <= 0 {
		return min(maxCols, 20), min(maxRows, 10)
	}
	if cell.Width <= 0 || cell.Height <= 0 {
		cell = DefaultCellSize
	}

	// Natural cell size capped at maxCols without upscaling tiny images unnecessarily.
	natCols := int(math.Ceil(float64(img.Width) / float64(cell.Width)))
	cols = min(maxCols, max(1, natCols))
	aspect := float64(img.Height) / float64(img.Width)
	cellAspect := float64(cell.Width) / float64(cell.Height)
	rows = max(1, int(math.Round(float64(cols)*aspect*cellAspect)))

	if rows > maxRows {
		rows = maxRows
		cols = max(1, min(maxCols, int(math.Round(float64(rows)/(aspect*cellAspect)))))
	}
	return cols, rows
}

const (
	kittyChunkSize = 4096
	kittyPrefix    = "\x1b_G"
	iterm2Prefix   = "\x1b]1337;File="
)

var nextImageID atomic.Uint32

// AllocateImageID returns a unique Kitty image ID in [1, 0x00ffffff] (24-bit
// RGB foreground safe for Unicode placeholders and signed 32-bit safe).
func AllocateImageID() uint32 {
	id := nextImageID.Add(1) & 0x00ffffff
	if id == 0 {
		id = nextImageID.Add(1) & 0x00ffffff
	}
	return id
}

// EncodeKittyUpload encodes pngData as a virtual Kitty graphics placement
// (a=T,f=100,t=d,U=1,q=2) ready to be referenced by KittyPlaceholderLines.
func EncodeKittyUpload(imageID uint32, pngData []byte, cols, rows int) string {
	if len(pngData) == 0 || cols <= 0 || rows <= 0 {
		return ""
	}
	header := fmt.Sprintf("a=T,f=100,t=d,U=1,q=2,i=%d,c=%d,r=%d", imageID, cols, rows)
	return encodeKittyChunked(header, pngData)
}

// EncodeKittyDirect encodes pngData as a direct Kitty graphics placement
// (a=T,f=100,q=2,C=1) that draws at the cursor without advancing it.
func EncodeKittyDirect(imageID uint32, pngData []byte, cols, rows int) string {
	if len(pngData) == 0 || cols <= 0 || rows <= 0 {
		return ""
	}
	header := fmt.Sprintf("a=T,f=100,q=2,C=1,i=%d,c=%d,r=%d", imageID, cols, rows)
	return encodeKittyChunked(header, pngData)
}

func encodeKittyChunked(header string, pngData []byte) string {
	encoded := base64.StdEncoding.EncodeToString(pngData)
	if len(encoded) <= kittyChunkSize {
		return "\x1b_G" + header + ";" + encoded + "\x1b\\"
	}
	var b strings.Builder
	b.Grow(len(encoded) + (len(encoded)/kittyChunkSize+1)*32)
	for offset := 0; offset < len(encoded); offset += kittyChunkSize {
		end := min(len(encoded), offset+kittyChunkSize)
		chunk := encoded[offset:end]
		more := 1
		if end >= len(encoded) {
			more = 0
		}
		if offset == 0 {
			fmt.Fprintf(&b, "\x1b_G%s,m=%d;%s\x1b\\", header, more, chunk)
		} else {
			fmt.Fprintf(&b, "\x1b_Gm=%d;%s\x1b\\", more, chunk)
		}
	}
	return b.String()
}

// KittyPlaceholderLines builds the rows of U+10EEEE Unicode placeholder cells
// referencing imageID uploaded via EncodeKittyUpload.
func KittyPlaceholderLines(imageID uint32, cols, rows int) []string {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	r := (imageID >> 16) & 0xff
	g := (imageID >> 8) & 0xff
	bl := imageID & 0xff
	fg := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, bl)
	fgReset := "\x1b[39m"

	lines := make([]string, rows)
	for row := 0; row < rows; row++ {
		var b strings.Builder
		b.WriteString(fg)
		rowDia := kitty.Diacritic(row)
		for col := 0; col < cols; col++ {
			b.WriteRune(kitty.Placeholder)
			b.WriteRune(rowDia)
			b.WriteRune(kitty.Diacritic(col))
		}
		b.WriteString(fgReset)
		lines[row] = b.String()
	}
	return lines
}

// DeleteKittyImage frees a single Kitty image and all of its placements.
func DeleteKittyImage(imageID uint32) string {
	return fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", imageID)
}

// DeleteAllKittyImages frees all Kitty graphics images and placements.
func DeleteAllKittyImages() string {
	return "\x1b_Ga=d,d=A,q=2\x1b\\"
}

// DeleteAllKittyPlacements clears visible Kitty placements while retaining uploaded image data.
func DeleteAllKittyPlacements() string {
	return "\x1b_Ga=d,d=a,q=2\x1b\\"
}

// EncodeITerm2 encodes image bytes as an iTerm2 OSC 1337 inline image sequence.
func EncodeITerm2(data []byte, name string, cols, rows int) string {
	if len(data) == 0 || cols <= 0 || rows <= 0 {
		return ""
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	b.Grow(len(encoded) + 128)
	b.WriteString("\x1b]1337;File=inline=1")
	if name != "" {
		b.WriteString(";name=")
		b.WriteString(base64.StdEncoding.EncodeToString([]byte(name)))
	}
	fmt.Fprintf(&b, ";size=%d;width=%d;height=%d;preserveAspectRatio=1:", len(data), cols, rows)
	b.WriteString(encoded)
	b.WriteByte('\x07')
	return b.String()
}

// IsImageLine reports whether line contains a raw inline graphics sequence
// (direct Kitty APC or iTerm2 OSC 1337) that must not be column-sliced.
func IsImageLine(line string) bool {
	if line == "" {
		return false
	}
	return strings.Contains(line, kittyPrefix) || strings.Contains(line, iterm2Prefix)
}

// StripImageSequences removes direct Kitty APC and iTerm2 OSC 1337 sequences
// (including any preceding iTerm2 cursor-up sequence) from line while preserving text.
func StripImageSequences(line string) string {
	if !IsImageLine(line) {
		return line
	}
	out := stripDelimited(line, kittyPrefix, "\x1b\\")
	out = stripITerm2(out)
	return out
}

func stripDelimited(s, prefix, suffix string) string {
	for {
		start := strings.Index(s, prefix)
		if start < 0 {
			return s
		}
		endRel := strings.Index(s[start+len(prefix):], suffix)
		if endRel < 0 {
			return s[:start]
		}
		end := start + len(prefix) + endRel + len(suffix)
		s = s[:start] + s[end:]
	}
}

func stripITerm2(s string) string {
	for {
		start := strings.Index(s, iterm2Prefix)
		if start < 0 {
			return s
		}
		// Strip optional preceding CSI <n>A cursor-up sequence used by multi-row iTerm2 images.
		cutStart := start
		if cutStart >= 4 && s[cutStart-1] == 'A' {
			i := cutStart - 2
			for i >= 0 && s[i] >= '0' && s[i] <= '9' {
				i--
			}
			if i >= 1 && s[i] == '[' && s[i-1] == '\x1b' {
				cutStart = i - 1
			}
		}
		endRel := strings.IndexByte(s[start+len(iterm2Prefix):], '\x07')
		if endRel < 0 {
			return s[:cutStart]
		}
		end := start + len(iterm2Prefix) + endRel + 1
		s = s[:cutStart] + s[end:]
	}
}
