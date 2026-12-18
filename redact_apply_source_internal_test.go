// SPDX-License-Identifier: MIT

package asposepdf

import (
	"errors"
	"maps"
	"math"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A cell is 100 by 100 with a mark in each quarter, and so is the group of a
// soft mask. The tests say for each way of painting with it which of the marks
// the redaction hides.
const quartersContent = "0.2 g 5 5 40 40 re f 0.4 g 55 5 40 40 re f 0.6 g 5 55 40 40 re f 0.8 g 55 55 40 40 re f 0 g " +
	"BT /F1 8 Tf 10 10 Td (ZQSW) Tj 50 0 Td (ZQSE) Tj -50 50 Td (ZQNW) Tj 50 0 Td (ZQNE) Tj ET"

var quarters = []string{"SW", "SE", "NW", "NE"}

func helvetica() pdfDict {
	return pdfDict{"/F1": pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")}}
}

// quartersCell is the cell of a tiling pattern with the marks.
func quartersCell(matrix [6]float64, xstep, ystep float64, entries pdfDict) *pdfStream {
	dict := pdfDict{"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1,
		"/BBox": pdfArray{0, 0, 100, 100}, "/XStep": xstep, "/YStep": ystep, "/Matrix": numberArray(matrix),
		"/Resources": pdfDict{"/Font": helvetica()}}
	maps.Copy(dict, entries)
	return &pdfStream{Dict: dict, Data: []byte(quartersContent), Decoded: true}
}

func numberArray(m [6]float64) pdfArray { return pdfArray{m[0], m[1], m[2], m[3], m[4], m[5]} }

// quartersGroup is a transparency group with the marks.
func quartersGroup(entries pdfDict) *pdfStream {
	dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 100, 100},
		"/Group": pdfDict{"/S": pdfName("/Transparency"), "/CS": pdfName("/DeviceGray")}, "/Resources": pdfDict{"/Font": helvetica()}}
	maps.Copy(dict, entries)
	return &pdfStream{Dict: dict, Data: []byte(quartersContent), Decoded: true}
}

func formOf(content string, box pdfArray, resources pdfDict, entries pdfDict) *pdfStream {
	dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": box}
	if resources != nil {
		dict["/Resources"] = resources
	}
	maps.Copy(dict, entries)
	return &pdfStream{Dict: dict, Data: []byte(content), Decoded: true}
}

// maskState is a graphics state that sets a soft mask.
func maskState(d *Document, group *pdfStream) pdfDict {
	return pdfDict{"/Type": pdfName("/ExtGState"), "/SMask": pdfDict{"/S": pdfName("/Luminosity"), "/G": asObject(d, group)}}
}

// contentPage is a document of one page of 300 by 300 with the content.
func contentPage(t *testing.T, content string, resources func(d *Document) pdfDict) (*Document, *Page) {
	t.Helper()
	d := NewDocument(300, 300)
	p := pageOf(t, d, 1)
	p.pageDict()["/Resources"] = resources(d)
	mustT(t, replacePageContents(p, []byte(content)))
	return d, p
}

// marksIn lists the quarters whose marks a file holds.
func marksIn(file []byte) string {
	var out []string
	for _, q := range quarters {
		if fileHolds(file, "ZQ"+q) {
			out = append(out, q)
		}
	}
	return strings.Join(out, " ")
}

// sameOutside compares two pages outside the regions, but for an edge and for
// what a further clip does to the rim of a shape.
func sameOutside(t *testing.T, before, after *Page, regions []Rectangle) {
	t.Helper()
	a, err := before.RenderImage(RenderOptions{DPI: 72})
	mustT(t, err)
	b, err := after.RenderImage(RenderOptions{DPI: 72})
	mustT(t, err)
	painted := false
	for y := range 300 {
	next:
		for x := range 300 {
			px, py := float64(x)+0.5, 300-float64(y)-0.5
			for _, r := range regions {
				if px > r.LLX-1.5 && px < r.URX+1.5 && py > r.LLY-1.5 && py < r.URY+1.5 {
					continue next
				}
			}
			was, is := a.At(x, y), b.At(x, y)
			painted = painted || was != a.At(299, 0)
			w, _, _, _ := was.RGBA()
			i, _, _, _ := is.RGBA()
			if max(w, i)-min(w, i) > 8<<8 {
				t.Fatalf("pixel %d, %d is %v, was %v", x, y, is, was)
			}
		}
	}
	if !painted {
		t.Error("the page shows nothing outside the regions")
	}
}

type paintedCase struct {
	name      string
	content   string
	resources func(d *Document) pdfDict
	regions   []Rectangle
	left      string // the marks that stay in the file
	asItWas   bool   // nothing is copied
	blind     bool   // nothing shows outside the regions, or it is not drawn here
}

func runPainted(t *testing.T, cases []paintedCase) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			was, before := contentPage(t, c.content, c.resources)
			if all := marksIn(savedFile(t, was)); all != "SW SE NW NE" {
				t.Fatalf("the document has the marks %q to begin with", all)
			}
			d, p := contentPage(t, c.content, c.resources)
			redactOver(t, p, c.regions...)
			file, back := redactedFile(t, d)
			if got := marksIn(file); got != c.left {
				t.Errorf("the file has the marks %q, want %q", got, c.left)
			}
			if !c.blind {
				sameOutside(t, before, pageOf(t, back, 1), c.regions)
			}
			copies := 0
			res := pageOf(t, back, 1).pageResources()
			for _, kind := range []string{"/Pattern", "/ExtGState"} {
				listed, _ := resolveRefToDict(back.objects, res[kind])
				copies += len(listed)
			}
			if c.asItWas && copies != 1 {
				t.Errorf("the page lists %d patterns and states, want the one it had", copies)
			}
		})
	}
}

func savedFile(t *testing.T, d *Document) []byte {
	t.Helper()
	var b strings.Builder
	_, err := d.WriteTo(&b)
	mustT(t, err)
	return []byte(b.String())
}

// The left half of the square from 100, 100 to 200, 200.
var leftOfSquare = []Rectangle{{LLX: 90, LLY: 90, URX: 150, URY: 210}}

