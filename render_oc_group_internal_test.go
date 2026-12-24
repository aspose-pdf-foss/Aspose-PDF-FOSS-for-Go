// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"image/color"
	"testing"
)

// layerPage is a 4x4 page whose content is content, with the optional
// content group 5 (its state in the default configuration off, given as an
// indirect array as some producers write it, or on), the graphics state GS0
// (group alpha 0.5) and the transparency group Fm0, which fills the page red
// (knockout when knockout is set).
func layerPage(t *testing.T, content string, off, knockout bool) *Document {
	t.Helper()
	state := "/OFF 7 0 R"
	if !off {
		state = "/ON 7 0 R"
	}
	group := "/Group<</S/Transparency>>"
	if knockout {
		group = "/Group<</S/Transparency/K true>>"
	}
	form := "1 0 0 rg 0 0 4 4 re f"
	var b bytes.Buffer
	var offs []int
	obj := func(body string, data string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s", len(offs), body)
		if data != "" {
			fmt.Fprintf(&b, "\nstream\n%s\nendstream", data)
		}
		b.WriteString("\nendobj\n")
	}
	b.WriteString("%PDF-1.7\n")
	obj("<</Type/Catalog/Pages 2 0 R/OCProperties<</OCGs[5 0 R]/D<<"+state+">>>>>>", "")
	obj("<</Type/Pages/Kids[3 0 R]/Count 1>>", "")
	obj("<</Type/Page/Parent 2 0 R/MediaBox[0 0 4 4]/Resources<</Properties<</L 5 0 R>>/ExtGState<</GS0<</ca 0.5>>>>/XObject<</Fm0 6 0 R>>>>/Contents 4 0 R>>", "")
	obj(fmt.Sprintf("<</Length %d>>", len(content)), content)
	obj("<</Type/OCG/Name(Layer)>>", "")
	obj(fmt.Sprintf("<</Type/XObject/Subtype/Form/BBox[0 0 4 4]%s/Length %d>>", group, len(form)), form)
	obj("[5 0 R]", "")
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Root 1 0 R/Size %d>>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	doc, err := OpenStream(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// A transparency group drawn in a hidden layer was drawn: it is rendered
// off-screen by a renderer of its own, which did not know the layer was
// hidden (pdf-go-ulo3; 49096.pdf drew its White layer, off, over the
// artwork). Each case is drawn as MuPDF draws it.
func TestTransparencyGroupInAHiddenLayer(t *testing.T) {
	const (
		withAlpha = "/OC /L BDC /GS0 gs /Fm0 Do EMC"
		alone     = "/OC /L BDC /Fm0 Do EMC"
	)
	white, pink, red := color.NRGBA{255, 255, 255, 255}, color.NRGBA{255, 128, 128, 255}, color.NRGBA{255, 0, 0, 255}
	for _, c := range []struct {
		name          string
		content       string
		off, knockout bool
		want          color.NRGBA
	}{
		{"group alpha, layer off", withAlpha, true, false, white},
		{"knockout group, layer off", alone, true, true, white},
		{"group alpha, layer on", withAlpha, false, false, pink},
		{"knockout group, layer on", alone, false, true, red},
	} {
		t.Run(c.name, func(t *testing.T) {
			im, err := layerPage(t, c.content, c.off, c.knockout).RenderImage(1, RenderOptions{DPI: 72})
			if err != nil {
				t.Fatal(err)
			}
			got := color.NRGBAModel.Convert(im.At(1, 1)).(color.NRGBA)
			if !nearNRGBA(got, c.want, 1) {
				t.Errorf("drawn %v, want %v", got, c.want)
			}
		})
	}
}
