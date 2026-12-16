// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"strings"
	"testing"
)

// What a page leaves in the file once a picture of it took the place of its
// content: Sanitize with ConvertPagesToImages, and FlattenTransparency without
// the text layer.

// rasterMarks are the places of what page 1 of drawnAndTagged shows and
// nothing else does.
var rasterMarks = []string{"content", "image", "form", "listed", "properties", "thumb",
	"actual", "alt", "expansion", "title", "summary", "imagealt", "formalt"}

// keptMarks are the places of what does not go with the content of page 1.
var keptMarks = []string{"two", "link", "own", "linkalt", "twoalt", "both", "empty", "bookmark", "label", "action"}

// drawnAndTagged is a tagged document of two pages with one resources
// dictionary, page 1 painting transparently. What page 1 holds has
// removedMark and a name of rasterMarks; a link on page 1, an element with no
// content, one with content on both pages and what page 2 has carry keptMark. A stamp annotation on page 1 has
// the dictionary too, and so does the form.
func drawnAndTagged(t *testing.T) *Document {
	t.Helper()
	d := NewDocument(200, 200)
	mustT(t, d.AddBlankPage(200, 200))
	content := func(data string) pdfRef {
		return asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(data), Decoded: true})
	}
	image := asObject(d, markedImage(removedMark+"-image"))
	form := asObject(d, plainForm(pdfDict{}, "% "+removedMark+"-form\n/Span <</MCID 0>> BDC\n0 0 5 5 re f\nEMC\n"))
	res := asObject(d, pdfDict{
		"/XObject": pdfDict{"/Im": image, "/Fm": form,
			"/Un":  asObject(d, plainForm(pdfDict{}, "% "+removedMark+"-listed\n")),
			"/Two": asObject(d, plainForm(pdfDict{}, "% "+keptMark+"-two\n1 1 5 5 re f\n"))},
		"/ExtGState":  pdfDict{"/GS": pdfDict{"/ca": 0.5}},
		"/Properties": pdfDict{"/MC": asObject(d, pdfDict{"/ActualText": removedMark + "-properties"})},
	})
	one, two := d.pages[0].Value.(pdfDict), d.pages[1].Value.(pdfDict)
	d.unlink(one["/Contents"], two["/Contents"]) // the empty ones of a new page
	one["/Resources"], two["/Resources"] = res, res
	one["/Contents"] = content("% " + removedMark + "-content\n/GS gs /P <</MCID 0>> BDC /Im Do EMC /Fm Do /Span /MC BDC 0 0 1 1 re f EMC\n")
	two["/Contents"] = content("/P <</MCID 0>> BDC /Two Do EMC\n")
	one["/StructParents"], two["/StructParents"] = 0, 1
	one["/Thumb"] = asObject(d, markedImage(removedMark+"-thumb"))

	look := plainForm(pdfDict{}, "0 0 1 1 re f\n")
	look.Dict["/Resources"], look.Dict["/StructParents"] = res, 4
	// What an annotation lists for itself is its own, drawn or not.
	own := plainForm(pdfDict{"/XObject": pdfDict{"/Own": asObject(d, plainForm(pdfDict{}, "% "+keptMark+"-own\n"))}}, "0 0 1 1 re f\n")
	link := asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Link"), "/Rect": pdfArray{0, 0, 9, 9},
		"/Contents": keptMark + "-link", "/StructParent": 2})
	one["/Annots"] = pdfArray{link, asObject(d, pdfDict{"/P": pdfRef{Num: d.pages[0].Num}, "/Subtype": pdfName("/Stamp"),
		"/Rect": pdfArray{0, 0, 9, 9}, "/AP": pdfDict{"/N": asObject(d, look), "/D": asObject(d, own)}}),
		pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Text"), "/Rect": pdfArray{0, 0, 9, 9}, "/StructParent": 3}}

	root := pdfDict{"/Type": pdfName("/StructTreeRoot")}
	tree := asObject(d, root)
	onOne, onTwo := pdfRef{Num: d.pages[0].Num}, pdfRef{Num: d.pages[1].Num}
	element := func(e pdfDict) pdfRef {
		e["/Type"], e["/S"], e["/P"] = pdfName("/StructElem"), pdfName("/P"), tree
		return asObject(d, e)
	}
	text := element(pdfDict{"/Pg": onOne, "/K": 0, "/ActualText": removedMark + "-actual", "/Alt": removedMark + "-alt",
		"/E": removedMark + "-expansion", "/T": removedMark + "-title"})
	linked := element(pdfDict{"/Pg": onOne, "/Alt": keptMark + "-linkalt", "/K": pdfDict{"/Type": pdfName("/OBJR"), "/Obj": link}})
	second := element(pdfDict{"/Pg": onTwo, "/K": 0, "/Alt": keptMark + "-twoalt"})
	both := element(pdfDict{"/Pg": onTwo, "/Alt": keptMark + "-both", "/K": pdfArray{1, pdfDict{"/Type": pdfName("/MCR"), "/Pg": onOne, "/MCID": 1}}})
	root["/K"] = pdfArray{text, linked, second, both,
		element(pdfDict{"/Pg": onOne, "/K": 5, "/A": asObject(d, pdfDict{"/O": pdfName("/Table"), "/Summary": removedMark + "-summary"})}),
		element(pdfDict{"/Pg": onOne, "/Alt": removedMark + "-imagealt", "/K": pdfDict{"/Type": pdfName("/OBJR"), "/Obj": image}}),
		element(pdfDict{"/Pg": onOne, "/Alt": removedMark + "-formalt", "/K": pdfDict{"/Type": pdfName("/MCR"), "/Stm": form, "/MCID": 0}}),
		element(pdfDict{"/Alt": keptMark + "-empty"}),
	}
	root["/ParentTree"] = pdfDict{"/Nums": pdfArray{0, pdfArray{text, both}, 1, pdfArray{second, both}, 2, linked}}
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/StructTreeRoot"], d.catalog["/MarkInfo"] = tree, pdfDict{"/Marked": true}

	// Bookmarks may name elements, here one whose /Type is left out, and a
	// destination may too.
	delete(d.objects[text.Num].Value.(pdfDict), "/Type")
	outline := pdfDict{"/Count": 2}
	first := pdfDict{"/Title": keptMark + "-bookmark", "/SE": text}
	last := pdfDict{"/Title": "link", "/SE": second, "/A": pdfDict{"/S": pdfName("/GoTo"), "/D": pdfArray{onTwo, pdfName("/Fit")}, "/SD": pdfArray{both, pdfName("/Fit")}}}
	outline["/First"], outline["/Last"] = asObject(d, first), asObject(d, last)
	first["/Next"], last["/Prev"] = outline["/Last"], outline["/First"]
	first["/Parent"] = asObject(d, outline)
	last["/Parent"] = first["/Parent"]
	d.catalog["/Outlines"] = first["/Parent"]
	// Neither is a structure element.
	d.catalog["/PageLabels"] = pdfDict{"/Nums": pdfArray{0, asObject(d, pdfDict{"/S": pdfName("/D"), "/P": keptMark + "-label"})}}
	d.catalog["/OpenAction"] = asObject(d, pdfDict{"/S": pdfName("/URI"), "/URI": keptMark + "-action"})
	return d
}

