// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"testing"
)

// zeroFlate is n zero bytes, Flate-compressed: a bilevel image of any size in
// a few kilobytes, as a corpus file drew a 35,000 x 35,000 one from 12 KB.
func zeroFlate(t *testing.T, n int) string {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(make([]byte, n)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// pdf-go-yymo: a 1-bit image of 35,000 x 35,000 pixels in a 12 KB file was
// expanded to 8 bits, encoded as PNG and decoded again to RGBA for drawing, 6 GB
// in all. An image over maxImagePixels is not decoded: Extract refuses it and
// rendering leaves it out, as it does any image it cannot read.
func TestImageOverTheLimitIsNotDecoded(t *testing.T) {
	defer func(v int) { maxImagePixels = v }(maxImagePixels)
	maxImagePixels = 1 << 20
	const side = 2048 // 4 million pixels, four times the limit
	image := fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 1 /ColorSpace /DeviceGray /Filter /FlateDecode /Length 0 >> stream\n%s\nendstream",
		side, side, zeroFlate(t, side*side/8))
	mask := fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 1 /ImageMask true /Filter /FlateDecode /Length 0 >> stream\n%s\nendstream",
		side, side, zeroFlate(t, side*side/8))
	small := "<< /Type /XObject /Subtype /Image /Width 2 /Height 2 /BitsPerComponent 8 /ColorSpace /DeviceGray /SMask 6 0 R /Length 0 >> stream\n\x00\x00\x00\x00\nendstream"
	objs := pageWith("", "", "<< /XObject << /Big 5 0 R /Mask 7 0 R /Small 8 0 R >> >>",
		"q 100 0 0 100 0 0 cm /Big Do Q q 100 0 0 100 0 100 cm /Mask Do Q q 10 0 0 10 0 0 cm /Small Do Q")
	objs = append(objs, image, image, mask, small)
	d, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	infos, err := p.ImageInfos()
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range infos {
		_, err := in.Extract()
		switch in.Name {
		case "/Big":
			if err == nil {
				t.Error("Extract of the image over the limit: no error")
			}
		case "/Small":
			if err != nil {
				t.Errorf("Extract of the small image: %v", err)
			}
		}
	}
	if _, _, _, ok := decodeSoftMaskData(d.objects, pdfRef{Num: 6}); ok {
		t.Error("a soft mask over the limit was decoded")
	}
	if _, _, _, ok := decodeStencilMask(d.objects, pdfRef{Num: 7}); ok {
		t.Error("a stencil mask over the limit was decoded")
	}
	if n := allocatedDuring(func() { _, err = p.RenderImage(RenderOptions{DPI: 72}) }); n > 4*uint64(maxImagePixels) {
		t.Errorf("rendering allocated %d MiB", n>>20)
	}
	if err != nil {
		t.Errorf("render: %v", err)
	}
	if b := newJBIG2Bitmap(side, side); len(b) != 0 {
		t.Errorf("a JBIG2 bitmap of %dx%d was allocated", side, side)
	}
}
