// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
)

// savedAndReopened writes d and opens the result.
func savedAndReopened(t *testing.T, d *Document) (*Document, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	back, err := OpenStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	return back, buf.Bytes()
}

// pageN is page n of d.
func pageN(t *testing.T, d *Document, n int) *Page {
	t.Helper()
	p, err := d.Page(n)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var issue32Fonts = []string{"testdata/DejaVuSans.ttf", "testdata/SourceSerif4-Regular.otf"}

// fontOnDeletedPage is a two-page document whose loaded font drew only on
// the page then deleted.
func fontOnDeletedPage(t *testing.T, path, text string) (*Document, Font) {
	t.Helper()
	d := NewDocument(200, 200)
	if err := d.AddBlankPage(200, 200); err != nil {
		t.Fatal(err)
	}
	f, err := d.LoadFont(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := pageN(t, d, 2).AddTextAt(text, TextStyle{Font: f, Size: 10}, 10, 100); err != nil {
		t.Fatal(err)
	}
	if err := d.DeletePages(2); err != nil {
		t.Fatal(err)
	}
	return d, f
}

// GitHub issue #32 point 1: Optimize removes unused objects first, the
// objects of a font no page draws with among them, and then subset the fonts
// still listed, reading objects that were gone.
func TestOptimizeAfterFontLostItsPage(t *testing.T) {
	for _, path := range issue32Fonts {
		d, _ := fontOnDeletedPage(t, path, "Hello")
		res, err := d.Optimize(DefaultOptimizationOptions())
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if res.SubsettedFonts != 0 {
			t.Errorf("%s: %d fonts subset, want 0: the font is not in the document", path, res.SubsettedFonts)
		}
		if back, _ := savedAndReopened(t, d); back.PageCount() != 1 {
			t.Errorf("%s: %d pages, want 1", path, back.PageCount())
		}
	}
}

// The same font drawn with again is embedded again: its text was written
// with a font resource pointing at nothing.
func TestDrawWithFontRemovedAsUnused(t *testing.T) {
	for _, path := range issue32Fonts {
		d, f := fontOnDeletedPage(t, path, "Hello")
		d.RemoveUnusedObjects()
		if err := pageN(t, d, 1).AddTextAt("World", TextStyle{Font: f, Size: 10}, 10, 100); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		// Subset to what the new text uses, not what the deleted page drew.
		if n, err := d.SubsetFonts(); err != nil || n != 1 {
			t.Fatalf("%s: SubsetFonts = %d, %v, want 1", path, n, err)
		}
		ef := f.(*embeddedFont)
		for _, r := range "He" {
			if ef.usedGlyphs[ef.ttf.glyphID(r)] {
				t.Errorf("%s: the glyph of %q, drawn only on the deleted page, is still recorded", path, r)
			}
		}
		back, file := savedAndReopened(t, d)
		if bytes.Contains(file, []byte("null")) {
			t.Errorf("%s: the file has a null reference", path)
		}
		text, err := pageN(t, back, 1).ExtractText()
		if err != nil || strings.TrimSpace(text) != "World" {
			t.Errorf("%s: extracted %q, %v, want World", path, text, err)
		}
	}
}

// A shaped glyph's text is folded into /ToUnicode on saving; with the font
// gone that read a missing object too.
func TestSaveAfterShapedFontRemovedAsUnused(t *testing.T) {
	d, f := fontOnDeletedPage(t, "testdata/DejaVuSans.ttf", "office")
	if !f.(*embeddedFont).textDirty {
		t.Skip("the font did not shape the text")
	}
	d.RemoveUnusedObjects()
	savedAndReopened(t, d)
}

// GitHub issue #32 point 2: the integer limit of PDF/A-2 and PDF/A-3 (ISO
// 19005-2 §6.1.13) holds in content streams too, where the numbers were
// checked for PDF/A-1 alone, so a document drawing to x = 3e9 was called
// conformant and failed veraPDF's 6.1.13-1.
func TestContentIntegerLimitBeyondPDFA1(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("a 32-bit int reads an integer past its range as its largest value, which is within the limit")
	}
	for _, c := range []struct {
		content string
		format  PDFAFormat
		want    bool
	}{
		{"10 10 m 2000000000 10 l S\n", PDFA2B, false},
		{"10 10 m 3000000000 10 l S\n", PDFA2B, true},
		{"10 10 m 3000000000 10 l S\n", PDFA3B, true},
		{"10 10 m -3000000000 10 l S\n", PDFA2B, true},
		{"10 10 m 1" + strings.Repeat("0", 300) + " 10 l S\n", PDFA2B, true},
		{"[3000000000 2] 0 d\n", PDFA2B, true}, // inside an array as well
		{"10 10 m 40000.5 10 l S\n", PDFA2B, false},
		{"10 10 m 40000.5 10 l S\n", PDFA1B, true},
		{"[40000.5 2] 0 d\n", PDFA1B, true},
		{"10 10 m 3000000000 10 l S\n", PDFA4, false}, // PDF 2.0 has no such limit
	} {
		d := NewDocument(200, 200)
		if err := pageN(t, d, 1).appendToContentStream([]byte(c.content)); err != nil {
			t.Fatal(err)
		}
		if got := pdfaHasRule(d.ValidatePDFA(c.format), "NUMBER_OUT_OF_RANGE"); got != c.want {
			t.Errorf("%s, %q: NUMBER_OUT_OF_RANGE reported %v, want %v", c.format, strings.TrimSpace(c.content)[:min(40, len(c.content)-1)], got, c.want)
		}
	}
	// Through the public drawing call, and after conversion. The coordinate
	// is a real and is written as one (3000000000.0, GitHub issue #33), which
	// parts 2 and 3 allow and part 1 does not; it was written as the integer
	// 3000000000, which none of them allows.
	for _, c := range []struct {
		format     PDFAFormat
		conformant bool
	}{{PDFA2B, true}, {PDFA3B, true}, {PDFA1B, false}} {
		d := NewDocument(200, 200)
		if err := pageN(t, d, 1).DrawLine(Point{X: 10, Y: 10}, Point{X: 3e9, Y: 10}, LineStyle{Width: 1, Color: &Color{A: 1}}); err != nil {
			t.Fatal(err)
		}
		r, err := d.ConvertToPDFA(c.format)
		if err != nil {
			t.Fatal(err)
		}
		if r.Conformant != c.conformant || pdfaHasRule(r, "NUMBER_OUT_OF_RANGE") == c.conformant {
			t.Errorf("%s, a line to x = 3e9: conformant %v, issues %v", c.format, r.Conformant, r.Issues)
		}
		content, err := pageN(t, d, 1).contentStreams()
		if err != nil {
			t.Fatal(err)
		}
		if want := "3000000000.0 10 l"; !bytes.Contains(content, []byte(want)) {
			t.Errorf("%s: the content has no %q: %q", c.format, want, content)
		}
	}
}

// GitHub issue #32 point 3: a charstring may compute the arguments of its
// accented-character endchar (seac) with operators the interpreter here does
// not run; it cleared the stack at them, saw an endchar without arguments,
// and the subset emptied the glyphs the character is made of. A charstring
// it cannot follow now counts as one that may compose others.
func TestSeacWithComputedArguments(t *testing.T) {
	const (
		zero    = 139 // the operand 0
		endchar = 14
		escape  = 12
	)
	n65, n200 := byte(65+139), []byte{247, 92}
	accents := append([]byte{n65}, append(n200, endchar)...) // 65 200 endchar
	for _, c := range []struct {
		name string
		cs   []byte
		want bool
	}{
		{"no arguments", []byte{zero + 100, zero, 21, zero + 50, zero + 50, 5, endchar}, false},
		{"four arguments", append([]byte{zero, zero}, accents...), true},
		{"add", append([]byte{zero, zero, escape, 10, zero}, accents...), true},
		{"dup", append([]byte{zero, escape, 27}, accents...), true},
		{"a reserved operator", append([]byte{zero, zero, 2}, accents...), true},
		{"flex", append(bytes.Repeat([]byte{zero + 1}, 13), escape, 35, endchar), false},
		{"hints and curves", []byte{zero, zero + 10, 1, zero, zero + 10, 3, zero + 5, zero + 5, 21,
			zero + 1, zero + 2, zero + 3, zero + 4, zero + 5, zero + 6, 8, endchar}, false},
	} {
		f := &cffFont{charStrings: [][]byte{c.cs}, unitsPerEm: 1000}
		if got := f.usesSeac(0); got != c.want {
			t.Errorf("%s: usesSeac = %v, want %v", c.name, got, c.want)
		}
	}
	// A real font: nothing in it is beyond the interpreter, so it is still subset.
	d := NewDocument(200, 200)
	f, err := d.LoadFont("testdata/SourceSerif4-Regular.otf")
	if err != nil {
		t.Fatal(err)
	}
	if err := pageN(t, d, 1).AddTextAt("Hällo Wörld, fi ffl", TextStyle{Font: f, Size: 10}, 10, 100); err != nil {
		t.Fatal(err)
	}
	if n, err := d.SubsetFonts(); err != nil || n != 1 {
		t.Errorf("SubsetFonts = %d, %v, want 1", n, err)
	}
}

// GitHub issue #32 point 4: SyncInfoToXMP replaced the packet with one built
// from /Info alone, so a PDF/A document lost its identification, and with it
// every other property that does not come from /Info.
func TestSyncInfoToXMPKeepsTheRestOfThePacket(t *testing.T) {
	d := NewDocument(200, 200)
	d.SetInfo(DocumentInfo{Title: "Report", Keywords: "one, two"})
	if r, err := d.ConvertToPDFA(PDFA2B); err != nil || !r.Conformant {
		t.Fatalf("convert: %v, %v", r, err)
	}
	meta, err := d.XMP()
	if err != nil {
		t.Fatal(err)
	}
	meta.Custom = append(meta.Custom, XMPProperty{Namespace: nsXMPMM, Prefix: "xmpMM", Name: "DocumentID", Value: "uuid:1234"})
	meta.MetadataDate = "2026-12-08T10:00:00Z"
	if err := d.SetXMP(meta); err != nil {
		t.Fatal(err)
	}
	back, _ := savedAndReopened(t, d)

	back.SetInfo(DocumentInfo{Title: "Report, revised", Keywords: "three"})
	if err := back.SyncInfoToXMP(); err != nil {
		t.Fatal(err)
	}
	if r := back.ValidatePDFA(PDFA2B); !r.Conformant {
		t.Errorf("not PDF/A-2b any more: %v", r.Issues)
	}
	got, err := back.XMP()
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Report, revised" || strings.Join(got.Keywords, "|") != "three" {
		t.Errorf("title %q, keywords %v: not taken from /Info", got.Title, got.Keywords)
	}
	if got.MetadataDate != "2026-12-08T10:00:00Z" {
		t.Errorf("MetadataDate %q: lost", got.MetadataDate)
	}
	want := map[string]string{"pdfaid:part": "2", "pdfaid:conformance": "B", "xmpMM:DocumentID": "uuid:1234", "pdf:Keywords": "three"}
	for _, p := range got.Custom {
		key := p.Prefix + ":" + p.Name
		if v, ok := want[key]; ok && v == p.Value {
			delete(want, key)
		}
	}
	if len(want) > 0 {
		t.Errorf("properties missing or changed after the sync: %v (have %v)", want, got.Custom)
	}
	// And once more through a file.
	again, _ := savedAndReopened(t, back)
	if r := again.ValidatePDFA(PDFA2B); !r.Conformant {
		t.Errorf("after saving: %v", r.Issues)
	}

	// Without a packet, or with one that does not parse, it is built from /Info.
	for _, raw := range []string{"", "<x:xmpmeta><rdf:RDF"} {
		d := NewDocument(200, 200)
		if raw != "" {
			if err := d.SetXMPRaw([]byte(raw)); err != nil {
				t.Fatal(err)
			}
		}
		d.SetInfo(DocumentInfo{Title: "Plain"})
		if err := d.SyncInfoToXMP(); err != nil {
			t.Fatal(err)
		}
		if got, err := d.XMP(); err != nil || got.Title != "Plain" {
			t.Errorf("packet %q: title %q, %v", raw, got.Title, err)
		}
	}
}