func TestRedactionReachesTheCellOfAPattern(t *testing.T) {
	cell := func(matrix [6]float64, xstep, ystep float64, entries pdfDict) func(d *Document) pdfDict {
		return func(d *Document) pdfDict {
			return pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, quartersCell(matrix, xstep, ystep, entries))}, "/Font": helvetica()}
		}
	}
	at := func(x, y float64) [6]float64 { return [6]float64{1, 0, 0, 1, x, y} }
	once := cell(at(100, 100), 1000, 1000, nil)
	tiled := cell(at(0, 0), 100, 100, nil)
	const square = "/Pattern cs /P1 scn 100 100 100 100 re f"
	h := 0.5 * 1.4142135623730951
	runPainted(t, []paintedCase{
		{name: "one tile", content: square, resources: once, regions: leftOfSquare, left: "SE NE"},
		{name: "a shape larger than the tile", content: "/Pattern cs /P1 scn 50 50 200 200 re f", resources: once, regions: leftOfSquare, left: "SE NE"},
		{name: "steps of zero", content: square, resources: cell(at(100, 100), 0, 0, nil), regions: leftOfSquare, left: "SE NE", blind: true},
		{name: "set with sc", content: "/Pattern cs /P1 sc 100 100 100 100 re f", resources: once, regions: leftOfSquare, left: "", blind: true}, // which paints nothing
		{name: "no region over it", content: square, resources: once, regions: []Rectangle{{LLX: 0, LLY: 0, URX: 90, URY: 300}}, left: "SW SE NW NE", asItWas: true},
		{name: "a region over a part without marks", content: square, resources: once, regions: []Rectangle{{LLX: 146, LLY: 90, URX: 154, URY: 210}}, left: "SW SE NW NE"},
		{name: "selected and not painted with", content: "/Pattern cs /P1 scn 100 100 100 100 re n 0 g 0 0 20 20 re f", resources: once, regions: leftOfSquare, left: ""},

		{name: "a tile that shows whole elsewhere", content: "/Pattern cs /P1 scn 0 0 300 300 re f", resources: tiled, regions: leftOfSquare, left: "SW SE NW NE", asItWas: true},
		{name: "the one tile of a lattice", content: "/Pattern cs /P1 scn 200 200 100 100 re f", resources: tiled,
			regions: []Rectangle{{LLX: 190, LLY: 190, URX: 250, URY: 300}}, left: "SE NE"},
		{name: "steps below zero", content: "/Pattern cs /P1 scn 200 200 100 100 re f", resources: cell(at(0, 0), -100, -100, nil),
			regions: []Rectangle{{LLX: 190, LLY: 190, URX: 250, URY: 300}}, left: "SE NE"},
		{name: "the same half of two tiles", content: "/Pattern cs /P1 scn 0 0 200 100 re f", resources: tiled,
			regions: []Rectangle{{URX: 50, URY: 100}, {LLX: 100, URX: 150, URY: 100}}, left: "SE NE"},
		{name: "other halves of two tiles", content: "/Pattern cs /P1 scn 0 0 200 100 re f", resources: tiled,
			regions: []Rectangle{{URX: 50, URY: 100}, {LLX: 150, URX: 200, URY: 100}}, left: "SW SE NW NE"},
		{name: "one tile under the region and half of the next", content: "/Pattern cs /P1 scn 0 0 200 100 re f", resources: tiled,
			regions: []Rectangle{{URX: 150, URY: 100}}, left: "SE NE"},
		{name: "the other tile is cut by the shape", content: "/Pattern cs /P1 scn 0 0 150 100 re f", resources: tiled,
			regions: []Rectangle{{URX: 100, URY: 50}}, left: "SW NW NE"},
		{name: "a clip leaves one tile", content: "100 100 100 100 re W n /Pattern cs /P1 scn 0 0 300 300 re f", resources: tiled, regions: leftOfSquare, left: "SE NE"},
		{name: "a clip that is over", content: "q 100 100 100 100 re W n Q /Pattern cs /P1 scn 0 0 300 300 re f", resources: tiled, regions: leftOfSquare, left: "SW SE NW NE", asItWas: true},
		{name: "another shape shows the rest", content: "/Pattern cs /P1 scn 100 100 100 100 re f 0 0 50 300 re f", resources: tiled, regions: leftOfSquare, left: "SW SE NW NE"},
		{name: "another shape under the region", content: "/Pattern cs /P1 scn 200 200 100 100 re f 100 100 40 100 re f", resources: tiled,
			regions: []Rectangle{{LLX: 90, LLY: 90, URX: 150, URY: 210}, {LLX: 190, LLY: 190, URX: 250, URY: 300}}, left: "SE NE"},

		{name: "mirrored", content: square, resources: cell([6]float64{-1, 0, 0, 1, 200, 100}, 1000, 1000, nil), regions: leftOfSquare, left: "SW NW"},
		{name: "a quarter turn", content: square, resources: cell([6]float64{0, 1, -1, 0, 200, 100}, 1000, 1000, nil), regions: leftOfSquare, left: "SW SE"},
		{name: "a quarter turn, repeated", content: "/Pattern cs /P1 scn 100 0 100 200 re f", resources: cell([6]float64{0, 1, -1, 0, 100, 0}, 100, 100, nil),
			regions: []Rectangle{{LLX: 100, URX: 150, URY: 200}}, left: "SW SE"},
		{name: "half the size", content: "/Pattern cs /P1 scn 100 100 50 50 re f", resources: cell([6]float64{.5, 0, 0, .5, 0, 0}, 100, 100, nil),
			regions: []Rectangle{{LLX: 90, LLY: 90, URX: 125, URY: 210}}, left: "SE NE"},
		{name: "an eighth of a turn", content: "/Pattern cs /P1 scn 50 50 200 200 re f", resources: cell([6]float64{h, h, -h, h, 150, 100}, 1000, 1000, nil),
			regions: []Rectangle{{LLX: 50, LLY: 90, URX: 250, URY: 172}}, left: "NE"},
		{name: "an eighth of a turn, in a shape that leans as well", content: "q 0.70710678 0.70710678 -0.70710678 0.70710678 150 100 cm /Pattern cs /P1 scn 0 0 100 100 re f Q",
			resources: cell([6]float64{h, h, -h, h, 150, 100}, 100, 100, nil), regions: []Rectangle{{LLX: 50, LLY: 90, URX: 250, URY: 172}}, left: "NE"},
		{name: "a shape that leans, after an upright one", content: "1 g 0 0 300 300 re f /Pattern cs /P1 scn 150 100 m 220.710678 170.710678 l 150 241.421356 l 79.289322 170.710678 l h f",
			resources: cell([6]float64{h, h, -h, h, 150, 100}, 100, 100, nil), regions: []Rectangle{{LLX: 50, LLY: 90, URX: 250, URY: 172}}, left: "NE"},
		{name: "a line that leans as well", content: "q 0.70710678 0.70710678 -0.70710678 0.70710678 150 100 cm /Pattern CS /P1 SCN 98 w 0 50 m 100 50 l S Q",
			resources: cell([6]float64{h, h, -h, h, 150, 100}, 200, 100, nil), regions: []Rectangle{{LLX: 50, LLY: 90, URX: 250, URY: 172}}, left: "NE", blind: true},
		{name: "a stencil that leans as well", content: "/Pattern cs /P1 scn q 70.710678 70.710678 -70.710678 70.710678 150 100 cm BI /W 1 /H 1 /IM true /D [1 0] ID \x80 EI Q",
			resources: cell([6]float64{h, h, -h, h, 150, 100}, 100, 100, nil), regions: []Rectangle{{LLX: 50, LLY: 90, URX: 250, URY: 172}}, left: "NE", blind: true},
		{name: "an eighth of a turn, repeated", content: "/Pattern cs /P1 scn 100 100 100 100 re f", resources: cell([6]float64{h, h, -h, h, 150, 100}, 100, 100, nil),
			regions: []Rectangle{{LLX: 90, LLY: 90, URX: 210, URY: 172}}, left: "NE"}, // corners of other tiles show too

		{name: "a line", content: "/Pattern CS /P1 SCN 100 w 100 150 m 200 150 l S", resources: once, regions: leftOfSquare, left: "SE NE", blind: true},
		{name: "a line beside the region", content: "/Pattern CS /P1 SCN 100 w 100 150 m 200 150 l S", resources: once,
			regions: []Rectangle{{LLX: 90, LLY: 90, URX: 210, URY: 145}}, left: "NW NE", blind: true},
		{name: "text", content: "/Pattern cs /P1 scn BT /F1 140 Tf 100 100 Td (M) Tj ET", resources: once,
			regions: []Rectangle{{LLX: 90, LLY: 90, URX: 130, URY: 210}}, left: "SE NE", blind: true},
		{name: "the outline of text", content: "/Pattern CS /P1 SCN BT 1 Tr /F1 140 Tf 100 100 Td (M) Tj ET", resources: once,
			regions: []Rectangle{{LLX: 90, LLY: 90, URX: 130, URY: 210}}, left: "SE NE", blind: true},
		{name: "a stencil", content: "/Pattern cs /P1 scn q 100 0 0 100 100 100 cm BI /W 1 /H 1 /IM true /D [1 0] ID \x80 EI Q", resources: once,
			regions: leftOfSquare, left: "SE NE", blind: true},
		{name: "no colour of its own", content: "/Cs1 cs 1 0 0 /P1 scn 100 100 100 100 re f", regions: leftOfSquare, left: "SE NE",
			resources: func(d *Document) pdfDict {
				res := cell(at(100, 100), 1000, 1000, pdfDict{"/PaintType": 2})(d)
				res["/ColorSpace"] = pdfDict{"/Cs1": pdfArray{pdfName("/Pattern"), pdfName("/DeviceRGB")}}
				return res
			}},
		{name: "the colour a Q brings back", content: "/Pattern cs /P1 scn q 0.5 g 0 0 50 50 re f Q 100 100 100 100 re f", resources: once, regions: leftOfSquare, left: "SE NE"},
		{name: "another colour by then", content: "/Pattern cs /P1 scn 100 220 50 50 re f 0.5 g 100 100 100 100 re f", resources: once, regions: leftOfSquare, left: "SW SE NW NE", asItWas: true, blind: true},

		{name: "a form that inherits the colour", content: "/Pattern cs /P1 scn /Fm1 Do", regions: leftOfSquare, left: "SE NE", blind: true,
			resources: func(d *Document) pdfDict {
				res := once(d)
				res["/XObject"] = pdfDict{"/Fm1": asObject(d, formOf("100 100 100 100 re f", pdfArray{0, 0, 300, 300}, pdfDict{}, nil))}
				return res
			}},
		{name: "a form", content: "q 1 0 0 1 100 100 cm /Fm1 Do Q", regions: leftOfSquare, left: "SE NE",
			resources: func(d *Document) pdfDict {
				return pdfDict{"/XObject": pdfDict{"/Fm1": asObject(d, formOf("/Pattern cs /P1 scn 0 0 100 100 re f", pdfArray{0, 0, 100, 100}, cell(at(0, 0), 1000, 1000, nil)(d), nil))}}
			}},
		{name: "a form without resources", content: "/Fm1 Do", regions: leftOfSquare, left: "SE NE", blind: true,
			resources: func(d *Document) pdfDict {
				res := once(d)
				res["/XObject"] = pdfDict{"/Fm1": asObject(d, formOf(square, pdfArray{0, 0, 300, 300}, nil, nil))}
				return res
			}},
		{name: "a cell in a cell", content: "/Pattern cs /P2 scn 100 100 100 100 re f", regions: leftOfSquare, left: "SE NE",
			resources: func(d *Document) pdfDict {
				outer := quartersCell(at(100, 100), 1000, 1000, pdfDict{"/Resources": cell(at(0, 0), 1000, 1000, nil)(d)})
				outer.Data = []byte("/Pattern cs /P1 scn 0 0 100 100 re f")
				return pdfDict{"/Pattern": pdfDict{"/P2": asObject(d, outer)}}
			}},
		{name: "no path but n", content: "/Pattern cs /P1 scn 0 0 300 300 re n 100 100 100 100 re f", resources: tiled, regions: leftOfSquare, left: "SE NE"},
		{name: "a line in another colour", content: "/Pattern cs /P1 scn 0 0 300 300 re S 100 100 100 100 re f", resources: tiled, regions: leftOfSquare, left: "SE NE"},
		{name: "another colour for lines by then", content: "/Pattern CS /P1 SCN q 100 100 100 100 re W n 100 w 100 150 m 200 150 l S Q 0.5 G 100 w 0 250 m 300 250 l S", resources: tiled, regions: leftOfSquare, left: "SE NE"},
		{name: "text filled and outlined", content: "/Pattern cs /P1 scn BT 2 Tr /F1 140 Tf 100 100 Td (M) Tj ET", resources: once,
			regions: []Rectangle{{LLX: 90, LLY: 90, URX: 130, URY: 210}}, left: "SE NE", blind: true},
		{name: "text outlined and filled", content: "/Pattern CS /P1 SCN BT 2 Tr /F1 140 Tf 100 100 Td (M) Tj ET", resources: once,
			regions: []Rectangle{{LLX: 90, LLY: 90, URX: 130, URY: 210}}, left: "SE NE", blind: true},
		{name: "text that only clips", content: "/Pattern cs /P1 scn 100 100 100 100 re f BT 3 Tr /F1 140 Tf 100 100 Td (M) Tj ET", resources: tiled, regions: leftOfSquare, left: "SE NE"},
		{name: "a form that inherits the colour of lines", content: "/Pattern CS /P1 SCN /Fm1 Do", regions: leftOfSquare, left: "SE NE", blind: true,
			resources: func(d *Document) pdfDict {
				res := once(d)
				res["/XObject"] = pdfDict{"/Fm1": asObject(d, formOf("100 w 100 150 m 200 150 l S", pdfArray{0, 0, 300, 300}, pdfDict{}, nil))}
				return res
			}},
		{name: "a form with a place of its own", content: "/Pattern cs /P1 scn /Fm1 Do", regions: leftOfSquare, left: "SE NE", blind: true,
			resources: func(d *Document) pdfDict {
				res := tiled(d)
				res["/XObject"] = pdfDict{"/Fm1": asObject(d, formOf("0 0 300 300 re f", pdfArray{100, 100, 200, 200}, pdfDict{}, nil))}
				return res
			}},
		{name: "a stencil in an object", content: "/Pattern cs /P1 scn q 100 0 0 100 100 100 cm /Im0 Do Q", regions: leftOfSquare, left: "SE NE", blind: true,
			resources: func(d *Document) pdfDict {
				res := once(d)
				res["/XObject"] = pdfDict{"/Im0": asObject(d, &pdfStream{Dict: pdfDict{"/Subtype": pdfName("/Image"), "/Width": 8, "/Height": 1, "/ImageMask": true, "/BitsPerComponent": 1}, Data: []byte{0}, Decoded: true})}
				return res
			}},
		{name: "an image has its own colours", content: "/Pattern cs /P1 scn q 300 0 0 300 0 0 cm /Im0 Do Q 100 100 100 100 re f", regions: leftOfSquare, left: "SE NE", blind: true,
			resources: func(d *Document) pdfDict {
				res := tiled(d)
				res["/XObject"] = pdfDict{"/Im0": asObject(d, grayPhoto(20, 20, nil))}
				return res
			}},
		{name: "an inline stencil with long names", content: "/Pattern cs /P1 scn q 100 0 0 100 100 100 cm BI /Width 1 /Height 1 /ImageMask true ID \x00 EI Q", resources: once,
			regions: leftOfSquare, left: "SE NE", blind: true},
		{name: "an inline image has its own colours", content: "/Pattern cs /P1 scn q 300 0 0 300 0 0 cm BI /W 1 /H 1 /CS /G /BPC 8 ID \x80 EI Q 100 100 100 100 re f", resources: tiled,
			regions: leftOfSquare, left: "SE NE", blind: true},
		{name: "a box given from its far corner", content: square, resources: cell(at(100, 100), 1000, 1000, pdfDict{"/BBox": pdfArray{100, 100, 0, 0}}), regions: leftOfSquare, left: "SE NE"},
		{name: "what the shape leaves out of one tile", content: "/Pattern cs /P1 scn 100 100 100 50 re f", resources: once,
			regions: []Rectangle{{LLX: 90, LLY: 90, URX: 150, URY: 140}}, left: "SE NW NE"},
		{name: "the lower halves of two tiles", content: "/Pattern cs /P1 scn 0 0 100 200 re f", resources: tiled,
			regions: []Rectangle{{URX: 100, URY: 50}, {LLY: 100, URX: 100, URY: 150}}, left: "NW NE"},
		{name: "the upper halves of two tiles", content: "/Pattern cs /P1 scn 0 0 100 200 re f", resources: tiled,
			regions: []Rectangle{{LLY: 50, URX: 100, URY: 100}, {LLY: 150, URX: 100, URY: 200}}, left: "SW SE"},
		{name: "tiles that lie over each other", content: "/Pattern cs /P1 scn 60 0 40 100 re f", resources: cell(at(0, 0), 60, 100, nil),
			regions: []Rectangle{{LLX: 50, URX: 110, URY: 50}}, left: "NW NE", blind: true},
		{name: "a cell the resources hold in place of a number", content: square, regions: leftOfSquare, left: "SE NE",
			resources: func(d *Document) pdfDict {
				res := once(d)
				patterns := asObject(d, res["/Pattern"])
				res["/Pattern"] = patterns
				return res
			}},
	})
}

