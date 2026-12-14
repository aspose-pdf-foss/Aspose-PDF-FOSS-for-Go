// SPDX-License-Identifier: MIT

package asposepdf

import (
	"image"
	"testing"
)

// A pattern's matrix maps pattern space to the default coordinate space of
// the content stream the pattern is painted in: the page's for a page, the
// form's for a form XObject (ISO 32000-1 §8.7.3.1), whatever the current
// matrix is when the pattern is used. The grey levels below are the ones
// MuPDF renders for the same pages.

// grayAxial is an axial shading from black at x=0 to white at x=100.
func grayAxial() pdfDict {
	return pdfDict{
		"/ShadingType": 2,
		"/ColorSpace":  pdfName("/DeviceGray"),
		"/Coords":      pdfArray{0, 0, 100, 0},
		"/Function": pdfDict{
			"/FunctionType": 2, "/Domain": pdfArray{0, 1},
			"/C0": pdfArray{0}, "/C1": pdfArray{1}, "/N": 1,
		},
		"/Extend": pdfArray{true, true},
	}
}

func grayAxialPattern() pdfDict {
	return pdfDict{"/Type": pdfName("/Pattern"), "/PatternType": 2, "/Shading": grayAxial()}
}

// halfBlackTiling is a 10 by 10 cell whose left half is black.
func halfBlackTiling() *pdfStream {
	return &pdfStream{
		Dict: pdfDict{
			"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1,
			"/BBox": pdfArray{0, 0, 10, 10}, "/XStep": 10, "/YStep": 10, "/Resources": pdfDict{},
		},
		Data:    []byte("0 g 0 0 5 10 re f\n"),
		Decoded: true,
	}
}

const fillWithPattern = "/Pattern cs /P scn 0 0 100 100 re f\n"

// patternForm is a 100 by 100 form filled with its pattern /P.
func patternForm(extra pdfDict) *pdfStream {
	d := pdfDict{
		"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"),
		"/BBox": pdfArray{0, 0, 100, 100},
	}
	for k, v := range extra {
		d[k] = v
	}
	return &pdfStream{Dict: d, Data: []byte(fillWithPattern), Decoded: true}
}

// renderPatternPage renders a 200 by 200 page with the resources and content
// given, a pixel to the point.
func renderPatternPage(t *testing.T, res pdfDict, content string) image.Image {
	t.Helper()
	doc := NewDocument(200, 200)
	p := mustPage(t, doc)
	for k, v := range res {
		p.pageResources()[k] = v
	}
	if err := p.appendToContentStream([]byte(content)); err != nil {
		t.Fatal(err)
	}
	img, err := p.RenderImage(RenderOptions{DPI: 72})
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// grayRow checks the grey level at each x of device row y.
func grayRow(t *testing.T, img image.Image, y int, want map[int]int) {
	t.Helper()
	for x, w := range want {
		r, g, b, _ := img.At(x, y).RGBA()
		got := int(r >> 8)
		if g>>8 != r>>8 || b>>8 != r>>8 {
			t.Errorf("(%d,%d) is not grey: %d %d %d", x, y, r>>8, g>>8, b>>8)
		}
		if got < w-5 || got > w+5 {
			t.Errorf("(%d,%d) is %d, MuPDF has %d", x, y, got, w)
		}
	}
}

// formSpaceGradient is the shading over 200 device pixels: the form's space
// is twice the page's.
var formSpaceGradient = map[int]int{25: 31, 50: 63, 100: 127, 150: 191}

func TestShadingPatternInAFormIsSetInFormSpace(t *testing.T) {
	own := pdfDict{"/Resources": pdfDict{"/Pattern": pdfDict{"/P": grayAxialPattern()}}}
	scaled := "q 2 0 0 2 0 0 cm /F Do Q\n"
	cases := []struct {
		name    string
		res     pdfDict
		content string
	}{
		{"painted under a scaled matrix", pdfDict{"/XObject": pdfDict{"/F": patternForm(own)}}, scaled},
		{"with a transparency group", pdfDict{"/XObject": pdfDict{"/F": patternForm(pdfDict{
			"/Resources": own["/Resources"], "/Group": pdfDict{"/S": pdfName("/Transparency")},
		})}}, scaled},
		{"with a matrix of its own", pdfDict{"/XObject": pdfDict{"/F": patternForm(pdfDict{
			"/Resources": own["/Resources"], "/Matrix": pdfArray{2, 0, 0, 2, 0, 0},
		})}}, "/F Do\n"},
		{"using the page's resources", pdfDict{
			"/XObject": pdfDict{"/F": patternForm(nil)},
			"/Pattern": pdfDict{"/P": grayAxialPattern()},
		}, scaled},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			grayRow(t, renderPatternPage(t, c.res, c.content), 100, formSpaceGradient)
		})
	}
}

