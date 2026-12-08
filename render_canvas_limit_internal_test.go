// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"math"
	"runtime"
	"strings"
	"testing"
)

// hugePage is a page the size of a corpus file's: 56,880 x 104,688 points,
// seven times the 14,400 PDF allows. At 50 DPI its canvas is 39,500 x 72,700
// pixels, 11 GB, which RenderImage allocated before drawing anything
// (pdf-go-yymo).
func hugePage(t *testing.T) *Page {
	t.Helper()
	d := NewDocument(56880, 104688)
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func allocatedDuring(fn func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

func TestRenderRefusesCanvasOverTheLimit(t *testing.T) {
	p := hugePage(t)
	var err error
	if n := allocatedDuring(func() { _, err = p.RenderImage(RenderOptions{DPI: 50}) }); n > 64<<20 {
		t.Errorf("RenderImage allocated %d MiB", n>>20)
	}
	if err == nil || !strings.Contains(err.Error(), "lower DPI") {
		t.Errorf("RenderImage: %v, want an error naming the limit", err)
	}
	img, err := p.RenderImage(RenderOptions{DPI: 1})
	if err != nil {
		t.Fatalf("at 1 DPI: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 790 || b.Dy() != 1454 {
		t.Errorf("at 1 DPI: %v", b)
	}
	if err := p.WriteSVG(&bytes.Buffer{}, SVGSaveOptions{DPI: 50}); err == nil {
		t.Error("WriteSVG: no error")
	}
	if _, _, err := p.renderContentForFlatten(50); err == nil {
		t.Error("FlattenTransparency's render: no error")
	}
}

// A box too large for an int must not wrap to a size that passes the check.
func TestDeviceMatrixClampsHugeBoxes(t *testing.T) {
	for _, v := range []float64{1e20, math.Inf(1), math.MaxFloat64} {
		_, w, h := deviceMatrix(Rectangle{URX: v, URY: 100}, 1, Rotate0)
		if err := checkCanvas(w, h, "render"); err == nil {
			t.Errorf("box %g wide: %dx%d passed", v, w, h)
		}
	}
	if _, w, h := deviceMatrix(Rectangle{URX: math.NaN(), URY: 100}, 1, Rotate0); checkCanvas(w, h, "render") == nil {
		t.Errorf("NaN box: %dx%d passed", w, h)
	}
	// Where a float converts to the largest int (arm64), the product of the two
	// sides wraps; it must not pass for that.
	for _, wh := range [][2]int64{{math.MaxInt64, 100}, {math.MaxInt64, math.MaxInt64}, {1 << 32, 1 << 32}} {
		if checkCanvas(int(wh[0]), int(wh[1]), "render") == nil {
			t.Errorf("%dx%d passed", wh[0], wh[1])
		}
	}
	if err := checkCanvas(16384, 16384, "render"); err != nil {
		t.Errorf("16384x16384: %v", err)
	}
}