func TestRedactionReachesTheGroupOfASoftMask(t *testing.T) {
	masked := func(entries pdfDict) func(d *Document) pdfDict {
		return func(d *Document) pdfDict {
			return pdfDict{"/ExtGState": pdfDict{"/GS1": asObject(d, maskState(d, quartersGroup(entries)))}}
		}
	}
	const fill = " 0.5 g 0 0 300 300 re f"
	runPainted(t, []paintedCase{
		{name: "on the page", content: "1 0 0 1 100 100 cm /GS1 gs" + fill, resources: masked(nil), regions: leftOfSquare, left: "SE NE"},
		{name: "a region clear of where it would be without the matrix", content: "1 0 0 1 100 100 cm /GS1 gs" + fill, resources: masked(nil),
			regions: []Rectangle{{LLX: 103, LLY: 103, URX: 150, URY: 210}}, left: "SE NE"},
		{name: "a matrix of its own", content: "/GS1 gs" + fill, resources: masked(pdfDict{"/Matrix": pdfArray{-1, 0, 0, 1, 200, 100}}), regions: leftOfSquare, left: "SW NW"},
		{name: "the matrix when it is set", content: "q 1 0 0 1 100 100 cm /GS1 gs 1 0 0 1 -100 -100 cm" + fill + " Q", resources: masked(nil), regions: leftOfSquare, left: "SE NE"},
		{name: "a matrix with a zero below zero", content: "/GS1 gs" + fill, resources: masked(pdfDict{"/Matrix": pdfArray{-1, math.Copysign(0, -1), 0, 1, 200, 100}}), regions: leftOfSquare, left: "SW NW"},
		{name: "no region over it", content: "/GS1 gs" + fill, resources: masked(nil), regions: leftOfSquare, left: "SW SE NW NE", asItWas: true},
		{name: "cut by the clip", content: "150 100 50 100 re W n 1 0 0 1 100 100 cm /GS1 gs" + fill, resources: masked(nil), regions: leftOfSquare, left: "SW SE NW NE", asItWas: true, blind: true},
		{name: "set in two places", content: "q 1 0 0 1 100 100 cm /GS1 gs" + fill + " Q q 1 0 0 1 50 100 cm /GS1 gs" + fill + " Q", resources: masked(nil),
			regions: []Rectangle{{LLX: 40, LLY: 90, URX: 150, URY: 210}}, left: "SE NE"},
		{name: "set where it shows too", content: "q 1 0 0 1 100 100 cm /GS1 gs" + fill + " Q q 1 0 0 1 200 100 cm /GS1 gs" + fill + " Q", resources: masked(nil),
			regions: leftOfSquare, left: "SW SE NW NE"},
		{name: "set twice in one place", content: "1 0 0 1 100 100 cm /GS1 gs" + fill + " /GS1 gs" + fill, resources: masked(nil), regions: leftOfSquare, left: "SE NE", asItWas: true},
		{name: "two states with one group", content: "1 0 0 1 100 100 cm q /GS1 gs" + fill + " Q /GS2 gs 0 g 0 0 100 100 re f", regions: leftOfSquare, left: "SE NE",
			resources: func(d *Document) pdfDict {
				one := maskState(d, quartersGroup(nil))
				two := maps.Clone(one)
				two["/ca"] = 0.5
				return pdfDict{"/ExtGState": pdfDict{"/GS1": one, "/GS2": two}}
			}},
		{name: "in a form", content: "1 0 0 1 100 100 cm /Fm1 Do", regions: leftOfSquare, left: "SE NE",
			resources: func(d *Document) pdfDict {
				return pdfDict{"/XObject": pdfDict{"/Fm1": asObject(d, formOf("/GS1 gs 0.5 g 0 0 100 100 re f", pdfArray{0, 0, 100, 100}, masked(nil)(d), nil))}}
			}},
		{name: "a pattern in the group", content: "1 0 0 1 100 100 cm /GS1 gs" + fill, regions: leftOfSquare, left: "SE NE",
			resources: func(d *Document) pdfDict {
				group := quartersGroup(pdfDict{"/Resources": pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, quartersCell(identityMatrix(), 1000, 1000, nil))}}})
				group.Data = []byte("/Pattern cs /P1 scn 0 0 100 100 re f")
				return pdfDict{"/ExtGState": pdfDict{"/GS1": maskState(d, group)}}
			}},
	})
}