// checkHolds says which of the marks a file has that it must not, and lacks
// that it must have.
func checkHolds(t *testing.T, file []byte, gone, kept []string) {
	t.Helper()
	for _, name := range gone {
		if fileHoldsWhole(file, name) {
			t.Errorf("the saved file still has %s", name)
		}
	}
	for _, name := range kept {
		if !fileHoldsWhole(file, name) {
			t.Errorf("the saved file lost %s", name)
		}
	}
}

func marked(mark string, names ...string) []string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = mark + "-" + name
	}
	return out
}

// The marks are where the tests below look for them.
func TestDrawnAndTaggedHoldsEveryMark(t *testing.T) {
	file := saved(t, drawnAndTagged(t))
	checkHolds(t, file, nil, append(marked(removedMark, rasterMarks...),
		marked(keptMark, keptMarks...)...))
}

// checkUntagged says what is left of the logical structure.
func checkUntagged(t *testing.T, file []byte) {
	t.Helper()
	d := reopened(t, file)
	for _, key := range []string{"/StructTreeRoot", "/MarkInfo"} {
		if d.catalog[key] != nil {
			t.Errorf("the catalog still has %s", key)
		}
	}
	if left := bookmarkElements(d); len(left) != 0 {
		t.Errorf("bookmarks still name the elements %v", left)
	}
	if fileHolds(file, "/StructParent") {
		t.Error("the file still has keys of the parent tree")
	}
}

