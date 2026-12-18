package widget

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
)

const (
	defaultMaxImageCols = 60
	defaultMaxImageRows = 16
)

// ImageOptions configures a native terminal Image component.
type ImageOptions struct {
	Filename  string        // optional file path or display name (absolute paths get OSC 8 file:// links on fallback)
	MIMEType  string        // optional MIME type hint (e.g. "image/png", "image/jpeg", "image/webp")
	Indent    string        // optional left gutter prefix prepended to each rendered row
	MaxWidth  int           // maximum width in terminal columns (default 60)
	MaxHeight int           // maximum height in terminal rows (default 16)
	CellSize  ansi.CellSize // optional fixed cell pixel dimensions (zero adapts to RenderContext.CellSizeOrDefault)
	// Transcoder optionally converts or downscales raw image bytes to PNG for
	// Kitty protocols (useful for formats outside Go's stdlib such as WebP, or
	// high-quality Retina downscaling). When nil, PNG/JPEG/GIF are handled
	// automatically with the standard library.
	Transcoder func(data []byte, mime string) ([]byte, error)
}

// Image renders an inline terminal image using the active protocol from
// tui.RenderContext (Kitty Unicode placeholders, direct Kitty placements, or
// iTerm2 OSC 1337), gracefully falling back to a concise text summary with an
// OSC 8 file:// hyperlink on terminals without graphics support.
type Image struct {
	tui.Node
	raw  []byte
	opts ImageOptions

	dims         ansi.ImageSize
	format       string
	hasDims      bool
	imageID      uint32
	pngData      []byte
	pngAttempted bool

	lastProto    ansi.ImageProtocol
	lastCellSize ansi.CellSize
	uploadedCols int
	uploadedRows int
}

// NewImage creates an inline terminal Image component from encoded image bytes.
func NewImage(data []byte, opts ImageOptions) *Image {
	if opts.MaxWidth <= 0 {
		opts.MaxWidth = defaultMaxImageCols
	}
	if opts.MaxHeight <= 0 {
		opts.MaxHeight = defaultMaxImageRows
	}
	dims, format, ok := ansi.ImageDimensions(data)
	return &Image{
		raw:     data,
		opts:    opts,
		dims:    dims,
		format:  format,
		hasDims: ok,
	}
}

// ImageID returns the allocated Kitty graphics image ID, or 0 if none was allocated.
func (img *Image) ImageID() uint32 { return img.imageID }

// Dimensions returns the parsed pixel size of the image and whether parsing succeeded.
func (img *Image) Dimensions() (ansi.ImageSize, bool) { return img.dims, img.hasDims }

// Invalidate clears cached lines and forces re-upload on the next Kitty render.
func (img *Image) Invalidate() {
	img.uploadedCols = 0
	img.uploadedRows = 0
	img.Node.Invalidate()
}

func (img *Image) effectiveCellSize(ctx tui.RenderContext) ansi.CellSize {
	if img.opts.CellSize.Width > 0 && img.opts.CellSize.Height > 0 {
		return img.opts.CellSize
	}
	return ctx.CellSizeOrDefault()
}

func (img *Image) Render(ctx tui.RenderContext, width int) []string {
	cell := img.effectiveCellSize(ctx)
	if ctx.ImageProtocol != img.lastProto || cell != img.lastCellSize {
		img.lastProto = ctx.ImageProtocol
		img.lastCellSize = cell
		img.Invalidate()
	}
	return img.Cache(ctx, width, func(cols int) []string {
		return img.renderRows(ctx, cols, cell)
	})
}

