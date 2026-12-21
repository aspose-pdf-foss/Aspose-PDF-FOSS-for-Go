// SPDX-License-Identifier: MIT

package asposepdf

import "testing"

// pdfaWithWhatItTakesOut is a document with everything ConvertToPDFA takes
// out of it held as objects, each with its marker: an XFA packet, the down
// and rollover appearances of a link, the appearances of a link that has no
// normal one, transfer functions, a widget's action, additional actions and
// a /CIDSet.
func pdfaWithWhatItTakesOut(t *testing.T) *Document {
	t.Helper()
	d := pagesWithText(t, 1)
	page := pageOf(t, d, 1)
	stream := func(mark string) pdfRef {
		return asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(removedMark + mark), Decoded: true})
	}
	appearance := func(mark string) pdfRef {
		return asObject(d, &pdfStream{Dict: pdfDict{
			"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 100, 20},
		}, Data: []byte("% " + removedMark + mark), Decoded: true})
	}
	uri := func(mark string) pdfRef {
		return asObject(d, pdfDict{"/S": pdfName("/URI"), "/URI": "http://example.com/" + removedMark + mark})
	}
	link := func(y float64) pdfDict {
		a := NewLinkAnnotation(page, Rectangle{LLX: 50, LLY: y, URX: 150, URY: y + 20})
		mustT(t, page.Annotations().Add(a))
		return d.objects[a.annotationBaseRef().objID].Value.(pdfDict)
	}
	link(700)["/AP"] = pdfDict{"/N": asObject(d, &pdfStream{Dict: pdfDict{
		"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 100, 20},
	}, Data: []byte("% " + keptMark + "-normal"), Decoded: true}), "/D": appearance("-down"), "/R": appearance("-rollover")}
	link(650)["/AP"] = pdfDict{"/D": appearance("-only-down")}
	// Additional actions: of a link, which PDF/A-4 allows /E and /X of.
	link(600)["/AA"] = pdfDict{"/E": uri("-kept-enter"), "/PO": uri("-page-open")}
	link(550)["/AA"] = pdfDict{"/PC": uri("-page-close")}

	f, err := d.Form().AddTextField(1, Rectangle{LLX: 50, LLY: 450, URX: 250, URY: 470}, "f")
	mustT(t, err)
	mustT(t, f.SetValue("value"))
	for _, obj := range d.objects {
		if dict, ok := obj.Value.(pdfDict); ok && dictGetName(dict, "/Subtype") == "/Widget" {
			dict["/A"] = uri("-widget")
		}
	}
	form, ok := resolveRefToDict(d.objects, d.catalog["/AcroForm"])
	if !ok {
		t.Fatal("no form")
	}
	form["/XFA"] = stream("-xfa")

	res, _ := resolveRefToDict(d.objects, page.pageDict()["/Resources"])
	res["/ExtGState"] = pdfDict{"/GT": asObject(d, pdfDict{
		"/Type": pdfName("/ExtGState"), "/TR": stream("-tr"), "/TR2": stream("-tr2"),
	})}

	ocg := asObject(d, pdfDict{"/Type": pdfName("/OCG"), "/Name": "Layer"})
	d.catalog["/OCProperties"] = pdfDict{"/OCGs": pdfArray{ocg}, "/D": pdfDict{
		"/Name": "Default", "/Order": pdfArray{ocg},
		"/AS": asObject(d, pdfArray{pdfDict{"/Event": pdfName("/View"), "/OCGs": pdfArray{ocg}, "/Category": pdfArray{pdfName("/View")}, "/Marker": removedMark + "-oc-as"}}),
	}}

	font, err := d.LoadFont("testdata/DejaVuSans.ttf")
	mustT(t, err)
	mustT(t, page.AddTextAt("text", TextStyle{Font: font, Size: 12}, 50, 300))
	for _, obj := range d.objects {
		if dict, ok := obj.Value.(pdfDict); ok && dictGetName(dict, "/Type") == "/FontDescriptor" && dict["/FontFile2"] != nil {
			dict["/CIDSet"] = stream("-cidset")
		}
	}
	return d
}

