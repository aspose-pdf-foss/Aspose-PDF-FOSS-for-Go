// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"image"
	"image/png"
	"math/rand"
	"strings"
	"testing"
)

// The data of an inline image, between ID and EI, is not a string object, and
// the string limit of PDF/A does not apply to it: an inline image of 40 KB
// was reported as STRING_TOO_LONG.
func TestInlineImageDataIsNotAString(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	rng := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Intn(256))
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	withImage := func() *Document {
		d := NewDocument(595, 842)
		if err := mustPage(t, d).AddInlineImageFromStream(bytes.NewReader(encoded.Bytes()), Rectangle{LLX: 100, LLY: 100, URX: 300, URY: 300}); err != nil {
			t.Fatal(err)
		}
		return d
	}
	// The image must be larger than the limit of every part for the test to
	// say anything.
	data, err := mustPage(t, withImage()).contentStreams()
	if err != nil {
		t.Fatal(err)
	}
	ops, err := parseContentStream(data)
	if err != nil {
		t.Fatal(err)
	}
	size := 0
	for _, op := range ops {
		if op.Operator == "BI" && len(op.Operands) == 2 {
			size = len(op.Operands[1].(string))
		}
	}
	if size <= 65535 {
		t.Fatalf("the inline image holds %d bytes, not more than the limit", size)
	}

	for _, format := range []PDFAFormat{PDFA1B, PDFA2B, PDFA3B} {
		d := withImage()
		rep, err := d.ConvertToPDFA(format)
		if err != nil {
			t.Fatal(err)
		}
		if hasPDFARule(rep, "STRING_TOO_LONG") {
			t.Errorf("%s: an inline image of %d bytes reported as a string: %v", format, size, rep.Issues)
		}
		if hasPDFARule(reopenDoc(t, d).ValidatePDFA(format), "STRING_TOO_LONG") {
			t.Errorf("%s, reopened: an inline image reported as a string", format)
		}

		// A string beside the image still counts, and so does one in the
		// image's own dictionary.
		d = withImage()
		if err := mustPage(t, d).appendToContentStream([]byte("BT /F1 1 Tf (" + strings.Repeat("a", 70000) + ") Tj ET\n")); err != nil {
			t.Fatal(err)
		}
		if !hasPDFARule(d.ValidatePDFA(format), "STRING_TOO_LONG") {
			t.Errorf("%s: a long string on a page with an inline image was not reported", format)
		}
		d = NewDocument(595, 842)
		lookup := strings.Repeat("a", 70000)
		if err := mustPage(t, d).appendToContentStream([]byte("BI /W 1 /H 1 /BPC 8 /CS [/I /G 255 (" + lookup + ")] ID \x00 EI\n")); err != nil {
			t.Fatal(err)
		}
		if !hasPDFARule(d.ValidatePDFA(format), "STRING_TOO_LONG") {
			t.Errorf("%s: a long string in an inline image's dictionary was not reported", format)
		}
		// So does one in a property list written in the content.
		d = NewDocument(595, 842)
		if err := mustPage(t, d).appendToContentStream([]byte("/Span <</ActualText (" + lookup + ")>> BDC EMC\n")); err != nil {
			t.Fatal(err)
		}
		if !hasPDFARule(d.ValidatePDFA(format), "STRING_TOO_LONG") {
			t.Errorf("%s: a long string in a marked-content property list was not reported", format)
		}
	}
}