func TestSanitizeToImagesLeavesOnlyThePictures(t *testing.T) {
	gone := append(marked(removedMark, rasterMarks...), marked(keptMark, "two", "linkalt", "twoalt", "both", "empty")...)
	t.Run("everything", func(t *testing.T) {
		builtAndOpened(t, drawnAndTagged, func(t *testing.T, d *Document) {
			res, err := SanitizeAllToImages(d, 50)
			mustT(t, err)
			if res.PagesRasterized != 2 {
				t.Errorf("%d pages rasterized, want 2", res.PagesRasterized)
			}
			file := saved(t, d)
			checkHolds(t, file, append(gone, marked(keptMark, "link", "own")...), marked(keptMark, "bookmark", "label"))
			checkUntagged(t, file)
			checkSavedFile(t, d, file)
		})
	})
	// The annotations stay, with the keys of the tree that is gone taken off.
	t.Run("pages alone", func(t *testing.T) {
		builtAndOpened(t, drawnAndTagged, func(t *testing.T, d *Document) {
			_, err := d.Sanitize(HiddenDataSanitizationOptions{ConvertPagesToImages: true, ImageDPI: 50})
			mustT(t, err)
			file := saved(t, d)
			checkHolds(t, file, gone, marked(keptMark, "link", "own", "bookmark", "label", "action"))
			checkUntagged(t, file)
			checkSavedFile(t, d, file)
			back := reopened(t, file)
			if annots, _ := resolveRefToArray(back.objects, back.pages[0].Value.(pdfDict)["/Annots"]); len(annots) != 3 {
				t.Errorf("page 1 has %d annotations, want 3", len(annots))
			}
		})
	})
}

// A page that fails leaves the document tagged, without what the pages before
// it had.
func TestSanitizeToImagesFailingPrunesThePagesDone(t *testing.T) {
	builtAndOpened(t, drawnAndTagged, func(t *testing.T, d *Document) {
		two := d.pages[1].Value.(pdfDict)
		box := two["/MediaBox"]
		two["/MediaBox"] = pdfArray{0, 0, 0, 0}
		if _, err := d.Sanitize(HiddenDataSanitizationOptions{ConvertPagesToImages: true, ImageDPI: 50}); err == nil {
			t.Fatal("Sanitize succeeded with a page of no size")
		}
		two["/MediaBox"] = box
		file := saved(t, d)
		checkHolds(t, file, marked(removedMark, rasterMarks...), marked(keptMark, keptMarks...))
		checkSavedFile(t, d, file)
	})
}

// FlattenTransparency does not sweep the document when a page fails; what the
// pages before it lost goes with the next save all the same.
func TestFlattenTransparencyFailingPrunesThePagesDone(t *testing.T) {
	builtAndOpened(t, drawnAndTagged, func(t *testing.T, d *Document) {
		d.pages[0].Value.(pdfDict)["/Group"] = asObject(d, pdfDict{"/S": pdfName("/Transparency"), "/Note": removedMark + "-group"})
		two := d.pages[1].Value.(pdfDict)
		box := two["/MediaBox"]
		two["/MediaBox"] = pdfArray{0, 0, 0, 0}
		if n, err := d.FlattenTransparency(FlattenTransparencyOptions{DPI: 50, NoTextLayer: true}); err == nil || n != 1 {
			t.Fatalf("FlattenTransparency gave %d pages and the error %v, want 1 and an error", n, err)
		}
		two["/MediaBox"] = box
		file := saved(t, d)
		checkHolds(t, file, append(marked(removedMark, rasterMarks...), removedMark+"-group"), marked(keptMark, keptMarks...))
		checkSavedFile(t, d, file)
	})
}

// The resources of a page that are its own, and not shared, go as well when
// the call fails later.
func TestFlattenTransparencyFailingDropsOwnResources(t *testing.T) {
	d := drawnAndTagged(t)
	one, two := d.pages[0].Value.(pdfDict), d.pages[1].Value.(pdfDict)
	delete(one, "/Annots")
	font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica"), "/Note": removedMark + "-font"})
	one["/Resources"] = asObject(d, pdfDict{"/Font": pdfDict{"/F1": font}, "/ExtGState": pdfDict{"/GS": pdfDict{"/ca": 0.5}}})
	box := two["/MediaBox"]
	two["/MediaBox"] = pdfArray{0, 0, 0, 0}
	if _, err := d.FlattenTransparency(FlattenTransparencyOptions{DPI: 50, NoTextLayer: true}); err == nil {
		t.Fatal("FlattenTransparency succeeded with a page of no size")
	}
	two["/MediaBox"] = box
	checkHolds(t, saved(t, d), marked(removedMark, "font"), nil)
}

