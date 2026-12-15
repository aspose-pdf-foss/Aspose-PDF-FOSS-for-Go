// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"strings"
	"testing"
)

// In a tagged document the structure tree carries text for the content of
// its elements. Redaction that removes the content must take that text too.

// redactedEntries are the entries of a structure element that hold text
// standing for its content, each with the suffix its value has in the
// fixtures after the element's name.
var redactedEntries = map[string]string{"/ActualText": "", "/Alt": "-alt", "/E": "-e", "/T": "-t"}

// redactedByHand is a tagged document of two pages as another producer may
// write it. Page 1 has a row for each way content is tied to an element; a
// redaction annotation lies over the rows that are to go. An element is
// named in /ID, and its text entries hold removedMark with the name when
// applying the redactions must clear them, keptMark when it must not.
func redactedByHand(t *testing.T) *Document {
	t.Helper()
	d := NewDocument(595, 842)
	mustT(t, d.AddBlankPage(595, 842))
	pg1, pg2 := pdfRef{Num: d.pages[0].Num}, pdfRef{Num: d.pages[1].Num}
	page := d.pages[0].Value.(pdfDict)
	stream := func(dict pdfDict, data string) pdfRef {
		return asObject(d, &pdfStream{Dict: dict, Data: []byte(data), Decoded: true})
	}
	font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	fonts := pdfDict{"/Font": pdfDict{"/F1": font}}
	form := func(extra pdfDict, width float64, data string) pdfRef {
		dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, width, 14}, "/Resources": fonts}
		for k, v := range extra {
			dict[k] = v
		}
		return stream(dict, data)
	}
	text := func(x, y float64, s string) string {
		return fmt.Sprintf("BT /F1 12 Tf %g %g Td (%s) Tj ET\n", x, y, s)
	}

	var content strings.Builder
	var redacts []Rectangle
	y := 810.0
	// row starts the next row and returns its height on the page. over says
	// what the redaction covers: "left" the row's start, "right" what lies
	// from x=340 on, "" nothing.
	row := func(over string) float64 {
		y -= 30
		switch over {
		case "left":
			redacts = append(redacts, Rectangle{LLX: 40, LLY: y - 6, URX: 330, URY: y + 18})
		case "right":
			redacts = append(redacts, Rectangle{LLX: 340, LLY: y - 6, URX: 585, URY: y + 18})
		}
		return y
	}
	// marked draws a row inside the marked content of the next id.
	mcid := 0
	marked := func(over string, props string, body func(y float64) string) {
		y := row(over)
		if props == "" {
			props = fmt.Sprintf("<</MCID %d>>", mcid)
		}
		fmt.Fprintf(&content, "/P %s BDC\n%sEMC\n", props, body(y))
		mcid++
	}
	place := func(name string) func(y float64) string {
		return func(y float64) string { return fmt.Sprintf("q 1 0 0 1 50 %g cm %s Do Q\n", y, name) }
	}
	image := func(y float64) string { return fmt.Sprintf("q 100 0 0 14 50 %g cm /Im0 Do Q\n", y) }

	marked("left", "", func(y float64) string { return text(50, y, removedMark+"-text-c") }) // 0
	marked("right", "", func(y float64) string {                                             // 1: half of it goes
		return text(50, y, keptMark+"-part-c") + text(350, y, removedMark+"-part-c")
	})
	marked("", "", func(y float64) string { return text(50, y, keptMark+"-stays-c") })          // 2
	marked("left", "", image)                                                                   // 3
	marked("", "", image)                                                                       // 4
	marked("left", "", func(y float64) string { return fmt.Sprintf("50 %g 100 14 re f\n", y) }) // 5
	marked("left", "", func(y float64) string {                                                 // 6: an inline image
		return fmt.Sprintf("q 100 0 0 14 50 %g cm BI /W 1 /H 1 /CS /G /BPC 8 ID \x00 EI Q\n", y)
	})
	marked("left", "", place("/FmText"))        // 7: a form whose text goes
	marked("right", "", place("/FmNear"))       // 8: a form the redaction reaches into and takes nothing of
	marked("left", "", func(y float64) string { // 9: marked content inside it, with text of its own
		return fmt.Sprintf("BT /F1 12 Tf 50 %g Td /Span <</ActualText (%s-nested-span)>> BDC (%s-nested-c) Tj EMC ET\n", y, removedMark, removedMark)
	})
	marked("left", "/MC10", func(y float64) string { return text(50, y, removedMark+"-named-c") }) // 10: a named property list
	for _, name := range []string{"-treeonly", "-konly", "-single", "-mcr", "-heir"} {             // 11-15
		marked("left", "", func(y float64) string { return text(50, y, removedMark+name+"-c") })
	}
	marked("", "", func(y float64) string { return text(50, y, keptMark+"-linktext-c") }) // 16
	// 17: an image an element refers to as an object as well; then one an
	// element refers to only so, outside any marked content.
	marked("left", "", func(y float64) string { return fmt.Sprintf("q 100 0 0 14 50 %g cm /Im1 Do Q\n", y) })
	fmt.Fprintf(&content, "q 100 0 0 14 50 %g cm /Im2 Do Q\n", row("left"))
	picture := func(key int, mark string) pdfRef {
		return asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 8, "/Height": 8,
			"/ColorSpace": pdfName("/DeviceRGB"), "/BitsPerComponent": 8, "/Filter": pdfName("/DCTDecode"), "/StructParent": key}, Data: markedJPEG(mark)})
	}
	im1, im2 := picture(10, removedMark+"-figobj-data"), picture(11, removedMark+"-figonly-data")
	// And one a redaction cuts: it is still drawn, with a part hidden.
	fmt.Fprintf(&content, "q 60 0 0 14 300 %g cm /Im3 Do Q\n", row("left"))
	im3 := picture(12, "cut-in-half")
	// 18 and 19: marked content inside marked content, of which only the
	// inner one loses anything.
	ny := row("right")
	fmt.Fprintf(&content, "/P <</MCID 18>> BDC\n%s/Span <</MCID 19>> BDC\n%sEMC\nEMC\n",
		text(50, ny, keptMark+"-outerid-c"), text(350, ny, removedMark+"-innerid-c"))

	// A form with marked content of its own, half of which goes, and two
	// forms that are each the content of one element.
	tagged := form(pdfDict{"/StructParents": 2}, 520,
		"/P <</MCID 0>> BDC\n"+text(0, 2, removedMark+"-inner-c")+"EMC\n/P <</MCID 1>> BDC\n"+text(300, 2, keptMark+"-innerkept-c")+"EMC\n")
	content.WriteString(place("/FmTagged")(row("left")))
	whole := form(pdfDict{"/StructParent": 3}, 280, text(0, 2, removedMark+"-whole-c"))
	content.WriteString(place("/FmWhole")(row("left")))
	wholeKept := form(pdfDict{"/StructParent": 4}, 280, text(0, 2, keptMark+"-wholekept-c"))
	content.WriteString(place("/FmWholeKept")(row("")))
	// Two more with marked content of their own: one the tree alone ties to
	// its element (the parent tree has no entry for its key), one the parent
	// tree alone. The id of the first is one the page keeps the content of.
	tagged2 := form(pdfDict{"/StructParents": 13}, 280, "/P <</MCID 2>> BDC\n"+text(0, 2, removedMark+"-stmonly-c")+"EMC\n")
	content.WriteString(place("/FmTagged2")(row("left")))
	tagged3 := form(pdfDict{"/StructParents": 14}, 280, "/P <</MCID 0>> BDC\n"+text(0, 2, removedMark+"-formtree-c")+"EMC\n")
	content.WriteString(place("/FmTagged3")(row("left")))
	// A form that draws an image an element refers to, which goes.
	im4 := picture(17, removedMark+"-figform-data")
	content.WriteString(place("/FmPic")(row("left")))

	im0 := stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 1, "/Height": 1,
		"/ColorSpace": pdfName("/DeviceGray"), "/BitsPerComponent": 8}, "\x80")
	page["/Contents"] = stream(pdfDict{}, content.String())
	page["/StructParents"] = 0
	page["/Resources"] = pdfDict{
		"/Font": pdfDict{"/F1": font},
		"/XObject": pdfDict{
			"/Im0": im0, "/Im1": im1, "/Im2": im2, "/Im3": im3,
			"/FmText":      form(nil, 280, text(0, 2, removedMark+"-form-c")),
			"/FmNear":      form(nil, 520, text(0, 2, keptMark+"-formnear-c")),
			"/FmTagged":    tagged,
			"/FmWhole":     whole,
			"/FmWholeKept": wholeKept,
			"/FmTagged2":   tagged2,
			"/FmTagged3":   tagged3,
			"/FmPic": stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 280, 14},
				"/Resources": pdfDict{"/XObject": pdfDict{"/ImIn": im4}}}, "q 100 0 0 14 0 0 cm /ImIn Do Q\n"),
		},
		"/Properties": pdfDict{"/MC10": asObject(d, pdfDict{"/MCID": 10, "/ActualText": removedMark + "-named-prop"})},
	}
	page2 := d.pages[1].Value.(pdfDict)
	page2["/Contents"] = stream(pdfDict{}, "/P <</MCID 0>> BDC\n"+text(50, 700, keptMark+"-otherpage-c")+"EMC\n")
	page2["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}}
	page2["/StructParents"] = 1

	// Annotations: a link wholly under a redaction, which goes; two with an
	// appearance a redaction reaches into, one losing text by it; and a form
	// field under a redaction, which loses its value.
	p := pageOf(t, d, 1)
	ly := row("left")
	link := NewLinkAnnotation(p, Rectangle{LLX: 50, LLY: ly, URX: 150, URY: ly + 12})
	link.SetContents(removedMark + "-link-contents")
	mustT(t, p.Annotations().Add(link))
	linkRef := pdfRef{Num: link.annotationBaseRef().objID}
	d.objects[linkRef.Num].Value.(pdfDict)["/StructParent"] = 5
	annots, _ := resolveRefToArray(d.objects, page["/Annots"])
	// note is an annotation with the key of the parent tree given, or with
	// none for -1.
	note := func(key int, over, s string, x float64) pdfRef {
		ny := row(over)
		dict := pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Square"),
			"/Rect": pdfArray{50.0, ny, 570.0, ny + 14}, "/AP": pdfDict{"/N": form(nil, 520, text(x, 2, s))}}
		if key >= 0 {
			dict["/StructParent"] = key
		}
		ref := asObject(d, dict)
		annots = append(annots, ref)
		return ref
	}
	noteRef := note(7, "right", removedMark+"-note-c", 300)
	noteKept := note(8, "right", keptMark+"-notekept-c", 0)
	// One the tree alone ties to its element, and one the parent tree alone.
	noteObjr := note(-1, "right", removedMark+"-objronly-c", 300)
	note(15, "right", removedMark+"-keyonly-c", 300)
	// One with an appearance for each of two states, the first losing text.
	sy := row("right")
	states := asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Square"), "/StructParent": 16, "/AS": pdfName("/On"),
		"/Rect": pdfArray{50.0, sy, 570.0, sy + 14}, "/AP": pdfDict{"/N": pdfDict{
			"/On":  form(nil, 520, text(300, 2, removedMark+"-states-c")),
			"/Off": form(nil, 520, text(0, 2, keptMark+"-statesoff-c")),
		}}})
	annots = append(annots, states)
	page["/Annots"] = annots
	fy := row("left")
	field, err := d.Form().AddTextField(1, Rectangle{LLX: 50, LLY: fy, URX: 250, URY: fy + 12}, "redactedfield")
	mustT(t, err)
	mustT(t, field.SetValue(removedMark+"-field-value"))
	var fieldRef pdfRef
	for num, obj := range d.objects {
		if dict, ok := obj.Value.(pdfDict); ok && dictGetString(dict, "/T") == "redactedfield" {
			fieldRef = pdfRef{Num: num}
			dict["/StructParent"] = 9
		}
	}
	if fieldRef.Num == 0 {
		t.Fatal("no object for the field")
	}
	// A field with no appearance, as a file that leaves drawing its fields
	// to the viewer has them: nothing but its value is under the redaction.
	by := row("left")
	bareRef := asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"), "/FT": pdfName("/Tx"), "/T": "barefield",
		"/V": removedMark + "-barefield-value", "/Rect": pdfArray{50.0, by, 250.0, by + 12}, "/P": pg1, "/StructParent": 18})
	acro, _ := resolveRefToDict(d.objects, d.catalog["/AcroForm"])
	fields, _ := resolveRefToArray(d.objects, acro["/Fields"])
	d.setEntry(acro, "/Fields", append(fields, bareRef))
	listed, _ := resolveRefToArray(d.objects, page["/Annots"])
	d.setEntry(page, "/Annots", append(listed, bareRef))

	// The structure. An element's /P is left out wherever the tree itself
	// gives its parent: only the element the parent tree alone names needs it.
	elem := func(s, mark, name string, entries pdfDict) pdfRef {
		entries["/Type"] = pdfName("/StructElem")
		entries["/S"] = pdfName(s)
		entries["/ID"] = name
		for key, suffix := range redactedEntries {
			entries[key] = mark + name + suffix
		}
		if name == "-text" {
			entries["/Alt"] = asObject(d, entries["/Alt"]) // a string may be an object
		}
		return asObject(d, entries)
	}
	gone := func(s, name string, entries pdfDict) pdfRef { return elem(s, removedMark, name, entries) }
	kept := func(s, name string, entries pdfDict) pdfRef { return elem(s, keptMark, name, entries) }
	on1 := func(id int) pdfDict { return pdfDict{"/Pg": pg1, "/K": pdfArray{id}} }
	objr := func(obj pdfRef) pdfDict { return pdfDict{"/Type": pdfName("/OBJR"), "/Obj": obj} }
	inForm := func(id int) pdfDict {
		return pdfDict{"/K": pdfArray{pdfDict{"/Type": pdfName("/MCR"), "/Pg": pg1, "/Stm": tagged, "/MCID": id}}}
	}

	byID := []pdfRef{
		gone("/P", "-text", on1(0)), gone("/P", "-part", on1(1)), kept("/P", "-stays", on1(2)),
		gone("/Figure", "-image", on1(3)), kept("/Figure", "-imagekept", on1(4)), gone("/Figure", "-path", on1(5)),
		gone("/Figure", "-inline", on1(6)), gone("/P", "-form", on1(7)), kept("/P", "-formnear", on1(8)),
		gone("/P", "-nested", on1(9)), gone("/P", "-named", on1(10)),
	}
	sect := gone("/Sect", "-sect", pdfDict{"/K": append(pdfArray{}, refsOf(byID)...)})

	konly := gone("/P", "-konly", on1(12))
	single := gone("/P", "-single", pdfDict{"/Pg": pg1, "/K": 13})
	// The element is of page 2; the reference names its own page.
	mcr := gone("/P", "-mcr", pdfDict{"/Pg": pg2, "/K": pdfArray{pdfDict{"/Type": pdfName("/MCR"), "/Pg": pg1, "/MCID": 14}}})
	heir := gone("/Span", "-heir", pdfDict{"/K": pdfArray{15}})
	// Elements that name no content: one names the page, one is under an
	// element that does, one has an empty list of content.
	bare := gone("/Figure", "-bare", pdfDict{"/Pg": pg1})
	bareHeir := gone("/Figure", "-bareheir", pdfDict{})
	bareList := gone("/Figure", "-barelist", pdfDict{"/Pg": pg1, "/K": pdfArray{}})
	heirParent := gone("/P", "-heirparent", pdfDict{"/Pg": pg1, "/K": pdfArray{heir, bareHeir}})
	linkElem := gone("/Link", "-link", pdfDict{"/Pg": pg1, "/K": pdfArray{16, objr(linkRef)}})
	inner := gone("/P", "-inner", inForm(0))
	wholeElem := gone("/Figure", "-whole", pdfDict{"/K": pdfArray{objr(whole)}})
	noteElem := gone("/Annot", "-note", pdfDict{"/K": pdfArray{objr(noteRef)}})
	fieldElem := gone("/Form", "-field", pdfDict{"/K": pdfArray{objr(fieldRef)}})
	figObj := gone("/Figure", "-figobj", pdfDict{"/Pg": pg1, "/K": pdfArray{17, objr(im1)}})
	outerID, innerID := gone("/P", "-outerid", on1(18)), gone("/Span", "-innerid", on1(19))
	stmOnly := gone("/P", "-stmonly", pdfDict{"/K": pdfArray{pdfDict{"/Type": pdfName("/MCR"), "/Pg": pg1, "/Stm": tagged2, "/MCID": 2}}})
	objrOnly := gone("/Annot", "-objronly", pdfDict{"/K": pdfArray{objr(noteObjr)}})
	statesElem := gone("/Annot", "-states", pdfDict{"/K": pdfArray{objr(states)}})
	bareElem := gone("/Form", "-barefield", pdfDict{"/K": pdfArray{objr(bareRef)}})
	misc := gone("/Sect", "-misc", pdfDict{"/K": pdfArray{konly, single, mcr, heirParent, linkElem, inner, wholeElem, noteElem, fieldElem, figObj,
		outerID, innerID, stmOnly, objrOnly, statesElem, bareElem, bare, bareList}})
	// A figure that is an image the page no longer draws goes; one that is an
	// image it still draws, in another place, stays.
	figOnly := gone("/Figure", "-figonly", pdfDict{"/K": pdfArray{pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg1, "/Obj": im2}}})
	figKept := kept("/Figure", "-figkept", pdfDict{"/K": pdfArray{pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg1, "/Obj": im0}}})
	figCut := gone("/Figure", "-figcut", pdfDict{"/K": pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg1, "/Obj": im3}})
	figForm := gone("/Figure", "-figform", pdfDict{"/K": pdfArray{pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg1, "/Obj": im4}}})
	figSect := gone("/Sect", "-figsect", pdfDict{"/K": pdfArray{figOnly, figKept, figCut, figForm}})

	otherPage := kept("/P", "-otherpage", pdfDict{"/Pg": pg2, "/K": pdfArray{0}})
	innerKept := kept("/P", "-innerkept", inForm(1))
	wholeKeptElem := kept("/Figure", "-wholekept", pdfDict{"/K": pdfArray{objr(wholeKept)}})
	noteKeptElem := kept("/Annot", "-notekept", pdfDict{"/K": pdfArray{objr(noteKept)}})
	// Of a page that lost nothing, and of no page.
	bareOther := kept("/Figure", "-bareother", pdfDict{"/Pg": pg2})
	bareNowhere := kept("/Figure", "-barenowhere", pdfDict{})
	aside := kept("/Sect", "-aside", pdfDict{"/K": pdfArray{otherPage, innerKept, wholeKeptElem, noteKeptElem, bareOther, bareNowhere}})

	doc := gone("/Document", "-doc", pdfDict{"/K": pdfArray{sect, aside, misc, figSect}})
	// An element no /K names: the parent tree has it, and /P leads up from
	// it, two elements up to the one the root leads to. Its own /K names
	// content that stays.
	lostTop := gone("/Sect", "-losttop", pdfDict{"/P": doc})
	lost := gone("/Sect", "-lost", pdfDict{"/P": lostTop})
	treeOnly := gone("/P", "-treeonly", pdfDict{"/Pg": pg1, "/P": lost, "/K": pdfArray{2}})
	formTree := gone("/P", "-formtree", pdfDict{"/P": lost})
	keyOnly := gone("/Annot", "-keyonly", pdfDict{"/P": lost})

	// The parent tree has no element for the ids 12 to 15: the tree alone
	// ties those to theirs.
	pageArr := append(pdfArray{}, refsOf(byID)...)
	pageArr = append(pageArr, treeOnly, pdfNull{}, pdfNull{}, pdfNull{}, pdfNull{}, linkElem, figObj, outerID, innerID)
	leaf := func(lo, hi int, nums pdfArray) pdfRef {
		return asObject(d, pdfDict{"/Limits": pdfArray{lo, hi}, "/Nums": nums})
	}
	parents := asObject(d, pdfDict{"/Kids": pdfArray{
		leaf(0, 3, pdfArray{0, asObject(d, pageArr), 1, asObject(d, pdfArray{otherPage}), 2, asObject(d, pdfArray{inner, innerKept}), 3, wholeElem}),
		leaf(4, 18, pdfArray{4, wholeKeptElem, 5, linkElem, 7, noteElem, 8, noteKeptElem, 9, fieldElem, 10, figObj, 11, figOnly, 12, figCut,
			14, asObject(d, pdfArray{formTree}), 15, keyOnly, 16, statesElem, 17, figForm, 18, bareElem}),
	}})
	d.catalog["/StructTreeRoot"] = asObject(d, pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": doc, "/ParentTree": parents})
	d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}

	for _, r := range redacts {
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, r)))
	}
	return d
}

