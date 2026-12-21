// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"testing"
)

// TestSetTextDropsOldContent: the content stream the paragraph was drawn in
// does not stay in the document once SetText replaces it.
func TestSetTextDropsOldContent(t *testing.T) {
	d := NewDocument(400, 400)
	p, _ := d.Page(1)
	if err := p.AddTextAt("OldParagraphWords here", TextStyle{Font: FontHelvetica, Size: 12}, 50, 300); err != nil {
		t.Fatal(err)
	}
	m, err := p.Paragraphs()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Sections[0].Paragraphs[0].SetText("New words"); err != nil {
		t.Fatal(err)
	}
	d.dropUnlinked() // as a save does first
	if found, _ := documentContainsBytes(d, "OldParagraphWords"); found {
		t.Error("the old text is still in the document")
	}
}

// formsBehindStructure draws at (x, y) on page p a form with the text in
// marked content, which a structure element with the text as /Alt and
// /ActualText stands for, then a form with no /BBox, which removing text
// refuses after it went through the first. It returns the element.
func formsBehindStructure(t *testing.T, p *Page, text string, x, y float64) pdfDict {
	t.Helper()
	d := p.doc
	font := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")}
	words := plainForm(pdfDict{"/Font": pdfDict{"/F": font}}, "/P <</MCID 0>> BDC BT /F 10 Tf 0 2 Td ("+text+") Tj ET EMC")
	words.Dict["/BBox"] = pdfArray{0, 0, 300, 20}
	words.Dict["/StructParents"] = 0
	boxless := plainForm(pdfDict{}, "0 0 10 10 re f")
	delete(boxless.Dict, "/BBox")
	wordsRef := asObject(d, words)
	res, _ := p.pageDict()["/Resources"].(pdfDict)
	if res == nil {
		res = pdfDict{}
		p.pageDict()["/Resources"] = res
	}
	res["/XObject"] = pdfDict{"/A": wordsRef, "/B": asObject(d, boxless)}
	at := fmt.Sprintf("1 0 0 1 %v %v cm", x, y)
	mustT(t, p.appendToContentStream([]byte("q "+at+" /A Do Q q "+at+" /B Do Q\n")))
	elem := pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/P"), "/Pg": pdfRef{Num: p.pageObj().Num},
		"/K":   pdfDict{"/Type": pdfName("/MCR"), "/MCID": 0, "/Stm": wordsRef},
		"/Alt": text, "/ActualText": text}
	elemRef := asObject(d, elem)
	root := pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": pdfArray{elemRef},
		"/ParentTree": pdfDict{"/Nums": pdfArray{0, pdfArray{elemRef}}}, "/ParentTreeNextKey": 1}
	elem["/P"] = asObject(d, root)
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/StructTreeRoot"] = elem["/P"]
	d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}
	return elem
}

// keepsStructureText fails the test when the element lost its text, or the
// record of what the call removed is left running for the calls after it.
func keepsStructureText(t *testing.T, d *Document, elem pdfDict, text string) {
	t.Helper()
	if d.redacting != nil || d.unlisted != nil {
		t.Error("the record of removals is left running")
	}
	for _, key := range []string{"/Alt", "/ActualText"} {
		if elem[key] != text {
			t.Errorf("%s of the element is %v after the call failed", key, elem[key])
		}
	}
}

// When SetText fails, the structure keeps the text it has for the paragraph:
// the page still shows it (GitHub issue #38 point 4).
func TestSetTextThatFailsKeepsTheStructureText(t *testing.T) {
	d := NewDocument(400, 400)
	p := pageOf(t, d, 1)
	elem := formsBehindStructure(t, p, "Paragraph words here", 50, 300)
	m, err := p.Paragraphs()
	mustT(t, err)
	if len(m.Sections) == 0 || len(m.Sections[0].Paragraphs) == 0 {
		t.Fatal("no paragraph found")
	}
	if err := m.Sections[0].Paragraphs[0].SetText("New words"); err == nil {
		t.Fatal("SetText went through a form with no /BBox")
	}
	keepsStructureText(t, d, elem, "Paragraph words here")
}

// So it is when TableAbsorber.Remove fails.
func TestTableRemoveThatFailsKeepsTheStructureText(t *testing.T) {
	d := NewDocumentFromFormat(PageFormatA4)
	p := pageOf(t, d, 1)
	tb := NewTable().SetColumnWidths([]float64{80, 80, 80}).
		SetDefaultCellBorder(BorderInfo{Sides: BorderSideAll, Width: 1})
	tb.AddRows([][]string{{"Name", "Qty", "Price"}, {"Apple", "3", "1.20"}, {"Pear", "5", "0.90"}})
	_, err := p.AddTable(tb, Rectangle{LLX: 100, LLY: 400, URX: 340, URY: 600})
	mustT(t, err)
	elem := formsBehindStructure(t, p, "Melon", 105, 560)
	a := NewTableAbsorber()
	mustT(t, a.Visit(p))
	if len(a.TableList()) != 1 {
		t.Fatalf("%d tables found, want 1", len(a.TableList()))
	}
	if err := a.Remove(a.TableList()[0]); err == nil {
		t.Fatal("Remove went through a form with no /BBox")
	}
	keepsStructureText(t, d, elem, "Melon")
}
