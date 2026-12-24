// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// spacePage is a PDF of one page w by h whose content is draw, with the
// image Im0 (dictionary entries dict besides its type and size, samples
// data) and the colour space CS0 (cs) in its resources; extra are objects 6
// on.
func spacePage(w, h int, dict string, data []byte, cs, draw string, extra ...string) []byte {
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
	res := "/XObject<</Im0 5 0 R>>"
	if cs != "" {
		res += "/ColorSpace<</CS0 " + cs + ">>"
	}
	obj(fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 %d %d]/Resources<<%s>>/Contents 4 0 R>>", w, h, res), nil)
	obj(fmt.Sprintf("<</Length %d>>", len(draw)), []byte(draw))
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Image/Width %d/Height %d%s/Length %d>>", w, h, dict, len(data)), data)
	for _, e := range extra {
		if body, stream, ok := bytes.Cut([]byte(e), []byte("stream:")); ok {
			obj(fmt.Sprintf("%s/Length %d>>", body, len(stream)), stream)
		} else {
			obj(e, nil)
		}
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Root 1 0 R/Size %d>>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}

// spaceCase is a page drawing one image, or filling with CS0, and the colours
// MuPDF 1.26 draws its pixels in, left to right along the row at y.
type spaceCase struct {
	name     string
	w, h     int
	dict     string
	data     []byte
	cs, draw string
	extra    []string
	y        int
	want     []color.NRGBA
	// within is how far a component may be from MuPDF's past 1, which
	// rounding gives (MuPDF rounds down): 0 but for lossy codecs and the Lab
	// conversion, which MuPDF makes through LittleCMS.
	within int
}

// Functions the colour spaces below transform their tints with.
const (
	whiteToRed  = "<</FunctionType 2/Domain[0 1]/C0[1 1 1]/C1[1 0 0]/N 1>>"
	whiteToBlak = "<</FunctionType 2/Domain[0 1]/C0[1]/C1[0]/N 1>>"
	labGreys    = "<</FunctionType 2/Domain[0 1]/C0[100 0 0]/C1[20 0 0]/N 1>>"
	labColours  = "<</FunctionType 2/Domain[0 1]/C0[90 -20 10]/C1[50 40 30]/N 1>>"
	// twoToRG gives the two tints of a DeviceN space as red and green.
	twoToRG = "<</FunctionType 4/Domain[0 1 0 1]/Range[0 1 0 1 0 1]stream:{0}"
	// fourToRGB gives the first three of four tints as red, green and blue.
	fourToRGB = "<</FunctionType 4/Domain[0 1 0 1 0 1 0 1]/Range[0 1 0 1 0 1]stream:{pop}"
	labD65    = "[/Lab<</WhitePoint[0.9505 1 1.089]>>]"
)

// grayJPEG is a w by h one-component JPEG whose left half is 0 and right
// half 255, as good as Go's encoder writes it.
func grayJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	im := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := w / 2; x < w; x++ {
			im.Pix[y*w+x] = 255
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// cmykJPEG is a 16x8 four-component JPEG Pillow 12 wrote Adobe's way, ink
// inverted: no ink on the left half, the first and third inks whole on the
// right. MuPDF and poppler read the stored bytes as the samples: 255 and
// 255 on the left, 0, 255, 0, 255 on the right.
const cmykJPEG = "" +
	"/9j/7gAOQWRvYmUAZAAAAAAA/9sAQwABAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEB" +
	"AQEB/8AAFAgACAAQBEMRAE0RAFkRAEsRAP/EAB8AAAEFAQEBAQEBAAAAAAAAAAABAgMEBQYHCAkKC//EALUQAAIBAwMCBAMFBQQEAAABfQECAwAE" +
	"EQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6" +
	"g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+v/aAA4EQwBNAFkA" +
	"SwAAPwD+/iv7+K/v4r+/iv8AAHor/AHor//Z"

func spaceCases(t *testing.T) []spaceCase {
	img := "q %d 0 0 %d 0 0 cm /Im0 Do Q"
	draw := func(w, h int) string { return fmt.Sprintf(img, w, h) }
	return []spaceCase{
		{name: "Separation over DeviceRGB", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace[/Separation/Spot/DeviceRGB 6 0 R]", data: []byte{0x00, 0x80, 0xff, 0x40},
			want: opaque(255, 255, 255, 255, 126, 126, 255, 0, 0, 255, 191, 191),
			draw: draw(4, 1), extra: []string{whiteToRed}},
		{name: "Separation over DeviceGray, 4 bits", w: 4, h: 1,
			dict: "/BitsPerComponent 4/ColorSpace[/Separation/Black/DeviceGray 6 0 R]", data: []byte{0x0f, 0x84},
			want: opaque(255, 255, 255, 0, 0, 0, 118, 118, 118, 187, 187, 187),
			draw: draw(4, 1), extra: []string{whiteToBlak}},
		{name: "Separation with /Decode [1 0]", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace[/Separation/Spot/DeviceRGB 6 0 R]/Decode[1 0]", data: []byte{0x00, 0x80, 0xff, 0x40},
			want: opaque(255, 0, 0, 255, 127, 127, 255, 255, 255, 255, 63, 63),
			draw: draw(4, 1), extra: []string{whiteToRed}},
		{name: "Separation, 1 bit, rows of 3", w: 3, h: 2, y: 1,
			dict: "/BitsPerComponent 1/ColorSpace[/Separation/Black/DeviceGray 6 0 R]", data: []byte{0xa0, 0x40},
			want: opaque(255, 255, 255, 0, 0, 0, 255, 255, 255),
			draw: draw(3, 2), extra: []string{whiteToBlak}},
		{name: "Separation with a colour key /Mask", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace[/Separation/Spot/DeviceRGB 6 0 R]/Mask[255 255]", data: []byte{0x00, 0x80, 0xff, 0x40},
			want: opaque(255, 255, 255, 255, 126, 126, 255, 255, 255, 255, 191, 191),
			draw: draw(4, 1), extra: []string{whiteToRed}},
		{name: "Separation over Lab, greys", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace[/Separation/Grey " + labD65 + " 6 0 R]", data: []byte{0x00, 0x80, 0xff, 0x40},
			want: opaque(254, 255, 254, 143, 144, 144, 48, 48, 48, 197, 197, 197),
			draw: draw(4, 1), extra: []string{labGreys}, within: 2},
		{name: "Separation over Lab, colours", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace[/Separation/Spot " + labD65 + " 6 0 R]", data: []byte{0x00, 0x80, 0xff, 0x40},
			want: opaque(189, 237, 206, 197, 163, 135, 186, 87, 70, 196, 199, 169),
			draw: draw(4, 1), extra: []string{labColours}, within: 3},
		{name: "Separation, the alternate and the function objects", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace 6 0 R", data: []byte{0x00, 0x80, 0xff, 0x40},
			want: opaque(255, 255, 255, 255, 126, 126, 255, 0, 0, 255, 191, 191),
			draw: draw(4, 1), extra: []string{"[/Separation/Spot 7 0 R 8 0 R]", "/DeviceRGB", whiteToRed}},
		{name: "DeviceN over DeviceRGB, a PostScript function", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace[/DeviceN[/A/B]/DeviceRGB 6 0 R]", data: []byte{0x00, 0xff, 0xff, 0x00, 0x80, 0x80, 0xff, 0xff},
			want: opaque(0, 255, 0, 255, 0, 0, 128, 128, 0, 255, 255, 0),
			draw: draw(4, 1), extra: []string{twoToRG}},
		{name: "Lab", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace[/Lab<</WhitePoint[0.9642 1 0.8249]/Range[-128 127 -128 127]>>]",
			data: []byte{0xff, 0x80, 0x80, 0x00, 0x80, 0x80, 0xa0, 0x90, 0x70, 0x60, 0x70, 0xa0},
			want: opaque(254, 255, 254, 1, 0, 1, 170, 142, 181, 75, 95, 33),
			draw: draw(4, 1), within: 3},
		{name: "CalGray, 1 bit", w: 4, h: 1,
			dict: "/BitsPerComponent 1/ColorSpace[/CalGray<</WhitePoint[0.9505 1 1.089]>>]", data: []byte{0x50},
			want: opaque(0, 0, 0, 255, 255, 255, 0, 0, 0, 255, 255, 255),
			draw: draw(4, 1)},
		// MuPDF reads CalGray by its Gamma: of 2.2, it is within 2 of grey.
		{name: "CalGray, 8 bits", w: 4, h: 1, within: 2,
			dict: "/BitsPerComponent 8/ColorSpace[/CalGray<</WhitePoint[0.9505 1 1.089]/Gamma 2.2>>]", data: []byte{0x40, 0x80, 0xc0, 0xff},
			want: opaque(62, 62, 62, 129, 129, 129, 193, 193, 193, 255, 255, 255),
			draw: draw(4, 1)},
		{name: "Indexed over Separation", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace[/Indexed[/Separation/Spot/DeviceRGB 6 0 R]2<0080ff>]", data: []byte{0, 1, 2, 1},
			want: opaque(255, 255, 255, 255, 126, 126, 255, 0, 0, 255, 126, 126),
			draw: draw(4, 1), extra: []string{whiteToRed}},
		// A table over Lab is mapped onto /Range (§8.6.6.3), which pdf.js
		// does and MuPDF does not (it takes a* and b* for the byte less
		// 128); the two agree on this one.
		{name: "Indexed over Lab", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace[/Indexed[/Lab<</WhitePoint[0.9505 1 1.089]/Range[-128 127 -128 127]>>]1<ff8080 a09070>]", data: []byte{0, 1, 1, 0},
			want: opaque(254, 255, 254, 170, 142, 181, 170, 142, 181, 254, 255, 254),
			draw: draw(4, 1), within: 3},
		{name: "Indexed over CalGray", w: 4, h: 1,
			dict: "/BitsPerComponent 1/ColorSpace[/Indexed[/CalGray<</WhitePoint[0.9505 1 1.089]>>]1<00ff>]", data: []byte{0xa0},
			want: opaque(255, 255, 255, 0, 0, 0, 255, 255, 255, 0, 0, 0),
			draw: draw(4, 1)},
		{name: "Separation as JPEG", w: 16, h: 8, y: 4,
			dict: "/BitsPerComponent 8/ColorSpace[/Separation/Spot/DeviceRGB 6 0 R]/Filter/DCTDecode", data: grayJPEG(t, 16, 8),
			want: opaque(255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0),
			draw: draw(16, 8), extra: []string{whiteToRed}, within: 2},
		{name: "DeviceN as a JPEG of four components", w: 16, h: 8, y: 4,
			dict: "/BitsPerComponent 8/ColorSpace[/DeviceN[/A/B/C/D]/DeviceRGB 6 0 R]/Filter/DCTDecode", data: jpxStream(t, cmykJPEG),
			want: opaque(255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255,
				0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 255, 0),
			draw: draw(16, 8), extra: []string{fourToRGB}, within: 2},
		{name: "Separation as JPEG 2000", w: 6, h: 5, y: 3,
			dict: "/BitsPerComponent 8/ColorSpace[/Separation/Black/DeviceGray 6 0 R]/Filter/JPXDecode", data: jpxStream(t, jpxOneTile),
			want: opaque(240, 240, 240, 226, 226, 226, 212, 212, 212, 198, 198, 198, 183, 183, 183, 169, 169, 169),
			draw: draw(6, 5), extra: []string{whiteToBlak}},
		// a* of 150 is past /Range: it is 100.
		{name: "a fill in Lab", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace/DeviceGray", data: []byte{0, 0, 0, 0},
			cs:     labD65,
			want:   opaque(118, 118, 118, 183, 125, 180, 255, 0, 151, 255, 0, 150),
			draw:   "/CS0 cs 50 0 0 sc 0 0 1 1 re f 60 30 -20 sc 1 0 1 1 re f 60 150 0 sc 2 0 1 1 re f 60 100 0 sc 3 0 1 1 re f",
			within: 3},
		{name: "a fill in Separation over Lab", w: 4, h: 1,
			dict: "/BitsPerComponent 8/ColorSpace/DeviceGray", data: []byte{0, 0, 0, 0},
			cs:    "[/Separation/Grey " + labD65 + " 6 0 R]",
			want:  opaque(254, 255, 254, 144, 144, 144, 48, 48, 48, 198, 198, 198),
			draw:  "/CS0 cs 0 scn 0 0 1 1 re f 0.5 scn 1 0 1 1 re f 1 scn 2 0 1 1 re f 0.25 scn 3 0 1 1 re f",
			extra: []string{labGreys}, within: 2},
	}
}

// The image path read a Separation image of one component as RGB, a DeviceN
// one by its alternate's components and CalGray as RGB, and a Lab
// alternate's values as RGB (pdf-go-mvs0): Separation, DeviceN and Lab
// samples now go through their tint transform and alternate to RGB, a
// palette over such a space too, and CalGray is grey.
func TestImageColourSpaces(t *testing.T) {
	for _, c := range spaceCases(t) {
		t.Run(c.name, func(t *testing.T) {
			doc, err := OpenStream(bytes.NewReader(spacePage(c.w, c.h, c.dict, c.data, c.cs, c.draw, c.extra...)))
			if err != nil {
				t.Fatal(err)
			}
			im, err := doc.RenderImage(1, RenderOptions{DPI: 72})
			if err != nil {
				t.Fatal(err)
			}
			for x, want := range c.want {
				got := color.NRGBAModel.Convert(im.At(x, c.y)).(color.NRGBA)
				if !nearNRGBA(got, want, c.within+1) {
					t.Errorf("pixel %d,%d is %v, want %v", x, c.y, got, want)
				}
			}
		})
	}
}

// opaque is the colours of n pixels, given as n triples.
func opaque(rgb ...uint8) []color.NRGBA {
	var out []color.NRGBA
	for i := 0; i+2 < len(rgb); i += 3 {
		out = append(out, color.NRGBA{rgb[i], rgb[i+1], rgb[i+2], 255})
	}
	return out
}

func nearNRGBA(a, b color.NRGBA, within int) bool {
	d := func(x, y uint8) bool { return int(x)-int(y) <= within && int(y)-int(x) <= within }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && a.A == b.A
}

// An extracted image is its samples converted as the page draws them.
func TestExtractedImageInItsColourSpace(t *testing.T) {
	c := spaceCases(t)[0]
	doc, err := OpenStream(bytes.NewReader(spacePage(c.w, c.h, c.dict, c.data, c.cs, c.draw, c.extra...)))
	if err != nil {
		t.Fatal(err)
	}
	images, err := doc.ExtractImages()
	if err != nil || len(images) != 1 || len(images[0]) != 1 {
		t.Fatalf("%v, %d pages", err, len(images))
	}
	im, err := png.Decode(bytes.NewReader(images[0][0].Data))
	if err != nil {
		t.Fatal(err)
	}
	for x, want := range c.want {
		if got := color.NRGBAModel.Convert(im.At(x, 0)).(color.NRGBA); !nearNRGBA(got, want, 1) {
			t.Errorf("pixel %d is %v, want %v", x, got, want)
		}
	}
}

// Lab samples are mapped onto /Range, [-100 100 -100 100] when it is not
// given (ISO 32000-1 Tables 66 and 90), as pdf.js and poppler map them;
// MuPDF takes a* and b* for the byte less 128 whatever the /Range.
func TestLabSamplesWithoutRange(t *testing.T) {
	render := func(cs string) color.NRGBA {
		t.Helper()
		doc, err := OpenStream(bytes.NewReader(spacePage(1, 1, "/BitsPerComponent 8/ColorSpace"+cs, []byte{0x80, 0xa0, 0x60}, "", "q 1 0 0 1 0 0 cm /Im0 Do Q")))
		if err != nil {
			t.Fatal(err)
		}
		im, err := doc.RenderImage(1, RenderOptions{DPI: 72})
		if err != nil {
			t.Fatal(err)
		}
		return color.NRGBAModel.Convert(im.At(0, 0)).(color.NRGBA)
	}
	if got, want := render(labD65), render("[/Lab<</WhitePoint[0.9505 1 1.089]/Range[-100 100 -100 100]>>]"); got != want {
		t.Errorf("without /Range %v, with [-100 100 -100 100] %v", got, want)
	}
	if got, other := render(labD65), render("[/Lab<</WhitePoint[0.9505 1 1.089]/Range[-128 127 -128 127]>>]"); got == other {
		t.Errorf("without /Range as with [-128 127 -128 127]: %v", got)
	}
}

// A Lab colour past /Range is drawn as the nearest in it (§8.6.5.4), as
// pdf.js draws it (MuPDF does not), and operands sc leaves out are 0, as
// MuPDF takes them.
func TestLabColoursPastRange(t *testing.T) {
	doc, err := OpenStream(bytes.NewReader(spacePage(4, 1, "/BitsPerComponent 8/ColorSpace/DeviceGray", []byte{0, 0, 0, 0},
		"[/Lab<</WhitePoint[0.9505 1 1.089]/Range[-20 20 -20 20]>>]",
		"/CS0 cs 60 40 -40 sc 0 0 1 1 re f 60 20 -20 sc 1 0 1 1 re f 50 sc 2 0 1 1 re f 50 0 0 sc 3 0 1 1 re f")))
	if err != nil {
		t.Fatal(err)
	}
	im, err := doc.RenderImage(1, RenderOptions{DPI: 72})
	if err != nil {
		t.Fatal(err)
	}
	at := func(x int) color.NRGBA { return color.NRGBAModel.Convert(im.At(x, 0)).(color.NRGBA) }
	if at(0) != at(1) {
		t.Errorf("60 40 -40 is %v, 60 20 -20 %v", at(0), at(1))
	}
	if at(2) != at(3) {
		t.Errorf("50 is %v, 50 0 0 %v", at(2), at(3))
	}
}
