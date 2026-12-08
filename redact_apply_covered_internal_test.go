// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"testing"
)

// An annotation under a redaction kept its own data in the saved file: the
// appearance was redacted, /Contents, /RC, /T and a link's URI were not
// (pdf-go-yggw). An annotation wholly under the fill is deleted.

var coveredFill = Rectangle{LLX: 100, LLY: 600, URX: 400, URY: 700}

// coveredDoc is an A4 page and its first page.
func coveredDoc(t *testing.T) (*Document, *Page) {
	t.Helper()
	d := NewDocumentFromFormat(PageFormatA4)
	return d, pageN(t, d, 1)
}

func addAnnot(t *testing.T, p *Page, a Annotation) {
	t.Helper()
	if err := p.Annotations().Add(a); err != nil {
		t.Fatal(err)
	}
}

// rawAnnot adds an annotation dictionary to the page and returns its number.
func rawAnnot(p *Page, dict pdfDict) int {
	d := p.doc
	id := d.nextID
	d.nextID++
	dict["/Type"] = pdfName("/Annot")
	d.objects[id] = &pdfObject{Num: id, Value: dict}
	appendAnnotToPage(d.objects, p.pageObj(), pdfRef{Num: id})
	return id
}

// redactAndSave applies a redaction over each rectangle and returns the saved
// file, uncompressed strings and all.
func redactAndSave(t *testing.T, d *Document, p *Page, fills ...Rectangle) []byte {
	t.Helper()
	for _, r := range fills {
		addAnnot(t, p, NewRedactAnnotation(p, r))
	}
	if err := d.ApplyRedactions(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func annotContents(p *Page) map[string]bool {
	got := map[string]bool{}
	for _, a := range p.Annotations().All() {
		got[a.Contents()] = true
	}
	return got
}

func TestApplyRedactionsDeletesAnnotationsUnderTheFill(t *testing.T) {
	d, p := coveredDoc(t)
	note := NewTextAnnotation(p, Point{X: 150, Y: 650})
	note.SetContents("NOTE-UNDER")
	note.SetTitle("AUTHOR-UNDER")
	addAnnot(t, p, note)
	free := NewFreeTextAnnotation(p, Rectangle{LLX: 200, LLY: 610, URX: 380, URY: 640}, "FREETEXT-UNDER", TextStyle{})
	addAnnot(t, p, free)
	link := NewLinkAnnotation(p, Rectangle{LLX: 120, LLY: 660, URX: 300, URY: 680})
	link.SetAction(NewGoToURIAction("https://example.com/LINK-UNDER"))
	addAnnot(t, p, link)

	partly := NewSquareAnnotation(p, Rectangle{LLX: 350, LLY: 650, URX: 450, URY: 720})
	partly.SetContents("SQUARE-PARTLY")
	addAnnot(t, p, partly)
	outside := NewTextAnnotation(p, Point{X: 50, Y: 100})
	outside.SetContents("NOTE-OUTSIDE")
	addAnnot(t, p, outside)
	// An empty rectangle lies under no fill.
	rawAnnot(p, pdfDict{"/Subtype": pdfName("/Text"), "/Rect": pdfArray{150, 650, 150, 650}, "/Contents": "NOTE-EMPTY-RECT"})

	saved := redactAndSave(t, d, p, coveredFill)
	for _, gone := range []string{"NOTE-UNDER", "AUTHOR-UNDER", "FREETEXT-UNDER", "LINK-UNDER"} {
		if bytes.Contains(saved, []byte(gone)) {
			t.Errorf("%s is still in the saved file", gone)
		}
	}
	got := annotContents(p)
	for _, kept := range []string{"SQUARE-PARTLY", "NOTE-OUTSIDE", "NOTE-EMPTY-RECT"} {
		if !got[kept] {
			t.Errorf("%s was deleted", kept)
		}
		if !bytes.Contains(saved, []byte(kept)) {
			t.Errorf("%s is not in the saved file", kept)
		}
	}
	if n := p.Annotations().Count(); n != 3 {
		t.Errorf("%d annotations left, want 3", n)
	}
	matches, err := p.SearchText("UNDER", SearchOptions{SearchInAnnotations: true})
	if err != nil || len(matches) != 0 {
		t.Errorf("SearchText in annotations: %d matches, %v", len(matches), err)
	}
}

// A pop-up window and the replies to an annotation go with it, wherever they
// are on the page; so does the pop-up of the redaction annotation itself.
func TestApplyRedactionsDeletesWhatHangsOnAnAnnotation(t *testing.T) {
	d, p := coveredDoc(t)
	far := pdfArray{450, 100, 550, 200}
	note := rawAnnot(p, pdfDict{"/Subtype": pdfName("/Text"), "/Rect": pdfArray{150, 650, 170, 670}, "/Contents": "PARENT-UNDER"})
	popup := rawAnnot(p, pdfDict{"/Subtype": pdfName("/Popup"), "/Rect": far, "/Parent": pdfRef{Num: note}, "/Contents": "POPUP-OF-PARENT"})
	d.objects[note].Value.(pdfDict)["/Popup"] = pdfRef{Num: popup}
	// The reply to the reply stands before the reply in /Annots.
	second := rawAnnot(p, pdfDict{"/Subtype": pdfName("/Text"), "/Rect": far, "/Contents": "REPLY-TO-REPLY"})
	reply := rawAnnot(p, pdfDict{"/Subtype": pdfName("/Text"), "/Rect": far, "/IRT": pdfRef{Num: note}, "/Contents": "REPLY-ELSEWHERE"})
	d.objects[second].Value.(pdfDict)["/IRT"] = pdfRef{Num: reply}
	// A pop-up named only by its annotation's /Popup, without /Parent.
	orphan := rawAnnot(p, pdfDict{"/Subtype": pdfName("/Popup"), "/Rect": far, "/Contents": "POPUP-BY-KEY"})
	d.objects[reply].Value.(pdfDict)["/Popup"] = pdfRef{Num: orphan}
	rawAnnot(p, pdfDict{"/Subtype": pdfName("/Text"), "/Rect": far, "/Contents": "UNRELATED"})

	ra := NewRedactAnnotation(p, coveredFill)
	addAnnot(t, p, ra)
	rawAnnot(p, pdfDict{"/Subtype": pdfName("/Popup"), "/Rect": far, "/Parent": pdfRef{Num: ra.objID}, "/Contents": "POPUP-OF-REDACT"})

	saved := redactAndSave(t, d, p)
	for _, gone := range []string{"PARENT-UNDER", "POPUP-OF-PARENT", "REPLY-ELSEWHERE", "REPLY-TO-REPLY", "POPUP-BY-KEY", "POPUP-OF-REDACT"} {
		if bytes.Contains(saved, []byte(gone)) {
			t.Errorf("%s is still in the saved file", gone)
		}
	}
	if got := annotContents(p); len(got) != 1 || !got["UNRELATED"] {
		t.Errorf("annotations left: %v", got)
	}
}

// Redactions side by side cover an annotation between them.
func TestApplyRedactionsDeletesAnnotationUnderSeveralFills(t *testing.T) {
	d, p := coveredDoc(t)
	rawAnnot(p, pdfDict{"/Subtype": pdfName("/Highlight"), "/Rect": pdfArray{120, 610, 380, 690}, "/Contents": "ACROSS-BOTH"})
	rawAnnot(p, pdfDict{"/Subtype": pdfName("/Highlight"), "/Rect": pdfArray{120, 610, 380, 720}, "/Contents": "PAST-BOTH"})
	saved := redactAndSave(t, d, p,
		Rectangle{LLX: 100, LLY: 600, URX: 250, URY: 700}, Rectangle{LLX: 250, LLY: 600, URX: 400, URY: 700})
	if bytes.Contains(saved, []byte("ACROSS-BOTH")) {
		t.Error("an annotation under two adjoining fills is still in the saved file")
	}
	if !annotContents(p)["PAST-BOTH"] {
		t.Error("an annotation reaching past the fills was deleted")
	}
}

// An annotation with an empty or unusable rectangle is under no fill, one
// spanning the origin included.
func TestApplyRedactionsKeepsAnnotationWithoutARectangle(t *testing.T) {
	d, p := coveredDoc(t)
	rawAnnot(p, pdfDict{"/Subtype": pdfName("/Text"), "/Rect": pdfArray{0, 0, 0, 0}, "/Contents": "EMPTY-AT-ORIGIN"})
	rawAnnot(p, pdfDict{"/Subtype": pdfName("/Text"), "/Contents": "NO-RECT"})
	redactAndSave(t, d, p, Rectangle{LLX: -50, LLY: -50, URX: 400, URY: 700})
	if got := annotContents(p); !got["EMPTY-AT-ORIGIN"] || !got["NO-RECT"] {
		t.Errorf("annotations left: %v", got)
	}
}

func TestRectUnderRegions(t *testing.T) {
	quad := func(x0, y0, x1, y1 float64) QuadPoint {
		return rectAsQuadPoint(Rectangle{LLX: x0, LLY: y0, URX: x1, URY: y1})
	}
	r := [4]float64{10, 10, 30, 30}
	for _, c := range []struct {
		name    string
		regions []QuadPoint
		want    bool
	}{
		{"one holding it", []QuadPoint{quad(0, 0, 40, 40)}, true},
		{"the same rectangle", []QuadPoint{quad(10, 10, 30, 30)}, true},
		{"one overlapping", []QuadPoint{quad(0, 0, 20, 40)}, false},
		{"two halves", []QuadPoint{quad(0, 0, 20, 40), quad(20, 0, 40, 40)}, true},
		{"two halves and a gap", []QuadPoint{quad(0, 0, 19, 40), quad(20, 0, 40, 40)}, false},
		{"two overlapping halves", []QuadPoint{quad(0, 0, 25, 40), quad(15, 0, 40, 40)}, true},
		{"three of four quarters", []QuadPoint{quad(0, 0, 20, 20), quad(20, 0, 40, 20), quad(0, 20, 20, 40)}, false},
		{"four quarters", []QuadPoint{quad(0, 0, 20, 20), quad(20, 0, 40, 20), quad(0, 20, 20, 40), quad(20, 20, 40, 40)}, true},
		{"elsewhere", []QuadPoint{quad(50, 50, 60, 60)}, false},
		{"none", nil, false},
	} {
		if got := rectUnderRegions(r, c.regions); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// A widget is not deleted: its field loses its value when every widget of
// the field is under the fill.
func TestApplyRedactionsClearsFieldUnderTheFill(t *testing.T) {
	d, p := coveredDoc(t)
	form := d.Form()
	under, err := form.AddTextField(1, Rectangle{LLX: 120, LLY: 620, URX: 300, URY: 650}, "under")
	if err != nil {
		t.Fatal(err)
	}
	if err := under.SetValue("FIELD-UNDER"); err != nil {
		t.Fatal(err)
	}
	under.node.dict["/DV"] = "DEFAULT-UNDER"
	under.node.widgets[0]["/MK"] = pdfDict{"/CA": "CAPTION-UNDER", "/BG": pdfArray{1.0}}
	partly, err := form.AddTextField(1, Rectangle{LLX: 350, LLY: 620, URX: 500, URY: 650}, "partly")
	if err != nil {
		t.Fatal(err)
	}
	if err := partly.SetValue("FIELD-PARTLY"); err != nil {
		t.Fatal(err)
	}
	box, err := form.AddCheckbox(1, Rectangle{LLX: 120, LLY: 660, URX: 140, URY: 680}, "box")
	if err != nil {
		t.Fatal(err)
	}
	box.SetChecked(true)
	if !box.Checked() {
		t.Fatal("the check box is not checked")
	}
	box.node.dict["/Opt"] = pdfArray{"EXPORT-VALUE"}
	_, boxHadOpt := box.node.dict["/Opt"]
	list, err := form.AddListBox(1, Rectangle{LLX: 310, LLY: 655, URX: 390, URY: 695}, "list",
		[]ChoiceOption{{Value: "OPTION-UNDER-A"}, {Value: "OPTION-UNDER-B"}})
	if err != nil {
		t.Fatal(err)
	}
	// A field whose value sits on its parent.
	parent := d.nextID
	d.nextID++
	kid, err := form.AddTextField(1, Rectangle{LLX: 150, LLY: 685, URX: 300, URY: 698}, "kid")
	if err != nil {
		t.Fatal(err)
	}
	d.objects[parent] = &pdfObject{Num: parent, Value: pdfDict{"/V": "VALUE-ON-PARENT"}}
	kid.node.dict["/Parent"] = pdfRef{Num: parent}

	saved := redactAndSave(t, d, p, coveredFill)
	for _, gone := range []string{"FIELD-UNDER", "DEFAULT-UNDER", "CAPTION-UNDER", "OPTION-UNDER"} {
		if bytes.Contains(saved, []byte(gone)) {
			t.Errorf("%s is still in the saved file", gone)
		}
	}
	if !bytes.Contains(saved, []byte("FIELD-PARTLY")) {
		t.Error("a field the fill covers in part lost its value")
	}
	form = d.Form()
	if _, ok := list.node.dict["/Opt"]; ok {
		t.Error("the list box under the fill kept its options")
	}
	if _, ok := box.node.dict["/Opt"]; ok != boxHadOpt {
		t.Error("the check box's export values changed")
	}
	for _, name := range []string{"under", "partly", "box", "kid", "list"} {
		if !form.HasField(name) {
			t.Errorf("field %q was removed", name)
		}
	}
	if v := form.Field("under").(*TextBoxField).Value(); v != "" {
		t.Errorf("value of the field under the fill: %q", v)
	}
	if form.Field("box").(*CheckboxField).Checked() {
		t.Error("the check box under the fill is still checked")
	}
	if as := box.node.widgets[0]["/AS"]; as != pdfName("/Off") {
		t.Errorf("appearance state of the check box under the fill: %v", as)
	}
	if mk, _ := under.node.widgets[0]["/MK"].(pdfDict); mk["/BG"] == nil {
		t.Errorf("the widget lost its background with its caption: %v", mk)
	}
	if v, ok := kid.node.dict["/V"]; !ok || v != "" {
		t.Errorf("a value inherited from the parent is not overridden: %v", v)
	}
	if n := p.Annotations().Count(); n != 5 {
		t.Errorf("%d annotations left, want the 5 widgets", n)
	}
}

// A field with a widget outside the fill keeps its value, and a signature
// field is left as it is.
func TestApplyRedactionsKeepsFieldsNotWhollyUnder(t *testing.T) {
	d, p := coveredDoc(t)
	form := d.Form()
	sig, err := form.AddTextField(1, Rectangle{LLX: 120, LLY: 620, URX: 300, URY: 650}, "sig")
	if err != nil {
		t.Fatal(err)
	}
	sig.node.dict["/FT"] = pdfName("/Sig")
	sig.node.dict["/V"] = pdfDict{"/Type": pdfName("/Sig"), "/Name": "SIGNER-NAME"}
	delete(sig.node.dict, "/AP")

	// One field, two widgets: one under the fill, one elsewhere.
	field := d.nextID
	d.nextID++
	in := rawAnnot(p, pdfDict{"/Subtype": pdfName("/Widget"), "/Rect": pdfArray{150, 660, 300, 690}, "/Parent": pdfRef{Num: field}})
	out := rawAnnot(p, pdfDict{"/Subtype": pdfName("/Widget"), "/Rect": pdfArray{150, 100, 300, 130}, "/Parent": pdfRef{Num: field}})
	d.objects[field] = &pdfObject{Num: field, Value: pdfDict{"/FT": pdfName("/Tx"), "/T": "two", "/V": "TWO-WIDGETS",
		"/Kids": pdfArray{pdfRef{Num: in}, pdfRef{Num: out}}}}
	root, _ := resolveRefToDict(d.objects, d.catalog["/AcroForm"])
	fields, _ := resolveRefToArray(d.objects, root["/Fields"])
	root["/Fields"] = append(fields, pdfRef{Num: field})

	saved := redactAndSave(t, d, p, coveredFill)
	for _, kept := range []string{"SIGNER-NAME", "TWO-WIDGETS"} {
		if !bytes.Contains(saved, []byte(kept)) {
			t.Errorf("%s is gone from the saved file", kept)
		}
	}
}