func refsOf(refs []pdfRef) []pdfValue {
	out := make([]pdfValue, len(refs))
	for i, r := range refs {
		out[i] = r
	}
	return out
}

var (
	redactedGone = []string{"-text", "-part", "-image", "-path", "-inline", "-form", "-nested", "-named", "-sect",
		"-konly", "-single", "-mcr", "-heir", "-heirparent", "-link", "-inner", "-whole", "-note", "-field", "-misc",
		"-doc", "-lost", "-losttop", "-treeonly", "-figobj", "-figsect", "-figcut",
		"-outerid", "-innerid", "-stmonly", "-formtree", "-objronly", "-keyonly", "-states", "-barefield",
		"-bare", "-bareheir", "-barelist"}
	// An element that was an object the page no longer draws, and nothing
	// else, goes whole.
	redactedOut  = []string{"-figonly", "-figform"}
	redactedKept = []string{"-stays", "-imagekept", "-formnear", "-otherpage", "-innerkept", "-wholekept", "-notekept", "-aside", "-figkept",
		"-bareother", "-barenowhere"}
	// Content the page still shows: the half of a paragraph that was not
	// redacted, and the text of the link's element.
	redactedShown = []string{"-part-c", "-linktext-c", "-outerid-c", "-statesoff-c"}
)

