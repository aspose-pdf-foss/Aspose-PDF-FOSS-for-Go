// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"image/color"
	"testing"
)

// jbig2Shape is the picture of the JBIG2 images below: '#' is black.
var jbig2Shape = jbig2Picture(
	"########",
	"#......#",
	"#.####.#",
	"#.#..#.#",
	"#.#..#.#",
	"#.####.#",
	"#......#",
	"########",
)

// jbig2StencilRows is the stencil /Mask of the images below, one byte a row:
// a 1 masks the image out there (ISO 32000-1 §8.9.6.3). The left half.
var jbig2StencilRows = bytes.Repeat([]byte{0xf0}, 8)

// jbig2OnGreen is a page of 8x8 filled green, with a JBIG2 image of
// jbig2Shape over it, whose dictionary has the entries dict besides its size
// and filter; /Mask 6 0 R names jbig2StencilRows. MuPDF draws each case as
// the test wants it.
func jbig2OnGreen(t *testing.T, dict string) *Document {
	t.Helper()
	data := jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 38, nil, jbig2Generic(8, 8, 0, 0, jbig2Coded(jbig2Shape))))
	content := "0 1 0 rg 0 0 8 8 re f q 8 0 0 8 0 0 cm /Im0 Do Q"
	var b bytes.Buffer
	var offs []int
	obj := func(body string, data []byte) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s", len(offs), body)
		if data != nil {
			b.WriteString("\nstream\n")
			b.Write(data)
			b.WriteString("\nendstream")
		}
		b.WriteString("\nendobj\n")
	}
	b.WriteString("%PDF-1.7\n")
	obj("<</Type/Catalog/Pages 2 0 R>>", nil)
	obj("<</Type/Pages/Kids[3 0 R]/Count 1>>", nil)
	obj("<</Type/Page/Parent 2 0 R/MediaBox[0 0 8 8]/Resources<</XObject<</Im0 5 0 R>>>>/Contents 4 0 R>>", nil)
	obj(fmt.Sprintf("<</Length %d>>", len(content)), []byte(content))
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Image/Width 8/Height 8/Filter/JBIG2Decode%s/Length %d>>", dict, len(data)), data)
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Image/Width 8/Height 8/BitsPerComponent 1/ImageMask true/Length %d>>", len(jbig2StencilRows)), jbig2StencilRows)
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Root 1 0 R/Size %d>>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	doc, err := OpenStream(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return doc
}

// A JBIG2 image was drawn as grey and its /Mask was not looked at: a line of
// text a stencil /Mask shapes over a solid JBIG2 image was drawn as a solid
// bar (pdf-go-9ted), and a palette's colours were not used. Its samples now
// go through /Decode, the colour space and /Mask as any image's.
func TestJBIG2ImageColoursAndMasks(t *testing.T) {
	var (
		black = color.NRGBA{0, 0, 0, 255}
		white = color.NRGBA{255, 255, 255, 255}
		red   = color.NRGBA{255, 0, 0, 255}
		blue  = color.NRGBA{0, 0, 255, 255}
		green = color.NRGBA{0, 255, 0, 255}
	)
	const (
		indexed = "/BitsPerComponent 1/ColorSpace[/Indexed/DeviceRGB 1<FF00000000FF>]" // black samples red, white ones blue
		gray    = "/BitsPerComponent 1/ColorSpace/DeviceGray"
	)
	for _, c := range []struct {
		name string
		dict string
		// want is the colour of a pixel the shape has black and of one it
		// has white, and whether the stencil masks the left half out.
		inked, blank color.NRGBA
		stencil      bool
	}{
		{"grey", gray, black, white, false},
		{"grey, no /BitsPerComponent: JBIG2 has one", "/ColorSpace/DeviceGray", black, white, false},
		{"CalGray, one component as DeviceGray", "/BitsPerComponent 1/ColorSpace[/CalGray<</WhitePoint[0.9505 1 1.089]>>]", black, white, false},
		{"grey, /Decode [1 0]", gray + "/Decode[1 0]", white, black, false},
		{"a palette", indexed, red, blue, false},
		{"a stencil /Mask", gray + "/Mask 6 0 R", black, white, true},
		{"a colour key /Mask over its black", gray + "/Mask[0 0]", green, white, false},
		{"a palette and a stencil /Mask", indexed + "/Mask 6 0 R", red, blue, true},
		// Its black is a sample of 0: no ink (pdf-go-mvs0).
		{"Separation", "/BitsPerComponent 1/ColorSpace[/Separation/Spot/DeviceRGB<</FunctionType 2/Domain[0 1]/C0[1 1 1]/C1[1 0 0]/N 1>>]", white, red, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := jbig2OnGreen(t, c.dict)
			im, err := doc.RenderImage(1, RenderOptions{DPI: 72})
			if err != nil {
				t.Fatal(err)
			}
			for y := range 8 {
				for x := range 8 {
					want := c.blank
					if jbig2Shape[y][x] == 1 {
						want = c.inked
					}
					if c.stencil && x < 4 {
						want = green
					}
					if got := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA); got != want {
						t.Fatalf("pixel %d,%d is %v, want %v", x, y, got, want)
					}
				}
			}
		})
	}
}