// The pixels of an image in a cell, as a browser prints a scan.
func TestRedactionOverwritesTheImageOfAPattern(t *testing.T) {
	d, p := contentPage(t, "0.24 0 0 -0.24 0 300 cm /Pattern cs /P1 scn 0 0 1250 1250 re f", func(d *Document) pdfDict {
		cell := &pdfStream{Dict: pdfDict{"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1,
			"/BBox": pdfArray{0, 0, 20, 20}, "/XStep": 20, "/YStep": 20, "/Matrix": pdfArray{15, 0, 0, -15, 0, 300},
			"/Resources": pdfDict{"/XObject": pdfDict{"/Im0": asObject(d, grayPhoto(20, 20, nil))}}},
			Data: []byte("20 0 0 -20 0 20 cm /Im0 Do"), Decoded: true}
		return pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, cell)}}
	})
	redactOver(t, p, Rectangle{LLX: 0, LLY: 0, URX: 150, URY: 300})
	_, back := redactedFile(t, d)
	st := onlyImage(t, back)
	if n := zeros(t, st); n != 200 {
		t.Errorf("%d samples are gone, want 200", n)
	}
	if pix, _ := decodeStreamOnce(st); pix[0] != 0 || pix[19] == 0 {
		t.Errorf("the first row is %v: the wrong half is gone", pix[:20])
	}
}

// Who else paints with the pattern or sets the state keeps all of it, and who
// only lists it does not keep what is gone.
func TestRedactedCellInSharedResources(t *testing.T) {
	for name, kind := range map[string]struct {
		content string
		res     func(d *Document) pdfDict
	}{
		"a pattern": {"/Pattern cs /P1 scn 100 100 100 100 re f", func(d *Document) pdfDict {
			return pdfDict{"/Pattern": asObject(d, pdfDict{"/P1": asObject(d, quartersCell([6]float64{1, 0, 0, 1, 100, 100}, 1000, 1000, nil))})}
		}},
		"a soft mask": {"1 0 0 1 100 100 cm /GS1 gs 0.5 g 0 0 100 100 re f", func(d *Document) pdfDict {
			return pdfDict{"/ExtGState": asObject(d, pdfDict{"/GS1": asObject(d, maskState(d, quartersGroup(nil)))})}
		}},
	} {
		for second, want := range map[string]string{"": "SE NE", kind.content: "SW SE NW NE"} {
			t.Run(name+" "+want, func(t *testing.T) {
				d, p := contentPage(t, kind.content, func(d *Document) pdfDict { return pdfDict{} })
				mustT(t, d.AddBlankPage(300, 300))
				res := asObject(d, kind.res(d))
				p.pageDict()["/Resources"] = res
				other := pageOf(t, d, 2)
				other.pageDict()["/Resources"] = res
				mustT(t, replacePageContents(other, []byte(second)))
				redactOver(t, p, leftOfSquare...)
				file, back := redactedFile(t, d)
				if got := marksIn(file); got != want {
					t.Errorf("the file has the marks %q, want %q", got, want)
				}
				if n := len(back.paintedStreams(t, pageOf(t, back, 2))); want != "SE NE" && n != 1 {
					t.Errorf("the second page lists %d patterns or states, want the one it had", n)
				}
				// Whatever the second page has, the first one shows half.
				marks := ""
				for _, st := range back.paintedStreams(t, pageOf(t, back, 1)) {
					marks += string(decodedStreamData(st))
				}
				if strings.Contains(marks, "ZQSW") || strings.Contains(marks, "ZQNW") || !strings.Contains(marks, "ZQSE") {
					t.Errorf("the redacted page paints with %s", marks)
				}
			})
		}
	}
}