// elementsByID is every structure element object of a document by its /ID.
func elementsByID(d *Document) map[string]pdfDict {
	out := map[string]pdfDict{}
	for _, obj := range d.objects {
		if dict, ok := obj.Value.(pdfDict); ok && dictGetName(dict, "/Type") == "/StructElem" {
			out[dictGetString(dict, "/ID")] = dict
		}
	}
	return out
}

func TestRedactionTakesTheTextOfTheStructure(t *testing.T) {
	builtAndOpened(t, redactedByHand, func(t *testing.T, d *Document) {
		before := saved(t, d)
		for _, name := range append(append([]string{}, redactedGone...), redactedOut...) {
			if !fileHolds(before, removedMark+name) {
				t.Fatalf("the file does not hold %q before the call: the case tests nothing", removedMark+name)
			}
		}
		mustT(t, d.ApplyRedactions())
		file := saved(t, d)
		checkMarks(t, file, append(append([]string{}, redactedGone...), redactedOut...), append(append([]string{}, redactedKept...), redactedShown...))
		checkSavedFile(t, d, file)

		back := reopened(t, file)
		// The parent tree has no key left for an image that is gone.
		keys := map[int]bool{}
		root, _ := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
		parents, _ := resolveRefToDict(back.objects, root["/ParentTree"])
		back.eachNumber(parents, func(key int, _ pdfValue) { keys[key] = true }, map[string]bool{}, 0)
		for key, want := range map[int]bool{0: true, 4: true, 12: true, 10: false, 11: false, 17: false} {
			if keys[key] != want {
				t.Errorf("the parent tree has the key %d: %v, want %v", key, keys[key], want)
			}
		}
		elems := elementsByID(back)
		for _, name := range redactedOut {
			if _, ok := elems[name]; ok {
				t.Errorf("the element %q is still there", name)
			}
		}
		for _, name := range redactedGone {
			e, ok := elems[name]
			if !ok {
				t.Errorf("the element %q is gone, and only its text was to go", name)
				continue
			}
			for key := range redactedEntries {
				if _, has := e[key]; has {
					t.Errorf("the element %q still has %s", name, key)
				}
			}
		}
		for _, name := range redactedKept {
			e, ok := elems[name]
			if !ok {
				t.Errorf("the element %q is gone", name)
				continue
			}
			for key, suffix := range redactedEntries {
				if got, want := dictGetString(e, key), keptMark+name+suffix; got != want {
					t.Errorf("the element %q has %s %q, want %q", name, key, got, want)
				}
			}
		}
	})
}

