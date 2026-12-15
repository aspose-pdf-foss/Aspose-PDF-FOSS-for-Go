// SPDX-License-Identifier: MIT

package asposepdf

import (
	"image"
	"testing"
)

// An uncoloured tiling pattern (PaintType 2) is a stencil: its cell says
// where to paint, and the colour comes with the pattern, as the operands of
// scn in the space under the Pattern space (ISO 32000-1 §8.7.3.3). The cell
// is to set no colour, and what it fills and what it strokes are both in
// that colour. The colours below are the ones MuPDF renders for the same
// pages.

// stencilCell is a 20 by 20 cell that fills its lower left quarter and
// strokes a line four units wide across its upper half, after the operators
// given.
func stencilCell(before string, res pdfDict) *pdfStream {
	if res == nil {
		res = pdfDict{}
	}
	return &pdfStream{
		Dict: pdfDict{
			"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 2, "/TilingType": 1,
			"/BBox": pdfArray{0, 0, 20, 20}, "/XStep": 20, "/YStep": 20, "/Resources": res,
		},
		Data:    []byte(before + " 0 0 10 10 re f 4 w 0 15 m 20 15 l S\n"),
		Decoded: true,
	}
}

// The page has a red stroke colour and a green fill colour when the pattern
// is selected: neither is the pattern's.
const beforeStencil = "1 0 0 RG 0 1 0 rg 7 w\n"

// stencilPage renders a 200 by 200 page filled with the cell in the colour
// given, in a Pattern space over the space under.
func stencilPage(t *testing.T, under pdfValue, cell *pdfStream, colour, after string) image.Image {
	t.Helper()
	return renderPatternPage(t, pdfDict{
		"/ColorSpace": pdfDict{"/Cs": pdfArray{pdfName("/Pattern"), under}},
		"/Pattern":    pdfDict{"/P": cell},
	}, beforeStencil+"/Cs cs "+colour+" /P scn 0 0 200 200 re f\n"+after)
}

// rgbAt checks the colour of the pixel at a point of the page.
func rgbAt(t *testing.T, img image.Image, what string, x, y int, want [3]int) {
	t.Helper()
	r, g, b, _ := img.At(x, 199-y).RGBA()
	got := [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
	for i := range got {
		if d := got[i] - want[i]; d < -2 || d > 2 {
			t.Errorf("%s at (%d,%d) is %v, MuPDF has %v", what, x, y, got, want)
			return
		}
	}
}

// stencilIs checks what the cell fills and what it strokes, and the page
// between the two.
func stencilIs(t *testing.T, img image.Image, want [3]int) {
	t.Helper()
	rgbAt(t, img, "the fill", 5, 5, want)
	rgbAt(t, img, "the stroke", 5, 15, want)
	rgbAt(t, img, "the fill, six tiles on", 125, 105, want)
	rgbAt(t, img, "the stroke, six tiles on", 125, 115, want)
	rgbAt(t, img, "the page", 15, 5, [3]int{255, 255, 255})
}

var blue = [3]int{0, 0, 255}

func TestUncolouredPatternStrokesInItsColour(t *testing.T) {
	stencilIs(t, stencilPage(t, pdfName("/DeviceRGB"), stencilCell("", nil), "0 0 1", ""), blue)
}

// A cell is to set no colour, and one that does is painted in the
// pattern's colour all the same.
func TestUncolouredPatternIgnoresColourOperators(t *testing.T) {
	spaces := pdfDict{"/ColorSpace": pdfDict{"/Rgb": pdfArray{pdfName("/CalRGB"), pdfDict{"/WhitePoint": pdfArray{0.9505, 1, 1.089}}}}}
	form := &pdfStream{
		Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 20, 20}},
		Data: []byte("1 0 0 rg 0 1 0 RG 0 0 10 10 re f 4 w 0 15 m 20 15 l S\n"), Decoded: true,
	}
	for _, c := range []struct {
		name string
		cell *pdfStream
	}{
		{"g", stencilCell("0.3 g", nil)},
		{"G", stencilCell("0.6 G", nil)},
		{"rg", stencilCell("1 0 0 rg", nil)},
		{"RG", stencilCell("0 1 0 RG", nil)},
		{"k", stencilCell("0 1 1 0 k", nil)},
		{"K", stencilCell("0 1 0 0 K", nil)},
		{"sc", stencilCell("/DeviceRGB cs 1 1 0 sc", nil)},
		{"SC", stencilCell("/DeviceGray CS 0.5 SC", nil)},
		{"scn", stencilCell("/Rgb cs 1 1 0 scn", spaces)},
		{"SCN", stencilCell("/Rgb CS 1 1 0 SCN", spaces)},
		{"between q and Q", stencilCell("q 1 0 0 rg 0 1 0 RG 0 0 10 10 re f 4 w 0 15 m 20 15 l S Q", nil)},
		{"in a form the cell draws", &pdfStream{
			Dict: pdfDict{
				"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 2, "/TilingType": 1,
				"/BBox": pdfArray{0, 0, 20, 20}, "/XStep": 20, "/YStep": 20,
				"/Resources": pdfDict{"/XObject": pdfDict{"/F": form}},
			},
			Data: []byte("/F Do\n"), Decoded: true,
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			stencilIs(t, stencilPage(t, pdfName("/DeviceRGB"), c.cell, "0 0 1", ""), blue)
		})
	}
}