func (img *Image) renderRows(ctx tui.RenderContext, width int, cell ansi.CellSize) []string {
	indentW := ansi.Width(img.opts.Indent)
	availW := max(1, width-indentW)
	maxCols := min(availW, img.opts.MaxWidth)

	if len(img.raw) == 0 || ctx.ImageProtocol == ansi.ImageProtocolNone || maxCols < 4 {
		return img.fallbackRows(ctx, width)
	}

	cols, rows := ansi.FitImageCells(img.dims, maxCols, img.opts.MaxHeight, cell)
	if cols <= 0 || rows <= 0 {
		return img.fallbackRows(ctx, width)
	}

	switch ctx.ImageProtocol {
	case ansi.ImageProtocolKittyPlaceholder:
		pngBytes := img.ensurePNG()
		if len(pngBytes) == 0 {
			return img.fallbackRows(ctx, width)
		}
		if img.imageID == 0 {
			img.imageID = ansi.AllocateImageID()
		}
		upload := ""
		if img.uploadedCols != cols || img.uploadedRows != rows {
			upload = ansi.EncodeKittyUpload(img.imageID, pngBytes, cols, rows)
			if ctx.EmitRaw != nil {
				ctx.EmitRaw(upload)
				upload = ""
			}
			img.uploadedCols = cols
			img.uploadedRows = rows
		}
		grid := ansi.KittyPlaceholderLines(img.imageID, cols, rows)
		out := make([]string, len(grid))
		for i, line := range grid {
			if i == 0 && upload != "" {
				out[i] = upload + img.opts.Indent + line
			} else {
				out[i] = img.opts.Indent + line
			}
		}
		return out

	case ansi.ImageProtocolKitty:
		pngBytes := img.ensurePNG()
		if len(pngBytes) == 0 {
			return img.fallbackRows(ctx, width)
		}
		if img.imageID == 0 {
			img.imageID = ansi.AllocateImageID()
		}
		seq := ansi.EncodeKittyDirect(img.imageID, pngBytes, cols, rows)
		out := make([]string, rows)
		out[0] = img.opts.Indent + seq
		return out

	case ansi.ImageProtocolITerm2:
		name := filepath.Base(img.opts.Filename)
		if name == "." || name == "/" {
			name = ""
		}
		seq := ansi.EncodeITerm2(img.raw, name, cols, rows)
		out := make([]string, rows)
		moveUp := ""
		if rows > 1 {
			moveUp = fmt.Sprintf("\x1b[%dA", rows-1)
		}
		out[rows-1] = moveUp + img.opts.Indent + seq
		return out
	}

	return img.fallbackRows(ctx, width)
}

func (img *Image) ensurePNG() []byte {
	if img.pngAttempted {
		return img.pngData
	}
	img.pngAttempted = true
	if img.opts.Transcoder != nil {
		if converted, err := img.opts.Transcoder(img.raw, img.opts.MIMEType); err == nil && len(converted) > 0 {
			img.pngData = converted
			if sz, _, ok := ansi.ImageDimensions(converted); ok {
				img.dims = sz
				img.hasDims = true
			}
			return img.pngData
		}
	}
	if img.format == "png" || strings.EqualFold(img.opts.MIMEType, "image/png") {
		img.pngData = img.raw
		return img.pngData
	}
	decoded, _, err := image.Decode(bytes.NewReader(img.raw))
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, decoded); err != nil {
		return nil
	}
	img.pngData = buf.Bytes()
	b := decoded.Bounds()
	img.dims = ansi.ImageSize{Width: b.Dx(), Height: b.Dy()}
	img.hasDims = b.Dx() > 0 && b.Dy() > 0
	return img.pngData
}

func (img *Image) fallbackRows(ctx tui.RenderContext, width int) []string {
	th := ctx.ThemeOrDefault()
	label := img.fallbackLabel()
	if img.opts.Filename != "" && filepath.IsAbs(img.opts.Filename) {
		u := url.URL{Scheme: "file", Path: img.opts.Filename}
		label = ansi.Hyperlink(label, u.String())
	}
	line := img.opts.Indent + th.Fg(th.Muted, label)
	return []string{ansi.Truncate(line, max(1, width), "…")}
}

func (img *Image) fallbackLabel() string {
	var parts []string
	if name := strings.TrimSpace(img.opts.Filename); name != "" {
		parts = append(parts, filepath.Base(name))
	} else if img.format != "" {
		parts = append(parts, img.format)
	} else if img.opts.MIMEType != "" {
		parts = append(parts, img.opts.MIMEType)
	}
	if img.hasDims {
		parts = append(parts, fmt.Sprintf("%d×%d", img.dims.Width, img.dims.Height))
	}
	if len(parts) == 0 {
		return "[image]"
	}
	return "[image: " + strings.Join(parts, " ") + "]"
}