// paintedStreams returns the cells and groups the resources of a page list.
func (d *Document) paintedStreams(t *testing.T, p *Page) []*pdfStream {
	t.Helper()
	var out []*pdfStream
	res := p.pageResources()
	patterns, _ := resolveRefToDict(d.objects, res["/Pattern"])
	for _, v := range patterns {
		out = append(out, resolveRef(d.objects, v).(*pdfStream))
	}
	states, _ := resolveRefToDict(d.objects, res["/ExtGState"])
	for _, v := range states {
		group, _ := maskGroup(d.objects, v)
		out = append(out, group)
	}
	return out
}

// An appearance stream paints with patterns too, its own or, when it has no
// resources, the page's.
func TestRedactionReachesTheCellOfAnAppearance(t *testing.T) {
	for _, own := range []bool{true, false} {
		d, p := contentPage(t, "", func(d *Document) pdfDict { return pdfDict{} })
		res := pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, quartersCell(identityMatrix(), 1000, 1000, nil))}}
		form := formOf("/Pattern cs /P1 scn 0 0 100 100 re f", pdfArray{0, 0, 100, 100}, nil, nil)
		if own {
			form.Dict["/Resources"] = res
		} else {
			p.pageDict()["/Resources"] = res
		}
		a := NewStampAnnotation(p, Rectangle{LLX: 100, LLY: 100, URX: 200, URY: 200}, StampNameDraft)
		mustT(t, p.Annotations().Add(a))
		a.annotationBaseRef().dict["/AP"] = pdfDict{"/N": asObject(d, form)}
		redactOver(t, p, leftOfSquare...)
		file, _ := redactedFile(t, d)
		if got := marksIn(file); got != "SE NE" {
			t.Errorf("own resources %v: the file has the marks %q, want \"SE NE\"", own, got)
		}
	}
}

// What cannot be placed is refused by both calls, with the document as it was.
func TestRedactionRefusesACellItCannotPlace(t *testing.T) {
	page := func(t *testing.T, content string, res func(d *Document) pdfDict) *Document {
		d, p := contentPage(t, content, res)
		redactOver(t, p, leftOfSquare...)
		return d
	}
	pattern := func(cell *pdfStream) func(d *Document) pdfDict {
		return func(d *Document) pdfDict { return pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, cell)}} }
	}
	mask := func(group *pdfStream) func(d *Document) pdfDict {
		return func(d *Document) pdfDict { return pdfDict{"/ExtGState": pdfDict{"/GS1": maskState(d, group)}} }
	}
	deep := func(d *Document) pdfDict {
		res := pattern(quartersCell(identityMatrix(), 1000, 1000, nil))(d)
		for range maxFormRedactDepth {
			cell := quartersCell(identityMatrix(), 1000, 1000, pdfDict{"/Resources": res, "/BBox": pdfArray{0, 0, 300, 300}})
			cell.Data = []byte("/Pattern cs /P1 scn 0 0 300 300 re f")
			res = pattern(cell)(d)
		}
		return res
	}
	const square = "/Pattern cs /P1 scn 100 100 100 100 re f"
	for _, c := range []struct {
		name, content, says string
		res                 func(d *Document) pdfDict
	}{
		{"a cell without a box", square, `tiling pattern "/P1"`, pattern(quartersCell(identityMatrix(), 100, 100, pdfDict{"/BBox": nil}))},
		{"too many tiles", "/Pattern cs /P1 scn 99 99 100 100 re f", "repeated too often", pattern(quartersCell(identityMatrix(), 0.001, 0.001, nil))},
		{"a group without a box", "/GS1 gs 0 0 300 300 re f", `graphics state "/GS1"`, mask(quartersGroup(pdfDict{"/BBox": nil}))},
		{"a group with no way back", "1 0 0 1 100 100 cm /GS1 gs 0 0 300 300 re f", `graphics state "/GS1"`, mask(quartersGroup(pdfDict{"/Matrix": pdfArray{1, 1, 1, 1, 0, 0}}))},
		{"cells in cells", square, "", deep},
		{"a cell in a cell without a box", square, `tiling pattern "/P1"`, func(d *Document) pdfDict {
			outer := quartersCell(identityMatrix(), 1000, 1000, pdfDict{"/BBox": pdfArray{0, 0, 300, 300},
				"/Resources": pattern(quartersCell(identityMatrix(), 100, 100, pdfDict{"/BBox": nil}))(d)})
			outer.Data = []byte(square)
			return pattern(outer)(d)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for call, err := range map[string]error{
				"ValidateRedactions": page(t, c.content, c.res).ValidateRedactions(),
				"ApplyRedactions":    page(t, c.content, c.res).ApplyRedactions(),
			} {
				if err == nil || !strings.Contains(err.Error(), c.says) {
					t.Errorf("%s: %v, want an error with %q", call, err, c.says)
				}
			}
			// Away from the region nothing is refused.
			d, p := contentPage(t, c.content, c.res)
			redactOver(t, p, Rectangle{LLX: 290, LLY: 290, URX: 299, URY: 299})
			if strings.Contains(c.content, "0 0 300 300 re") {
				return
			}
			mustT(t, d.ValidateRedactions())
			mustT(t, d.ApplyRedactions())
		})
	}
}

// A copy costs a placement of the page's budget, as a form does.
func TestCellsAndGroupsTakeFromTheBudget(t *testing.T) {
	d, p := contentPage(t, "", func(d *Document) pdfDict {
		return pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, quartersCell(identityMatrix(), 1000, 1000, nil))}}
	})
	spent := &formRedactBudget{}
	for spent.consume() == nil {
	}
	for budget, ok := range map[*formRedactBudget]bool{{}: true, spent: false} {
		_, err := redactPaintSources(d, []byte("/Pattern cs /P1 scn 0 0 100 100 re f"), identityMatrix(), quadsOf([]Rectangle{{URX: 50, URY: 50}}),
			maps.Clone(p.pageResources()), nil, 0, budget)
		if (err == nil) != ok {
			t.Errorf("with a budget that allows it %v: %v", ok, err)
		}
	}
}

// A call that takes text alone reaches into a form, and leaves what the form
// paints with.
func TestReplacingTextLeavesTheCellsOfAForm(t *testing.T) {
	d, _ := contentPage(t, "/Fm1 Do", func(d *Document) pdfDict {
		return pdfDict{"/XObject": pdfDict{"/Fm1": asObject(d, formOf("/Pattern cs /P1 scn 0 0 100 100 re f 0 g BT /F1 12 Tf 10 10 Td (WORD) Tj ET", pdfArray{0, 0, 100, 100},
			pdfDict{"/Font": helvetica(), "/Pattern": pdfDict{"/P1": asObject(d, quartersCell(identityMatrix(), 1000, 1000, nil))}}, nil))}}
	})
	n, err := d.ReplaceText("WORD", "word")
	mustT(t, err)
	file := savedFile(t, d)
	back, err := OpenStream(strings.NewReader(string(file)))
	mustT(t, err)
	cells := 0
	for _, o := range back.objects {
		if st, ok := o.Value.(*pdfStream); ok && st.Dict["/PatternType"] != nil {
			cells++
		}
	}
	if got := marksIn(file); n != 1 || cells != 1 || got != "SW SE NW NE" {
		t.Errorf("%d words replaced, and the file has %d cells with the marks %q", n, cells, got)
	}
}

