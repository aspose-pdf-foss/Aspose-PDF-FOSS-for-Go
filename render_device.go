// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
)

// DefaultDPI is the rendering resolution used when RenderOptions.DPI is unset.
// 150 matches Aspose.PDF for .NET's default Resolution.
const DefaultDPI = 150

// RenderOptions controls page rasterization.
type RenderOptions struct {
	DPI        float64 // dots per inch; 0 → DefaultDPI
	Background *Color  // page backdrop; nil → opaque white
}

func (o RenderOptions) dpi() float64 {
	if o.DPI <= 0 {
		return DefaultDPI
	}
	return o.DPI
}

// intersectRects returns the intersection of two rectangles (degenerate —
// zero or negative extent — when they do not overlap).
func intersectRects(a, b Rectangle) Rectangle {
	return Rectangle{
		LLX: math.Max(a.LLX, b.LLX),
		LLY: math.Max(a.LLY, b.LLY),
		URX: math.Min(a.URX, b.URX),
		URY: math.Min(a.URY, b.URY),
	}
}

// RenderImage rasterizes the page to an *image.RGBA at the requested DPI.
// The rendered region is the CropBox intersected with the MediaBox per ISO
// 32000-1 §7.7.3.3 (a stray CropBox larger than the page would otherwise
// shrink the content into a corner of an oversized canvas). Content the
// renderer does not yet support is skipped rather than erroring, so a page
// always produces an image.
func (p *Page) RenderImage(opts RenderOptions) (image.Image, error) {
	defer p.holdDecoded().release()
	if err := p.doc.ApplyTextChanges(); err != nil {
		return nil, err
	}
	return p.renderImage(opts, false, false, false)
}

// renderBox returns the region RenderImage rasterizes: the CropBox
// intersected with the MediaBox per ISO 32000-1 §7.7.3.3 (a stray CropBox
// larger than the page would otherwise shrink the content into a corner of
// an oversized canvas), falling back to the plain MediaBox when the
// intersection is degenerate.
func (p *Page) renderBox() (Rectangle, error) {
	box, err := p.CropBox()
	if err != nil {
		return Rectangle{}, err
	}
	if mb, mbErr := p.MediaBox(); mbErr == nil {
		if ix := intersectRects(box, mb); ix.URX > ix.LLX && ix.URY > ix.LLY {
			box = ix
		} else {
			box = mb
		}
	}
	return box, nil
}