// Marked content carries text for what it encloses in its property list:
// /ActualText, /Alt and /E, written in the content or in a list the
// resources name. markedByHand is a page, with no structure tree, that has a
// sequence for each way of losing content under a redaction, and for each way
// of keeping it. The names are as in redactedByHand.
func markedByHand(t *testing.T) *Document {
	t.Helper()
	d := NewDocument(595, 842)
	page := d.pages[0].Value.(pdfDict)
	stream := func(dict pdfDict, data string) pdfRef {
		return asObject(d, &pdfStream{Dict: dict, Data: []byte(data), Decoded: true})
	}
	font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	form := func(own bool, data string) pdfRef {
		dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 280, 14}}
		if own {
			dict["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}}
		}
		return stream(dict, data)
	}
	text := func(x, y float64, s string) string {
		return fmt.Sprintf("BT /F1 12 Tf %g %g Td (%s) Tj ET\n", x, y, s)
	}
	box := func(y float64) string { return fmt.Sprintf("50 %g 100 14 re f\n", y) }
	place := func(name string, y float64) string { return fmt.Sprintf("q 1 0 0 1 50 %g cm %s Do Q\n", y, name) }

	var content strings.Builder
	var redacts []Rectangle
	y := 810.0
	// row starts the next row; one that is over lies under a redaction.
	row := func(over bool) float64 {
		y -= 30
		if over {
			redacts = append(redacts, Rectangle{LLX: 40, LLY: y - 6, URX: 330, URY: y + 18})
		}
		return y
	}
	// tail starts a row with a redaction over the end of a form drawn in it,
	// where the form has nothing.
	tail := func() float64 {
		y -= 30
		redacts = append(redacts, Rectangle{LLX: 260, LLY: y - 6, URX: 330, URY: y + 18})
		return y
	}
	seq := func(over bool, tag, props string, body func(y float64) string) {
		fmt.Fprintf(&content, "%s %s BDC\n%sEMC\n", tag, props, body(row(over)))
	}
	alt := func(mark, name string) string { return fmt.Sprintf("<</Alt (%s%s)>>", mark, name) }

	seq(true, "/Figure", alt(removedMark, "-imgalt"), func(y float64) string {
		return fmt.Sprintf("q 100 0 0 14 50 %g cm /Im1 Do Q\n", y)
	})
	seq(true, "/Figure", fmt.Sprintf("<</Alt (%[1]s-pathalt) /E (%[1]s-pathe) /ActualText (%[1]s-pathat)>>", removedMark), box)
	seq(true, "/Figure", alt(removedMark, "-inlinealt"), func(y float64) string {
		return fmt.Sprintf("q 100 0 0 14 50 %g cm BI /W 1 /H 1 /CS /G /BPC 8 ID \x00 EI Q\n", y)
	})
	seq(true, "/Span", fmt.Sprintf("<</E (%[1]s-texte) /Alt (%[1]s-textalt)>>", removedMark), func(y float64) string {
		return text(50, y, removedMark+"-text-c")
	})
	seq(true, "/Figure", "/MCa", box) // a list the resources name
	// One sequence inside another: the outer one's text is of the inner one's
	// content too. And of two inside a third, the one that lost nothing keeps
	// its text.
	seq(true, "/Sect", alt(removedMark, "-outer"), func(y float64) string {
		return "/Span " + alt(removedMark, "-inner") + " BDC\n" + box(y) + "EMC\n" + text(350, y, keptMark+"-beside-c")
	})
	seq(true, "/Sect", alt(removedMark, "-sibouter"), func(y float64) string {
		return "/Span " + alt(keptMark, "-sibkept") + " BDC\n" + text(350, y, keptMark+"-sib-c") + "EMC\n" +
			"/Span " + alt(removedMark, "-sibgone") + " BDC\n" + box(y) + "EMC\n"
	})
	// Forms: one with resources and a sequence of its own, one whose text
	// goes, and one with no resources, which names a list of the page's.
	content.WriteString(place("/FmSeq", row(true)))
	content.WriteString(place("/FmText", row(true)))
	content.WriteString(place("/FmHeir", row(true)))
	// A list two sequences name, one of which loses its content; and lists
	// that a sequence that loses its content names and a form with no
	// resources, which loses nothing, names too: a form a redaction reaches
	// into, which is copied, and one it does not reach.
	seq(true, "/Span", "/MCshared", func(y float64) string { return text(50, y, removedMark+"-shared-c") })
	seq(false, "/Span", "/MCshared", func(y float64) string { return text(50, y, keptMark+"-shared-c") })
	seq(true, "/Span", "/MCboth", box)
	content.WriteString(place("/FmHeirKept", tail()))
	seq(true, "/Span", "/MCfar", box)
	content.WriteString(place("/FmHeirFar", row(false)))
	// A list a marked point names too; and a form with resources, whose
	// list of the same name as one of the page's is another list.
	content.WriteString("/Note /MCdp DP\n")
	seq(true, "/Span", "/MCdp", box)
	content.WriteString(place("/FmOwn", row(false)))

	seq(false, "/Span", fmt.Sprintf("<</Alt (%[1]s-keptalt) /E (%[1]s-kepte) /ActualText (%[1]s-keptat)>>", keptMark), func(y float64) string {
		return text(50, y, "untouched")
	})
	// A layer: its list has no text, and stays named.
	seq(true, "/OC", "/L1", box)

	// Annotations. One has an appearance a redaction takes text from, in a
	// sequence that names a list of the appearance. One has an appearance
	// with no resources, which names a list of the page's that a sequence
	// of the page named too, until it lost its content.
	ay := row(true)
	shown := stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 520, 14},
		"/Resources": pdfDict{"/Font": pdfDict{"/F1": font},
			"/Properties": pdfDict{"/MCap": asObject(d, pdfDict{"/ActualText": removedMark + "-apat"})}}},
		"/Span /MCap BDC\n"+text(0, 2, removedMark+"-ap-c")+"EMC\n/Figure "+alt(removedMark, "-apalt")+" BDC\n0 0 100 14 re f\nEMC\n")
	seq(true, "/Span", "/MCapheir", box)
	hy := row(false)
	bare := stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 100, 14}},
		"/Span /MCapheir BDC\n0 0 100 14 re f\nEMC\n")
	// And one has resources, with a list of its own by the name of a list
	// of the page's.
	oy := row(false)
	owned := stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 100, 14},
		"/Resources": pdfDict{"/Properties": pdfDict{"/MCa": asObject(d, pdfDict{"/Alt": keptMark + "-apown"})}}},
		"/Span /MCa BDC\n0 0 100 14 re f\nEMC\n")
	page["/Annots"] = pdfArray{
		asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Square"), "/Rect": pdfArray{50.0, oy, 150.0, oy + 14}, "/AP": pdfDict{"/N": owned}}),
		asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Square"), "/Rect": pdfArray{50.0, ay, 570.0, ay + 14}, "/AP": pdfDict{"/N": shown}}),
		asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Square"), "/Rect": pdfArray{50.0, hy, 150.0, hy + 14}, "/AP": pdfDict{"/N": bare}}),
	}

	page["/Contents"] = stream(pdfDict{}, content.String())
	page["/Resources"] = pdfDict{
		"/Font": pdfDict{"/F1": font},
		"/XObject": pdfDict{
			"/Im1": asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 8, "/Height": 8,
				"/ColorSpace": pdfName("/DeviceRGB"), "/BitsPerComponent": 8, "/Filter": pdfName("/DCTDecode")}, Data: markedJPEG(removedMark + "-imgdata")}),
			"/FmSeq": stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 280, 14},
				"/Resources": pdfDict{"/Properties": pdfDict{"/MCformunused": asObject(d, pdfDict{"/Alt": keptMark + "-formunused"})}}},
				"/Figure "+alt(removedMark, "-formalt")+" BDC\n0 0 100 14 re f\nEMC\n"),
			"/FmText":     form(true, text(0, 2, removedMark+"-formtext-c")),
			"/FmHeir":     form(false, "/Span /MCheir BDC\n"+text(0, 2, removedMark+"-heir-c")+"EMC\n"),
			"/FmHeirKept": form(false, "/Span /MCboth BDC\n"+text(0, 2, keptMark+"-both-c")+"EMC\n"),
			"/FmHeirFar":  form(false, "/Span /MCfar BDC\n"+text(0, 2, keptMark+"-far-c")+"EMC\n"),
			"/FmOwn": stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 280, 14},
				"/Resources": pdfDict{"/Properties": pdfDict{"/MCa": asObject(d, pdfDict{"/Alt": keptMark + "-ownlist"})}}},
				"/Span /MCa BDC\n0 0 100 14 re f\nEMC\n"),
		},
		"/Properties": asObject(d, pdfDict{
			"/MCa":      asObject(d, pdfDict{"/Alt": removedMark + "-named"}),
			"/MCheir":   asObject(d, pdfDict{"/ActualText": removedMark + "-heirat"}),
			"/MCshared": asObject(d, pdfDict{"/Alt": keptMark + "-shared"}),
			"/MCboth":   asObject(d, pdfDict{"/Alt": keptMark + "-both"}),
			"/MCfar":    asObject(d, pdfDict{"/Alt": keptMark + "-far"}),
			"/MCapheir": asObject(d, pdfDict{"/Alt": keptMark + "-apheir"}),
			"/MCdp":     asObject(d, pdfDict{"/Alt": keptMark + "-dp"}),
			// One nothing names: it is none of redaction's business.
			"/MCunused": asObject(d, pdfDict{"/Alt": keptMark + "-unused"}),
			"/L1":       asObject(d, pdfDict{"/Type": pdfName("/OCG"), "/Name": keptMark + "-layer"}),
		}),
	}
	p := pageOf(t, d, 1)
	for _, r := range redacts {
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, r)))
	}
	return d
}

var (
	markedGone = []string{"-imgalt", "-imgdata", "-pathalt", "-pathe", "-pathat", "-inlinealt", "-texte", "-textalt", "-text-c",
		"-named", "-outer", "-inner", "-sibouter", "-sibgone", "-formalt", "-formtext-c", "-heir-c", "-heirat", "-shared-c",
		"-apat", "-ap-c", "-apalt"}
	markedKept = []string{"-beside-c", "-sibkept", "-sib-c", "-shared-c", "-shared", "-both-c", "-both", "-far-c", "-far",
		"-keptalt", "-kepte", "-keptat", "-layer", "-apheir", "-dp", "-ownlist", "-unused", "-formunused", "-apown"}
)

func TestRedactionTakesTheTextOfMarkedContent(t *testing.T) {
	builtAndOpened(t, markedByHand, func(t *testing.T, d *Document) {
		before := saved(t, d)
		for _, name := range markedGone {
			if !fileHolds(before, removedMark+name) {
				t.Fatalf("the file does not hold %q before the call: the case tests nothing", removedMark+name)
			}
		}
		mustT(t, d.ApplyRedactions())
		file := saved(t, d)
		checkMarks(t, file, markedGone, markedKept)
		checkSavedFile(t, d, file)

		// The layer's sequence still names its list, and the list is the layer.
		back := reopened(t, file)
		p := pageOf(t, back, 1)
		data, err := p.contentStreams()
		mustT(t, err)
		if !strings.Contains(string(data), "/OC /L1 BDC") {
			t.Errorf("the layer's sequence no longer names its list:\n%s", data)
		}
		lists, _ := resolveRefToDict(back.objects, p.pageResources()["/Properties"])
		if layer, _ := resolveRefToDict(back.objects, lists["/L1"]); dictGetName(layer, "/Type") != "/OCG" {
			t.Errorf("the page's property lists have no layer: %v", lists)
		}
	})
}

