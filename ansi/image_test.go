package ansi

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestDetectImageProtocol(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	tests := []struct {
		name string
		env  map[string]string
		want ImageProtocol
	}{
		{"kitty window", map[string]string{"KITTY_WINDOW_ID": "1"}, ImageProtocolKittyPlaceholder},
		{"ghostty", map[string]string{"TERM_PROGRAM": "ghostty"}, ImageProtocolKittyPlaceholder},
		{"wezterm", map[string]string{"TERM_PROGRAM": "WezTerm"}, ImageProtocolKitty},
		{"warp", map[string]string{"TERM_PROGRAM": "WarpTerminal"}, ImageProtocolKitty},
		{"iterm2", map[string]string{"TERM_PROGRAM": "iTerm.app"}, ImageProtocolITerm2},
		{"tmux blocks kitty", map[string]string{"KITTY_WINDOW_ID": "1", "TMUX": "/tmp/tmux-1"}, ImageProtocolNone},
		{"no_color disables", map[string]string{"KITTY_WINDOW_ID": "1", "NO_COLOR": "1"}, ImageProtocolNone},
		{"override wins", map[string]string{"TUI_IMAGE_PROTOCOL": "iterm2"}, ImageProtocolITerm2},
		{"unknown terminal", map[string]string{"TERM": "xterm-256color"}, ImageProtocolNone},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectImageProtocol(env(tc.env)); got != tc.want {
				t.Fatalf("DetectImageProtocol() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestImageDimensionsPNGAndWebP(t *testing.T) {
	pngBytes := makeTestPNG(t, 320, 160)
	sz, format, ok := ImageDimensions(pngBytes)
	if !ok || format != "png" || sz.Width != 320 || sz.Height != 160 {
		t.Fatalf("ImageDimensions(png) = (%+v, %q, %v)", sz, format, ok)
	}

	// Minimal VP8X WebP header: 640x480 (stored as width-1, height-1 in 24-bit LE).
	webp := make([]byte, 30)
	copy(webp[0:4], "RIFF")
	copy(webp[8:12], "WEBP")
	copy(webp[12:16], "VP8X")
	wMinus1 := uint32(639)
	hMinus1 := uint32(479)
	webp[24] = byte(wMinus1)
	webp[25] = byte(wMinus1 >> 8)
	webp[26] = byte(wMinus1 >> 16)
	webp[27] = byte(hMinus1)
	webp[28] = byte(hMinus1 >> 8)
	webp[29] = byte(hMinus1 >> 16)
	_ = binary.LittleEndian

	sz, format, ok = ImageDimensions(webp)
	if !ok || format != "webp" || sz.Width != 640 || sz.Height != 480 {
		t.Fatalf("ImageDimensions(webp) = (%+v, %q, %v)", sz, format, ok)
	}
}

func TestKittyAndITerm2EncodingAndStrip(t *testing.T) {
	pngBytes := makeTestPNG(t, 120, 60)
	upload := EncodeKittyUpload(42, pngBytes, 14, 4)
	if !strings.HasPrefix(upload, "\x1b_Ga=T,f=100,t=d,U=1,q=2,i=42,c=14,r=4") || !strings.HasSuffix(upload, "\x1b\\") {
		t.Fatalf("unexpected Kitty upload: %q", upload)
	}
	grid := KittyPlaceholderLines(42, 14, 4)
	if len(grid) != 4 {
		t.Fatalf("len(grid) = %d, want 4", len(grid))
	}
	if Width(grid[0]) != 14 {
		t.Fatalf("Width(grid[0]) = %d, want 14", Width(grid[0]))
	}
	if IsImageLine(grid[0]) {
		t.Fatalf("placeholder rows should behave as ordinary cell lines, not raw image lines")
	}

	direct := "  " + EncodeKittyDirect(7, pngBytes, 10, 3)
	if !IsImageLine(direct) {
		t.Fatalf("expected IsImageLine true for direct Kitty placement")
	}
	if got := StripImageSequences(direct); got != "  " {
		t.Fatalf("StripImageSequences(direct) = %q, want %q", got, "  ")
	}

	it2 := "\x1b[3A" + EncodeITerm2(pngBytes, "shot.png", 10, 4)
	if !IsImageLine(it2) {
		t.Fatalf("expected IsImageLine true for iTerm2 sequence")
	}
	if got := StripImageSequences(it2); got != "" {
		t.Fatalf("StripImageSequences(it2) = %q, want empty", got)
	}
}

func TestCellSizeFromPixels(t *testing.T) {
	if _, ok := CellSizeFromPixels(80, 24, 0, 0); ok {
		t.Fatalf("zero pixel dimensions must return false")
	}
	if _, ok := CellSizeFromPixels(80, 24, 800, 240); ok {
		t.Fatalf("ratio 1.0 outside monospace bounds must return false")
	}
	if _, ok := CellSizeFromPixels(80, 24, 400, 600); ok {
		t.Fatalf("ratio 5.0 outside monospace bounds must return false")
	}
	standard, ok := CellSizeFromPixels(100, 40, 1800, 1440)
	if !ok || standard != DefaultCellSize {
		t.Fatalf("standard 1:2 HiDPI terminal = (%+v, %v), want (%+v, true)", standard, ok, DefaultCellSize)
	}
	tall, ok := CellSizeFromPixels(100, 40, 900, 840)
	if !ok || tall.Width != 9 || tall.Height != 21 {
		t.Fatalf("9x21 terminal = (%+v, %v), want ({9 21}, true)", tall, ok)
	}
}