// What ConvertToPDFA takes out of a document is not saved: it used to delete
// the entries and leave their objects in the file (GHSA-wgqr-r96r-69vj
// point 3), the XFA packet with the form's data among them.
func TestConvertToPDFADropsWhatItTakesOut(t *testing.T) {
	marks := []string{"-xfa", "-down", "-rollover", "-only-down", "-tr", "-tr2", "-widget", "-cidset"}
	for _, format := range []PDFAFormat{PDFA1B, PDFA2B, PDFA4} {
		t.Run(format.String(), func(t *testing.T) {
			d := pdfaWithWhatItTakesOut(t)
			before := saved(t, d)
			gone := marks
			if format == PDFA4 {
				gone = append(gone, "-page-open", "-page-close")
			} else {
				gone = append(gone, "-oc-as") // PDF/A-4 allows it
			}
			for _, mark := range append(gone, "-kept-enter", "-oc-as") {
				if !fileHolds(before, removedMark+mark) {
					t.Fatalf("the file does not hold %q before the call: the case tests nothing", mark)
				}
			}
			if _, err := d.ConvertToPDFA(format); err != nil {
				t.Fatal(err)
			}
			after := saved(t, d)
			for _, mark := range gone {
				if fileHolds(after, removedMark+mark) {
					t.Errorf("%q is still in the file", mark)
				}
			}
			if !fileHolds(after, keptMark+"-normal") {
				t.Error("the normal appearance of the link is gone")
			}
			if format == PDFA4 && !fileHolds(after, removedMark+"-kept-enter") {
				t.Error("the action PDF/A-4 allows is gone")
			}
		})
	}
}

// A TrueType font that turns symbolic for PDF/A-1 gets a new descriptor and
// /ToUnicode, and loses its /Encoding: the old ones are not saved.
func TestPDFA1TrueTypeDropsWhatItReplaces(t *testing.T) {
	d, p := ttTextDoc(t, "AB", ttDifferences())
	d.embedStandardFonts()
	font := ttPageFont(t, d, p)
	enc := ttDifferences()
	enc["/Marker"] = removedMark + "-encoding"
	font["/Encoding"] = asObject(d, enc)
	font["/ToUnicode"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("% " + removedMark + "-tounicode"), Decoded: true})
	old, ok := font["/FontDescriptor"].(pdfRef)
	if !ok {
		t.Fatal("the descriptor is not an object: the case tests nothing")
	}
	before := saved(t, d)
	marks := []string{"-encoding", "-tounicode"}
	for _, mark := range marks {
		if !fileHolds(before, removedMark+mark) {
			t.Fatalf("the file does not hold %q before the call: the case tests nothing", mark)
		}
	}
	d.fixTrueTypeEncodings()
	after := saved(t, d)
	for _, mark := range marks {
		if fileHolds(after, removedMark+mark) {
			t.Errorf("%q is still in the file", mark)
		}
	}
	// The new descriptor is a copy of the old one, which is not saved.
	if d.objects[old.Num] != nil {
		t.Error("the old descriptor is still in the document")
	}
}

// PDF/A-1 gives a subset font a /CIDSet of its own: the one it had is not saved.
func TestPDFA1DropsTheCIDSetItReplaces(t *testing.T) {
	d := NewDocument(300, 400)
	page, _ := d.Page(1)
	font, err := d.LoadFont("testdata/DejaVuSans.ttf")
	mustT(t, err)
	mustT(t, page.AddTextAt("text", TextStyle{Font: font, Size: 12}, 50, 300))
	if _, err := d.SubsetFonts(); err != nil {
		t.Fatal(err)
	}
	var desc pdfDict
	for _, obj := range d.objects {
		if dict, ok := obj.Value.(pdfDict); ok && dictGetName(dict, "/Subtype") == "/CIDFontType2" {
			if !isSubsetFontName(fontBaseName(d.objects, dict)) {
				t.Fatal("the font is not a subset: the case tests nothing")
			}
			desc, _ = resolveRefToDict(d.objects, dict["/FontDescriptor"])
		}
	}
	if desc == nil {
		t.Fatal("no CID font")
	}
	desc["/CIDSet"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("% " + removedMark + "-cidset"), Decoded: true})
	if !fileHolds(saved(t, d), removedMark+"-cidset") {
		t.Fatal("the file does not hold the /CIDSet before the call: the case tests nothing")
	}
	if _, err := d.ConvertToPDFA(PDFA1B); err != nil {
		t.Fatal(err)
	}
	if _, ok := resolveRef(d.objects, desc["/CIDSet"]).(*pdfStream); !ok {
		t.Fatal("the font has no /CIDSet after the conversion")
	}
	if fileHolds(saved(t, d), removedMark+"-cidset") {
		t.Error("the replaced /CIDSet is still in the file")
	}
}