// A state without a soft mask has no content, and stays listed as any resource
// nothing uses does.
func TestRedactionKeepsStatesWithoutAMask(t *testing.T) {
	d, p := contentPage(t, "q 1 0 0 1 100 100 cm /GS1 gs 0.5 g 0 0 40 40 re f Q", func(d *Document) pdfDict {
		return pdfDict{"/ExtGState": pdfDict{"/GS1": maskState(d, quartersGroup(nil)), "/GS2": asObject(d, pdfDict{"/ca": 0.5})}}
	})
	redactOver(t, p, leftOfSquare...)
	_, back := redactedFile(t, d)
	states, _ := resolveRefToDict(back.objects, pageOf(t, back, 1).pageResources()["/ExtGState"])
	if states["/GS2"] == nil {
		t.Errorf("the state is gone: %v", states)
	}
}

// What a group draws from the resources of the page goes with the group, from
// the dictionary another page shares as well.
func TestWhatAGroupDrewLeavesSharedResources(t *testing.T) {
	d, p := contentPage(t, "q 1 0 0 1 100 100 cm /GS1 gs 0.5 g 0 0 100 100 re f Q", func(d *Document) pdfDict { return pdfDict{} })
	group := quartersGroup(pdfDict{"/Resources": nil})
	delete(group.Dict, "/Resources")
	group.Data = []byte("/Fm1 Do")
	res := asObject(d, pdfDict{
		"/XObject":   asObject(d, pdfDict{"/Fm1": asObject(d, formOf(quartersContent, pdfArray{0, 0, 100, 100}, pdfDict{"/Font": helvetica()}, nil))}),
		"/ExtGState": asObject(d, pdfDict{"/GS1": asObject(d, maskState(d, group))}),
	})
	p.pageDict()["/Resources"] = res
	mustT(t, d.AddBlankPage(300, 300))
	pageOf(t, d, 2).pageDict()["/Resources"] = res
	redactOver(t, p, Rectangle{LLX: 90, LLY: 90, URX: 210, URY: 210})
	file, _ := redactedFile(t, d)
	if got := marksIn(file); got != "" {
		t.Errorf("the file has the marks %q, want none", got)
	}
}

// What is hidden of a cell is not what is hidden of the page where the cell
// lies: a copy made inside of it is not for the page.
func TestRedactionOfAFormInACellAndOnThePage(t *testing.T) {
	d, p := contentPage(t, "/Pattern cs /P1 scn 0 0 150 100 re f /Fm1 Do", func(d *Document) pdfDict {
		form := pdfDict{"/Fm1": asObject(d, formOf(quartersContent, pdfArray{0, 0, 100, 100}, pdfDict{"/Font": helvetica()}, nil))}
		cell := quartersCell(identityMatrix(), 100, 100, pdfDict{"/Resources": pdfDict{"/XObject": form}})
		cell.Data = []byte("/Fm1 Do")
		return pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, cell)}, "/XObject": maps.Clone(form)}
	})
	redactOver(t, p, Rectangle{URX: 100, URY: 50})
	file, back := redactedFile(t, d)
	if got := marksIn(file); got != "SW NW NE" {
		t.Errorf("the file has the marks %q, want \"SW NW NE\"", got)
	}
	text, err := pageOf(t, back, 1).ExtractText()
	mustT(t, err)
	if got := strings.Join(strings.Fields(text), " "); got != "ZQNW ZQNE" {
		t.Errorf("the page has %q, want \"ZQNW ZQNE\"", got)
	}
}

// The check goes by where content is on the page, with every matrix on the way:
// an image that cannot be decoded is refused under the region and not beside it.
func TestValidationFindsContentWhereItIs(t *testing.T) {
	bad := func(d *Document) pdfDict {
		return pdfDict{"/XObject": pdfDict{"/Im0": asObject(d, &pdfStream{Dict: pdfDict{"/Subtype": pdfName("/Image"), "/Width": 64, "/Height": 64,
			"/BitsPerComponent": 8, "/ColorSpace": pdfName("/DeviceGray"), "/Filter": pdfName("/DCTDecode")}, Data: []byte("no image")})}}
	}
	const draw = "q 40 0 0 40 0 0 cm /Im0 Do Q"
	moved := pdfArray{1, 0, 0, 1, 100, 100}
	box := pdfArray{0, 0, 100, 100}
	for name, c := range map[string]struct {
		content string
		res     func(d *Document) pdfDict
	}{
		"a form drawn under a matrix": {"1 0 0 1 100 100 cm /Fm1 Do", func(d *Document) pdfDict {
			return pdfDict{"/XObject": pdfDict{"/Fm1": asObject(d, formOf(draw, box, bad(d), nil))}}
		}},
		"a form with a matrix": {"/Fm1 Do", func(d *Document) pdfDict {
			return pdfDict{"/XObject": pdfDict{"/Fm1": asObject(d, formOf(draw, box, bad(d), pdfDict{"/Matrix": moved}))}}
		}},
		"a cell": {"/Pattern cs /P1 scn 0 0 300 300 re f", func(d *Document) pdfDict {
			cell := quartersCell([6]float64{1, 0, 0, 1, 100, 100}, 1000, 1000, pdfDict{"/Resources": bad(d)})
			cell.Data = []byte(draw)
			return pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, cell)}}
		}},
		"a group": {"1 0 0 1 100 100 cm /GS1 gs 0 g 0 0 100 100 re f", func(d *Document) pdfDict {
			group := quartersGroup(pdfDict{"/Resources": bad(d)})
			group.Data = []byte(draw)
			return pdfDict{"/ExtGState": pdfDict{"/GS1": maskState(d, group)}}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for region, ok := range map[Rectangle]bool{{LLX: 90, LLY: 90, URX: 120, URY: 150}: false, {LLX: 150, LLY: 150, URX: 190, URY: 190}: true} {
				d, p := contentPage(t, c.content, c.res)
				redactOver(t, p, region)
				if err := d.ValidateRedactions(); (err == nil) != ok {
					t.Errorf("ValidateRedactions over %v: %v", region, err)
				}
				if err := d.ApplyRedactions(); (err == nil) != ok {
					t.Errorf("ApplyRedactions over %v: %v", region, err)
				}
			}
		})
	}
}

// What is hidden of a cell of 100 by 100, for paints given by their two boxes.
func TestHiddenPartOfACell(t *testing.T) {
	rect := func(x0, y0, x1, y1 float64) Rectangle { return Rectangle{LLX: x0, LLY: y0, URX: x1, URY: y1} }
	first := rect(0, 0, 100, 100) // the first tile, which the region covers
	for _, c := range []struct {
		name   string
		cell   Rectangle
		paints []tilingPaint
		region Rectangle
		want   []Rectangle
	}{
		{"one tile", first, []tilingPaint{{box: first, lattice: first}}, rect(0, 0, 50, 100), []Rectangle{rect(0, 0, 50, 100)}},
		{"a whole tile beside", first, []tilingPaint{{box: first, lattice: first}, {box: rect(100, 0, 200, 100), lattice: rect(100, 0, 200, 100)}}, first, nil},
		// A shape that leans reaches less far than its box.
		{"half a tile by the lattice", first, []tilingPaint{{box: first, lattice: first}, {box: rect(100, 0, 300, 100), lattice: rect(100, 0, 150, 100)}}, first,
			[]Rectangle{rect(51, 0, 100, 100)}},
		{"half a tile by the box", first, []tilingPaint{{box: first, lattice: first}, {box: rect(100, 0, 150, 100), lattice: rect(100, 0, 300, 100)}}, first,
			[]Rectangle{rect(51, 0, 100, 100)}},
		{"a cell on the other side of its origin", rect(-100, -100, 0, 0), []tilingPaint{{box: first, lattice: first}, {box: rect(100, 0, 150, 100), lattice: rect(100, 0, 150, 100)}}, first,
			[]Rectangle{rect(-49, -100, 0, 0)}},
		// The upper half of the cell shows in neither tile, and is under no
		// region there.
		{"a part under no region", first, []tilingPaint{{box: rect(0, 0, 100, 50), lattice: rect(0, 0, 100, 50)}, {box: rect(100, 0, 150, 49), lattice: rect(100, 0, 150, 49)}}, rect(0, 0, 100, 50),
			[]Rectangle{rect(51, 0, 100, 50)}},
	} {
		u := &tilingUse{box: &c.cell, m: identityMatrix(), inv: identityMatrix(), xstep: 100, ystep: 100, paints: c.paints}
		got, err := u.hidden(quadsOf([]Rectangle{c.region}), new(int))
		mustT(t, err)
		var boxes []Rectangle
		for _, q := range got {
			boxes = append(boxes, rectOfQuad(q))
		}
		if !slices.Equal(boxes, c.want) {
			t.Errorf("%s: %v, want %v", c.name, boxes, c.want)
		}
	}
}

