// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
)

// smaskDecodePDF is a page drawing a red 2x2 image whose 8-bit soft mask is all
// zeros under /Decode [1 0], so the image is fully opaque.
func smaskDecodePDF() []byte {
	objs := pageWith("", "", "<< /XObject << /Im0 5 0 R >> >>", "q 100 0 0 100 50 50 cm /Im0 Do Q")
	objs = append(objs,
		"<< /Type /XObject /Subtype /Image /Width 2 /Height 2 /BitsPerComponent 8 /ColorSpace /DeviceRGB /SMask 6 0 R /Length 0 >> stream\n"+strings.Repeat("\xff\x00\x00", 4)+"\nendstream",
		"<< /Type /XObject /Subtype /Image /Width 2 /Height 2 /BitsPerComponent 8 /ColorSpace /DeviceGray /Decode [1 0] /Length 0 >> stream\n"+strings.Repeat("\x00", 4)+"\nendstream",
	)
	return hardeningPDF(objs...)
}

func opaqueShare(t *testing.T, data []byte) float64 {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	opaque := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a == 0xffff {
				opaque++
			}
		}
	}
	return float64(opaque) / float64(b.Dx()*b.Dy())
}

// pdf-go-2a12: reading an 8-bit soft mask with /Decode [1 0] inverted the
// document's own mask data, as the samples were not copied before the
// inversion. Every read flipped it again, and a save after a read or a render
// wrote the inverted mask, so the image vanished from the saved file.
func TestSoftMaskDecodeDoesNotChangeTheDocument(t *testing.T) {
	d, err := openCrafted(t, smaskDecodePDF())
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	for read := 1; read <= 2; read++ {
		infos, err := p.ImageInfos()
		if err != nil || len(infos) != 1 {
			t.Fatalf("read %d: %d images, %v", read, len(infos), err)
		}
		img, err := infos[0].Extract()
		if err != nil {
			t.Fatal(err)
		}
		if got := opaqueShare(t, img.Data); got != 1 {
			t.Errorf("read %d: %.0f%% of the image opaque, want all of it", read, got*100)
		}
	}
	if _, err := p.RenderImage(RenderOptions{DPI: 36}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	back, err := OpenStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	bp, err := back.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	infos, err := bp.ImageInfos()
	if err != nil || len(infos) != 1 {
		t.Fatalf("saved copy: %d images, %v", len(infos), err)
	}
	img, err := infos[0].Extract()
	if err != nil {
		t.Fatal(err)
	}
	if got := opaqueShare(t, img.Data); got != 1 {
		t.Errorf("saved copy: %.0f%% of the image opaque, want all of it", got*100)
	}
}
