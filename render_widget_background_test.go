// SPDX-License-Identifier: MIT

package asposepdf_test

import (
	"bytes"
	"fmt"
	"image"
	"testing"

	pdf "github.com/aspose-pdf-foss/aspose-pdf-foss-for-go"
)

// fieldOverPageContent builds a one-page document whose content draws a black
// box, with a form field (widget dictionary entries in widget) over it. The
// field's appearance draws a blue mark in its right half and nothing else, so
// the page's box under its left half shows only if nothing else is painted.
func fieldOverPageContent(t *testing.T, widget string) []byte {
	t.Helper()
	content := "0 0 0 rg 55 42 30 16 re f"
	ap := "/Tx BMC q 0 0 1 rg 70 4 20 12 re f Q EMC"
	var b bytes.Buffer
	var offs []int
	obj := func(body string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), body)
	}
	b.WriteString("%PDF-1.7\n")
	obj("<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]>>>>")
	obj("<</Type/Pages/Kids[3 0 R]/Count 1>>")
	obj("<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 100]/Contents 5 0 R/Annots[4 0 R]>>")
	obj("<</Type/Annot/Subtype/Widget/T(f)/Rect[50 40 150 60]/F 4/P 3 0 R/AP<</N 6 0 R>>" + widget + ">>")
	obj(fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content))
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Form/BBox[0 0 100 20]/Length %d>>\nstream\n%s\nendstream", len(ap), ap))
	if bytes.Contains([]byte(widget), []byte("/Parent 7 0 R")) {
		obj("<</FT/Tx/T(parent)/Kids[4 0 R]>>")
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Root 1 0 R/Size %d>>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}

func pixelAt(t *testing.T, img image.Image, x, y int) (uint32, uint32, uint32) {
	t.Helper()
	r, g, b, _ := img.At(x, y).RGBA()
	return r >> 8, g >> 8, b >> 8
}

// TestFieldAppearanceDrawnAsItIs: a text or choice field with an appearance
// is drawn as the appearance says, as MuPDF and poppler draw it; nothing is
// painted under it, white or its /MK /BG (pdf-go-3pgo: the renderer filled the
// field's rectangle first, hiding the page's content under it). A viewer paints
// /MK /BG only in an appearance it makes itself.
func TestFieldAppearanceDrawnAsItIs(t *testing.T) {
	cases := []struct{ name, widget string }{
		{"text, no MK", "/FT/Tx"},
		{"text, MK BG red", "/FT/Tx/MK<</BG[1 0 0]>>"},
		{"choice, MK BG gray", "/FT/Ch/MK<</BG[0.5]>>"},
		{"text by its parent, MK BG CMYK", "/Parent 7 0 R/MK<</BG[0 1 1 0]>>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := fieldOverPageContent(t, c.widget)
			doc, err := pdf.OpenStream(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			img, err := doc.RenderImage(1, pdf.RenderOptions{DPI: 72})
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			// The page's black box under the field's left half (60,50 in user
			// space; at 72 DPI y = 100-50).
			if r, g, b := pixelAt(t, img, 60, 50); r > 0x40 || g > 0x40 || b > 0x40 {
				t.Errorf("page content under the field is covered: got (%d,%d,%d), want black", r, g, b)
			}
			// The appearance's own mark (field x 70-90, y 4-16 → page 120-140, 44-56).
			if r, g, b := pixelAt(t, img, 130, 50); b < 0xC0 || r > 0x40 || g > 0x40 {
				t.Errorf("field appearance not drawn: got (%d,%d,%d), want blue", r, g, b)
			}
			// Outside both: the page is white.
			if r, g, b := pixelAt(t, img, 100, 50); r < 0xF0 || g < 0xF0 || b < 0xF0 {
				t.Errorf("field rectangle painted: got (%d,%d,%d), want white", r, g, b)
			}

			// Flattening bakes the appearance into the page as the renderer
			// draws it: the page looks the same afterwards.
			if err := doc.Flatten(); err != nil {
				t.Fatalf("flatten: %v", err)
			}
			flat, err := doc.RenderImage(1, pdf.RenderOptions{DPI: 72})
			if err != nil {
				t.Fatalf("render flattened: %v", err)
			}
			bounds := img.Bounds()
			for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
				for x := bounds.Min.X; x < bounds.Max.X; x++ {
					r1, g1, b1 := pixelAt(t, img, x, y)
					r2, g2, b2 := pixelAt(t, flat, x, y)
					if r1 != r2 || g1 != g2 || b1 != b2 {
						t.Fatalf("flattened page differs at (%d,%d): (%d,%d,%d) before, (%d,%d,%d) after", x, y, r1, g1, b1, r2, g2, b2)
					}
				}
			}
		})
	}
}
