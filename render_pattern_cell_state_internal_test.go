// SPDX-License-Identifier: MIT

package asposepdf

import (
	"image"
	"testing"
)

// The cell of a tiling pattern is painted with the graphics state in effect
// at the beginning of the pattern's parent content stream (ISO 32000-1
// §8.7.3.1), not the one in effect when a path is filled with the pattern: a
// line width, a dash or a fill colour set before the fill is not the
// cell's. What is checked below is what MuPDF renders for the same pages.

// stateCell is a coloured 40 by 40 cell.
func stateCell(content string) *pdfStream {
	return &pdfStream{
		Dict: pdfDict{
			"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1,
			"/BBox": pdfArray{0, 0, 40, 40}, "/XStep": 40, "/YStep": 40, "/Resources": pdfDict{},
		},
		Data:    []byte(content),
		Decoded: true,
	}
}

const (
	// A line across the cell at half its height, in the width of the state.
	thinLine = "0 0 1 RG 0 20 m 40 20 l S\n"
	// A line 8 wide from (10,20) to (30,20): a cap shows past its ends.
	shortLine = "0 0 1 RG 8 w 10 20 m 30 20 l S\n"
	// A corner 6 wide with its point at (20,28): a mitre shows above it.
	sharpCorner = "0 0 1 RG 6 w 8 8 m 20 28 l 32 8 l S\n"
	// The page filled with the pattern /P.
	fillPage = "/Pattern cs /P scn 0 0 200 200 re f\n"
)

// inked reports, for points of the cell at (80,80), whether the cell's blue
// is there.
func inked(t *testing.T, img image.Image, want map[[2]int]bool) {
	t.Helper()
	for p, w := range want {
		r, _, b, _ := img.At(80+p[0], 199-(80+p[1])).RGBA()
		if got := b>>8 > 200 && r>>8 < 200; got != w {
			t.Errorf("(%d,%d) of the cell: painted %v, in MuPDF %v", p[0], p[1], got, w)
		}
	}
}

func TestPatternCellFillsBlackUnlessItSetsAColour(t *testing.T) {
	img := renderPatternPage(t, pdfDict{"/Pattern": pdfDict{"/P": stateCell("0 0 40 20 re f\n")}},
		"0 1 0 rg\n"+fillPage)
	rgbAt(t, img, "the cell's fill", 100, 90, [3]int{0, 0, 0})
}

// What the page sets before the fill is not the cell's.
func TestPatternCellStrokeStateIsNotThatOfTheFill(t *testing.T) {
	uncoloured := stateCell("0 20 m 40 20 l S\n")
	uncoloured.Dict["/PaintType"] = 2
	for _, c := range []struct {
		name, before string
		cell         *pdfStream
		fill         string
		want         map[[2]int]bool
	}{
		{"line width", "9 w\n", stateCell(thinLine), fillPage, map[[2]int]bool{{20, 20}: true, {20, 23}: false}},
		{"dash", "[4 4] 0 d\n", stateCell(thinLine), fillPage, map[[2]int]bool{{2, 20}: true, {6, 20}: true}},
		{"line cap", "2 J\n", stateCell(shortLine), fillPage, map[[2]int]bool{{20, 20}: true, {32, 20}: false, {8, 20}: false}},
		{"line join", "1 j\n", stateCell(sharpCorner), fillPage, map[[2]int]bool{{20, 28}: true, {20, 31}: true}},
		{"miter limit", "1 M\n", stateCell(sharpCorner), fillPage, map[[2]int]bool{{20, 28}: true, {20, 31}: true}},
		{"line width, uncoloured", "9 w\n", uncoloured, "/Cs cs 0 0 1 /P scn 0 0 200 200 re f\n", map[[2]int]bool{{20, 20}: true, {20, 23}: false}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inked(t, renderPatternPage(t, pdfDict{
				"/ColorSpace": pdfDict{"/Cs": pdfArray{pdfName("/Pattern"), pdfName("/DeviceRGB")}},
				"/Pattern":    pdfDict{"/P": c.cell},
			}, c.before+c.fill), c.want)
		})
	}
}

// A pattern selected in a form has the state the form began with, which is
// the page's when it drew the form; what the form sets after is not it.
func TestPatternCellStrokeStateIsThatAtTheStartOfItsStream(t *testing.T) {
	for _, c := range []struct {
		name, page, form string
		cell             *pdfStream
		want             map[[2]int]bool
	}{
		{"line width", "9 w /F Do\n", "2 w " + fillPage, stateCell(thinLine),
			map[[2]int]bool{{20, 20}: true, {20, 23}: true, {20, 26}: false}},
		{"dash and its phase", "[4 4] 2 d /F Do\n", "[] 0 d " + fillPage, stateCell("0 0 1 RG 4 w 0 20 m 40 20 l S\n"),
			map[[2]int]bool{{1, 20}: true, {3, 20}: false, {5, 20}: false, {7, 20}: true}},
		{"line cap", "2 J /F Do\n", "0 J " + fillPage, stateCell(shortLine),
			map[[2]int]bool{{32, 20}: true, {8, 20}: true}},
		{"line join", "1 j /F Do\n", "0 j " + fillPage, stateCell(sharpCorner),
			map[[2]int]bool{{20, 28}: true, {20, 31}: false}},
		{"miter limit", "1 M /F Do\n", "10 M " + fillPage, stateCell(sharpCorner),
			map[[2]int]bool{{20, 28}: true, {20, 31}: false}},
	} {
		t.Run(c.name, func(t *testing.T) {
			pats := pdfDict{"/P": c.cell}
			form := &pdfStream{
				Dict: pdfDict{
					"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"),
					"/BBox": pdfArray{0, 0, 200, 200}, "/Resources": pdfDict{"/Pattern": pats},
				},
				Data: []byte(c.form), Decoded: true,
			}
			inked(t, renderPatternPage(t, pdfDict{"/XObject": pdfDict{"/F": form}}, c.page), c.want)
		})
	}
}

