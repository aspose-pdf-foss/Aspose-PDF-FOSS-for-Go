// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"strings"
	"testing"
)

// GitHub issue #35: a real closer to zero than 1.175e-38 was written with
// every digit it has, 324 decimal places for the smallest, and parts 2 and 3
// of PDF/A allow none but zero that close (veraPDF 6.1.13-5). It is written
// as 0, which is what a reader makes of it; anything further from zero keeps
// its digits.
func TestRealNearZeroIsWrittenAsZero(t *testing.T) {
	for _, c := range []struct {
		val  float64
		want string
	}{
		{1e-40, "0"},
		{-1e-40, "0"},
		{5e-324, "0"}, // the smallest a float64 holds
		{-5e-324, "0"},
		{1.1749e-38, "0"},
		{math.Nextafter(pdfaMinReal, 0), "0"},
		{pdfaMinReal, "0." + strings.Repeat("0", 37) + "1175"},
		{-pdfaMinReal, "-0." + strings.Repeat("0", 37) + "1175"},
		{1.176e-38, "0." + strings.Repeat("0", 37) + "1176"},
		{1e-7, "0.0000001"}, // a small scale stays what it is
		{-1e-7, "-0.0000001"},
		{0, "0"},
	} {
		if got := realString(c.val); got != c.want {
			t.Errorf("realString(%v) = %q, want %q", c.val, got, c.want)
		}
		var buf bytes.Buffer
		if err := writeValue(&buf, c.val, nil, nil); err != nil || buf.String() != c.want {
			t.Errorf("writeValue(%v) = %q, %v; want %q", c.val, buf.String(), err, c.want)
		}
		buf.Reset()
		serializeOperand(&buf, c.val)
		if buf.String() != c.want {
			t.Errorf("serializeOperand(%v) = %q, want %q", c.val, buf.String(), c.want)
		}
		if got := formNum(c.val); got != c.want {
			t.Errorf("formNum(%v) = %q, want %q", c.val, got, c.want)
		}
	}
}

// issue35Cases are the calls of the report, each with what it has to write.
func issue35Cases(t *testing.T) map[string]struct {
	draw func(d *Document, p *Page) error
	want string
} {
	t.Helper()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	form := func(d *Document, w float64) *XForm {
		f := d.CreateForm(w, 10)
		if err := f.Canvas().DrawRectangle(Rectangle{URX: w, URY: 10}, ShapeStyle{FillColor: &Color{}}); err != nil {
			t.Fatal(err)
		}
		return f
	}
	type c = struct {
		draw func(d *Document, p *Page) error
		want string
	}
	return map[string]c{
		"AddForm, LLX 1e-40": {func(d *Document, p *Page) error {
			return p.AddForm(form(d, 10), Rectangle{LLX: 1e-40, LLY: 100, URX: 10, URY: 110})
		}, "1 0 0 1 0 100 cm"},
		"AddForm, LLX 5e-324": {func(d *Document, p *Page) error {
			return p.AddForm(form(d, 10), Rectangle{LLX: 5e-324, LLY: 100, URX: 10, URY: 110})
		}, "1 0 0 1 0 100 cm"},
		"AddForm, LLX -1e-40": {func(d *Document, p *Page) error {
			return p.AddForm(form(d, 10), Rectangle{LLX: -1e-40, LLY: 100, URX: 10, URY: 110})
		}, "1 0 0 1 0 100 cm"},
		"AddForm, 1e-39 wide": {func(d *Document, p *Page) error {
			return p.AddForm(form(d, 10), Rectangle{LLY: 100, URX: 1e-39, URY: 110})
		}, "0 0 0 1 0 100 cm"},
		"AddForm of a form 1e-40 wide": {func(d *Document, p *Page) error {
			return p.AddForm(form(d, 1e-40), Rectangle{LLY: 100, URX: 1e-40, URY: 110})
		}, "/BBox [0 0 0 10]"},
		"AddInlineImage, LLX 1e-40": {func(d *Document, p *Page) error {
			return p.AddInlineImageFromStream(bytes.NewReader(img.Bytes()), Rectangle{LLX: 1e-40, LLY: 100, URX: 10, URY: 110})
		}, "10 0 0 10 0 100 cm"},
	}
}