// Tiles a region cuts are kept to a limit, past which a cell is refused when
// what is hidden of it depends on them.
func TestCutTilesAreKeptToALimit(t *testing.T) {
	defer func(n int) { maxTilesCut = n }(maxTilesCut)
	rect := func(x0, y0, x1, y1 float64) Rectangle { return Rectangle{LLX: x0, LLY: y0, URX: x1, URY: y1} }
	paint := func(r Rectangle) tilingPaint { return tilingPaint{box: r, lattice: r} }
	// The left halves of five tiles, each twice.
	var halves []tilingPaint
	for i := range 10 {
		x := float64(i/2) * 100
		halves = append(halves, paint(rect(x, 0, x+50-float64(i%2), 100)))
	}
	foot := rect(0, 0, 500, 20) // a region over the lower part of them all
	for _, c := range []struct {
		name    string
		kept    int
		paints  []tilingPaint
		regions []Rectangle
		hides   bool
		err     error
	}{
		{"as many as are kept", 5, halves, []Rectangle{foot}, true, nil},
		{"more than are kept", 4, halves, []Rectangle{foot}, false, errCellCount},
		{"and a tile under a region", 3, halves, []Rectangle{foot, rect(400, 0, 500, 100)}, true, nil},
		{"and tiles under none", 1, []tilingPaint{paint(rect(0, 0, 50, 100)), paint(rect(100, 30, 150, 100)), paint(rect(200, 30, 250, 100))}, []Rectangle{rect(0, 0, 100, 20)}, true, nil},
		{"and a whole tile beside", 4, append(slices.Clone(halves), paint(rect(500, 0, 600, 100))), []Rectangle{foot}, false, nil},
		{"and the other halves beside", 4, append(slices.Clone(halves), paint(rect(500, 0, 560, 100)), paint(rect(640, 0, 700, 100))), []Rectangle{foot}, false, nil},
	} {
		maxTilesCut = c.kept
		cell := rect(0, 0, 100, 100)
		u := &tilingUse{box: &cell, m: identityMatrix(), inv: identityMatrix(), xstep: 100, ystep: 100, paints: c.paints}
		got, err := u.hidden(quadsOf(c.regions), new(int))
		if (len(got) > 0) != c.hides || err != c.err {
			t.Errorf("%s: %v, %v", c.name, got, err)
		}
	}
}

// The hidden part by its definition, point by point: what lies under a region
// in some tile and shows in none is hidden, and what shows in one is not.
func TestHiddenPartPointByPoint(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	rect := func(size float64) Rectangle {
		x, y := r.Float64()*100, r.Float64()*100
		return Rectangle{LLX: x, LLY: y, URX: x + 1 + r.Float64()*size, URY: y + 1 + r.Float64()*size}
	}
	in := func(q Rectangle, x, y float64) bool { return x > q.LLX && x < q.URX && y > q.LLY && y < q.URY }
	matrices := [][6]float64{identityMatrix(), {1, 0, 0, 1, 7, 3}, {0, 1, -1, 0, 50, 0}, {.8, .6, -.6, .8, 3, 4}, {.5, .2, 0, 2, 1, 1}}
	steps := []float64{0, 3, 7, 12, 25, 60, 200}
	points := 0
	for n := range 4000 {
		u := newTilingUse(nil, quartersCell(matrices[r.Intn(len(matrices))], steps[r.Intn(len(steps))], steps[r.Intn(len(steps))],
			pdfDict{"/BBox": pdfArray{0, 0, 2 + r.Float64()*30, 2 + r.Float64()*30}}), identityMatrix())
		for range 1 + r.Intn(3) {
			box := rect(60)
			u.paints = append(u.paints, tilingPaint{box: box, lattice: rectUnder(box, u.inv)})
		}
		regions := []Rectangle{rect(80)}
		if p := u.paints[0].box; r.Intn(2) == 0 { // all of a shape but its upper edge
			regions = append(regions, Rectangle{LLX: p.LLX - 1, LLY: p.LLY - 1, URX: p.URX + 1, URY: p.URY - r.Float64()})
		}
		quads := quadsOf(regions)
		hidden, err := u.hidden(quads, new(int))
		mustT(t, err)
		if !slices.ContainsFunc(u.paints, func(p tilingPaint) bool { return underAny(p.box, quads) }) {
			if hidden != nil {
				t.Fatalf("case %d: %v hidden with no region over a shape", n, hidden)
			}
			continue
		}
		cell := rectUnder(*u.box, u.m)
		for range 30 {
			x, y := cell.LLX+r.Float64()*(cell.URX-cell.LLX), cell.LLY+r.Float64()*(cell.URY-cell.LLY)
			shows, under, tiles := false, false, map[tileAt]bool{}
			for _, p := range u.paints {
				i0, i1, j0, j1 := u.span(p.lattice)
				for j := j0; j <= j1; j++ {
					for i := i0; i <= i1; i++ {
						tile := moved(*u.box, i*u.xstep, j*u.ystep)
						if !overlap(tile, p.lattice) || !overlap(rectUnder(tile, u.m), p.box) {
							continue
						}
						tiles[tileAt{i, j}] = true
						px, py := x+i*u.xstep*u.m[0]+j*u.ystep*u.m[2], y+i*u.xstep*u.m[1]+j*u.ystep*u.m[3]
						covered := slices.ContainsFunc(regions, func(q Rectangle) bool { return in(q, px, py) })
						painted := in(widened(intersectRects(p.box, rectUnder(intersectRects(tile, p.lattice), u.m)), 1, 1), px, py)
						under, shows = under || covered, shows || painted && !covered
					}
				}
			}
			got := slices.ContainsFunc(hidden, func(q QuadPoint) bool { return in(rectOfQuad(q), x, y) })
			if got {
				points++
			}
			if got && shows && len(tiles) > 1 || !got && under && !shows {
				t.Fatalf("case %d: point %v, %v hidden %v, though it shows %v and is under a region %v", n, x, y, got, shows, under)
			}
		}
	}
	if points < 1000 {
		t.Errorf("only %d points were hidden", points)
	}
}

// Edges that meet but for the rounding of a matrix are not apart.
func TestEdgesMeetWithinASlack(t *testing.T) {
	a, b := Rectangle{URX: 0.3, URY: 1}, Rectangle{URX: math.Nextafter(0.3, 1), URY: 1}
	if !contains(a, b) {
		t.Errorf("%v does not hold %v", a, b)
	}
	if next := (Rectangle{LLX: 0.3, URX: 1, URY: 1}); overlap(b, next) {
		t.Errorf("%v lies in %v", b, next)
	}
	if left := cutOut([]Rectangle{b}, a); len(left) != 0 {
		t.Errorf("a sliver is left: %v", left)
	}
}

// A cell with nothing to paint on is no reason to refuse.
func TestRedactionPassesOverACellThatPaintsNothing(t *testing.T) {
	for _, entries := range []pdfDict{{"/Matrix": pdfArray{1, 1, 1, 1, 0, 0}}, {"/BBox": pdfArray{0, 0, 0, 100}}} {
		d, p := contentPage(t, "/Pattern cs /P1 scn 100 100 100 100 re f", func(d *Document) pdfDict {
			return pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, quartersCell(identityMatrix(), 100, 100, entries))}}
		})
		redactOver(t, p, leftOfSquare...)
		redactedFile(t, d)
	}
	// Nor is a shape the region covers, whose pattern goes with it.
	d, p := contentPage(t, "/Pattern cs /P1 scn 100 100 40 100 re f", func(d *Document) pdfDict {
		return pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, quartersCell(identityMatrix(), 100, 100, pdfDict{"/BBox": nil}))}}
	})
	redactOver(t, p, leftOfSquare...)
	if file, _ := redactedFile(t, d); marksIn(file) != "" {
		t.Errorf("the file has the marks %q", marksIn(file))
	}
}