// An e-invoice keeps its extension schema and the properties it declares.
func TestSyncInfoToXMPKeepsExtensionSchema(t *testing.T) {
	d := invoiceTestDoc(t)
	if r, err := d.AttachInvoice(ciiInvoice("urn:cen.eu:en16931:2017")); err != nil || !r.Conformant {
		t.Fatalf("attach: %v, %v", r, err)
	}
	back := saveAndReopen(t, d)
	info, err := back.Info()
	if err != nil {
		t.Fatal(err)
	}
	info.Title = "Invoice, corrected"
	back.SetInfo(info)
	if err := back.SyncInfoToXMP(); err != nil {
		t.Fatal(err)
	}
	if r := back.ValidatePDFA(PDFA3B); !r.Conformant {
		t.Errorf("not PDF/A-3b any more: %v", r.Issues)
	}
	again := saveAndReopen(t, back)
	inv, err := again.Invoice()
	if err != nil || inv == nil || inv.Profile != InvoiceProfileEN16931 {
		t.Errorf("Invoice() = %+v, %v", inv, err)
	}
	if got, _ := again.XMP(); got.Title != "Invoice, corrected" {
		t.Errorf("title %q", got.Title)
	}
	raw, _ := again.XMPRaw()
	if n := strings.Count(string(raw), "pdfaExtension:schemas"); n != 2 { // the opening and the closing tag
		t.Errorf("pdfaExtension:schemas appears %d times, want 2", n)
	}
}