// A redaction that reaches nothing changes nothing the structure or the
// marked content says.
func TestRedactionThatReachesNothingLeavesTheText(t *testing.T) {
	for name, build := range map[string]func(t *testing.T) *Document{"structure": redactedByHand, "marked content": markedByHand} {
		t.Run(name, func(t *testing.T) {
			builtAndOpened(t, build, func(t *testing.T, d *Document) {
				p := pageOf(t, d, 1)
				coll := p.Annotations()
				for i := coll.Count() - 1; i >= 0; i-- {
					if _, ok := coll.At(i).(*RedactAnnotation); ok {
						mustT(t, coll.DeleteAt(i))
					}
				}
				texts, err := d.ExtractText()
				mustT(t, err)
				content, err := p.contentStreams()
				mustT(t, err)
				ops, err := parseContentStream(content)
				mustT(t, err)
				lists, _ := resolveRefToDict(d.objects, p.pageResources()["/Properties"])
				elems := map[string]string{}
				for id, e := range elementsByID(d) {
					elems[id] = fmt.Sprint(e["/ActualText"], e["/Alt"], e["/E"], e["/T"], e["/K"])
				}

				mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 400, LLY: 2, URX: 500, URY: 8})))
				mustT(t, d.ApplyRedactions())
				checkSavedFile(t, d, saved(t, d))

				after, err := d.ExtractText()
				mustT(t, err)
				if fmt.Sprint(after) != fmt.Sprint(texts) {
					t.Errorf("the text changed:\n%q\n%q", texts, after)
				}
				content, err = p.contentStreams()
				mustT(t, err)
				// The redaction's own fill is drawn after the content.
				if got, want := string(content), strings.TrimSpace(string(serializeContentOps(ops))); !strings.Contains(got, want) {
					t.Errorf("the content changed:\n%s\nwas\n%s", got, want)
				}
				now, _ := resolveRefToDict(d.objects, p.pageResources()["/Properties"])
				if len(now) != len(lists) {
					t.Errorf("the page has %d property lists, had %d", len(now), len(lists))
				}
				for id, e := range elementsByID(d) {
					if got := fmt.Sprint(e["/ActualText"], e["/Alt"], e["/E"], e["/T"], e["/K"]); got != elems[id] {
						t.Errorf("the element %q changed: %s, was %s", id, got, elems[id])
					}
				}
			})
		})
	}
}

// A tree built with TaggedContent in this session is the same tree.
func TestRedactionTakesTheTextOfATreeBuiltHere(t *testing.T) {
	d := NewDocument(595, 842)
	tc := d.TaggedContent()
	tc.SetTitle("Tagged")
	tc.SetLanguage("en")
	p := pageOf(t, d, 1)
	tag := func(parent *StructElement, y float64, mark, name string) *StructElement {
		e, err := p.TagContent(parent, StructP, func() error {
			return p.AddText(mark+name+"-c", TextStyle{Size: 12}, Rectangle{LLX: 50, LLY: y, URX: 400, URY: y + 20})
		})
		mustT(t, err)
		e.SetActualText(mark + name)
		e.SetAlt(mark + name + "-alt")
		return e
	}
	sect := tc.Root().AddChild(StructSect)
	sect.dict["/T"] = removedMark + "-sect"
	goneElem := tag(sect, 700, removedMark, "-gone")
	keptElem := tag(nil, 500, keptMark, "-kept")
	had := map[string]bool{}
	for _, issue := range d.ValidatePDFUA().Issues {
		had[issue.Rule] = true
	}
	mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 40, LLY: 690, URX: 420, URY: 730})))

	mustT(t, d.ApplyRedactions())
	file := saved(t, d)
	checkMarks(t, file, []string{"-sect", "-gone", "-gone-alt", "-gone-c"}, []string{"-kept", "-kept-alt", "-kept-c"})
	checkSavedFile(t, d, file)
	for _, e := range []*StructElement{sect, goneElem, keptElem} {
		if !e.inDocument() {
			t.Error("an element left the document, and only its text was to go")
		}
	}
	// The elements go on being used.
	_, err := p.TagContent(goneElem, StructSpan, func() error {
		return p.AddText(keptMark+"-later-c", TextStyle{Size: 12}, Rectangle{LLX: 50, LLY: 300, URX: 400, URY: 320})
	})
	mustT(t, err)
	for _, issue := range d.ValidatePDFUA().Issues {
		if !had[issue.Rule] {
			t.Errorf("after the redaction: %+v", issue)
		}
	}
	checkMarks(t, saved(t, d), nil, []string{"-later-c"})
}

// failsByHand is a tagged document whose second page cannot be redacted: a
// form with no /BBox lies under its redaction. Before it fails, the page
// loses a link the redaction covers. The first page has text under a
// redaction when first is set.
func failsByHand(t *testing.T, first bool) *Document {
	t.Helper()
	d := NewDocument(595, 842)
	mustT(t, d.AddBlankPage(595, 842))
	pg1, pg2 := pdfRef{Num: d.pages[0].Num}, pdfRef{Num: d.pages[1].Num}
	font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	stream := func(dict pdfDict, data string) pdfRef {
		return asObject(d, &pdfStream{Dict: dict, Data: []byte(data), Decoded: true})
	}
	page1, page2 := d.pages[0].Value.(pdfDict), d.pages[1].Value.(pdfDict)
	page1["/Contents"] = stream(pdfDict{}, "/P <</MCID 0>> BDC\nBT /F1 12 Tf 50 700 Td ("+removedMark+"-first-c) Tj ET\nEMC\n")
	page1["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}}
	page1["/StructParents"] = 0
	page2["/Contents"] = stream(pdfDict{}, "q 1 0 0 1 50 700 cm /FmBad Do Q\n")
	page2["/Resources"] = pdfDict{"/XObject": pdfDict{"/FmBad": stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form")}, "0 0 10 10 re f\n")}}

	p2 := pageOf(t, d, 2)
	link := NewLinkAnnotation(p2, Rectangle{LLX: 50, LLY: 600, URX: 150, URY: 612})
	mustT(t, p2.Annotations().Add(link))
	linkRef := pdfRef{Num: link.annotationBaseRef().objID}
	d.objects[linkRef.Num].Value.(pdfDict)["/StructParent"] = 1

	elem := func(name string, entries pdfDict) pdfRef {
		entries["/Type"], entries["/S"], entries["/ID"] = pdfName("/StructElem"), pdfName("/P"), name
		entries["/ActualText"] = removedMark + name
		entries["/Alt"] = asObject(d, removedMark+name+"-alt")
		return asObject(d, entries)
	}
	firstElem := elem("-first", pdfDict{"/Pg": pg1, "/K": 0})
	// With an element under it, the link's is not left with nothing when the
	// link goes, and stays.
	linkElem := elem("-link", pdfDict{"/Pg": pg2, "/K": pdfArray{pdfDict{"/Type": pdfName("/OBJR"), "/Obj": linkRef},
		asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Span"), "/ID": "-linkchild"})}})
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/StructTreeRoot"] = asObject(d, pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": pdfArray{firstElem, linkElem},
		"/ParentTree": pdfDict{"/Nums": pdfArray{0, pdfArray{firstElem}, 1, linkElem}}})
	d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}

	if first {
		p1 := pageOf(t, d, 1)
		mustT(t, p1.Annotations().Add(NewRedactAnnotation(p1, Rectangle{LLX: 40, LLY: 690, URX: 400, URY: 720})))
	}
	mustT(t, p2.Annotations().Add(NewRedactAnnotation(p2, Rectangle{LLX: 40, LLY: 590, URX: 400, URY: 720})))
	d.RemoveUnusedObjects() // the content the pages were made with
	return d
}

// When a page cannot be redacted, what was redacted before it failed has
// lost its content, and loses its text in the structure too.
func TestRedactionThatFailsTakesTheTextOfWhatItRedacted(t *testing.T) {
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprintf("first page redacted %v", first), func(t *testing.T) {
			builtAndOpened(t, func(t *testing.T) *Document { return failsByHand(t, first) }, func(t *testing.T, d *Document) {
				if err := d.ApplyRedactions(); err == nil {
					t.Fatal("no error for a form with no /BBox under a redaction")
				}
				file := saved(t, d)
				gone, kept := []string{"-link", "-link-alt"}, []string{}
				if first {
					gone = append(gone, "-first", "-first-alt", "-first-c")
				}
				checkMarks(t, file, gone, kept)
				if !first && !(fileHolds(file, removedMark+"-first-alt") && fileHolds(file, removedMark+"-first-c")) {
					t.Error("the first page, which had no redaction, lost text")
				}
				if n := reopened(t, file).RemoveUnusedObjects(); n != 0 {
					t.Errorf("the saved file has %d objects nothing uses", n)
				}
			})
		})
	}
}

// An element that is nothing but an image the page drew outside marked
// content: when a redaction takes the image, nothing else tells of it.
func TestRedactionTakesAnImageTheTreeAloneRefersTo(t *testing.T) {
	build := func(t *testing.T) *Document {
		d := NewDocument(595, 842)
		pg := pdfRef{Num: d.pages[0].Num}
		page := d.pages[0].Value.(pdfDict)
		im := asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 8, "/Height": 8,
			"/ColorSpace": pdfName("/DeviceRGB"), "/BitsPerComponent": 8, "/Filter": pdfName("/DCTDecode"), "/StructParent": 0},
			Data: markedJPEG(removedMark + "-figure-data")})
		page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("q 100 0 0 14 50 700 cm /Im0 Do Q\n"), Decoded: true})
		page["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": im}}
		figure := asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Figure"), "/ID": "-figure", "/Alt": removedMark + "-figure",
			"/K": pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg, "/Obj": im}})
		// An element with nothing in it, so that the figure is not all the
		// document's element has: left with nothing, that would go too.
		other := asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Sect"), "/ID": "-other", "/T": keptMark + "-other"})
		doc := asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Document"), "/ID": "-doc", "/T": removedMark + "-doc",
			"/K": pdfArray{figure, other}})
		if d.catalog == nil {
			d.catalog = pdfDict{}
		}
		d.catalog["/StructTreeRoot"] = asObject(d, pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": doc,
			"/ParentTree": pdfDict{"/Nums": pdfArray{0, figure}}})
		d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}
		p := pageOf(t, d, 1)
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 40, LLY: 690, URX: 330, URY: 720})))
		return d
	}
	builtAndOpened(t, build, func(t *testing.T, d *Document) {
		mustT(t, d.ApplyRedactions())
		file := saved(t, d)
		checkMarks(t, file, []string{"-figure", "-figure-data", "-doc"}, []string{"-other"})
		checkSavedFile(t, d, file)
		elems := elementsByID(reopened(t, file))
		if _, ok := elems["-figure"]; ok {
			t.Error("the figure's element is still there")
		}
		if _, ok := elems["-doc"]; !ok {
			t.Error("the document's element is gone")
		}
	})
}