// The group of a soft mask is a form painted with the matrix current when the
// mask was set. 53928.pdf of the corpus fades a black overlay with such a
// shading: read in page space the shading was white over the whole page, and
// the overlay solid black.
func TestShadingPatternInASoftMaskGroup(t *testing.T) {
	group := patternForm(pdfDict{
		"/Resources": pdfDict{"/Pattern": pdfDict{"/P": grayAxialPattern()}},
		"/Group":     pdfDict{"/S": pdfName("/Transparency")},
	})
	res := pdfDict{"/ExtGState": pdfDict{"/GS1": pdfDict{
		"/SMask": pdfDict{"/S": pdfName("/Luminosity"), "/G": group},
	}}}
	img := renderPatternPage(t, res, "q 2 0 0 2 0 0 cm /GS1 gs 0 g 0 0 100 100 re f Q\n")
	// Black through a mask of luminosity x/200, over white.
	grayRow(t, img, 100, map[int]int{25: 224, 50: 192, 100: 128, 150: 63})
}

func TestTilingPatternInAFormIsSetInFormSpace(t *testing.T) {
	form := patternForm(pdfDict{"/Resources": pdfDict{"/Pattern": pdfDict{"/P": halfBlackTiling()}}})
	img := renderPatternPage(t, pdfDict{"/XObject": pdfDict{"/F": form}}, "q 2 0 0 2 0 0 cm /F Do Q\n")
	// A cell is 20 device pixels wide there, its left 10 black.
	grayRow(t, img, 100, map[int]int{5: 0, 15: 255, 25: 0, 35: 255, 105: 0, 115: 255, 185: 0, 195: 255})
}

// On the page itself the current matrix does not move a pattern.
func TestPatternOnThePageKeepsPageSpace(t *testing.T) {
	res := pdfDict{"/Pattern": pdfDict{"/P": grayAxialPattern()}}
	img := renderPatternPage(t, res, "q 2 0 0 2 0 0 cm "+fillWithPattern+"Q\n")
	grayRow(t, img, 100, map[int]int{25: 64, 50: 128, 100: 255, 150: 255})
}

// The page's space is back once the form is done.
func TestPatternAfterAFormIsBackInPageSpace(t *testing.T) {
	form := patternForm(pdfDict{"/Resources": pdfDict{"/Pattern": pdfDict{"/P": grayAxialPattern()}}})
	res := pdfDict{
		"/XObject": pdfDict{"/F": form},
		"/Pattern": pdfDict{"/P": grayAxialPattern()},
	}
	// The form over the lower half, twice as wide; then the page's own fill
	// over the upper half.
	img := renderPatternPage(t, res, "q 2 0 0 1 0 0 cm /F Do Q\n/Pattern cs /P scn 0 100 200 100 re f\n")
	grayRow(t, img, 150, map[int]int{50: 63, 150: 191})
	grayRow(t, img, 50, map[int]int{50: 128, 150: 255})
}

// A pattern keeps the space it was selected in: one the page selects and a
// form then fills with is still set in the page's.
func TestPatternSelectedOnThePageAndUsedInAForm(t *testing.T) {
	form := &pdfStream{
		Dict: pdfDict{
			"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"),
			"/BBox": pdfArray{0, 0, 100, 100}, "/Resources": pdfDict{},
		},
		Data:    []byte("0 0 100 100 re f\n"),
		Decoded: true,
	}
	content := "/Pattern cs /P scn q 2 0 0 2 0 0 cm /F Do Q\n"
	t.Run("shading", func(t *testing.T) {
		res := pdfDict{"/XObject": pdfDict{"/F": form}, "/Pattern": pdfDict{"/P": grayAxialPattern()}}
		grayRow(t, renderPatternPage(t, res, content), 100, map[int]int{25: 64, 50: 128, 100: 255, 150: 255})
	})
	t.Run("tiling", func(t *testing.T) {
		res := pdfDict{"/XObject": pdfDict{"/F": form}, "/Pattern": pdfDict{"/P": halfBlackTiling()}}
		grayRow(t, renderPatternPage(t, res, content), 100, map[int]int{2: 0, 7: 255, 12: 0, 17: 255, 102: 0, 107: 255})
	})
}

