// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"
)

// rgbJPEG is a w by h three-component JPEG, red on the left half and blue on
// the right, as good as Go's encoder writes it.
func rgbJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	return twoColourJPEG(t, w, h, color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255})
}

// twoColourJPEG is a w by h three-component JPEG, left on the left half and
// right on the right.
func twoColourJPEG(t *testing.T, w, h int, left, right color.NRGBA) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := left
			if x >= w/2 {
				c = right
			}
			im.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// wideRGBProfile is an ICC matrix/TRC profile with AdobeRGB (1998)
// primaries adapted to D50 and a gamma of 2.2, which no reader takes for
// sRGB.
func wideRGBProfile() []byte {
	type tag struct {
		sig  string
		data []byte
	}
	s15 := func(v float64) []byte { return binary.BigEndian.AppendUint32(nil, uint32(int32(math.Round(v*65536)))) }
	xyz := func(x, y, z float64) []byte {
		b := append([]byte("XYZ \x00\x00\x00\x00"), s15(x)...)
		return append(append(b, s15(y)...), s15(z)...)
	}
	curv := []byte("curv\x00\x00\x00\x00\x00\x00\x00\x01\x02\x33\x00\x00")
	tags := []tag{
		{"wtpt", xyz(0.9642, 1, 0.8249)},
		{"rXYZ", xyz(0.6097, 0.3111, 0.0195)},
		{"gXYZ", xyz(0.2053, 0.6257, 0.0609)},
		{"bXYZ", xyz(0.1492, 0.0632, 0.7446)},
		{"rTRC", curv}, {"gTRC", curv}, {"bTRC", curv},
	}
	off := 128 + 4 + 12*len(tags)
	var table, data []byte
	for _, t := range tags {
		table = append(table, t.sig...)
		table = binary.BigEndian.AppendUint32(table, uint32(off+len(data)))
		table = binary.BigEndian.AppendUint32(table, uint32(len(t.data)))
		data = append(data, t.data...)
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
	}
	h := make([]byte, 128)
	binary.BigEndian.PutUint32(h[0:], uint32(off+len(data)))
	h[8] = 2
	h[9] = 0x10
	copy(h[12:], "mntrRGB XYZ ")
	copy(h[36:], "acsp")
	copy(h[68:], s15(0.9642))
	copy(h[72:], s15(1))
	copy(h[76:], s15(0.8249))
	b := binary.BigEndian.AppendUint32(h, uint32(len(tags)))
	return append(append(b, table...), data...)
}

// dctDecodeCases are JPEGs in device and ICCBased spaces with a /Decode, as
// MuPDF 1.26 draws them along the row at y.
func dctDecodeCases(t *testing.T) []spaceCase {
	draw := "q 16 0 0 8 0 0 cm /Im0 Do Q"
	halves := func(left, right []uint8) []color.NRGBA {
		var rgb []uint8
		for x := 0; x < 16; x++ {
			if x < 8 {
				rgb = append(rgb, left...)
			} else {
				rgb = append(rgb, right...)
			}
		}
		return opaque(rgb...)
	}
	white, black := []uint8{255, 255, 255}, []uint8{0, 0, 0}
	return []spaceCase{
		// No ink on the left, the first and third inks whole on the right.
		{name: "DeviceCMYK stored Adobe's way, inverted", w: 16, h: 8, y: 4,
			dict: "/BitsPerComponent 8/ColorSpace/DeviceCMYK/Decode[1 0 1 0 1 0 1 0]/Filter/DCTDecode", data: jpxStream(t, cmykJPEG),
			want: halves(white, []uint8{0, 166, 80}), draw: draw, within: 2},
		{name: "DeviceGray, inverted", w: 16, h: 8, y: 4,
			dict: "/BitsPerComponent 8/ColorSpace/DeviceGray/Decode[1 0]/Filter/DCTDecode", data: grayJPEG(t, 16, 8),
			want: halves(white, black), draw: draw, within: 2},
		{name: "DeviceGray, half the range", w: 16, h: 8, y: 4,
			dict: "/BitsPerComponent 8/ColorSpace/DeviceGray/Decode[0 0.5]/Filter/DCTDecode", data: grayJPEG(t, 16, 8),
			want: halves(black, []uint8{127, 127, 127}), draw: draw, within: 2},
		{name: "ICCBased of one component, inverted", w: 16, h: 8, y: 4,
			dict: "/BitsPerComponent 8/ColorSpace[/ICCBased 6 0 R]/Decode[1 0]/Filter/DCTDecode", data: grayJPEG(t, 16, 8),
			extra: []string{"<</N 1/Alternate/DeviceGray stream:not a profile"},
			want:  halves(white, black), draw: draw, within: 2},
		// Mid colours, which the profile moves, once (twice is 30 levels
		// off); MuPDF's upsampling makes them vary along the row.
		{name: "ICCBased RGB, wide gamut, inverted", w: 16, h: 8, y: 4,
			dict:  "/BitsPerComponent 8/ColorSpace[/ICCBased 6 0 R]/Decode[1 0 1 0 1 0]/Filter/DCTDecode",
			data:  twoColourJPEG(t, 16, 8, color.NRGBA{64, 160, 96, 255}, color.NRGBA{200, 100, 40, 255}),
			extra: []string{"<</N 3/Alternate/DeviceRGB stream:" + string(wideRGBProfile())},
			want:  opaque(211, 97, 167, 225, 92, 162, 226, 92, 162, 208, 98, 167, 207, 98, 167), draw: draw, within: 12},
		// Away from the edge, where decoders upsample the colour alike.
		{name: "DeviceRGB, inverted", w: 16, h: 8, y: 4,
			dict: "/BitsPerComponent 8/ColorSpace/DeviceRGB/Decode[1 0 1 0 1 0]/Filter/DCTDecode", data: rgbJPEG(t, 16, 8),
			want: opaque(9, 253, 243, 1, 252, 255, 1, 252, 255), draw: draw, within: 12},
	}
}

