// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func pdfaHasRule(r *PDFAValidationReport, rule string) bool {
	for _, is := range r.Issues {
		if is.Rule == rule {
			return true
		}
	}
	return false
}

// PDF/A asks for the fonts used to render text to be embedded. A face that
// merely sits in a resource dictionary — every Acrobat form leaves
// ZapfDingbats in /AcroForm/DR — renders nothing, and reporting it would
// raise a violation no conforming validator raises.
func TestPDFAUnusedFontIsNotAViolation(t *testing.T) {
	doc := NewDocument(300, 200)
	page, _ := doc.Page(1)
	fontID := doc.addObject(pdfDict{
		"/Type":     pdfName("/Font"),
		"/Subtype":  pdfName("/Type1"),
		"/BaseFont": pdfName("/ZapfDingbats"),
	})
	pd, _ := page.pageObj().Value.(pdfDict)
	pd["/Resources"] = pdfDict{"/Font": pdfDict{"/ZaDb": pdfRef{Num: fontID}}}

	if rep := doc.ValidatePDFA(PDFA2B); pdfaHasRule(rep, "FONT_NOT_EMBEDDED") {
		t.Error("a font nothing draws with was reported as a violation")
	}

	// Once something is drawn with it, it has to be embedded.
	if err := page.appendToContentStream([]byte("BT /ZaDb 12 Tf 20 20 Td (n) Tj ET\n")); err != nil {
		t.Fatal(err)
	}
	if rep := doc.ValidatePDFA(PDFA2B); !pdfaHasRule(rep, "FONT_NOT_EMBEDDED") {
		t.Error("a non-embedded font used for rendering was not reported")
	}
}

// A visible annotation must carry its own appearance: a conforming reader is
// not allowed to build one, so a checkbox or a square with no /AP would simply
// not show up in an archival viewer.
func TestConvertToPDFAGeneratesMissingAppearance(t *testing.T) {
	doc := NewDocument(300, 200)
	page, _ := doc.Page(1)
	sq := NewSquareAnnotation(page, Rectangle{LLX: 20, LLY: 20, URX: 120, URY: 90})
	sq.SetColor(&Color{R: 1, A: 1})
	if err := page.Annotations().Add(sq); err != nil {
		t.Fatal(err)
	}
	// Drop the appearance, as a producer that leaves it to the viewer does.
	delete(sq.dict, "/AP")
	if rep := doc.ValidatePDFA(PDFA2B); !pdfaHasRule(rep, "ANNOTATION_NO_AP") {
		t.Fatal("setup: expected the missing appearance to be reported")
	}

	rep, err := doc.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sq.dict["/AP"]; !ok {
		t.Error("conversion left the annotation without an appearance")
	}
	if pdfaHasRule(rep, "ANNOTATION_NO_AP") {
		t.Error("the missing appearance is still reported after conversion")
	}
}

// A composite (CJK) font with no program of its own is embedded from the face
// the renderer would use for the same document, carrying only the glyphs the
// text needs — a whole CJK font runs to tens of megabytes.
func TestConvertToPDFAEmbedsCompositeFont(t *testing.T) {
	if fontRepo.findCJK(fontInfo{name: "/SimSun"}, "GB1") == nil {
		t.Skip("no CJK face installed")
	}
	doc := NewDocument(300, 200)
	page, _ := doc.Page(1)

	cidID := doc.addObject(pdfDict{
		"/Type":     pdfName("/Font"),
		"/Subtype":  pdfName("/CIDFontType2"),
		"/BaseFont": pdfName("/SimSun"),
		"/CIDSystemInfo": pdfDict{
			"/Registry": "Adobe", "/Ordering": "GB1", "/Supplement": 2,
		},
		"/DW": 1000,
	})
	fontID := doc.addObject(pdfDict{
		"/Type":            pdfName("/Font"),
		"/Subtype":         pdfName("/Type0"),
		"/BaseFont":        pdfName("/SimSun"),
		"/Encoding":        pdfName("/UniGB-UCS2-H"),
		"/DescendantFonts": pdfArray{pdfRef{Num: cidID}},
	})
	pd, _ := page.pageObj().Value.(pdfDict)
	pd["/Resources"] = pdfDict{"/Font": pdfDict{"/C0": pdfRef{Num: fontID}}}
	// U+4F60 U+597D ("hello") as UCS-2 codes, which the encoding CMap turns
	// into the CIDs the font is asked for.
	if err := page.appendToContentStream([]byte("BT /C0 24 Tf 20 100 Td <4F60597D> Tj ET\n")); err != nil {
		t.Fatal(err)
	}
	if rep := doc.ValidatePDFA(PDFA2B); !pdfaHasRule(rep, "FONT_NOT_EMBEDDED") {
		t.Fatal("setup: the composite font should start out unembedded")
	}

	rep, err := doc.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if pdfaHasRule(rep, "FONT_NOT_EMBEDDED") {
		t.Fatal("the composite font was not embedded")
	}
	cid, ok := doc.objects[cidID].Value.(pdfDict)
	if !ok {
		t.Fatal("the descendant font is gone")
	}
	if _, ok := resolveRef(doc.objects, cid["/CIDToGIDMap"]).(*pdfStream); !ok {
		t.Error("no /CIDToGIDMap stream maps the document CIDs onto the subset")
	}
	desc, ok := resolveRefToDict(doc.objects, cid["/FontDescriptor"])
	if !ok {
		t.Fatal("no font descriptor")
	}
	prog, ok := resolveRef(doc.objects, desc["/FontFile2"]).(*pdfStream)
	if !ok {
		t.Fatal("no embedded font program")
	}
	if n := len(decodedStreamData(prog)); n == 0 || n > 400*1024 {
		t.Errorf("embedded program is %d bytes; expected a subset, not the whole face", n)
	}
	if w, ok := cid["/W"].(pdfArray); !ok || len(w) == 0 {
		t.Error("the descendant carries no widths for its CIDs")
	}
	// A subset is named one (ISO 32000-1 §9.6.4, GitHub issue #30).
	for what, v := range map[string]pdfValue{"BaseFont": cid["/BaseFont"], "FontName": desc["/FontName"]} {
		if n, _ := v.(pdfName); len(n) < 8 || n[7] != '+' {
			t.Errorf("%s %v carries no subset tag", what, v)
		}
	}
}