// The calls of GitHub issue #35 write 0 where they wrote such a number, so
// the document converts and the file written conforms, as it did with the
// same rectangle through AddImage or DrawRectangle.
func TestDrawingNearZeroConformsToPDFA(t *testing.T) {
	for name, c := range issue35Cases(t) {
		for _, format := range []PDFAFormat{PDFA2B, PDFA3B} {
			d := NewDocument(200, 200)
			p, err := d.Page(1)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.draw(d, p); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			r, err := d.ConvertToPDFA(format)
			if err != nil {
				t.Fatal(err)
			}
			if !r.Conformant {
				t.Errorf("%s, %s: converted with issues %v", name, format, r.Issues)
			}
			var out bytes.Buffer
			if _, err := d.WriteTo(&out); err != nil {
				t.Fatal(err)
			}
			back, err := OpenStream(bytes.NewReader(out.Bytes()))
			if err != nil {
				t.Fatalf("%s: reopen: %v", name, err)
			}
			if r := back.ValidatePDFA(format); !r.Conformant {
				t.Errorf("%s, %s: the file written has issues %v", name, format, r.Issues)
			}
			if text := issue35Text(t, back); !strings.Contains(text, c.want) {
				t.Errorf("%s, %s: the file written has no %q in\n%s", name, format, c.want, text)
			}
		}
	}
}

// issue35Text is the page's content and the dictionaries of the forms it
// draws, as the file holds them.
func issue35Text(t *testing.T, d *Document) string {
	t.Helper()
	var sb strings.Builder
	for _, id := range sortedObjectIDs(d.objects) {
		st, ok := d.objects[id].Value.(*pdfStream)
		if !ok || dictGetName(st.Dict, "/Type") == "/Metadata" || st.Dict["/N"] != nil {
			continue
		}
		var dict bytes.Buffer
		serializeOperand(&dict, st.Dict)
		sb.Write(dict.Bytes())
		sb.WriteByte('\n')
		sb.Write(decodedStreamData(st))
		sb.WriteByte('\n')
	}
	return sb.String()
}

// What a conversion can repair of such numbers it does: one in an object is
// written as 0, and is 0 from then on. One in a content stream is not
// rewritten and is still reported, as is one in the objects of a document
// only validated: the file it was opened from has the number.
func TestPDFAConversionZeroesRealsNearZero(t *testing.T) {
	tiny := "0." + strings.Repeat("0", 42) + "1"
	for _, format := range []PDFAFormat{PDFA2B, PDFA3B} {
		d, err := openCrafted(t, extGStateFile(tiny))
		if err != nil {
			t.Fatal(err)
		}
		if !pdfaHasRule(d.ValidatePDFA(format), "NUMBER_OUT_OF_RANGE") {
			t.Errorf("%s: /X %s in the file opened is not reported", format, tiny)
		}
		r, err := d.ConvertToPDFA(format)
		if err != nil {
			t.Fatal(err)
		}
		if !r.Conformant {
			t.Errorf("%s: converted with issues %v", format, r.Issues)
		}
		var out bytes.Buffer
		if _, err := d.WriteTo(&out); err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out.Bytes(), []byte("/X 0\n")) {
			t.Errorf("%s: the file written has no /X 0", format)
		}
	}
	// Negative, and nested in an array of a dictionary in a stream's own.
	d, err := openCrafted(t, hardeningPDF(pageWith("", "/PieceInfo << /A [ 1 << /B [ -"+tiny+" ] >> ] >>", "<< >>", "0 0 m 10 10 l S")...))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := d.ConvertToPDFA(PDFA2B); err != nil || pdfaHasRule(r, "NUMBER_OUT_OF_RANGE") {
		t.Errorf("a nested number: %v, issues %v", err, r.Issues)
	}
	// In the catalog, written as an object of its own.
	d, err = openCrafted(t, hardeningPDF(pageWith("/PieceInfo << /A [ "+tiny+" ] >>", "", "<< >>", "0 0 m 10 10 l S")...))
	if err != nil {
		t.Fatal(err)
	}
	if !pdfaHasRule(d.ValidatePDFA(PDFA2B), "NUMBER_OUT_OF_RANGE") {
		t.Error("a number in the catalog is not reported")
	}
	if r, err := d.ConvertToPDFA(PDFA2B); err != nil || pdfaHasRule(r, "NUMBER_OUT_OF_RANGE") {
		t.Errorf("a number in the catalog: %v, issues %v", err, r.Issues)
	}
	// A content stream keeps its numbers.
	d, err = openCrafted(t, hardeningPDF(pageWith("", "", "<< >>", "0 0 m "+tiny+" 10 l S")...))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := d.ConvertToPDFA(PDFA2B); err != nil || !pdfaHasRule(r, "NUMBER_OUT_OF_RANGE") {
		t.Errorf("a number in content: %v, issues %v", err, r.Issues)
	}
}