// Where a form is on the page depends on the forms around it: a copy made of it
// in one place is not for another.
func TestRedactionOfAFormInAFormDrawnTwice(t *testing.T) {
	d, p := contentPage(t, "/Fm1 Do 1 0 0 1 150 0 cm /Fm1 Do", func(d *Document) pdfDict {
		inner := asObject(d, formOf(quartersContent, pdfArray{0, 0, 100, 100}, pdfDict{"/Font": helvetica()}, nil))
		outer := asObject(d, formOf("/Fm2 Do", pdfArray{0, 0, 100, 100}, pdfDict{"/XObject": pdfDict{"/Fm2": inner}}, nil))
		return pdfDict{"/XObject": pdfDict{"/Fm1": outer}}
	})
	redactOver(t, p, Rectangle{LLX: 0, LLY: 0, URX: 50, URY: 100}, Rectangle{LLX: 200, LLY: 0, URX: 250, URY: 100})
	_, back := redactedFile(t, d)
	for place, want := range map[Rectangle]string{{URX: 150, URY: 100}: "ZQNE ZQSE", {LLX: 150, URX: 300, URY: 100}: "ZQNW ZQSW"} {
		text, err := pageOf(t, back, 1).ExtractText(TextExtractOptions{Rectangle: &place})
		mustT(t, err)
		if got := strings.Join(strings.Fields(text), " "); got != want {
			t.Errorf("at %v the page has %q, want %q", place, got, want)
		}
	}
}

// Shapes and images in a form that leans are compared with a region as they
// lie on the page.
func TestRedactionOfAFormThatLeans(t *testing.T) {
	const turn = "0.70710678 0.70710678 -0.70710678 0.70710678 150 100 cm /Fm1 Do"
	page := func() (*Document, *Page) {
		return contentPage(t, turn, func(d *Document) pdfDict {
			return pdfDict{"/XObject": pdfDict{"/Fm1": asObject(d, formOf(quartersContent+" q 40 0 0 40 55 55 cm /Im0 Do Q", pdfArray{0, 0, 100, 100},
				pdfDict{"/Font": helvetica(), "/XObject": pdfDict{"/Im0": asObject(d, grayPhoto(20, 20, nil))}}, nil))}}
		})
	}
	region := Rectangle{LLX: 50, LLY: 90, URX: 250, URY: 172}
	_, before := page()
	d, p := page()
	redactOver(t, p, region)
	file, back := redactedFile(t, d)
	if got := marksIn(file); got != "NE" {
		t.Errorf("the file has the marks %q, want \"NE\"", got)
	}
	sameOutside(t, before, pageOf(t, back, 1), []Rectangle{region})
	if n := zeros(t, onlyImage(t, back)); n != 0 {
		t.Errorf("%d samples of the image beside the region are gone", n)
	}
}

// The copies of a pattern and of a state do not make marked content count as
// changed, so that its element keeps the text it stands for.
func TestRedactedCellLeavesMarkedContentAsItIs(t *testing.T) {
	for _, with := range []string{"/Pattern cs /P1 scn ", "/GS1 gs 0.5 g "} {
		redactTwoFigures(t, with)
	}
}

func redactTwoFigures(t *testing.T, with string) {
	d, p := contentPage(t, "", func(d *Document) pdfDict {
		at := [6]float64{1, 0, 0, 1, 100, 100}
		return pdfDict{"/Pattern": pdfDict{"/P1": asObject(d, quartersCell(at, 1000, 1000, nil))},
			"/ExtGState": pdfDict{"/GS1": maskState(d, quartersGroup(pdfDict{"/Matrix": numberArray(at)}))}}
	})
	d.TaggedContent()
	for what, content := range map[string]string{
		keptMark: with + "160 110 30 80 re f\n", removedMark: with + "100 100 100 100 re f\n"} {
		el, err := p.TagContent(nil, StructFigure, func() error { return p.appendToContentStream([]byte(content)) })
		mustT(t, err)
		el.SetAlt(what)
	}
	redactOver(t, p, leftOfSquare...)
	file, _ := redactedFile(t, d)
	if !fileHolds(file, keptMark) {
		t.Error("the figure beside the region lost its text")
	}
	if fileHolds(file, removedMark) {
		t.Error("the figure under the region kept its text")
	}
	if got := marksIn(file); got != "SE NE" {
		t.Errorf("the file has the marks %q, want \"SE NE\"", got)
	}
}

// What finding the hidden part of the cells takes is bounded for a page, not
// for each pattern; what is painted in one place counts once.
func TestRedactionOfPatternsIsBounded(t *testing.T) {
	defer func(v int) { maxTilingWork = v }(maxTilingWork)
	const square = "100 100 100 100 re f "
	page := func(patterns int) *Document {
		var content strings.Builder
		d, p := contentPage(t, "", func(d *Document) pdfDict {
			listed := pdfDict{}
			for i := range patterns {
				name := "/P" + strconv.Itoa(i)
				listed[name] = asObject(d, quartersCell([6]float64{1, 0, 0, 1, 100, 100}, 1000, 1000, nil))
				content.WriteString("/Pattern cs " + name + " scn " + strings.Repeat(square, 500))
			}
			return pdfDict{"/Pattern": listed}
		})
		mustT(t, replacePageContents(p, []byte(content.String())))
		redactOver(t, p, leftOfSquare...)
		return d
	}
	maxTilingWork = 100
	mustT(t, page(1).ApplyRedactions())
	for call, err := range map[string]error{"ValidateRedactions": page(30).ValidateRedactions(), "ApplyRedactions": page(30).ApplyRedactions()} {
		if !errors.Is(err, errCellCount) {
			t.Errorf("%s: %v", call, err)
		}
	}
}

// GHSA-47rr-m6qm-r2rh point 8: the rows of tiles were gone through without
// a count when the box in the lattice is empty across, and a tiny step gave
// so many that past 2^53 a step left the row where it was.
func TestTileRowsAreCounted(t *testing.T) {
	rect := func(x0, y0, x1, y1 float64) Rectangle { return Rectangle{LLX: x0, LLY: y0, URX: x1, URY: y1} }
	cell := rect(0, 0, 1, 1)
	for _, c := range []struct {
		name         string
		lattice      Rectangle
		xstep, ystep float64
		err          error
	}{
		{"no columns, many rows", rect(10, 0, 4, 1), 1, 1e-12, nil},
		{"no columns, rows past 2^53", rect(10, 0, 4, 1), 1, 1e-300, nil},
		{"no rows, columns past 2^53", rect(0, 10, 1, 4), 1e-300, 1, nil},
		{"rows past 2^53", rect(0, 0, 1, 1), 1, 1e-300, errCellCount},
		{"columns past 2^53", rect(0, 0, 1, 1), 1e-300, 1, errCellCount},
		{"rows past the work", rect(0, 0, 1, 1), 1, 1e-9, errCellCount},
	} {
		u := &tilingUse{box: &cell, m: identityMatrix(), inv: identityMatrix(), xstep: c.xstep, ystep: c.ystep,
			paints: []tilingPaint{{box: cell, lattice: c.lattice}}}
		var err error
		withinDeadline(t, 5*time.Second, func() { _, err = u.hidden(quadsOf([]Rectangle{rect(0, 0, 10, 10)}), new(int)) })
		if err != c.err {
			t.Errorf("%s: %v, want %v", c.name, err, c.err)
		}
	}
}