// Producers write one CIDFont once and point several Type0 fonts at it. The
// program embedded for it has to cover what every one of them draws: built for
// the first alone, it left the others' text with no glyphs, so a converted
// document lost that text on the page.
func TestConvertToPDFASharedCIDFontCoversAllItsFonts(t *testing.T) {
	if fontRepo.findCJK(fontInfo{name: "/SimSun"}, "GB1") == nil {
		t.Skip("no CJK face installed")
	}
	doc := NewDocument(300, 200)
	page, _ := doc.Page(1)
	cidID := doc.addObject(pdfDict{
		"/Type":          pdfName("/Font"),
		"/Subtype":       pdfName("/CIDFontType2"),
		"/BaseFont":      pdfName("/SimSun"),
		"/CIDSystemInfo": pdfDict{"/Registry": "Adobe", "/Ordering": "GB1", "/Supplement": 2},
		"/DW":            1000,
	})
	newFont := func() int {
		return doc.addObject(pdfDict{
			"/Type":            pdfName("/Font"),
			"/Subtype":         pdfName("/Type0"),
			"/BaseFont":        pdfName("/SimSun"),
			"/Encoding":        pdfName("/UniGB-UCS2-H"),
			"/DescendantFonts": pdfArray{pdfRef{Num: cidID}},
		})
	}
	f0, f1 := newFont(), newFont()
	pd, _ := page.pageObj().Value.(pdfDict)
	pd["/Resources"] = pdfDict{"/Font": pdfDict{"/C0": pdfRef{Num: f0}, "/C1": pdfRef{Num: f1}}}
	// Each font draws a character the other does not.
	if err := page.appendToContentStream([]byte("BT /C0 24 Tf 20 100 Td <4F60> Tj /C1 24 Tf 40 0 Td <597D> Tj ET\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.ConvertToPDFA(PDFA2B); err != nil {
		t.Fatal(err)
	}
	if rep := doc.ValidatePDFA(PDFA2B); pdfaHasRule(rep, "NOTDEF_GLYPH_USED") || pdfaHasRule(rep, "GLYPH_MISSING") {
		t.Errorf("text lost its glyphs: %+v", rep.Issues)
	}
	for _, id := range []int{f0, f1} {
		font := doc.objects[id].Value.(pdfDict)
		if dictGetName(font, "/BaseFont") == "" || !pdfaFontEmbedded(doc.objects, font) {
			t.Errorf("font %d not embedded: %v", id, font)
		}
	}
}

// A font's name says more than its descriptor's flags: producers write the
// Serif flag on Helvetica, and the text must not come back in a serif face.
func TestFallbackFontNameBeatsSerifFlag(t *testing.T) {
	for name, want := range map[string]string{
		"/Helvetica-Bold": "Arimo",
		"/Helvetica":      "Arimo",
		"/ArialMT":        "Arimo",
		"/Garamond":       "Tinos", // the flag is all there is to go on
	} {
		f := fallbackFontFor(fontInfo{name: name, serif: true})
		if f == nil || !strings.HasPrefix(f.postScriptName, want) {
			t.Errorf("%s: wrong substitute, want %s", name, want)
		}
	}
}

// The fonts are found in a map of objects, and the report listed them in the
// order the map happened to give: two runs over one document disagreed.
func TestPDFAFontIssuesComeInOneOrder(t *testing.T) {
	doc := NewDocument(300, 200)
	page, _ := doc.Page(1)
	fonts := pdfDict{}
	var content strings.Builder
	var want []string
	for i := 0; i < 24; i++ {
		name := fmt.Sprintf("/Face%02d", i)
		id := doc.addObject(pdfDict{
			"/Type":     pdfName("/Font"),
			"/Subtype":  pdfName("/Type1"),
			"/BaseFont": pdfName(name),
		})
		fonts[fmt.Sprintf("/F%d", i)] = pdfRef{Num: id}
		fmt.Fprintf(&content, "BT /F%d 12 Tf 20 20 Td (n) Tj ET\n", i)
		want = append(want, name)
	}
	pd, _ := page.pageObj().Value.(pdfDict)
	pd["/Resources"] = pdfDict{"/Font": fonts}
	if err := page.appendToContentStream([]byte(content.String())); err != nil {
		t.Fatal(err)
	}

	for run := 0; run < 8; run++ {
		var got []string
		for _, is := range doc.ValidatePDFA(PDFA2B).Issues {
			if is.Rule == "FONT_NOT_EMBEDDED" {
				got = append(got, strings.Fields(is.Message)[1])
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("run %d: fonts reported as %v, want them in object order %v", run, got, want)
		}
	}
}
