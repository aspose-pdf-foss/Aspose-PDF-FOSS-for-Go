// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// removeTextDoc builds two pages sharing a Form XObject that shows text.
// Page 1 also shows text of its own with Tj, TJ, ' and ", one span under
// /ActualText, a rectangle, and text in a font with no known widths.
func removeTextDoc(t *testing.T) *Document {
	t.Helper()
	d := NewDocument(400, 400)
	if err := d.AddBlankPage(400, 400); err != nil {
		t.Fatal(err)
	}
	font := d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	odd := d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type3")}) // nothing known about it
	formData := []byte("BT /F1 12 Tf 10 10 Td (FormSecret) Tj ET")
	form := d.addObject(&pdfStream{
		Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 50},
			"/Resources": pdfDict{"/Font": pdfDict{"/F1": pdfRef{Num: font}}}, "/Length": len(formData)},
		Data: formData, Decoded: true,
	})
	pages := d.Pages()
	for i, p := range pages {
		p.pageDict()["/Resources"] = pdfDict{
			"/Font":    pdfDict{"/F1": pdfRef{Num: font}, "/F2": pdfRef{Num: odd}},
			"/XObject": pdfDict{"/Fm": pdfRef{Num: form}},
		}
		content := "q 1 0 0 1 50 300 cm /Fm Do Q "
		if i == 0 {
			content += "0 0 1 rg 20 20 100 50 re f " +
				"BT /F1 12 Tf 20 200 Td (PlainSecret) Tj [(Kern) -100 (Secret)] TJ 14 TL (QuoteSecret) ' 2 1 (DQuoteSecret) \" ET " +
				"/Span <</ActualText (ActualSecret)>> BDC BT /F1 12 Tf 20 150 Td (x) Tj ET EMC " +
				"BT /F2 12 Tf 20 100 Td (OddSecret) Tj ET"
		}
		if err := p.appendToContentStream([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func pageText(t *testing.T, p *Page) string {
	t.Helper()
	s, err := p.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(s)
}

// TestRemoveAllTextDocument: every text operator goes from every page and
// from the form they draw, /ActualText too, while the rectangle stays; the
// removed text is gone from the saved file (pdf-go-7ukm).
func TestRemoveAllTextDocument(t *testing.T) {
	d := removeTextDoc(t)
	if err := d.RemoveAllText(); err != nil {
		t.Fatal(err)
	}
	// Both pages draw one clone; the original form, unused, is gone by the
	// time the document is saved.
	d.dropUnlinked()
	if n := formCount(d); n != 1 {
		t.Errorf("%d forms, want 1", n)
	}
	for _, p := range d.Pages() {
		if s := pageText(t, p); s != "" {
			t.Errorf("page %d still has text %q", p.Number(), s)
		}
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	re, err := OpenStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"FormSecret", "PlainSecret", "Secret)", "QuoteSecret", "DQuoteSecret", "ActualSecret", "OddSecret"} {
		if found, _ := documentContainsBytes(re, s); found {
			t.Errorf("%q still in the saved file", s)
		}
	}
	p, _ := re.Page(1)
	data, _ := p.contentStreams()
	if !bytes.Contains(data, []byte("re")) || !bytes.Contains(data, []byte("Do")) {
		t.Errorf("graphics lost: %s", data)
	}
}

// TestRemoveAllTextPageKeepsSharedForm: removing the text of one page clones
// the form it shares with another page, which keeps its text; the form is
// cloned once however often the page draws it.
func TestRemoveAllTextPageKeepsSharedForm(t *testing.T) {
	d := removeTextDoc(t)
	p1, _ := d.Page(1)
	if err := p1.appendToContentStream([]byte("q 1 0 0 1 50 340 cm /Fm Do Q")); err != nil {
		t.Fatal(err)
	}
	before := formCount(d)
	if err := p1.RemoveAllText(); err != nil {
		t.Fatal(err)
	}
	if s := pageText(t, p1); s != "" {
		t.Errorf("page 1 still has text %q", s)
	}
	p2, _ := d.Page(2)
	if s := pageText(t, p2); s != "FormSecret" {
		t.Errorf("page 2 text = %q, want FormSecret", s)
	}
	// One clone for both placements; the original stays, page 2 draws it.
	if added := formCount(d) - before; added != 1 {
		t.Errorf("%d forms added, want 1", added)
	}
}

// TestRemoveAllTextNoText: a page with no text is left byte for byte.
func TestRemoveAllTextNoText(t *testing.T) {
	d := NewDocument(200, 200)
	p, _ := d.Page(1)
	if err := p.DrawRectangle(Rectangle{LLX: 10, LLY: 10, URX: 50, URY: 50}, ShapeStyle{FillColor: &Color{A: 1}}); err != nil {
		t.Fatal(err)
	}
	before, _ := p.contentStreams()
	contents := p.pageDict()["/Contents"]
	if err := d.RemoveAllText(); err != nil {
		t.Fatal(err)
	}
	after, _ := p.contentStreams()
	if !bytes.Equal(before, after) {
		t.Error("content of a page without text changed")
	}
	if got := p.pageDict()["/Contents"]; !equalValue(got, contents) {
		t.Error("/Contents replaced on a page without text")
	}
}

func equalValue(a, b pdfValue) bool { return fmt.Sprint(a) == fmt.Sprint(b) }

// formCount counts the Form XObjects in the document.
func formCount(d *Document) int {
	n := 0
	for _, o := range d.objects {
		if st, ok := o.Value.(*pdfStream); ok && st.Dict["/Subtype"] == pdfName("/Form") {
			n++
		}
	}
	return n
}

// TestRemoveAllTextInheritingForm: a form with no /Resources of its own,
// drawing through the page's resources a form that shows text, has the text
// removed too — the page's resources are redirected to both clones.
func TestRemoveAllTextInheritingForm(t *testing.T) {
	d := NewDocument(400, 400)
	font := d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	innerData := []byte("BT /F1 12 Tf 10 10 Td (InnerSecret) Tj ET")
	inner := d.addObject(&pdfStream{
		Dict: pdfDict{"/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 50},
			"/Resources": pdfDict{"/Font": pdfDict{"/F1": pdfRef{Num: font}}}},
		Data: innerData, Decoded: true,
	})
	outerData := []byte("/In Do")
	outer := d.addObject(&pdfStream{Dict: pdfDict{"/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 50}}, Data: outerData, Decoded: true})
	p, _ := d.Page(1)
	p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Out": pdfRef{Num: outer}, "/In": pdfRef{Num: inner}}}
	if err := p.appendToContentStream([]byte("q 1 0 0 1 50 300 cm /Out Do Q")); err != nil {
		t.Fatal(err)
	}
	if s := pageText(t, p); s != "InnerSecret" {
		t.Fatalf("before: %q", s)
	}
	if err := p.RemoveAllText(); err != nil {
		t.Fatal(err)
	}
	if s := pageText(t, p); s != "" {
		t.Errorf("text left: %q", s)
	}
	d.dropUnlinked() // as a save does first
	if found, _ := documentContainsBytes(d, "InnerSecret"); found {
		t.Error("InnerSecret still in the document")
	}
}

// TestRemoveAllTextSelfDrawingForm: a form with no /Resources of its own
// that draws itself through the page's resources — a cycle — is walked once.
func TestRemoveAllTextSelfDrawingForm(t *testing.T) {
	d := NewDocument(400, 400)
	font := d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	selfData := []byte("BT /F1 12 Tf 10 10 Td (LoopSecret) Tj ET /Self Do")
	self := d.addObject(&pdfStream{Dict: pdfDict{"/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 50}}, Data: selfData, Decoded: true})
	p, _ := d.Page(1)
	p.pageDict()["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": pdfRef{Num: font}}, "/XObject": pdfDict{"/Self": pdfRef{Num: self}}}
	if err := p.appendToContentStream([]byte("/Self Do")); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveAllText(); err != nil {
		t.Fatal(err)
	}
	d.dropUnlinked() // as a save does first
	if found, _ := documentContainsBytes(d, "LoopSecret"); found {
		t.Error("LoopSecret still in the document")
	}
}

// TestRemoveAllTextInheritingFormPerResources: one form with no /Resources of
// its own, drawn on two pages whose resources name different inner forms
// under the same name, is stripped per page — each page keeps its own inner
// form's graphics.
func TestRemoveAllTextInheritingFormPerResources(t *testing.T) {
	d := NewDocument(400, 400)
	if err := d.AddBlankPage(400, 400); err != nil {
		t.Fatal(err)
	}
	font := d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	inner := func(rect string) int {
		data := []byte(rect + " re f BT /F1 12 Tf 10 10 Td (Inner) Tj ET")
		return d.addObject(&pdfStream{Dict: pdfDict{"/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 50},
			"/Resources": pdfDict{"/Font": pdfDict{"/F1": pdfRef{Num: font}}}}, Data: data, Decoded: true})
	}
	outer := d.addObject(&pdfStream{Dict: pdfDict{"/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 50}}, Data: []byte("/In Do"), Decoded: true})
	marks := []string{"1 1 11 11", "2 2 22 22"}
	for i, p := range d.Pages() {
		p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Out": pdfRef{Num: outer}, "/In": pdfRef{Num: inner(marks[i])}}}
		if err := p.appendToContentStream([]byte("/Out Do")); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.RemoveAllText(); err != nil {
		t.Fatal(err)
	}
	for i, p := range d.Pages() {
		xo, _ := resolveRefToDict(d.objects, p.pageResources()["/XObject"])
		st, _ := resolveRef(d.objects, xo["/In"]).(*pdfStream)
		if st == nil || !bytes.Contains(st.Data, []byte(marks[i])) || bytes.Contains(st.Data, []byte("Inner")) {
			t.Errorf("page %d /In = %v; want its own inner form, text-free", i+1, st)
		}
	}
}

// When a page fails, the forms RemoveAllText copied for it are not left in
// the document: nothing uses them (GitHub issue #38 point 5). The copies the
// pages before it use stay.
func TestRemoveAllTextLeavesNoCopiesWhenAPageFails(t *testing.T) {
	d := NewDocument(200, 200)
	mustT(t, d.AddBlankPage(200, 200))
	font := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")}
	words := func(text string) pdfRef {
		return asObject(d, plainForm(pdfDict{"/Font": pdfDict{"/F": font}}, "BT /F 10 Tf 0 2 Td ("+text+") Tj ET"))
	}
	// A chain of forms nested deeper than the removal goes.
	next := asObject(d, plainForm(pdfDict{}, "0 0 1 1 re f"))
	for i := 0; i < maxTextRemoveDepth+2; i++ {
		next = asObject(d, plainForm(pdfDict{"/XObject": pdfDict{"/N": next}}, "/N Do"))
	}
	for i, draws := range []string{"/A Do", "/A Do /Deep Do"} {
		page := d.pages[i].Value.(pdfDict)
		xobjects := pdfDict{"/A": words(fmt.Sprintf("page %d", i+1))}
		if i == 1 {
			xobjects["/Deep"] = next
		}
		page["/Resources"] = pdfDict{"/XObject": xobjects}
		page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(draws), Decoded: true})
	}
	from := d.nextID
	if err := d.RemoveAllText(); err == nil || !strings.Contains(err.Error(), "page 2") {
		t.Fatalf("error %v, want one of page 2", err)
	}
	d.dropUnlinked() // as a save does first
	live := d.reachableIDs(false)
	for num := range d.objects {
		if num >= from && !live[num] {
			t.Errorf("object %d, made by the call, is used by nothing", num)
		}
	}
	// Page 1 draws the copy without its text.
	a, _ := resolveRefToDict(d.objects, pageOf(t, d, 1).pageResources()["/XObject"])
	if ref, _ := a["/A"].(pdfRef); d.objects[ref.Num] == nil || ref.Num < from {
		t.Errorf("page 1 draws %v, want the copy the call made", a["/A"])
	}
	text, err := pageOf(t, d, 1).ExtractText()
	mustT(t, err)
	if strings.Contains(text, "page 1") {
		t.Errorf("page 1 still has its text: %q", text)
	}
}

// failingPageDoc is three pages of a tagged document. Pages 1 and 2 each
// draw a form whose marked text, "Gone" and "Kept", an element of the
// structure tree has as /ActualText and /Alt; both forms are keyed alike in
// the parent tree. Page 2 then draws what the call fails on: forms nested
// deeper than RemoveAllText follows them (deep), or text in a font whose
// widths are unknown (font). Page 3 lists the form of page 2 and does not
// draw it. With redact, pages 1 and 2 are covered by a redaction, and page 2
// has a note under it, which an element describes as "Note"; the element
// has marked content of page 3 too, so it stays in the tree without the
// note.
func failingPageDoc(t *testing.T, deep, redact bool) (d *Document, elems, forms map[string]int) {
	t.Helper()
	d = NewDocument(200, 200)
	mustT(t, d.AddBlankPage(200, 200))
	mustT(t, d.AddBlankPage(200, 200))
	font := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")}
	unknown := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/UnknownCustomFontXYZ")}
	root := d.addObject(pdfDict{"/Type": pdfName("/StructTreeRoot")})
	elem := func(word string, page int, k pdfValue) int {
		return d.addObject(pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/P"), "/P": pdfRef{Num: root},
			"/Pg": pdfRef{Num: d.pages[page].Num}, "/ActualText": word, "/Alt": word, "/K": k})
	}
	var kids, keyed pdfArray
	elems, forms = map[string]int{}, map[string]int{}
	for i, word := range []string{"Gone", "Kept"} {
		form := d.addObject(nil)
		e := elem(word, i, pdfDict{"/Type": pdfName("/MCR"), "/Stm": pdfRef{Num: form}, "/MCID": i})
		st := plainForm(pdfDict{"/Font": pdfDict{"/F": font}}, fmt.Sprintf("/P <</MCID %d>> BDC BT /F 10 Tf 0 2 Td (%s) Tj ET EMC", i, word))
		st.Dict["/StructParents"] = 0
		d.objects[form] = &pdfObject{Num: form, Value: st}
		kids = append(kids, pdfRef{Num: e})
		keyed = append(keyed, pdfRef{Num: e})
		elems[word], forms[word] = e, form
		page := d.pages[i].Value.(pdfDict)
		xobjects := pdfDict{"/A": pdfRef{Num: form}}
		draws := "/A Do"
		if i == 1 {
			fails := asObject(d, plainForm(pdfDict{"/Font": pdfDict{"/F": unknown}}, "BT /F 10 Tf 0 2 Td (Kept) Tj ET"))
			if deep {
				fails = asObject(d, plainForm(pdfDict{}, "0 0 1 1 re f"))
				for range maxTextRemoveDepth + 2 {
					fails = asObject(d, plainForm(pdfDict{"/XObject": pdfDict{"/N": fails}}, "/N Do"))
				}
			}
			xobjects["/Fails"] = fails
			draws += " /Fails Do"
		}
		page["/Resources"] = pdfDict{"/XObject": xobjects}
		page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(draws), Decoded: true})
	}
	nums := pdfArray{0, keyed}
	if redact {
		for i := range 2 {
			p := pageOf(t, d, i+1)
			mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 0, LLY: 0, URX: 200, URY: 200})))
		}
		p := pageOf(t, d, 2)
		note := NewTextAnnotation(p, Point{X: 50, Y: 50})
		mustT(t, p.Annotations().Add(note))
		note.dict["/StructParent"] = 1
		e := elem("Note", 1, pdfArray{pdfDict{"/Type": pdfName("/OBJR"), "/Obj": pdfRef{Num: note.objID}},
			pdfDict{"/Type": pdfName("/MCR"), "/Pg": pdfRef{Num: d.pages[2].Num}, "/MCID": 0}})
		kids = append(kids, pdfRef{Num: e})
		nums = append(nums, 1, pdfRef{Num: e}, 2, pdfArray{pdfRef{Num: e}})
		elems["Note"] = e
	}
	third := d.pages[2].Value.(pdfDict)
	third["/Resources"] = pdfDict{"/XObject": pdfDict{"/A": pdfRef{Num: forms["Kept"]}}}
	third["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("/P <</MCID 0>> BDC 0 0 1 1 re f EMC"), Decoded: true})
	third["/StructParents"] = 2
	d.objects[root].Value.(pdfDict)["/K"] = kids
	d.objects[root].Value.(pdfDict)["/ParentTree"] = asObject(d, pdfDict{"/Nums": nums})
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/StructTreeRoot"] = pdfRef{Num: root}
	return d, elems, forms
}

// A page a call that keeps the pages before it fails on keeps what the
// structure tree has for its text: the page still shows it. What the call
// recorded for that page before it failed, a form it copied without its
// text, is not applied, nor does the element come to refer to the copy, which
// no page draws; what it recorded for the pages before it is (pdf-go-gay7).
// Both forms are keyed alike, so the page that fails adds to what the one
// before it recorded. A note ApplyRedactions deleted on that page is gone
// whatever failed after, and so is what the tree has for it.
func TestCallsKeepTheStructureOfAPageThatFails(t *testing.T) {
	for _, c := range []struct {
		name         string
		deep, redact bool
		call         func(d *Document) error
		gone         []string
	}{
		{"RemoveAllText", true, false, func(d *Document) error { return d.RemoveAllText() }, []string{"Gone"}},
		{"ApplyRedactions", false, true, func(d *Document) error { return d.ApplyRedactions() }, []string{"Gone", "Note"}},
		{"ReplaceText", false, false, func(d *Document) error {
			_, err := d.ReplaceText("Gone|Kept", "new", ReplaceOptions{Regex: true})
			return err
		}, []string{"Gone"}},
		{"Page.ReplaceText", false, false, func(d *Document) error {
			_, err := pageOf(t, d, 2).ReplaceText("Kept", "new")
			return err
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, elems, forms := failingPageDoc(t, c.deep, c.redact)
			if err := c.call(d); err == nil || c.name != "Page.ReplaceText" && !strings.Contains(err.Error(), "page 2") {
				t.Fatalf("error %v, want one of page 2", err)
			}
			for word, e := range elems {
				want := !slices.Contains(c.gone, word)
				obj := d.objects[e]
				if obj == nil {
					t.Fatalf("the element of %q left the tree", word)
				}
				dict := obj.Value.(pdfDict)
				for _, key := range []string{"/ActualText", "/Alt"} {
					if _, has := dict[key]; has != want {
						t.Errorf("the element of %q has %s: %v, want %v", word, key, has, want)
					}
				}
			}
			kept := d.objects[elems["Kept"]].Value.(pdfDict)["/K"].(pdfDict)
			if kept["/Stm"] != (pdfRef{Num: forms["Kept"]}) {
				t.Errorf("the element of the page that failed refers to %v, want the form it draws, %d", kept["/Stm"], forms["Kept"])
			}
			text, err := pageOf(t, d, 2).ExtractText()
			mustT(t, err)
			if !strings.Contains(text, "Kept") {
				t.Errorf("page 2 lost its text: %q", text)
			}
			xobjects, _ := resolveRefToDict(d.objects, pageOf(t, d, 3).pageResources()["/XObject"])
			if xobjects["/A"] != (pdfRef{Num: forms["Kept"]}) {
				t.Errorf("page 3, which the call did not reach, lists %v, want the form %d", xobjects["/A"], forms["Kept"])
			}
		})
	}
}

// recordPage takes back what a page recorded only when the page's content
// is as it was: a page whose content was replaced before something else
// failed has lost what it showed, and the record of that stays.
func TestRecordPageKeepsTheRecordOfAReplacedPage(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		d, _, _ := failingPageDoc(t, true, false)
		p := pageOf(t, d, 2)
		d.recordRemovals()
		err := d.recordPage(p, func() error {
			d.redacting.touch(p.pageObj().Num)
			if replaced {
				mustT(t, replacePageContents(p, []byte("")))
			}
			return errors.New("failed")
		})
		if err == nil {
			t.Fatal("the error of the page is lost")
		}
		if got := d.redacting.touched[p.pageObj().Num]; got != replaced {
			t.Errorf("content replaced %v: the record has the page: %v", replaced, got)
		}
		d.stopRecording()
	}
}