// The comparison finds the sequences that changed by the operators that
// open and close marked content, which redaction leaves where they were. A
// stream where they are not where they were has no sequence known to be
// whole.
func TestMarkedContentThatDoesNotMatchIsAllTakenAsChanged(t *testing.T) {
	var m *redactMarks
	before := "/Span <</Alt (first)>> BDC\n0 0 1 1 re\nf\nEMC\n/Span <</Alt (second)>> BDC\n5 5 1 1 re\nf\nEMC\n"
	for name, c := range map[string]struct {
		after string
		gone  []string
		kept  []string
	}{
		"matching":     {"/Span <</Alt (first)>> BDC\n0 0 1 1 re\nf\nEMC\n/Span <</Alt (second)>> BDC\nEMC\n", []string{"second"}, []string{"first"}},
		"one more end": {"/Span <</Alt (first)>> BDC\n0 0 1 1 re\nf\nEMC\n/Span <</Alt (second)>> BDC\nEMC\nEMC\n", []string{"first", "second"}, nil},
		"another kind": {"/Span <</Alt (first)>> BDC\n0 0 1 1 re\nf\n/Span <</Alt (second)>> BDC\nEMC\nEMC\n", []string{"first", "second"}, nil},
	} {
		got := c.after
		if data := m.changes(nil, []byte(before), []byte(c.after), pdfDict{}, pdfDict{}).data; data != nil {
			got = string(data)
		}
		for _, s := range c.gone {
			if strings.Contains(got, s) {
				t.Errorf("%s: the content still has %q:\n%s", name, s, got)
			}
		}
		for _, s := range c.kept {
			if !strings.Contains(got, s) {
				t.Errorf("%s: the content lost %q:\n%s", name, s, got)
			}
		}
	}
}

// A sequence whose own properties redaction rewrote, with nothing inside it
// changed, counts as a change of the sequence around it.
func TestASequenceRewrittenIsAChangeOfTheOneAroundIt(t *testing.T) {
	var m *redactMarks
	before := "/Sect <</Alt (around)>> BDC\n/Span <</ActualText (inside)>> BDC\n0 0 1 1 re\nf\nEMC\nEMC\n"
	after := "/Sect <</Alt (around)>> BDC\n/Span <<>> BDC\n0 0 1 1 re\nf\nEMC\nEMC\n"
	data := m.changes(nil, []byte(before), []byte(after), pdfDict{}, pdfDict{}).data
	if data == nil || strings.Contains(string(data), "around") {
		t.Errorf("the sequence around kept its text:\n%s", data)
	}
}

// An element that names a page and no content loses its text when the page
// loses anything: content no element stands for, an annotation taken, a
// field emptied, an appearance redacted into.
func TestRedactionTakesTheTextOfAnElementThatNamesOnlyItsPage(t *testing.T) {
	for name, put := range map[string]func(t *testing.T, d *Document, page pdfDict){
		"content": func(t *testing.T, d *Document, page pdfDict) {
			font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
			page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("BT /F1 12 Tf 50 700 Td (" + removedMark + "-c) Tj ET\n"), Decoded: true})
			page["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}}
		},
		"an annotation": func(t *testing.T, d *Document, page pdfDict) {
			p := pageOf(t, d, 1)
			link := NewLinkAnnotation(p, Rectangle{LLX: 50, LLY: 700, URX: 150, URY: 712})
			link.SetContents(removedMark + "-c")
			mustT(t, p.Annotations().Add(link))
		},
		// With no appearance: nothing but the value is under the redaction.
		"a field": func(t *testing.T, d *Document, page pdfDict) {
			widget := asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"), "/FT": pdfName("/Tx"), "/T": "named",
				"/V": removedMark + "-c", "/Rect": pdfArray{50.0, 700.0, 250.0, 712.0}, "/P": pdfRef{Num: d.pages[0].Num}})
			page["/Annots"] = pdfArray{widget}
			if d.catalog == nil {
				d.catalog = pdfDict{}
			}
			d.catalog["/AcroForm"] = pdfDict{"/Fields": pdfArray{widget}}
		},
		"an appearance": func(t *testing.T, d *Document, page pdfDict) {
			font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
			shown := asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 520, 14},
				"/Resources": pdfDict{"/Font": pdfDict{"/F1": font}}}, Data: []byte("BT /F1 12 Tf 0 2 Td (" + removedMark + "-c) Tj ET\n"), Decoded: true})
			page["/Annots"] = pdfArray{asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Square"),
				"/Rect": pdfArray{50.0, 700.0, 570.0, 714.0}, "/AP": pdfDict{"/N": shown}})}
		},
	} {
		t.Run(name, func(t *testing.T) {
			build := func(t *testing.T) *Document {
				d := NewDocument(595, 842)
				mustT(t, d.AddBlankPage(595, 842))
				pg1, pg2 := pdfRef{Num: d.pages[0].Num}, pdfRef{Num: d.pages[1].Num}
				put(t, d, d.pages[0].Value.(pdfDict))
				elem := func(mark, name string, entries pdfDict) pdfRef {
					entries["/Type"], entries["/S"], entries["/ID"], entries["/Alt"] = pdfName("/StructElem"), pdfName("/Figure"), name, mark+name
					return asObject(d, entries)
				}
				if d.catalog == nil {
					d.catalog = pdfDict{}
				}
				d.catalog["/StructTreeRoot"] = asObject(d, pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": pdfArray{
					elem(removedMark, "-here", pdfDict{"/Pg": pg1}), elem(keptMark, "-there", pdfDict{"/Pg": pg2}),
				}})
				d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}
				p := pageOf(t, d, 1)
				mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 40, LLY: 690, URX: 330, URY: 720})))
				d.RemoveUnusedObjects() // the content the pages were made with
				return d
			}
			builtAndOpened(t, build, func(t *testing.T, d *Document) {
				mustT(t, d.ApplyRedactions())
				file := saved(t, d)
				checkMarks(t, file, []string{"-here", "-c"}, []string{"-there"})
				checkSavedFile(t, d, file)
			})
		})
	}
}