// A structure tree goes without /MarkInfo beside it, and the other way round.
func TestSanitizeToImagesDropsEitherMarkOfStructure(t *testing.T) {
	for _, key := range []string{"/StructTreeRoot", "/MarkInfo"} {
		d := drawnAndTagged(t)
		delete(d.catalog, key)
		_, err := d.Sanitize(HiddenDataSanitizationOptions{ConvertPagesToImages: true, ImageDPI: 50})
		mustT(t, err)
		file := saved(t, d)
		checkHolds(t, file, marked(removedMark, rasterMarks...), nil)
		checkUntagged(t, file)
	}
}

// Without the text layer a rasterized page leaves nothing but the picture. Its
// annotations stay, and what the structure tree says of them and of the other
// pages.
func TestFlattenTransparencyWithoutTextLeavesOnlyThePicture(t *testing.T) {
	builtAndOpened(t, drawnAndTagged, func(t *testing.T, d *Document) {
		n, err := d.FlattenTransparency(FlattenTransparencyOptions{DPI: 50, NoTextLayer: true, Pages: []int{1}})
		mustT(t, err)
		if n != 1 {
			t.Fatalf("%d pages rasterized, want 1", n)
		}
		file := saved(t, d)
		checkHolds(t, file, marked(removedMark, rasterMarks...), marked(keptMark, keptMarks...))
		checkSavedFile(t, d, file)

		back := reopened(t, file)
		if key := back.pages[0].Value.(pdfDict)["/StructParents"]; key != nil {
			t.Errorf("page 1 still has the key %v of the parent tree", key)
		}
		tree, _ := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
		parents, _ := resolveRefToDict(back.objects, tree["/ParentTree"])
		if keys, _ := readTree(t, back, parents, "/Nums", true); fmt.Sprint(keys) != "[1 2]" {
			t.Errorf("the parent tree has the keys %v, want [1 2]", keys)
		}
		// The link is still on page 1, and its element says so.
		kids, _ := resolveRefToArray(back.objects, tree["/K"])
		found := false
		for _, kid := range kids {
			e, _ := resolveRefToDict(back.objects, kid)
			if e["/Alt"] == keptMark+"-linkalt" {
				found = true
				if page, _ := e["/Pg"].(pdfRef); page.Num != back.pages[0].Num {
					t.Errorf("the element of the link has /Pg %v, want page 1, object %d", e["/Pg"], back.pages[0].Num)
				}
			}
		}
		if !found {
			t.Error("the element of the link is not in the tree")
		}
	})
}

// bookmarkElements returns what the bookmarks of a document have as /SE.
func bookmarkElements(d *Document) []pdfValue {
	var out []pdfValue
	for _, obj := range d.objects {
		if item, ok := obj.Value.(pdfDict); ok && item["/Title"] != nil && item["/SE"] != nil {
			out = append(out, item["/SE"])
		}
	}
	return out
}

// A bookmark that names an element of a deleted page does not keep it.
func TestDeletePageTakesElementsABookmarkNames(t *testing.T) {
	builtAndOpened(t, drawnAndTagged, func(t *testing.T, d *Document) {
		mustT(t, d.DeletePage(1))
		file := saved(t, d)
		checkHolds(t, file, marked(removedMark, rasterMarks...), marked(keptMark, "two", "twoalt", "both", "empty", "bookmark"))
		if n := len(bookmarkElements(reopened(t, file))); n != 1 {
			t.Errorf("%d bookmarks name an element, want the one of page 2", n)
		}
		checkSavedFile(t, d, file)
	})
}

