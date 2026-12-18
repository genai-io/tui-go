package widget_test

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/widget"
)

func samplePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	im.Set(0, 0, color.RGBA{R: 12, G: 180, B: 90, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func sampleJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	im.Set(0, 0, color.RGBA{R: 200, G: 50, B: 30, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, im, nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestImageFallbackAndHyperlink(t *testing.T) {
	im := widget.NewImage(samplePNG(t, 400, 200), widget.ImageOptions{
		Filename: "/tmp/diagram.png",
		Indent:   "  ",
	})
	rows := im.Render(tui.RenderContext{ImageProtocol: ansi.ImageProtocolNone}, 80)
	if len(rows) != 1 {
		t.Fatalf("fallback rows = %d, want 1", len(rows))
	}
	plain := ansi.Strip(rows[0])
	if !strings.Contains(plain, "[image: diagram.png 400×200]") {
		t.Fatalf("unexpected fallback label: %q", plain)
	}
	if !strings.Contains(rows[0], "\x1b]8;;file:///tmp/diagram.png\x07") {
		t.Fatalf("expected OSC 8 file:// hyperlink on fallback: %q", rows[0])
	}
}

func TestImageKittyPlaceholderUploadOnceAndResize(t *testing.T) {
	// JPEG input auto-transcodes to PNG via Go stdlib for Kitty!
	im := widget.NewImage(sampleJPEG(t, 360, 180), widget.ImageOptions{
		Filename: "photo.jpg",
		MIMEType: "image/jpeg",
		Indent:   "  ",
	})

	ht := term.NewHeadless(80, 24)
	proto := ansi.ImageProtocolKittyPlaceholder
	eng := tui.New(tui.Options{
		Terminal:      ht,
		Mode:          tui.ModeFullscreen,
		ImageProtocol: &proto,
	})
	eng.SetRoot(im)
	eng.RenderNow()

	if im.ImageID() == 0 {
		t.Fatalf("expected non-zero Kitty image ID")
	}
	raw1 := ht.RawOutput()
	if !strings.Contains(raw1, "\x1b_Ga=T,f=100,t=d,U=1,q=2") {
		t.Fatalf("expected Kitty virtual placement upload in first frame")
	}
	if !strings.Contains(raw1, "\U0010EEEE") {
		t.Fatalf("expected Kitty Unicode placeholder grid in first frame")
	}

	// Second identical render must NOT re-upload the image payload.
	eng.RequestRender()
	eng.RenderNow()
	if count := strings.Count(ht.RawOutput(), "\x1b_Ga=T,f=100,t=d,U=1,q=2"); count != 1 {
		t.Fatalf("expected upload emitted once, got %d times", count)
	}
}

func TestImageDirectKittyAndITerm2ThroughEngine(t *testing.T) {
	for _, proto := range []ansi.ImageProtocol{ansi.ImageProtocolKitty, ansi.ImageProtocolITerm2} {
		t.Run(proto.String(), func(t *testing.T) {
			im := widget.NewImage(samplePNG(t, 240, 120), widget.ImageOptions{
				Filename: "chart.png",
				Indent:   "  ",
			})
			ht := term.NewHeadless(80, 24)
			p := proto
			eng := tui.New(tui.Options{
				Terminal:      ht,
				Mode:          tui.ModeFullscreen,
				ImageProtocol: &p,
			})
			eng.SetRoot(im)
			eng.RenderNow()

			raw := ht.RawOutput()
			if proto == ansi.ImageProtocolKitty && !strings.Contains(raw, "\x1b_Ga=T,f=100,q=2,C=1") {
				t.Fatalf("expected direct Kitty placement sequence")
			}
			if proto == ansi.ImageProtocolITerm2 && !strings.Contains(raw, "\x1b]1337;File=inline=1") {
				t.Fatalf("expected iTerm2 OSC 1337 sequence")
			}

			// Show an overlay on top of the image and verify it renders cleanly without panic or corruption.
			ov := tui.Box(tui.Text("Modal Dialog")).Border(tui.BorderRounded)
			eng.ShowOverlay(ov, tui.OverlayOptions{Anchor: tui.AnchorCenter, Width: tui.Cells(24)})
			eng.RenderNow()
			if !strings.Contains(strings.Join(ht.ScreenLines(), "\n"), "Modal Dialog") {
				t.Fatalf("expected overlay visible over image")
			}
		})
	}
}

func TestImageAdaptsToViewportCellAspectRatio(t *testing.T) {
	im := widget.NewImage(samplePNG(t, 192, 168), widget.ImageOptions{
		Filename:  "logo.png",
		MaxWidth:  10,
		MaxHeight: 3,
	})
	var upload strings.Builder
	defaultCtx := tui.RenderContext{
		ImageProtocol: ansi.ImageProtocolKittyPlaceholder,
		Viewport:      term.Size{Width: 100, Height: 40, PixelWidth: 900, PixelHeight: 720},
		EmitRaw:       func(seq string) { upload.WriteString(seq) },
	}
	im.Render(defaultCtx, 80)
	if !strings.Contains(upload.String(), ",c=7,r=3") {
		t.Fatalf("1:2 terminal expected c=7,r=3, got %q", upload.String())
	}

	upload.Reset()
	tallCtx := tui.RenderContext{
		ImageProtocol: ansi.ImageProtocolKittyPlaceholder,
		Viewport:      term.Size{Width: 100, Height: 40, PixelWidth: 900, PixelHeight: 840},
		EmitRaw:       func(seq string) { upload.WriteString(seq) },
	}
	im.Render(tallCtx, 80)
	if !strings.Contains(upload.String(), ",c=8,r=3") {
		t.Fatalf("9x21 terminal expected re-upload at c=8,r=3, got %q", upload.String())
	}
}