// renderImage is RenderImage with the HTML exporter's/FlattenTransparency's
// internal switches: suppressText skips glyph painting (text-clip
// accumulation for Tr 4-7 still works), producing the graphics-only
// background the visible-text mode layers real text over; hideFormWidgets
// skips convertible form-field widget appearances (replaced by real HTML
// controls in interactive-forms mode); skipAnnotations skips the whole
// annotation pass (flatten_transparency.go — the replacement raster covers
// page content only). Live in html_export.go / html_export_forms.go /
// flatten_transparency.go.
func (p *Page) renderImage(opts RenderOptions, suppressText, hideFormWidgets, skipAnnotations bool) (image.Image, error) {
	box, err := p.renderBox()
	if err != nil {
		return nil, fmt.Errorf("render: %w", err)
	}
	scale := opts.dpi() / 72.0
	base, w, h := deviceMatrix(box, scale, p.Rotation())
	if err := checkCanvas(w, h, "render"); err != nil {
		return nil, err
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fillBackground(img, opts.Background)

	rd := newRenderer(p, img, w, h, base)
	rd.suppressText = suppressText
	rd.hideFormWidgets = hideFormWidgets
	rd.skipAnnotations = skipAnnotations
	rd.run()
	return img, nil
}

// RenderPNG renders the page and writes it as PNG.
func (p *Page) RenderPNG(w io.Writer, opts RenderOptions) error {
	defer p.holdDecoded().release()
	img, err := p.RenderImage(opts)
	if err != nil {
		return err
	}
	return png.Encode(w, img)
}

// RenderJPEG renders the page and writes it as JPEG. quality is 1..100;
// values outside that range use 90.
func (p *Page) RenderJPEG(w io.Writer, opts RenderOptions, quality int) error {
	defer p.holdDecoded().release()
	img, err := p.RenderImage(opts)
	if err != nil {
		return err
	}
	if quality < 1 || quality > 100 {
		quality = 90
	}
	return jpeg.Encode(w, img, &jpeg.Options{Quality: quality})
}

// RenderGIF renders the page and writes it as GIF (256 colours, quantized).
func (p *Page) RenderGIF(w io.Writer, opts RenderOptions) error {
	defer p.holdDecoded().release()
	img, err := p.RenderImage(opts)
	if err != nil {
		return err
	}
	return gif.Encode(w, img, &gif.Options{NumColors: 256})
}

// RenderImage renders the 1-based page number to an image.
func (d *Document) RenderImage(pageNum int, opts RenderOptions) (image.Image, error) {
	defer d.holdDecoded().release()
	p, err := d.Page(pageNum)
	if err != nil {
		return nil, err
	}
	return p.RenderImage(opts)
}

// Resolution is a rendering resolution in DPI. Mirrors Aspose.PDF for .NET's
// Aspose.Pdf.Devices.Resolution.
type Resolution struct{ DPI float64 }

// NewResolution returns a Resolution of the given DPI.
func NewResolution(dpi float64) Resolution { return Resolution{DPI: dpi} }

func (r Resolution) options() RenderOptions { return RenderOptions{DPI: r.DPI} }

// PngDevice renders a page to PNG at a fixed resolution. Mirrors Aspose.PDF for
// .NET's PngDevice.
type PngDevice struct{ res Resolution }

// NewPngDevice returns a PngDevice for the given resolution.
func NewPngDevice(res Resolution) *PngDevice { return &PngDevice{res: res} }

// Process renders page and writes it to w as PNG.
func (d *PngDevice) Process(page *Page, w io.Writer) error {
	return page.RenderPNG(w, d.res.options())
}

// JpegDevice renders a page to JPEG. Mirrors Aspose.PDF for .NET's JpegDevice.
type JpegDevice struct {
	res     Resolution
	quality int
}

// NewJpegDevice returns a JpegDevice; quality outside 1..100 defaults to 90.
func NewJpegDevice(res Resolution, quality int) *JpegDevice {
	return &JpegDevice{res: res, quality: quality}
}

// Process renders page and writes it to w as JPEG.
func (d *JpegDevice) Process(page *Page, w io.Writer) error {
	return page.RenderJPEG(w, d.res.options(), d.quality)
}

// GifDevice renders a page to GIF. Mirrors Aspose.PDF for .NET's GifDevice.
type GifDevice struct{ res Resolution }

// NewGifDevice returns a GifDevice for the given resolution.
func NewGifDevice(res Resolution) *GifDevice { return &GifDevice{res: res} }

// Process renders page and writes it to w as GIF.
func (d *GifDevice) Process(page *Page, w io.Writer) error {
	return page.RenderGIF(w, d.res.options())
}

// deviceMatrix builds the matrix mapping PDF user space to device pixels
// (origin top-left, Y down) for the given crop box, scale, and page rotation,
// and returns the pixel dimensions.
func deviceMatrix(box Rectangle, s float64, rot RotationAngle) (m [6]float64, w, h int) {
	bw := (box.URX - box.LLX) * s
	bh := (box.URY - box.LLY) * s

	switch normalizeRotation(rot) {
	case Rotate90:
		m = [6]float64{0, s, s, 0, -box.LLY * s, -box.LLX * s}
		w, h = roundPx(bh), roundPx(bw)
	case Rotate180:
		m = [6]float64{-s, 0, 0, s, box.URX * s, -box.LLY * s}
		w, h = roundPx(bw), roundPx(bh)
	case Rotate270:
		m = [6]float64{0, -s, -s, 0, box.URY * s, box.URX * s}
		w, h = roundPx(bh), roundPx(bw)
	default: // Rotate0
		m = [6]float64{s, 0, 0, -s, -box.LLX * s, box.URY * s}
		w, h = roundPx(bw), roundPx(bh)
	}
	return m, w, h
}

// roundPx rounds a pixel size. A size too large for the canvas check comes back
// as one past it, and NaN as 0: converting such a float to int gives whatever
// the platform makes of it, which can wrap to a size that passes.
func roundPx(v float64) int {
	switch {
	case math.IsNaN(v):
		return 0
	case v > float64(maxRenderPixels):
		return maxRenderPixels + 1
	case v < -float64(maxRenderPixels):
		return -maxRenderPixels - 1
	}
	return int(math.Round(v))
}

// maxRenderPixels caps a page canvas: 2^28 pixels, 1 GiB in RGBA. An A0 poster
// at 300 DPI is 139 million pixels; a page large enough to pass this at the
// chosen DPI is not one a viewer shows at that resolution either. A variable
// only so tests can lower it.
var maxRenderPixels = 1 << 28

// checkCanvas refuses a canvas with no area or one over maxRenderPixels,
// before anything is allocated: a page of 56,880 x 104,688 points took 11 GB
// at 50 DPI (pdf-go-yymo), and a larger box would take the process down.
func checkCanvas(w, h int, what string) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%s: degenerate page size %dx%d", what, w, h)
	}
	// Each side first, so the product cannot overflow.
	if w > maxRenderPixels || h > maxRenderPixels || int64(w)*int64(h) > int64(maxRenderPixels) {
		return fmt.Errorf("%s: the page is %dx%d pixels at this resolution, over the limit of %d; render it at a lower DPI", what, w, h, maxRenderPixels)
	}
	return nil
}

func normalizeRotation(r RotationAngle) RotationAngle {
	n := int(r) % 360
	if n < 0 {
		n += 360
	}
	return RotationAngle(n)
}

// fillBackground paints the whole image with bg (opaque white when nil).
func fillBackground(img *image.RGBA, bg *Color) {
	r, g, b := uint8(255), uint8(255), uint8(255)
	if bg != nil {
		r, g, b = colorToRGB8(*bg)
	}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i+0] = r
		img.Pix[i+1] = g
		img.Pix[i+2] = b
		img.Pix[i+3] = 255
	}
}

// applyPt transforms (x,y) by a PDF [a b c d e f] matrix.
func applyPt(m [6]float64, x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

func colorToRGB8(c Color) (uint8, uint8, uint8) {
	return clamp8(c.R), clamp8(c.G), clamp8(c.B)
}

func clamp8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

func cmykToRGB8(c, m, y, k float64) (uint8, uint8, uint8) {
	return adobeCMYKToRGB(c, m, y, k)
}