// The cell of a tiling pattern is a content stream too, and a pattern it
// selects is set in the space of the tile being painted: the shading starts
// again in every tile.
func TestShadingPatternInATilingCell(t *testing.T) {
	cell := func(matrix pdfArray) *pdfStream {
		d := pdfDict{
			"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1,
			"/BBox": pdfArray{0, 0, 100, 100}, "/XStep": 100, "/YStep": 100,
			"/Resources": pdfDict{"/Pattern": pdfDict{"/P": grayAxialPattern()}},
		}
		if matrix != nil {
			d["/Matrix"] = matrix
		}
		return &pdfStream{Dict: d, Data: []byte(fillWithPattern), Decoded: true}
	}
	fill := "/Pattern cs /T scn 0 0 200 200 re f\n"
	t.Run("tiles of 100", func(t *testing.T) {
		img := renderPatternPage(t, pdfDict{"/Pattern": pdfDict{"/T": cell(nil)}}, fill)
		grayRow(t, img, 150, map[int]int{25: 64, 75: 192, 125: 64, 175: 192})
	})
	t.Run("tiles of 50", func(t *testing.T) {
		img := renderPatternPage(t, pdfDict{"/Pattern": pdfDict{"/T": cell(pdfArray{0.5, 0, 0, 0.5, 0, 0})}}, fill)
		grayRow(t, img, 150, map[int]int{10: 51, 25: 129, 75: 129, 110: 51, 125: 129})
	})
}

// The pattern's own matrix comes first, then the form's space: with a
// translation in one and a scale in the other the order shows.
func TestPatternMatrixInAFormComesBeforeTheFormSpace(t *testing.T) {
	scaled := "q 2 0 0 2 0 0 cm /F Do Q\n"
	t.Run("shading", func(t *testing.T) {
		pat := grayAxialPattern()
		pat["/Matrix"] = pdfArray{0.5, 0, 0, 0.5, 20, 0}
		form := patternForm(pdfDict{"/Resources": pdfDict{"/Pattern": pdfDict{"/P": pat}}})
		img := renderPatternPage(t, pdfDict{"/XObject": pdfDict{"/F": form}}, scaled)
		// Pattern space 0..100 is 20..70 in the form and 40..140 on the page.
		grayRow(t, img, 100, map[int]int{20: 0, 65: 66, 90: 129, 115: 193, 160: 255})
	})
	t.Run("tiling", func(t *testing.T) {
		pat := halfBlackTiling()
		pat.Dict["/Matrix"] = pdfArray{1, 0, 0, 1, 5, 0}
		form := patternForm(pdfDict{"/Resources": pdfDict{"/Pattern": pdfDict{"/P": pat}}})
		img := renderPatternPage(t, pdfDict{"/XObject": pdfDict{"/F": form}}, scaled)
		// Cells of 20 pixels starting at 10, their left half black.
		grayRow(t, img, 100, map[int]int{7: 255, 12: 0, 17: 0, 22: 255, 27: 255, 32: 0, 112: 0, 122: 255})
	})
}

// The page's space is back after a tiling fill, too.
func TestPatternAfterATilingFillIsBackInPageSpace(t *testing.T) {
	cell := &pdfStream{
		Dict: pdfDict{
			"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1,
			"/BBox": pdfArray{0, 0, 100, 100}, "/XStep": 100, "/YStep": 100,
			"/Resources": pdfDict{"/Pattern": pdfDict{"/P": grayAxialPattern()}},
		},
		Data:    []byte(fillWithPattern),
		Decoded: true,
	}
	res := pdfDict{"/Pattern": pdfDict{"/T": cell, "/S": grayAxialPattern()}}
	img := renderPatternPage(t, res, "/Pattern cs /T scn 0 0 200 100 re f /S scn 0 100 200 100 re f\n")
	grayRow(t, img, 50, map[int]int{25: 64, 50: 128, 75: 193, 100: 255, 150: 255})
}