// The cell strokes with the alpha the pattern is painted with, the fill's.
func TestUncolouredPatternStrokesWithTheFillAlpha(t *testing.T) {
	img := renderPatternPage(t, pdfDict{
		"/ColorSpace": pdfDict{"/Cs": pdfArray{pdfName("/Pattern"), pdfName("/DeviceRGB")}},
		"/Pattern":    pdfDict{"/P": stencilCell("", nil)},
		"/ExtGState":  pdfDict{"/Half": pdfDict{"/ca": 0.5, "/CA": 1.0}},
	}, beforeStencil+"/Half gs /Cs cs 0 0 1 /P scn 0 0 200 200 re f\n")
	stencilIs(t, img, [3]int{128, 128, 255})
}

// A pattern selected for stroking on the page is not the cell's stroke
// colour.
func TestUncolouredPatternStrokesWhenThePageStrokesWithAPattern(t *testing.T) {
	stencilIs(t, renderPatternPage(t, pdfDict{
		"/ColorSpace": pdfDict{"/Cs": pdfArray{pdfName("/Pattern"), pdfName("/DeviceRGB")}},
		"/Pattern":    pdfDict{"/P": stencilCell("", nil)},
	}, "/Cs CS 0 1 1 /P SCN /Cs cs 0 0 1 /P scn 0 0 200 200 re f\n"), blue)
}

// The colour is one of the space under the Pattern space.
func TestUncolouredPatternColourIsOfTheSpaceUnder(t *testing.T) {
	// One ink, blue at full tint.
	ink := pdfDict{"/FunctionType": 2, "/Domain": pdfArray{0, 1}, "/C0": pdfArray{1, 1, 1}, "/C1": pdfArray{0, 0, 1}, "/N": 1}
	// Two inks: the first is that blue, the second adds nothing.
	twoInks := &pdfStream{
		Dict:    pdfDict{"/FunctionType": 4, "/Domain": pdfArray{0, 1, 0, 1}, "/Range": pdfArray{0, 1, 0, 1, 0, 1}},
		Data:    []byte("{ pop 1 exch sub dup 1 }"),
		Decoded: true,
	}
	for _, c := range []struct {
		name   string
		under  pdfValue
		colour string
		want   [3]int
	}{
		{"DeviceGray", pdfName("/DeviceGray"), "0.5", [3]int{127, 127, 127}},
		{"DeviceCMYK", pdfName("/DeviceCMYK"), "1 0 0 0", [3]int{0, 173, 239}},
		{"Separation", pdfArray{pdfName("/Separation"), pdfName("/Spot"), pdfName("/DeviceRGB"), ink}, "1", blue},
		{"Separation, half a tint", pdfArray{pdfName("/Separation"), pdfName("/Spot"), pdfName("/DeviceRGB"), ink}, "0.5", [3]int{127, 127, 255}},
		{"DeviceN", pdfArray{pdfName("/DeviceN"), pdfArray{pdfName("/A"), pdfName("/B")}, pdfName("/DeviceRGB"), twoInks}, "1 0.4", blue},
	} {
		t.Run(c.name, func(t *testing.T) {
			stencilIs(t, stencilPage(t, c.under, stencilCell("", nil), c.colour, ""), c.want)
		})
	}
}

// The pattern's colour is the cell's alone: what the page paints after the
// fill is in the page's colours, and colour operators count again.
func TestUncolouredPatternLeavesThePageItsColours(t *testing.T) {
	img := renderPatternPage(t, pdfDict{
		"/ColorSpace": pdfDict{"/Cs": pdfArray{pdfName("/Pattern"), pdfName("/DeviceRGB")}},
		"/Pattern":    pdfDict{"/P": stencilCell("", nil)},
	}, beforeStencil+"/Cs cs 0 0 1 /P scn 0 0 200 100 re f\n"+
		"10 w 0 150 m 200 150 l S\n"+
		"1 1 0 rg 0 120 50 20 re f\n")
	rgbAt(t, img, "the cell's fill", 5, 5, blue)
	rgbAt(t, img, "the cell's stroke", 5, 15, blue)
	rgbAt(t, img, "the page's stroke", 100, 150, [3]int{255, 0, 0})
	rgbAt(t, img, "the page's fill", 25, 130, [3]int{255, 255, 0})
}

// A coloured pattern (PaintType 1) sets its own colours, and strokes in the
// stroke colour it sets.
func TestColouredPatternKeepsItsColours(t *testing.T) {
	cell := stencilCell("1 0 0 rg 0 0.5 0 RG", nil)
	cell.Dict["/PaintType"] = 1
	img := renderPatternPage(t, pdfDict{"/Pattern": pdfDict{"/P": cell}},
		"/Pattern cs /P scn 0 0 200 200 re f\n")
	rgbAt(t, img, "the fill", 5, 5, [3]int{255, 0, 0})
	rgbAt(t, img, "the stroke", 5, 15, [3]int{0, 127, 0})
}