// An element whose marked content draws nothing says as little about what it
// stands for as one that names no content: text read out for a picture the
// page draws outside marked content is written that way.
func TestRedactionTakesTheTextOfAnElementWhoseMarkedContentDrawsNothing(t *testing.T) {
	build := func(t *testing.T) *Document {
		d := NewDocument(595, 842)
		mustT(t, d.AddBlankPage(595, 842))
		pg1, pg2 := pdfRef{Num: d.pages[0].Num}, pdfRef{Num: d.pages[1].Num}
		font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
		form := asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 10, 10},
			"/StructParents": 2}, Data: []byte("/P <</MCID 0>> BDC EMC\n1 0 0 rg 0 0 5 5 re f\n"), Decoded: true})
		one, two := d.pages[0].Value.(pdfDict), d.pages[1].Value.(pdfDict)
		one["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte(
			"/P <</MCID 0>> BDC EMC\n" +
				"/P <</MCID 1>> BDC EMC\n" +
				"/P <</MCID 2>> BDC BT /F1 12 Tf 50 500 Td (stays) Tj ET EMC\n" +
				"/Sect <</MCID 3>> BDC /P <</MCID 4>> BDC 0 0 1 rg 50 400 20 20 re f EMC EMC\n" +
				"/P <</MCID 5>> BDC q 1 0 0 1 0 0 cm Q EMC\n" +
				"/P <</MCID 7>> BDC EMC\n" +
				"/P <</MCID 8>> BDC 50 300 10 10 re f EMC\n" +
				"q 1 0 0 1 400 300 cm /Fm0 Do Q\n" +
				"BT /F1 12 Tf 50 700 Td (" + removedMark + "-c) Tj ET\n")})
		one["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}, "/XObject": pdfDict{"/Fm0": form}}
		one["/StructParents"] = 0
		two["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte("/P <</MCID 0>> BDC EMC\n")})
		two["/StructParents"] = 1
		elem := func(mark, name string, entries pdfDict) pdfRef {
			entries["/Type"], entries["/S"], entries["/ID"], entries["/Alt"] = pdfName("/StructElem"), pdfName("/Figure"), name, mark+name
			return asObject(d, entries)
		}
		empty := elem(removedMark, "-empty", pdfDict{"/Pg": pg1, "/K": 0})
		byRef := elem(removedMark, "-emptyref", pdfDict{"/K": pdfArray{pdfDict{"/Type": pdfName("/MCR"), "/Pg": pg1, "/MCID": 1}}})
		drawn := elem(keptMark, "-drawn", pdfDict{"/Pg": pg1, "/K": 2})
		around := elem(keptMark, "-around", pdfDict{"/Pg": pg1, "/K": 3})
		inside := elem(keptMark, "-inside", pdfDict{"/Pg": pg1, "/K": 4})
		idle := elem(removedMark, "-idle", pdfDict{"/Pg": pg1, "/K": pdfArray{5}})
		absent := elem(removedMark, "-absent", pdfDict{"/Pg": pg1, "/K": 6})
		elsewhere := elem(keptMark, "-elsewhere", pdfDict{"/Pg": pg2, "/K": 0})
		inForm := elem(keptMark, "-inform", pdfDict{"/K": pdfDict{"/Type": pdfName("/MCR"), "/Pg": pg1, "/Stm": form, "/MCID": 0}})
		// The two the parent tree alone names; it does not name three of the
		// others.
		treeOnly := elem(removedMark, "-treeonly", pdfDict{})
		treeKept := elem(keptMark, "-treekept", pdfDict{})
		if d.catalog == nil {
			d.catalog = pdfDict{}
		}
		d.catalog["/StructTreeRoot"] = asObject(d, pdfDict{"/Type": pdfName("/StructTreeRoot"),
			"/K": pdfArray{empty, byRef, drawn, around, inside, idle, absent, elsewhere, inForm},
			"/ParentTree": pdfDict{"/Nums": pdfArray{
				0, pdfArray{empty, pdfNull{}, drawn, around, inside, pdfNull{}, pdfNull{}, treeOnly, treeKept},
				1, pdfArray{elsewhere},
				2, pdfArray{inForm},
			}}})
		d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}
		p := pageOf(t, d, 1)
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 40, LLY: 690, URX: 330, URY: 720})))
		d.RemoveUnusedObjects() // the content the pages were made with
		return d
	}
	builtAndOpened(t, build, func(t *testing.T, d *Document) {
		mustT(t, d.ApplyRedactions())
		file := saved(t, d)
		checkMarks(t, file, []string{"-c", "-empty", "-emptyref", "-idle", "-absent", "-treeonly"},
			[]string{"-drawn", "-around", "-inside", "-elsewhere", "-inform", "-treekept"})
		checkSavedFile(t, d, file)
	})
}

// Each operator that puts something on the page makes the marked content it
// is in drawn, and the marked content around that.
func TestWhatMarkedContentDraws(t *testing.T) {
	draws := map[string]string{
		"Tj": "BT (a) Tj ET", "TJ": "BT [(a) 5 (b)] TJ ET", "'": "BT (a) ' ET", "\"": "BT 1 2 (a) \" ET",
		"Do": "/Im0 Do", "sh": "/Sh0 sh", "BI": "BI /W 1 /H 1 /BPC 8 /CS /G ID x EI",
		"S": "0 0 m 1 1 l S", "s": "0 0 m 1 1 l 1 0 l s", "f": "0 0 1 1 re f", "F": "0 0 1 1 re F", "f*": "0 0 1 1 re f*",
		"B": "0 0 1 1 re B", "B*": "0 0 1 1 re B*", "b": "0 0 m 1 1 l 1 0 l b", "b*": "0 0 m 1 1 l 1 0 l b*",
	}
	if len(draws) != len(paintingOperators) {
		t.Fatalf("%d operators have a case, of %d", len(draws), len(paintingOperators))
	}
	var m *redactMarks
	for op, content := range draws {
		ops, ok := m.markedOps(nil, []byte("/Sect <</MCID 2>> BDC /P <</MCID 0>> BDC "+content+" EMC EMC\n"+
			"/P <</MCID 1>> BDC q 1 0 0 1 0 0 cm 0 0 1 1 re W n BT /F1 9 Tf 1 2 Td 3 Tr ET Q EMC\n"), pdfDict{})
		if !ok {
			t.Fatalf("%s: the content was not read", op)
		}
		got := ops.painted()
		if !got[0] || !got[2] || got[1] || len(got) != 2 {
			t.Errorf("%s: the marked content that draws is %v, want 0 and 2", op, got)
		}
	}
}

// Operators are compared as values, not as the text they are written with.
func TestOperandsWrittenTheSame(t *testing.T) {
	for name, c := range map[string]struct {
		a, b pdfValue
		same bool
	}{
		"integers":            {1, 1, true},
		"other integers":      {1, 2, false},
		"an integer, a real":  {1, 1.0, true},
		"a real, an integer":  {2.0, 2, true},
		"an integer, another": {1, 1.5, false},
		"a real, another":     {1.5, 1, false},
		"reals":               {1.5, 1.5, true},
		"other reals":         {1.5, 1.25, false},
		"a number, a name":    {1, pdfName("/1"), false},
		"a real, a string":    {1.5, "1.5", false},
		"names":               {pdfName("/A"), pdfName("/A"), true},
		"other names":         {pdfName("/A"), pdfName("/B"), false},
		"a name, a string":    {pdfName("/A"), "/A", false},
		"strings":             {"a", "a", true},
		"other strings":       {"a", "b", false},
		"a string, a name":    {"/A", pdfName("/A"), false},
		"arrays":              {pdfArray{"a", -120, "b"}, pdfArray{"a", -120.0, "b"}, true},
		"other arrays":        {pdfArray{"a", -120, "b"}, pdfArray{"a", -121, "b"}, false},
		"a longer array":      {pdfArray{"a"}, pdfArray{"a", 1}, false},
		"an array, a string":  {pdfArray{"a"}, "a", false},
		"arrays in arrays":    {pdfArray{pdfArray{1}}, pdfArray{pdfArray{2}}, false},
		"lists":               {pdfDict{"/MCID": 1}, pdfDict{"/MCID": 1}, true},
		"other lists":         {pdfDict{"/MCID": 1}, pdfDict{"/MCID": 2}, false},
		"nulls":               {pdfNull{}, pdfNull{}, true},
		"a null, a number":    {pdfNull{}, 0, false},
		"truths":              {true, false, false},
	} {
		if got := sameOperand(c.a, c.b); got != c.same {
			t.Errorf("%s: the same is %v, want %v", name, got, c.same)
		}
	}
	op := func(name string, operands ...pdfValue) markedOp {
		return markedOp{op: contentOp{Operator: name, Operands: operands}}
	}
	draws := func(obj int, name string) markedOp {
		return markedOp{op: contentOp{Operator: "Do", Operands: []pdfValue{pdfName(name)}}, obj: obj}
	}
	for name, c := range map[string]struct {
		a, b markedOp
		same bool
	}{
		"an operator":            {op("Tj", "a"), op("Tj", "a"), true},
		"another operator":       {op("Tj", "a"), op("'", "a"), false},
		"other operands":         {op("Tj", "a"), op("Tj", "b"), false},
		"fewer operands":         {op("Td", 1, 2), op("Td", 1), false},
		"an object by two names": {draws(7, "/Fm0"), draws(7, "/Fm9"), true},
		"two objects by a name":  {draws(7, "/Fm0"), draws(8, "/Fm0"), false},
		"an object and none":     {draws(7, "/Fm0"), draws(0, "/Fm0"), false},
		"none and an object":     {draws(0, "/Fm0"), draws(7, "/Fm0"), false},
		"a name nothing has":     {draws(0, "/Fm0"), draws(0, "/Fm0"), true},
		"two names nothing has":  {draws(0, "/Fm0"), draws(0, "/Fm1"), false},
		"an object, an operator": {draws(7, "/Fm0"), op("Tj", "a"), false},
	} {
		if got := sameMarked(c.a, c.b); got != c.same {
			t.Errorf("%s: the same is %v, want %v", name, got, c.same)
		}
	}
}