// The stream a pattern is selected in is its parent, wherever it is painted.
func TestPatternSelectedOnThePageAndPaintedInAForm(t *testing.T) {
	form := &pdfStream{
		Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 200}},
		Data: []byte("5 w 0 0 200 200 re f\n"), Decoded: true,
	}
	img := renderPatternPage(t, pdfDict{
		"/XObject": pdfDict{"/F": form},
		"/Pattern": pdfDict{"/P": stateCell(thinLine)},
	}, "3 w /Pattern cs /P scn 9 w /F Do\n")
	inked(t, img, map[[2]int]bool{{20, 20}: true, {20, 22}: false})
}

// The state a form began with is that form's: a pattern selected on the page
// after the form has the page's.
func TestPatternSelectedAfterAFormHasThePageState(t *testing.T) {
	form := &pdfStream{
		Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 200}},
		Data: []byte("0 0 m\n"), Decoded: true,
	}
	img := renderPatternPage(t, pdfDict{
		"/XObject": pdfDict{"/F": form},
		"/Pattern": pdfDict{"/P": stateCell(thinLine)},
	}, "9 w /F Do\n"+fillPage)
	inked(t, img, map[[2]int]bool{{20, 20}: true, {20, 23}: false})
}

// The page begins with a line one unit wide, which is not the thinnest line
// there is: at four pixels to the unit the cell's line is four pixels wide.
func TestPatternCellOfThePageStrokesOneUnitWide(t *testing.T) {
	doc := NewDocument(200, 200)
	p := mustPage(t, doc)
	p.pageResources()["/Pattern"] = pdfDict{"/P": stateCell(thinLine)}
	if err := p.appendToContentStream([]byte("9 w\n" + fillPage)); err != nil {
		t.Fatal(err)
	}
	img, err := p.RenderImage(RenderOptions{DPI: 288})
	if err != nil {
		t.Fatal(err)
	}
	// The line is at y = 100: MuPDF paints 0.4 of a unit either side of it
	// and nothing 0.7 away.
	for off, want := range map[float64]bool{0.3: true, -0.3: true, 0.7: false, -0.7: false} {
		r, _, b, _ := img.At(400, int((200-(100+off))*4)).RGBA()
		if got := b>>8 > 200 && r>>8 < 200; got != want {
			t.Errorf("%.1f of a unit from the line: painted %v, in MuPDF %v", off, got, want)
		}
	}
}

// A pattern is a fill colour, painted with the alpha of fills: so is what
// its cell strokes.
func TestPatternCellStrokesWithTheFillAlpha(t *testing.T) {
	res := func() pdfDict {
		return pdfDict{
			"/Pattern":   pdfDict{"/P": stateCell("1 0 0 RG 8 w 0 20 m 40 20 l S\n")},
			"/ExtGState": pdfDict{"/Strokes": pdfDict{"/CA": 0.5}, "/Fills": pdfDict{"/ca": 0.5}},
		}
	}
	rgbAt(t, renderPatternPage(t, res(), "/Strokes gs\n"+fillPage), "the stroke under a stroke alpha", 100, 100, [3]int{255, 0, 0})
	rgbAt(t, renderPatternPage(t, res(), "/Fills gs\n"+fillPage), "the stroke under a fill alpha", 100, 100, [3]int{255, 128, 128})
}

// A soft mask in effect at the fill masks the pattern once.
func TestSoftMaskIsAppliedOnceToAPatternFill(t *testing.T) {
	group := &pdfStream{
		Dict: pdfDict{
			"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 200},
			"/Group": pdfDict{"/S": pdfName("/Transparency"), "/CS": pdfName("/DeviceGray")},
		},
		Data: []byte("0.5 g 0 0 200 200 re f\n"), Decoded: true,
	}
	img := renderPatternPage(t, pdfDict{
		"/Pattern": pdfDict{"/P": stateCell("1 0 0 rg 0 0 40 40 re f\n")},
		"/ExtGState": pdfDict{"/Mask": pdfDict{"/SMask": pdfDict{
			"/Type": pdfName("/Mask"), "/S": pdfName("/Luminosity"), "/G": group,
		}}},
	}, "/Mask gs\n"+fillPage)
	rgbAt(t, img, "the masked fill", 100, 100, [3]int{255, 128, 128})
}
