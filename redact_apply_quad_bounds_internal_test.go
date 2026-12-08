// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"strings"
	"testing"
)

// GHSA-8q3m-xrqx-vhxp: a /Redact annotation whose /QuadPoints are not an
// axis-aligned rectangle is filled over the quad's bounding box, and images and
// paths were removed by that box, but since v0.19.0 text was removed only where
// it lay inside the quad itself. Text in the box's corners — on the page, in a
// Form XObject, in an annotation's appearance — was hidden under the fill and
// stayed in the saved file. Everything under the fill must go.
func TestApplyRedactionsNonRectangularQuadRemovesWhatTheFillCovers(t *testing.T) {
	doc := NewDocument(595, 842)
	page, _ := doc.Page(1)
	style := TextStyle{Font: FontHelvetica, Size: 14}

	// A diamond around (300, 400); its bounding box is x 200..400, y 300..500.
	q := QuadPoint{X1: 300, Y1: 500, X2: 400, Y2: 400, X3: 200, Y3: 400, X4: 300, Y4: 300}

	mustNil := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mustNil(page.AddTextAt("CORNERTEXT", style, 210, 480)) // in the box, outside the diamond
	mustNil(page.AddTextAt("CENTRE", style, 275, 395))     // inside the diamond
	mustNil(page.AddTextAt("OUTSIDE", style, 420, 480))    // beyond the box
	form := doc.CreateForm(70, 20)
	mustNil(form.Canvas().AddTextAt("FORMTEXT", TextStyle{Font: FontHelvetica, Size: 10}, 2, 5))
	mustNil(page.AddForm(form, Rectangle{LLX: 325, LLY: 305, URX: 395, URY: 325})) // lower-right corner
	// In the lower-left corner, reaching out below the box: an annotation
	// wholly under the fill would be deleted, not redacted into.
	ft := NewFreeTextAnnotation(page, Rectangle{LLX: 205, LLY: 285, URX: 265, URY: 325}, "ANNOTTEXT",
		TextStyle{Font: FontHelvetica, Size: 10})
	mustNil(page.Annotations().Add(ft))

	ra := NewRedactAnnotation(page, Rectangle{LLX: 200, LLY: 300, URX: 400, URY: 500})
	ra.SetQuadPoints([]QuadPoint{q})
	mustNil(page.Annotations().Add(ra))
	mustNil(doc.ValidateRedactions())
	mustNil(doc.ApplyRedactions())

	var buf bytes.Buffer
	if _, err := doc.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	re, err := OpenStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := re.Page(1)
	text, err := p2.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(text), " "); got != "OUTSIDE" {
		t.Errorf("page text after ApplyRedactions and save = %q, want %q", got, "OUTSIDE")
	}
	for _, s := range []string{"CORNERTEXT", "CENTRE", "FORMTEXT"} {
		if found, _ := documentContainsBytes(re, s); found {
			t.Errorf("%q is still in the saved file under the redaction fill", s)
		}
	}
	// The annotation keeps its own /Contents (redaction rewrites appearances,
	// not annotation data); what it draws must go. It wraps its text onto two
	// lines, "ANNOTTEX" and "T".
	ap, _ := resolveRef(doc.objects, ft.dict["/AP"]).(pdfDict)
	if s, ok := resolveRef(doc.objects, ap["/N"]).(*pdfStream); !ok {
		t.Error("the free-text annotation lost its appearance")
	} else if bytes.Contains(decodedStreamData(s), []byte("ANNOT")) {
		t.Errorf("the free-text appearance still draws its text: %q", decodedStreamData(s))
	}
	if found, _ := documentContainsBytes(re, "OUTSIDE"); !found {
		t.Error("text beyond the fill was removed too")
	}
}
