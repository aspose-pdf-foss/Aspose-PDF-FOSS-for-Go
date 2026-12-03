// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"image"
	"testing"
)

// renderCounting renders p at 72 DPI and reports how many images the render
// decoded.
func renderCounting(t *testing.T, p *Page) (*image.RGBA, int) {
	t.Helper()
	box, err := p.renderBox()
	if err != nil {
		t.Fatal(err)
	}
	base, w, h := deviceMatrix(box, 1, p.Rotation())
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fillBackground(img, nil)
	rd := newRenderer(p, img, w, h, base)
	rd.run()
	return img, rd.images.decodes
}

// An image in a tiling pattern's cell is drawn once per tile; it is decoded once
// per render. Each draw used to decode it, encode it as PNG and decode that, and
// a page tiled 280 times took 17 s to render.
func TestRenderDecodesARepeatedImageOnce(t *testing.T) {
	d := NewDocument(300, 300)
	p, _ := d.Page(1)
	tp := d.CreateTilingPattern(30, 30)
	if err := tp.Canvas().AddImage("testdata/Penguins.jpg", Rectangle{LLX: 2, LLY: 2, URX: 28, URY: 28}); err != nil {
		t.Fatal(err)
	}
	if err := p.DrawRectangle(Rectangle{LLX: 0, LLY: 0, URX: 300, URY: 300}, ShapeStyle{FillTiling: tp}); err != nil {
		t.Fatal(err)
	}
	cached, n := renderCounting(t, p)
	if n != 1 {
		t.Errorf("decoded %d times, want 1", n)
	}

	saved := maxCachedImagePixels
	maxCachedImagePixels = 0 // nothing fits: every draw decodes, as before the cache
	defer func() { maxCachedImagePixels = saved }()
	uncached, n := renderCounting(t, p)
	if n < 100 {
		t.Errorf("without room in the cache decoded %d times, want one per tile", n)
	}
	if !bytes.Equal(cached.Pix, uncached.Pix) {
		t.Error("the cached render differs")
	}
	if countInk(cached) == 0 {
		t.Error("nothing drawn")
	}
}
