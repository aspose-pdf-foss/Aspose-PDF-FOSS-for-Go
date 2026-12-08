// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"strings"
	"testing"
)

// An annotation may be written as a dictionary in /Annots itself, not as a
// reference to an object. The annotation collection lists objects only, so
// redaction did not see such an annotation at all (pdf-go-mt6w): a /Redact was
// not applied, an appearance under a region was not redacted into, an
// annotation under the fill kept its data, and Sanitize left it in place.

// directAnnotsDoc is a page with text at (120, 650), and in its /Annots, as
// direct dictionaries: a /Redact over coveredFill, a note under it, a stamp
// with an appearance reaching out of it, and a note elsewhere.
func directAnnotsDoc(t *testing.T) (*Document, *Page) {
	t.Helper()
	d, p := coveredDoc(t)
	if err := p.AddTextAt("PAGETEXT-UNDER", TextStyle{Font: FontHelvetica, Size: 12}, 120, 650); err != nil {
		t.Fatal(err)
	}
	ap := d.addObject(&pdfStream{
		Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 30},
			"/Resources": pdfDict{"/Font": pdfDict{"/F1": pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")}}}},
		Data:    []byte("BT /F1 10 Tf 5 10 Td (APTEXT-UNDER) Tj ET"),
		Decoded: true,
	})
	p.pageDict()["/Annots"] = pdfArray{
		pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Redact"),
			"/Rect": pdfArray{coveredFill.LLX, coveredFill.LLY, coveredFill.URX, coveredFill.URY}},
		pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Text"), "/Rect": pdfArray{150, 620, 170, 640}, "/Contents": "DIRECT-NOTE-UNDER"},
		pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Stamp"), "/Rect": pdfArray{300, 660, 500, 690}, "/Contents": "DIRECT-STAMP-PARTLY",
			"/AP": pdfDict{"/N": pdfRef{Num: ap}}},
		pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Text"), "/Rect": pdfArray{50, 100, 70, 120}, "/Contents": "DIRECT-NOTE-OUTSIDE"},
	}
	return d, p
}

func TestApplyRedactionsSeesDirectAnnotationDictionaries(t *testing.T) {
	d, p := directAnnotsDoc(t)
	if n := p.Annotations().Count(); n != 0 {
		t.Fatalf("the collection lists %d direct dictionaries; the fixture no longer tests anything", n)
	}
	if !pageHasRedact(p) {
		t.Fatal("the redaction written as a direct dictionary is not found")
	}
	if err := d.ValidateRedactions(); err != nil {
		t.Fatal(err)
	}
	if p.Annotations().Count() != 0 {
		t.Error("ValidateRedactions changed the document")
	}
	if err := d.ApplyRedactions(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	re, err := OpenStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"PAGETEXT-UNDER", "DIRECT-NOTE-UNDER", "APTEXT-UNDER"} {
		if found, _ := documentContainsBytes(re, gone); found {
			t.Errorf("%s is still in the saved file", gone)
		}
	}
	got := annotContents(p)
	if len(got) != 2 || !got["DIRECT-STAMP-PARTLY"] || !got["DIRECT-NOTE-OUTSIDE"] {
		t.Errorf("annotations left: %v", got)
	}
	if text, _ := pageN(t, re, 1).ExtractText(); strings.Contains(text, "PAGETEXT") {
		t.Errorf("page text after the redaction: %q", text)
	}
}

// The pre-flight check reads a direct dictionary's appearance too.
func TestValidateRedactionsSeesDirectAnnotationDictionaries(t *testing.T) {
	d, p := directAnnotsDoc(t)
	annots := p.pageDict()["/Annots"].(pdfArray)
	stamp := annots[2].(pdfDict)
	ap, _ := resolveRefToDict(d.objects, stamp["/AP"])
	delete(resolveRef(d.objects, ap["/N"]).(*pdfStream).Dict, "/BBox")
	if err := d.ValidateRedactions(); err == nil {
		t.Error("ValidateRedactions passed a malformed appearance in a direct dictionary")
	}
	if err := d.ApplyRedactions(); err == nil {
		t.Error("ApplyRedactions did not refuse it")
	}
}

func TestSanitizeRemovesDirectAnnotationDictionaries(t *testing.T) {
	// The removal on its own, without the redaction pass that runs before it.
	alone, _ := directAnnotsDoc(t)
	if n := alone.removeNonWidgetAnnotations(); n != 4 {
		t.Errorf("%d annotations removed, want 4", n)
	}

	d, p := directAnnotsDoc(t)
	res, err := d.Sanitize(HiddenDataSanitizationOptions{RemoveAnnotations: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.AnnotationsRemoved == 0 {
		t.Error("no annotation reported removed")
	}
	if annots, _ := resolveRefToArray(d.objects, p.pageDict()["/Annots"]); len(annots) != 0 {
		t.Errorf("%d annotations left in /Annots", len(annots))
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"DIRECT-NOTE-UNDER", "DIRECT-STAMP-PARTLY", "DIRECT-NOTE-OUTSIDE", "APTEXT-UNDER"} {
		if bytes.Contains(buf.Bytes(), []byte(gone)) {
			t.Errorf("%s is still in the saved file", gone)
		}
	}
}