// What another page draws too stays there, though page 1 lost it.
func TestFlattenTransparencyKeepsWhatAnotherPageDraws(t *testing.T) {
	d := drawnAndTagged(t)
	d.pages[1].Value.(pdfDict)["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("/Im Do\n"), Decoded: true})
	_, err := d.FlattenTransparency(FlattenTransparencyOptions{DPI: 50, NoTextLayer: true, Pages: []int{1}})
	mustT(t, err)
	file := saved(t, d)
	checkHolds(t, file, marked(removedMark, "content", "form", "listed", "properties", "thumb"), marked(removedMark, "image"))
	if infos, err := pageOf(t, reopened(t, file), 2).ImageInfos(); err != nil || len(infos) != 1 {
		t.Errorf("page 2 has the images %v (%v), want one", infos, err)
	}
}

// With the text layer, the default, the text has its place in the tree still.
func TestFlattenTransparencyWithTextKeepsTheStructure(t *testing.T) {
	d := drawnAndTagged(t)
	_, err := d.FlattenTransparency(FlattenTransparencyOptions{DPI: 50, Pages: []int{1}})
	mustT(t, err)
	file := saved(t, d)
	checkHolds(t, file, nil, append(marked(removedMark, "actual", "alt", "expansion", "title"), marked(keptMark, "linkalt", "twoalt")...))
	if key := reopened(t, file).pages[0].Value.(pdfDict)["/StructParents"]; key != 0 {
		t.Errorf("page 1 has the key %v of the parent tree, want 0", key)
	}
}

// taggedPages is a document of two pages tagged in this session, with the
// element of page 1.
func taggedPages(t *testing.T) (*Document, *StructElement) {
	t.Helper()
	d := pagesWithText(t, 2)
	d.TaggedContent()
	one := tagText(t, d, 1, removedMark+"-one")
	tagText(t, d, 2, keptMark+"-two")
	res, _ := resolveRefToDict(d.objects, d.pages[0].Value.(pdfDict)["/Resources"])
	res["/ExtGState"] = pdfDict{"/GS": pdfDict{"/ca": 0.5}}
	return d, one
}

func tagText(t *testing.T, d *Document, page int, text string) *StructElement {
	t.Helper()
	p := pageOf(t, d, page)
	e, err := p.TagContent(nil, StructP, func() error {
		return p.AddText("shown", TextStyle{Size: 12}, Rectangle{LLX: 50, LLY: 400, URX: 400, URY: 500})
	})
	mustT(t, err)
	e.SetActualText(text)
	return e
}

// A tree built in this session goes on after a page was rasterized: the page
// is tagged anew under a key and marked-content ids of its own.
func TestTaggingAPageAfterItWasRasterized(t *testing.T) {
	d, one := taggedPages(t)
	_, err := d.FlattenTransparency(FlattenTransparencyOptions{DPI: 50, NoTextLayer: true, Pages: []int{1}})
	mustT(t, err)
	if one.inDocument() {
		t.Error("the element of page 1 is still in the document")
	}
	tagText(t, d, 1, keptMark+"-anew")
	file := saved(t, d)
	checkHolds(t, file, marked(removedMark, "one"), marked(keptMark, "two", "anew"))
	checkSavedFile(t, d, file)

	back := reopened(t, file)
	tree, _ := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
	parents, _ := resolveRefToDict(back.objects, tree["/ParentTree"])
	keys, values := readTree(t, back, parents, "/Nums", true)
	key := back.pages[0].Value.(pdfDict)["/StructParents"]
	for i := range keys {
		if keys[i] != key {
			continue
		}
		ids, _ := resolveRefToArray(back.objects, values[i])
		if len(ids) != 1 {
			t.Fatalf("page 1 has %d marked-content ids, want 1", len(ids))
		}
		if e, _ := resolveRefToDict(back.objects, ids[0]); e["/ActualText"] != keptMark+"-anew" {
			t.Errorf("the content of page 1 belongs to %v", e)
		}
		return
	}
	t.Errorf("the key %v of page 1 is not among %v", key, keys)
}

// After Sanitize the document is not tagged: the handles of the old tree are
// refused, and a new one starts from nothing.
func TestTaggingAfterSanitizeToImages(t *testing.T) {
	d, _ := taggedPages(t)
	old := d.TaggedContent().Root()
	_, err := d.Sanitize(HiddenDataSanitizationOptions{ConvertPagesToImages: true, ImageDPI: 50})
	mustT(t, err)
	file := saved(t, d)
	checkHolds(t, file, append(marked(removedMark, "one"), marked(keptMark, "two")...), nil)
	checkUntagged(t, file)
	checkSavedFile(t, d, file)

	if d.TaggedContent().Root() == old {
		t.Fatal("the tree that was removed is handed out again")
	}
	p := pageOf(t, d, 1)
	if _, err := p.TagContent(old, StructP, func() error { return nil }); err == nil {
		t.Error("content was tagged under an element of the old tree")
	}
	tagText(t, d, 1, keptMark+"-anew")
	file = saved(t, d)
	checkHolds(t, file, marked(keptMark, "two"), marked(keptMark, "anew"))
	checkSavedFile(t, d, file)
	if text, err := pageOf(t, reopened(t, file), 1).ExtractText(); err != nil || !strings.Contains(text, "shown") {
		t.Errorf("page 1 reads %q (%v)", text, err)
	}
}