// A page with no property lists in its resources has the text of its marked
// content in the content itself.
func TestRedactionTakesTheTextOfMarkedContentWrittenInPlace(t *testing.T) {
	build := func(t *testing.T) *Document {
		d := NewDocument(595, 842)
		page := d.pages[0].Value.(pdfDict)
		page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte(
			"/Span <</ActualText (" + removedMark + "-at)>> BDC 0 0 1 rg 50 700 20 10 re f EMC\n" +
				"/Span <</ActualText (" + keptMark + "-at)>> BDC 0 0 1 rg 50 400 20 10 re f EMC\n")})
		page["/Resources"] = pdfDict{}
		p := pageOf(t, d, 1)
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 40, LLY: 690, URX: 330, URY: 720})))
		d.RemoveUnusedObjects() // the content the page was made with
		return d
	}
	builtAndOpened(t, build, func(t *testing.T, d *Document) {
		mustT(t, d.ApplyRedactions())
		file := saved(t, d)
		for _, mark := range []string{removedMark + "-at"} {
			if fileHolds(file, mark) {
				t.Errorf("the saved file still holds %q", mark)
			}
		}
		if !fileHolds(file, keptMark+"-at") {
			t.Errorf("the saved file lost %q", keptMark+"-at")
		}
		checkSavedFile(t, d, file)
	})
}

// Content with no marked content names no property list with BDC; it may
// name one with a marked point, and an annotation's appearance with no
// resources of its own may name the page's.
func TestRedactionOfContentWithNoMarkedContentKeepsTheListsOthersName(t *testing.T) {
	build := func(t *testing.T) *Document {
		d := NewDocument(595, 842)
		page := d.pages[0].Value.(pdfDict)
		font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
		form := asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 595, 842}},
			Data: []byte("/Note /L2 DP\nBT /F1 12 Tf 50 700 Td (" + removedMark + "-c) Tj ET\n"), Decoded: true})
		page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte("/Fm0 Do\n")})
		page["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}, "/XObject": pdfDict{"/Fm0": form},
			"/Properties": pdfDict{"/L2": pdfDict{"/Note": keptMark + "-dp"}}}
		p := pageOf(t, d, 1)
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 40, LLY: 690, URX: 330, URY: 720})))

		// A page with no lists, and an appearance that names one all the same.
		mustT(t, d.AddBlankPage(595, 842))
		second := d.pages[1].Value.(pdfDict)
		second["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true,
			Data: []byte("BT /F1 12 Tf 50 700 Td (" + removedMark + "-c) Tj ET\n")})
		second["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}}
		shown := asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 100, 20}},
			Data: []byte("/Span /L1 BDC 0 0 1 rg 0 0 10 10 re f EMC\n"), Decoded: true})
		second["/Annots"] = pdfArray{asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Square"),
			"/Rect": pdfArray{50.0, 300.0, 150.0, 320.0}, "/Contents": keptMark + "-note", "/AP": pdfDict{"/N": shown}})}
		p = pageOf(t, d, 2)
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 40, LLY: 690, URX: 330, URY: 720})))
		d.RemoveUnusedObjects() // the content the pages were made with
		return d
	}
	builtAndOpened(t, build, func(t *testing.T, d *Document) {
		mustT(t, d.ApplyRedactions())
		file := saved(t, d)
		if fileHolds(file, removedMark+"-c") {
			t.Errorf("the saved file still holds the redacted text")
		}
		for _, mark := range []string{keptMark + "-dp", keptMark + "-note"} {
			if !fileHolds(file, mark) {
				t.Errorf("the saved file lost %q", mark)
			}
		}
		// The list is the form's now: its copy names it, the page does not.
		again := reopened(t, file)
		res := pageOf(t, again, 1).pageResources()
		if lists, _ := resolveRefToDict(again.objects, res["/Properties"]); lists["/L2"] != nil {
			t.Errorf("the page's resources keep the list its content does not name")
		}
		forms, _ := resolveRefToDict(again.objects, res["/XObject"])
		if len(forms) != 1 {
			t.Fatalf("the page draws %d objects, want the form", len(forms))
		}
		for _, v := range forms {
			st, _ := resolveRef(again.objects, v).(*pdfStream)
			if st == nil {
				t.Fatal("the form is no stream")
			}
			own, _ := resolveRefToDict(again.objects, st.Dict["/Resources"])
			if lists, _ := resolveRefToDict(again.objects, own["/Properties"]); lists["/L2"] == nil {
				t.Errorf("the form's resources lost the list its marked point names")
			}
		}
		checkSavedFile(t, d, file)
	})
}

// A file may hold a part of a tree that no /K names from the root down: it
// stays in the file by the /P of an element that is named, and its text
// with it.
func TestRedactionTakesTheTextOfElementsTheRootDoesNotLeadTo(t *testing.T) {
	build := func(t *testing.T) *Document {
		d := NewDocument(595, 842)
		pg := pdfRef{Num: d.pages[0].Num}
		font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
		page := d.pages[0].Value.(pdfDict)
		page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte(
			"/P <</MCID 0>> BDC BT /F1 12 Tf 50 700 Td (" + removedMark + "-c) Tj ET EMC\n" +
				"/P <</MCID 1>> BDC BT /F1 12 Tf 50 500 Td (stays) Tj ET EMC\n" +
				"/P <</MCID 2>> BDC BT /F1 12 Tf 200 700 Td (" + removedMark + "-c) Tj ET EMC\n" +
				"/P <</MCID 3>> BDC BT /F1 12 Tf 50 450 Td (stays) Tj ET EMC\n" +
				"/P <</MCID 4>> BDC BT /F1 12 Tf 50 400 Td (stays) Tj ET EMC\n" +
				"/P <</MCID 5>> BDC BT /F1 12 Tf 50 350 Td (stays) Tj ET EMC\n")})
		page["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}}
		if d.catalog == nil {
			d.catalog = pdfDict{}
		}
		root := asObject(d, pdfDict{"/Type": pdfName("/StructTreeRoot")})
		elem := func(mark, name string, parent pdfRef, entries pdfDict) pdfRef {
			entries["/S"], entries["/P"], entries["/ID"] = pdfName("/Span"), parent, name
			if mark != "" {
				entries["/Alt"] = mark + name
			}
			return asObject(d, entries)
		}
		above := elem(removedMark, "-above", root, pdfDict{"/Pg": pg, "/K": 5})
		keptAbove := elem(keptMark, "-keptabove", root, pdfDict{"/Pg": pg, "/K": 4})
		// Three parts the root does not lead to. The elements of the first
		// are made kid first, so that the kid has the lower number.
		apart := asObject(d, pdfDict{})
		apartKid := elem(removedMark, "-apartkid", apart, pdfDict{"/Pg": pg, "/K": 0})
		apartKept := elem(keptMark, "-apartkept", apart, pdfDict{"/Pg": pg, "/K": 1})
		d.objects[apart.Num].Value = pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Sect"), "/P": above, "/ID": "-apart",
			"/Alt": removedMark + "-apart", "/K": pdfArray{apartKid, apartKept}}
		other := elem(keptMark, "-other", keptAbove, pdfDict{})
		otherKid := elem(keptMark, "-otherkid", other, pdfDict{"/Pg": pg, "/K": 3})
		d.objects[other.Num].Value.(pdfDict)["/K"] = pdfArray{otherKid}
		heir := elem(removedMark, "-apartheir", above, pdfDict{"/K": 2}) // its page is the one of the element above
		// What keeps each in the file: an element the root names, whose /P is
		// not the element that names it.
		hooks := pdfArray{above, keptAbove}
		for _, to := range []pdfRef{apart, heir, other} {
			hooks = append(hooks, elem("", "-hook", to, pdfDict{"/K": pdfArray{}}))
		}
		d.objects[root.Num].Value.(pdfDict)["/K"] = hooks
		d.catalog["/StructTreeRoot"] = root
		d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}
		p := pageOf(t, d, 1)
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 40, LLY: 690, URX: 330, URY: 720})))
		d.RemoveUnusedObjects() // the content the page was made with
		return d
	}
	builtAndOpened(t, build, func(t *testing.T, d *Document) {
		mustT(t, d.ApplyRedactions())
		file := saved(t, d)
		checkMarks(t, file, []string{"-c", "-above", "-apart", "-apartkid", "-apartheir"},
			[]string{"-keptabove", "-apartkept", "-other", "-otherkid"})
		checkSavedFile(t, d, file)
	})
}

func TestWhatIsAStructureElement(t *testing.T) {
	d := NewDocument(595, 842)
	root := asObject(d, pdfDict{"/Type": pdfName("/StructTreeRoot")})
	for name, c := range map[string]struct {
		dict pdfDict
		want bool
	}{
		"an element":             {pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/P"), "/P": root}, true},
		"one with no type":       {pdfDict{"/S": pdfName("/P"), "/P": root}, true},
		"one in its parent":      {pdfDict{"/S": pdfName("/P"), "/P": pdfDict{"/S": pdfName("/Sect")}}, true},
		"an action":              {pdfDict{"/Type": pdfName("/Action"), "/S": pdfName("/GoTo"), "/P": root}, false},
		"an action with no type": {pdfDict{"/S": pdfName("/URI"), "/URI": "x"}, false},
		"a page label":           {pdfDict{"/S": pdfName("/D"), "/P": "A-"}, false},
		"a field":                {pdfDict{"/T": "name", "/P": root}, false},
		"a type that is no name": {pdfDict{"/S": "P", "/P": root}, false},
		"a parent that is gone":  {pdfDict{"/S": pdfName("/P"), "/P": pdfRef{Num: 9999}}, false},
		"nothing":                {nil, false},
	} {
		if got := d.structElement(c.dict); got != c.want {
			t.Errorf("%s: a structure element is %v, want %v", name, got, c.want)
		}
	}
}
