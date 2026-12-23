// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// softMaskedImage builds a one-page document showing a red image of 16x16
// over the whole 16x16 page, under the soft mask whose dictionary entries
// (without /Length) and data are given.
func softMaskedImage(t *testing.T, maskDict string, maskData []byte) *Document {
	t.Helper()
	red := bytes.Repeat([]byte{255, 0, 0}, 16*16)
	content := "q 16 0 0 16 0 0 cm /Im0 Do Q"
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
	obj("<</Type/Page/Parent 2 0 R/MediaBox[0 0 16 16]/Resources<</XObject<</Im0 5 0 R>>>>/Contents 4 0 R>>", nil)
	obj(fmt.Sprintf("<</Length %d>>", len(content)), []byte(content))
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Image/Width 16/Height 16/ColorSpace/DeviceRGB/BitsPerComponent 8/SMask 6 0 R/Length %d>>", len(red)), red)
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Image/ColorSpace/DeviceGray/BitsPerComponent 8%s/Length %d>>", maskDict, len(maskData)), maskData)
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

// quarterMask is opaque in the top right and the bottom left quarter of 16x16.
func quarterMask(x, y int) byte {
	if (x < 8) != (y < 8) {
		return 255
	}
	return 0
}

// quarterMaskJPEG is quarterMask as a gray JPEG.
func quarterMaskJPEG(t *testing.T) []byte {
	t.Helper()
	g := image.NewGray(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			g.SetGray(x, y, color.Gray{Y: quarterMask(x, y)})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, g, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// A soft mask stored as a JPEG or a JPEG 2000 file was refused, and the image
// drawn and extracted opaque (pdf-go-uwfp). It is decoded as the images are;
// its size is the file's, whatever the dictionary says, and /Decode applies
// to a JPEG (ISO 32000-1 §8.9.5 has a JPEG 2000 image ignore it).
func TestSoftMaskInAnImageFile(t *testing.T) {
	jpg := quarterMaskJPEG(t)
	// jpxOneTile: one gray component of 6x5, sample jpxSample(x, y, 0).
	jpx := jpxStream(t, jpxOneTile)
	jpxAlpha := func(x, y int) byte { return jpxSample(x*6/16, y*5/16, 0) }
	jpgAlpha := quarterMask
	opaque := func(int, int) byte { return 255 }
	cases := []struct {
		name  string
		dict  string
		data  []byte
		alpha func(x, y int) byte
	}{
		{"JPEG", "/Width 16/Height 16/Filter/DCTDecode", jpg, jpgAlpha},
		{"JPEG, the dictionary stating another size", "/Width 4/Height 2/Filter/DCTDecode", jpg, jpgAlpha},
		{"JPEG under Flate", "/Width 16/Height 16/Filter[/FlateDecode/DCTDecode]", flateEncode(jpg), jpgAlpha},
		{"JPEG, /Decode [1 0]", "/Width 16/Height 16/Filter/DCT/Decode[1 0]", jpg, func(x, y int) byte { return 255 - jpgAlpha(x, y) }},
		{"JPEG 2000", "/Width 6/Height 5/Filter/JPXDecode", jpx, jpxAlpha},
		// A file that cannot be decoded is no mask, as before.
		{"JPEG cut short", "/Width 16/Height 16/Filter/DCTDecode", jpg[:len(jpg)/3], opaque},
		{"JPEG 2000, /Decode ignored", "/Width 6/Height 5/Filter/JPXDecode/Decode[1 0]", jpx, jpxAlpha},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := softMaskedImage(t, c.dict, c.data)
			pg, err := doc.Page(1)
			if err != nil {
				t.Fatal(err)
			}
			imgs, err := pg.ExtractImages()
			if err != nil || len(imgs) != 1 {
				t.Fatalf("extract: %d images, %v", len(imgs), err)
			}
			got, err := decodeExtracted(&imgs[0])
			if err != nil {
				t.Fatalf("decode extracted: %v", err)
			}
			if b := got.Bounds(); b.Dx() < 16 || b.Dy() < 16 {
				t.Fatalf("extracted image is %dx%d, want the image's 16x16 at least", b.Dx(), b.Dy())
			}
			sx, sy := got.Bounds().Dx()/16, got.Bounds().Dy()/16
			page, err := doc.RenderImage(1, RenderOptions{DPI: 72})
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			for _, p := range [][2]int{{2, 3}, {5, 12}, {12, 4}, {14, 14}} {
				x, y := p[0], p[1]
				want := int(c.alpha(x, y))
				_, _, _, a := got.At(x*sx+sx/2, y*sy+sy/2).RGBA()
				if d := int(a>>8) - want; d < -24 || d > 24 {
					t.Errorf("extracted alpha at (%d,%d) = %d, want %d", x, y, a>>8, want)
				}
				// Red over white: the green channel is what shows through.
				_, g, _, _ := page.At(x, y).RGBA()
				if d := int(g>>8) - (255 - want); d < -24 || d > 24 {
					t.Errorf("rendered green at (%d,%d) = %d, want %d", x, y, g>>8, 255-want)
				}
			}
		})
	}
}

// gsMaskedImage is a black image of 16x16 over a white page, drawn under a
// graphics state whose soft mask is a uniform gray of 0.5, with its own soft
// mask of a uniform 64 when own is set.
func gsMaskedImage(t *testing.T, own bool) []byte {
	t.Helper()
	black := bytes.Repeat([]byte{0, 0, 0}, 16*16)
	mask := bytes.Repeat([]byte{64}, 16*16)
	group := "0.5 g 0 0 16 16 re f"
	content := "/GS0 gs q 16 0 0 16 0 0 cm /Im0 Do Q"
	smask := ""
	if own {
		smask = "/SMask 6 0 R"
	}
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
	obj("<</Type/Page/Parent 2 0 R/MediaBox[0 0 16 16]/Resources<</XObject<</Im0 5 0 R>>/ExtGState<</GS0 7 0 R>>>>/Contents 4 0 R>>", nil)
	obj(fmt.Sprintf("<</Length %d>>", len(content)), []byte(content))
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Image/Width 16/Height 16/ColorSpace/DeviceRGB/BitsPerComponent 8%s/Length %d>>", smask, len(black)), black)
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Image/Width 16/Height 16/ColorSpace/DeviceGray/BitsPerComponent 8/Length %d>>", len(mask)), mask)
	obj("<</Type/ExtGState/SMask<</Type/Mask/S/Luminosity/G 8 0 R>>>>", nil)
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Form/BBox[0 0 16 16]/Group<</S/Transparency/CS/DeviceGray>>/Length %d>>", len(group)), []byte(group))
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Root 1 0 R/Size %d>>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}

// An image with a soft mask of its own is drawn through that mask alone, not
// through the graphics state's as well, as MuPDF and poppler draw it
// (pdf-go-00dq): Illustrator writes a shadow with both, and the two together
// drew it at half its strength. An image without one keeps the state's.
func TestImageSoftMaskInPlaceOfTheGraphicsStates(t *testing.T) {
	for _, c := range []struct {
		name string
		own  bool
		want int // the red of the page under the image
	}{
		{"own mask", true, 255 - 64},
		{"no mask of its own", false, 255 - 128},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc, err := OpenStream(bytes.NewReader(gsMaskedImage(t, c.own)))
			if err != nil {
				t.Fatal(err)
			}
			img, err := doc.RenderImage(1, RenderOptions{DPI: 72})
			if err != nil {
				t.Fatal(err)
			}
			r, _, _, _ := img.At(8, 8).RGBA()
			if d := int(r>>8) - c.want; d < -3 || d > 3 {
				t.Errorf("red under the image = %d, want %d", r>>8, c.want)
			}
		})
	}
}
