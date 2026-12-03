// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"testing"
)

// A clip set in a tiling cell is a mask per tile; masks are reused from one
// tile to the next, and a cell leaving a q open does not carry its state, or a
// mask about to be reused, into the next tile. Rendering is the same with and
// without reuse.
func TestTilingCellClipsReuseMasks(t *testing.T) {
	for _, cell := range []string{
		"q 2 2 12 12 re W n 1 0 0 rg 0 0 20 20 re f Q q 4 4 6 6 re W n 0 0 1 rg 0 0 20 20 re f",
		// A stray Q would restore what the previous tile left open.
		"Q 0 1 0 rg 0 0 20 20 re f q 2 2 12 12 re W n q 4 4 6 6 re W n 1 0 0 rg 0 0 20 20 re f",
	} {
		checkCellClipReuse(t, cell)
	}
}

func checkCellClipReuse(t *testing.T, cell string) {
	t.Helper()
	objs := pageWith("", "",
		"<< /Pattern << /P0 5 0 R >> >>",
		"/Pattern cs /P0 scn 0 0 200 200 re f")
	objs = append(objs, "<< /Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 20 20] /XStep 20 /YStep 20 /Resources << >> /Length 0 >> stream\n"+
		cell+"\nendstream")
	d := openHardening(t, hardeningPDF(objs...))
	p, _ := d.Page(1)

	reused, _ := renderCounting(t, p)
	saved := maxFreeClips
	maxFreeClips = 0
	defer func() { maxFreeClips = saved }()
	fresh, _ := renderCounting(t, p)
	if !bytes.Equal(reused.Pix, fresh.Pix) {
		t.Error("reusing masks changed the render")
	}
	if countInk(fresh) == 0 {
		t.Error("nothing drawn")
	}

	// Reuse happens: a renderer that drew the pattern keeps masks to reuse.
	maxFreeClips = saved
	box, _ := p.renderBox()
	base, w, h := deviceMatrix(box, 1, p.Rotation())
	rd := newRenderer(p, reused, w, h, base)
	rd.run()
	if len(rd.clipFree) == 0 {
		t.Error("no mask kept for reuse")
	}
}