// The JPEG paths left the /Decode of a device or ICCBased image out
// (pdf-go-oyn7): a CMYK JPEG stored with its ink inverted, which producers
// write with /Decode [1 0 1 0 1 0 1 0], was drawn as a negative. Each case
// is drawn as MuPDF draws it, and extracted as drawn.
func TestJPEGWithDecode(t *testing.T) {
	for _, c := range dctDecodeCases(t) {
		t.Run(c.name, func(t *testing.T) {
			doc, err := OpenStream(bytes.NewReader(spacePage(c.w, c.h, c.dict, c.data, c.cs, c.draw, c.extra...)))
			if err != nil {
				t.Fatal(err)
			}
			im, err := doc.RenderImage(1, RenderOptions{DPI: 72})
			if err != nil {
				t.Fatal(err)
			}
			images, err := doc.ExtractImages()
			if err != nil || len(images) != 1 || len(images[0]) != 1 {
				t.Fatalf("extracted %v, %v", images, err)
			}
			extracted, _, err := image.Decode(bytes.NewReader(images[0][0].Data))
			if err != nil {
				t.Fatal(err)
			}
			for x, want := range c.want {
				got := color.NRGBAModel.Convert(im.At(x, c.y)).(color.NRGBA)
				if !nearNRGBA(got, want, c.within+1) {
					t.Errorf("pixel %d,%d is %v, want %v", x, c.y, got, want)
				}
				if got := color.NRGBAModel.Convert(extracted.At(x, c.y)).(color.NRGBA); !nearNRGBA(got, want, c.within+1) {
					t.Errorf("extracted pixel %d,%d is %v, want %v", x, c.y, got, want)
				}
			}
		})
	}
}

// A JPEG whose components are not its colour space's is drawn as it was,
// its /Decode left: neither MuPDF nor poppler draws it (one paints white,
// the other black).
func TestJPEGWithDecodeOfOtherComponents(t *testing.T) {
	draw := "q 16 0 0 8 0 0 cm /Im0 Do Q"
	data := grayJPEG(t, 16, 8)
	render := func(decode string) *image.NRGBA {
		t.Helper()
		doc, err := OpenStream(bytes.NewReader(spacePage(16, 8, "/BitsPerComponent 8/ColorSpace/DeviceRGB"+decode+"/Filter/DCTDecode", data, "", draw)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.ExtractImages(); err != nil {
			t.Errorf("%s: %v", decode, err)
		}
		im, err := doc.RenderImage(1, RenderOptions{DPI: 72})
		if err != nil {
			t.Fatal(err)
		}
		return toNRGBA(im)
	}
	plain, with := render(""), render("/Decode[1 0 1 0 1 0]")
	if !bytes.Equal(plain.Pix, with.Pix) {
		t.Error("drawn otherwise with its /Decode")
	}
	if c := plain.NRGBAAt(12, 4); c.R < 250 {
		t.Errorf("the white half is %v", c)
	}
}

// /Decode maps each sample linearly (ISO 32000-1 §8.9.5.2): an RGB JPEG
// with [1 0 1 0 1 0] is the one without it inverted, pixel by pixel, and
// with [0 1 0 1 0 1] the one without it.
func TestJPEGDecodeIsLinear(t *testing.T) {
	data := rgbJPEG(t, 16, 8)
	render := func(decode string) *image.NRGBA {
		t.Helper()
		doc, err := OpenStream(bytes.NewReader(spacePage(16, 8, "/BitsPerComponent 8/ColorSpace/DeviceRGB"+decode+"/Filter/DCTDecode", data, "", "q 16 0 0 8 0 0 cm /Im0 Do Q")))
		if err != nil {
			t.Fatal(err)
		}
		im, err := doc.RenderImage(1, RenderOptions{DPI: 72})
		if err != nil {
			t.Fatal(err)
		}
		return toNRGBA(im)
	}
	plain, inverted, identity := render(""), render("/Decode[1 0 1 0 1 0]"), render("/Decode[0 1 0 1 0 1]")
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			p, i, s := plain.NRGBAAt(x, y), inverted.NRGBAAt(x, y), identity.NRGBAAt(x, y)
			if !nearNRGBA(i, color.NRGBA{255 - p.R, 255 - p.G, 255 - p.B, 255}, 1) {
				t.Errorf("inverted pixel %d,%d is %v, the plain one %v", x, y, i, p)
			}
			if !nearNRGBA(s, p, 0) {
				t.Errorf("identity pixel %d,%d is %v, the plain one %v", x, y, s, p)
			}
		}
	}
}
