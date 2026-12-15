// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

// What a deleted page leaves in the trees of the catalog: the structure
// elements standing for its content, and the form fields shown on it.
// removed_data_internal_test.go has the page itself.

func mustT(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// pagesWithText is a document of n pages, each with its number as text.
func pagesWithText(t testing.TB, n int) *Document {
	t.Helper()
	d := NewDocument(595, 842)
	for i := 1; i < n; i++ {
		mustT(t, d.AddBlankPage(595, 842))
	}
	for i := 1; i <= n; i++ {
		mustT(t, pageOf(t, d, i).AddText(fmt.Sprintf("page %d", i), TextStyle{Size: 12}, removedRect))
	}
	return d
}

// builtAndOpened runs a test on a document as built and on the same document
// read back from a file.
func builtAndOpened(t *testing.T, build func(t *testing.T) *Document, run func(t *testing.T, d *Document)) {
	t.Helper()
	t.Run("built", func(t *testing.T) { run(t, build(t)) })
	t.Run("opened", func(t *testing.T) { run(t, reopened(t, saved(t, build(t)))) })
}

// nullsIn lists the places of a document read from a file where a reference
// to an object the document did not have was written, which is written as
// null: an entry of a dictionary, or an item of an array that lists objects.
// (A page's array of the parent tree may hold null, for a marked-content id
// with no element.)
func nullsIn(d *Document) []string {
	var out []string
	var walk func(where string, v pdfValue, depth int)
	walk = func(where string, v pdfValue, depth int) {
		if depth > 20 {
			return
		}
		switch val := v.(type) {
		case pdfDict:
			for k, dv := range val {
				if _, null := dv.(pdfNull); null {
					out = append(out, where+" "+k)
				}
				if arr, ok := dv.(pdfArray); ok {
					switch k {
					case "/K", "/Kids", "/Fields", "/CO", "/Annots", "/Nums", "/Names":
						for _, item := range arr {
							if _, null := item.(pdfNull); null {
								out = append(out, where+" "+k+" item")
							}
						}
					}
				}
				walk(where+" "+k, dv, depth+1)
			}
		case pdfArray:
			for _, item := range val {
				walk(where, item, depth+1)
			}
		case *pdfStream:
			walk(where, val.Dict, depth+1)
		}
	}
	for num, obj := range d.objects {
		walk(fmt.Sprintf("object %d", num), obj.Value, 0)
	}
	return out
}

// checkSavedFile is what holds of every file saved after a removal: it opens
// without repair, holds no object nothing uses and no reference to an object
// it does not have, and a second save gives the same bytes.
func checkSavedFile(t *testing.T, d *Document, file []byte) {
	t.Helper()
	back := reopened(t, file)
	if back.NeedsRepair() {
		t.Errorf("the saved file needs repair: %+v", back.repair)
	}
	if nulls := nullsIn(back); len(nulls) != 0 {
		t.Errorf("the saved file refers to objects it does not have: %q", nulls)
	}
	if n := back.RemoveUnusedObjects(); n != 0 {
		t.Errorf("the saved file has %d objects nothing uses", n)
	}
	if again := saved(t, d); !bytes.Equal(file, again) {
		t.Errorf("a second save differs: %d bytes, then %d", len(file), len(again))
	}
}

// checkMarks reports each removed mark the file still holds and each kept
// mark it lost. A mark is removedMark or keptMark with the name of its case.
func checkMarks(t *testing.T, file []byte, removed, kept []string) {
	t.Helper()
	for _, name := range removed {
		if fileHolds(file, removedMark+name) {
			t.Errorf("the saved file still holds %q", removedMark+name)
		}
	}
	for _, name := range kept {
		if !fileHoldsWhole(file, keptMark+name) {
			t.Errorf("the saved file lost %q", keptMark+name)
		}
	}
}

// structuredByHand is a tagged document of three pages as another producer
// may write it, with an element for each way one is tied to a page, a parent
// tree and an ID tree of several levels. What is tied to page 2 alone carries
// removedMark and the name of its case; the rest carries keptMark.
func structuredByHand(t *testing.T) *Document {
	t.Helper()
	d := pagesWithText(t, 3)
	pg := func(n int) pdfRef { return pdfRef{Num: d.pages[n-1].Num} }
	for n, key := range []int{0, 1, 3} {
		d.pages[n].Value.(pdfDict)["/StructParents"] = key
	}
	annot := func(key int, text string, pages ...int) pdfRef {
		ref := asObject(d, pdfDict{
			"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Text"), "/Rect": pdfArray{10, 10, 30, 30},
			"/Contents": text, "/StructParent": key,
		})
		for _, n := range pages {
			dict := d.pages[n-1].Value.(pdfDict)
			list, _ := dict["/Annots"].(pdfArray)
			dict["/Annots"] = append(list, ref)
		}
		return ref
	}
	elem := func(s, text string, entries pdfDict) pdfRef {
		entries["/Type"] = pdfName("/StructElem")
		entries["/S"] = pdfName(s)
		entries["/ActualText"] = text
		return asObject(d, entries)
	}
	mcr := func(page, mcid int) pdfDict {
		return pdfDict{"/Type": pdfName("/MCR"), "/Pg": pg(page), "/MCID": mcid}
	}
	objr := func(obj pdfRef) pdfDict { return pdfDict{"/Type": pdfName("/OBJR"), "/Obj": obj} }

	goneNote := annot(2, removedMark+"-note", 2)
	keptNote := annot(4, keptMark+"-note", 3)
	bothNote := annot(5, keptMark+"-both", 2, 3)
	staleNote := annot(6, keptMark+"-there", 3)
	form := func(text string) pdfRef {
		return asObject(d, &pdfStream{
			Dict:    pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 1, 1}},
			Data:    []byte("% " + text + "\n"),
			Decoded: true,
		})
	}
	drawn, shownForm := form(removedMark+"-form"), form(keptMark+"-form")
	// A form with marked content of its own has a key of the parent tree, as a page has.
	d.objects[drawn.Num].Value.(*pdfStream).Dict["/StructParents"] = 8
	d.objects[shownForm.Num].Value.(*pdfStream).Dict["/StructParents"] = 9

	first := elem("/P", keptMark+"-first", pdfDict{"/Pg": pg(1), "/K": 0, "/ID": "idKept"})
	// Tied to page 2 alone, each in its own way.
	byID := elem("/P", removedMark+"-int", pdfDict{"/Pg": pg(2), "/K": 0, "/ID": "idGone"})
	byMCR := elem("/Span", removedMark+"-mcr", pdfDict{"/K": pdfArray{mcr(2, 1)}, "/ID": "idZ"})
	byOBJR := elem("/Link", removedMark+"-objr", pdfDict{"/K": objr(goneNote)})
	byXObject := elem("/Figure", removedMark+"-xobj", pdfDict{"/K": pdfArray{
		pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg(2), "/Obj": drawn},
	}})
	noKids := elem("/Figure", removedMark+"-nokids", pdfDict{"/Pg": pg(2)})
	byMCRObject := elem("/Span", removedMark+"-mcrobj", pdfDict{"/K": pdfArray{asObject(d, mcr(2, 6))}})
	inForm := elem("/Span", removedMark+"-inform", pdfDict{"/K": pdfArray{
		pdfDict{"/Type": pdfName("/MCR"), "/Pg": pg(2), "/Stm": drawn, "/MCID": 0},
	}})
	sect := elem("/Sect", removedMark+"-sect", pdfDict{"/K": pdfArray{byID, byMCR, byOBJR, byXObject, noKids, byMCRObject, inForm}})
	div := elem("/Div", removedMark+"-div", pdfDict{"/K": sect})
	// With content on a page that stays.
	span := elem("/P", keptMark+"-span", pdfDict{"/Pg": pg(1), "/K": pdfArray{
		1, mcr(2, 2), mcr(3, 0),
		pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Span"), "/Pg": pg(2), "/K": 4, "/ActualText": removedMark + "-inline"},
	}})
	moved := elem("/P", keptMark+"-moved", pdfDict{"/Pg": pg(2), "/K": pdfArray{3, mcr(3, 1)}})
	empty := elem("/Div", keptMark+"-empty", pdfDict{"/K": pdfArray{}})
	link := elem("/Link", keptMark+"-link", pdfDict{"/K": pdfArray{objr(keptNote)}})
	twice := elem("/Annot", keptMark+"-twice", pdfDict{"/Pg": pg(2), "/K": pdfArray{objr(bothNote)}})
	stale := elem("/Annot", keptMark+"-stale", pdfDict{"/K": pdfArray{
		pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg(2), "/Obj": staleNote},
	}})
	arrayed := elem("/P", keptMark+"-array", pdfDict{"/K": asObject(d, pdfArray{mcr(2, 5), mcr(3, 2)})})
	shown := elem("/Figure", keptMark+"-shown", pdfDict{"/K": pdfArray{
		pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg(3), "/Obj": shownForm},
	}})
	// An element with no page of its own is on its parent's.
	holder := elem("/Div", removedMark+"-holder", pdfDict{"/Pg": pg(2), "/K": pdfArray{
		elem("/Span", removedMark+"-heir", pdfDict{"/K": 7}),
	}})
	// An element of the section a second time: a tree is not to name one twice, and a damaged one does.
	doc := elem("/Document", keptMark+"-doc", pdfDict{"/K": pdfArray{first, div, span, moved, empty, link, twice, stale, arrayed, shown, holder, byMCR}})

	node := func(pairs string, lo, hi pdfValue, list pdfArray) pdfRef {
		return asObject(d, pdfDict{"/Limits": pdfArray{lo, hi}, pairs: list})
	}
	leafA := node("/Nums", 0, 1, pdfArray{
		0, asObject(d, pdfArray{first, span}),
		1, asObject(d, pdfArray{byID, byMCR, span, moved, pdfNull{}, arrayed, byMCRObject}),
	})
	leafGone := node("/Nums", 2, 2, pdfArray{2, byOBJR})
	// An entry naming an element of page 2 for content of page 3: the file is wrong there.
	leafB := node("/Nums", 3, 3, pdfArray{3, asObject(d, pdfArray{span, moved, arrayed, byID})})
	// The entry with the key 7 has the key of no annotation, and names an
	// element of page 2. The last two are the forms': the one drawn on page 2
	// with its element, the one drawn on page 3 with no element to name.
	leafD := node("/Nums", 4, 9, pdfArray{
		4, link, 5, twice, 6, stale, 7, byMCR,
		8, asObject(d, pdfArray{inForm}), 9, asObject(d, pdfArray{pdfNull{}}),
	})
	mid := node("/Kids", 2, 9, pdfArray{leafGone, leafB, leafD})
	// A node whose only change is in the leaf under it.
	parents := asObject(d, pdfDict{"/Kids": pdfArray{node("/Kids", 0, 1, pdfArray{leafA}), mid}})
	ids := asObject(d, pdfDict{"/Kids": pdfArray{
		node("/Names", "idGone", "idKept", pdfArray{"idGone", byID, "idKept", first}),
		node("/Names", "idZ", "idZ", pdfArray{"idZ", byMCR}),
	}})
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/StructTreeRoot"] = asObject(d, pdfDict{
		"/Type": pdfName("/StructTreeRoot"), "/K": doc, "/ParentTree": parents, "/IDTree": ids,
	})
	d.catalog["/MarkInfo"] = asObject(d, pdfDict{"/Marked": true})
	return d
}

var (
	handRemoved = []string{"-note", "-int", "-mcr", "-objr", "-xobj", "-form", "-nokids", "-mcrobj", "-inform", "-sect", "-div", "-inline", "-holder", "-heir"}
	handKept    = []string{"-first", "-span", "-moved", "-empty", "-link", "-twice", "-stale", "-array", "-shown", "-form", "-doc", "-note", "-both", "-there"}
)

// readTree reads a number or name tree as a file has it: the keys in order,
// with their values. It checks what the format asks of every node below the
// root: that it holds something, and that /Limits are its least and greatest
// keys.
func readTree(t *testing.T, d *Document, node pdfDict, pairs string, root bool) (keys, values []pdfValue) {
	t.Helper()
	if arr, ok := resolveRefToArray(d.objects, node[pairs]); ok {
		for i := 0; i+1 < len(arr); i += 2 {
			keys, values = append(keys, arr[i]), append(values, arr[i+1])
		}
	}
	kids, _ := resolveRefToArray(d.objects, node["/Kids"])
	for _, kid := range kids {
		sub, ok := resolveRefToDict(d.objects, kid)
		if !ok {
			t.Errorf("a kid of the tree is %#v, which is no node", kid)
			continue
		}
		k, v := readTree(t, d, sub, pairs, false)
		keys, values = append(keys, k...), append(values, v...)
	}
	if root {
		if _, ok := node["/Limits"]; ok {
			t.Error("the root of the tree has /Limits")
		}
		return keys, values
	}
	if len(keys) == 0 {
		t.Error("a node of the tree holds nothing")
		return keys, values
	}
	limits, _ := resolveRefToArray(d.objects, node["/Limits"])
	if want := (pdfArray{keys[0], keys[len(keys)-1]}); !reflect.DeepEqual(limits, want) {
		t.Errorf("/Limits %v of a node with the keys %v", limits, keys)
	}
	return keys, values
}

// elementsByText is every structure element object of a document by its
// /ActualText, which the fixtures make its name.
func elementsByText(d *Document) map[string]pdfDict {
	out := map[string]pdfDict{}
	for _, obj := range d.objects {
		if dict, ok := obj.Value.(pdfDict); ok && dictGetName(dict, "/Type") == "/StructElem" {
			out[dictGetString(dict, "/ActualText")] = dict
		}
	}
	return out
}

func TestDeletedPageTakesWhatStoodForItInTheStructure(t *testing.T) {
	builtAndOpened(t, structuredByHand, func(t *testing.T, d *Document) {
		before := saved(t, d)
		for _, name := range handRemoved {
			if !fileHolds(before, removedMark+name) {
				t.Fatalf("the file does not hold %q before the call: the case tests nothing", removedMark+name)
			}
		}
		mustT(t, d.DeletePage(2))
		file := saved(t, d)
		checkMarks(t, file, handRemoved, handKept)
		checkSavedFile(t, d, file)

		back := reopened(t, file)
		root, ok := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
		if !ok {
			t.Fatal("no structure tree in the saved file")
		}
		elems := elementsByText(back)
		name := func(v pdfValue) string {
			dict, _ := resolveRefToDict(back.objects, v)
			return strings.TrimPrefix(dictGetString(dict, "/ActualText"), keptMark)
		}

		parents, _ := resolveRefToDict(back.objects, root["/ParentTree"])
		keys, values := readTree(t, back, parents, "/Nums", true)
		if want := []pdfValue{0, 3, 4, 5, 6, 9}; !reflect.DeepEqual(keys, want) {
			t.Fatalf("the parent tree has the keys %v, want %v", keys, want)
		}
		if arr, _ := resolveRefToArray(back.objects, values[5]); !reflect.DeepEqual(arr, pdfArray{pdfNull{}}) {
			t.Errorf("the entry of the form drawn on page 3 is %v, want it as it was", arr)
		}
		for i, want := range [][]string{{"-first", "-span"}, {"-span", "-moved", "-array", ""}} {
			arr, _ := resolveRefToArray(back.objects, values[[]int{0, 1}[i]])
			var got []string
			for _, item := range arr {
				got = append(got, name(item))
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the parent tree gives page %d the elements %q, want %q", 1+2*i, got, want)
			}
			if i == 1 && len(arr) == 4 {
				if _, null := arr[3].(pdfNull); !null {
					t.Errorf("what named a removed element is %#v, want null", arr[3])
				}
			}
		}
		for i, want := range []string{"-link", "-twice", "-stale"} {
			if got := name(values[2+i]); got != want {
				t.Errorf("the parent tree gives the annotation with the key %v the element %q, want %q", keys[2+i], got, want)
			}
		}

		ids, _ := resolveRefToDict(back.objects, root["/IDTree"])
		keys, values = readTree(t, back, ids, "/Names", true)
		if want := []pdfValue{"idKept"}; !reflect.DeepEqual(keys, want) || name(values[0]) != "-first" {
			t.Errorf("the ID tree has %v, the first for %q: want %v for the first paragraph", keys, name(values[0]), want)
		}

		// The elements that stay, with what they are left with.
		kidsOf := func(text string) pdfArray {
			e, ok := elems[keptMark+text]
			if !ok {
				t.Fatalf("no element %q", text)
			}
			if arr, ok := resolveRefToArray(back.objects, e["/K"]); ok {
				return arr
			}
			return pdfArray{e["/K"]}
		}
		if k := kidsOf("-doc"); len(k) != 9 {
			t.Errorf("the document element has %d kids, want the 9 that stay", len(k))
		}
		if k := kidsOf("-shown"); len(k) != 1 {
			t.Errorf("the figure drawn on page 3 has the kids %v", k)
		}
		span := kidsOf("-span")
		if len(span) != 2 || span[0] != 1 {
			t.Errorf("the paragraph on pages 1 to 3 has the kids %v, want the id on page 1 and the reference on page 3", span)
		} else if ref, _ := span[1].(pdfDict); ref["/MCID"] != 0 {
			t.Errorf("its second kid is %v", span[1])
		}
		if _, ok := elems[keptMark+"-span"]["/Pg"].(pdfRef); !ok {
			t.Error("the paragraph on pages 1 to 3 lost its page, which stays")
		}
		for _, text := range []string{"-moved", "-twice"} {
			if pgv, has := elems[keptMark+text]["/Pg"]; has {
				t.Errorf("the element %q still names its page, which is gone: %v", text, pgv)
			}
		}
		if k := kidsOf("-moved"); len(k) != 1 {
			t.Errorf("the element that named page 2 and has content on page 3 has the kids %v, want the one on page 3", k)
		}
		if k := kidsOf("-array"); len(k) != 1 {
			t.Errorf("the element whose kids are an object has %v, want the one on page 3", k)
		}
		if k := kidsOf("-empty"); len(k) != 0 {
			t.Errorf("the element with no kids has %v", k)
		}
		for _, text := range []string{"-link", "-twice", "-stale"} {
			k := kidsOf(text)
			if len(k) != 1 {
				t.Errorf("the element %q has the kids %v, want its annotation", text, k)
				continue
			}
			ref, _ := k[0].(pdfDict)
			if a, ok := resolveRefToDict(back.objects, ref["/Obj"]); !ok || dictGetName(a, "/Subtype") != "/Text" {
				t.Errorf("the element %q refers to %v, which is no annotation of the file", text, ref["/Obj"])
			}
		}
	})
}

// Leaving a page out with Reorder deletes it, as DeletePages does; and the
// other ways of dropping what is not used prune the structure too.
func TestStructureIsPrunedHoweverThePageGoes(t *testing.T) {
	// inMemory fails for each element of page 2 the document still has.
	inMemory := func(t *testing.T, d *Document, after string) {
		t.Helper()
		for _, obj := range d.objects {
			if dict, ok := obj.Value.(pdfDict); ok && strings.HasPrefix(dictGetString(dict, "/ActualText"), removedMark) {
				t.Errorf("the document still has the element %q after %s", dictGetString(dict, "/ActualText"), after)
			}
		}
	}
	ways := map[string]func(t *testing.T, d *Document) []byte{
		"Reorder": func(t *testing.T, d *Document) []byte {
			mustT(t, d.Reorder([]int{3, 1}))
			return saved(t, d)
		},
		"RemoveUnusedObjects": func(t *testing.T, d *Document) []byte {
			mustT(t, d.DeletePage(2))
			d.RemoveUnusedObjects()
			inMemory(t, d, "RemoveUnusedObjects")
			return saved(t, d)
		},
		"many pages": func(t *testing.T, d *Document) []byte {
			for i := 0; i < 6; i++ {
				mustT(t, d.AddBlankPage(595, 842))
			}
			mustT(t, d.DeletePages(2, 4, 5, 6, 7, 8))
			return saved(t, d)
		},
		"linearized": func(t *testing.T, d *Document) []byte {
			mustT(t, d.DeletePage(2))
			var b bytes.Buffer
			_, err := d.WriteToLinearized(&b)
			mustT(t, err)
			return b.Bytes()
		},
		"appended": func(t *testing.T, d *Document) []byte {
			mustT(t, d.DeletePage(2))
			target := NewDocument(595, 842)
			mustT(t, target.Append(d))
			inMemory(t, d, "it was appended to another")
			return saved(t, target)
		},
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			builtAndOpened(t, structuredByHand, func(t *testing.T, d *Document) {
				checkMarks(t, way(t, d), handRemoved, handKept)
			})
		})
	}
}

// A page listed twice stays while one of its places does, and so does what
// stands for it.
func TestStructureOfAPageStillListedStays(t *testing.T) {
	d := structuredByHand(t)
	mustT(t, d.Reorder([]int{1, 2, 2, 3}))
	mustT(t, d.DeletePage(2))
	file := saved(t, d)
	for _, name := range handRemoved {
		if !fileHolds(file, removedMark+name) {
			t.Errorf("the saved file lost %q, of a page that is still there", removedMark+name)
		}
	}
}

// taggedDoc is a document of three pages tagged through the library: a
// paragraph on each of pages 1 and 3, and on page 2 a section with a figure
// and a linked paragraph.
type taggedDoc struct {
	d       *Document
	sect    *StructElement
	figure  *StructElement
	link    *StructElement
	parThre *StructElement
}

func taggedBySession(t *testing.T) *taggedDoc {
	t.Helper()
	d := pagesWithText(t, 3)
	tc := d.TaggedContent()
	tc.SetTitle("Tagged")
	tc.SetLanguage("en")
	out := &taggedDoc{d: d}
	tag := func(page int, parent *StructElement, typ StructType, text string) *StructElement {
		p := pageOf(t, d, page)
		e, err := p.TagContent(parent, typ, func() error {
			return p.AddText("shown", TextStyle{Size: 12}, Rectangle{LLX: 50, LLY: 400, URX: 400, URY: 500})
		})
		mustT(t, err)
		e.SetActualText(text)
		return e
	}
	tag(1, nil, StructP, keptMark+"-one")
	out.sect = tc.Root().AddChild(StructSect)
	out.sect.dict["/T"] = removedMark + "-sect"
	out.figure = tag(2, out.sect, StructFigure, removedMark+"-figure")
	out.link = tag(2, out.sect, StructLink, removedMark+"-link")
	note := NewLinkAnnotation(pageOf(t, d, 2), Rectangle{LLX: 50, LLY: 700, URX: 150, URY: 720})
	note.SetContents(removedMark + "-annot")
	mustT(t, pageOf(t, d, 2).Annotations().Add(note))
	mustT(t, out.link.AddObjectReference(note))
	out.parThre = tag(3, nil, StructP, keptMark+"-three")
	rep, err := d.ConvertToPDFUA()
	mustT(t, err)
	if !rep.Conformant {
		t.Fatalf("the document is not PDF/UA to begin with: %+v", rep.Issues)
	}
	return out
}

var (
	sessionRemoved = []string{"-sect", "-figure", "-link", "-annot"}
	sessionKept    = []string{"-one", "-three"}
)

func TestDeletedPageTakesItsElementsOfATreeBuiltHere(t *testing.T) {
	td := taggedBySession(t)
	d := td.d
	before := saved(t, d)
	for _, name := range sessionRemoved {
		if !fileHolds(before, removedMark+name) {
			t.Fatalf("the file does not hold %q before the call", removedMark+name)
		}
	}
	mustT(t, d.DeletePage(2))
	file := saved(t, d)
	checkMarks(t, file, sessionRemoved, sessionKept)
	checkSavedFile(t, d, file)

	back := reopened(t, file)
	root, _ := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
	parents, _ := resolveRefToDict(back.objects, root["/ParentTree"])
	keys, values := readTree(t, back, parents, "/Nums", true)
	if len(keys) != 2 {
		t.Fatalf("the parent tree has the keys %v, want one for each page that stays", keys)
	}
	for i, p := range back.pages {
		if got := p.Value.(pdfDict)["/StructParents"]; got != keys[i] {
			t.Errorf("page %d has the key %v, the parent tree %v", i+1, got, keys[i])
		}
		arr, _ := resolveRefToArray(back.objects, values[i])
		if len(arr) != 1 {
			t.Errorf("page %d has %d elements in the parent tree, want 1", i+1, len(arr))
		}
	}
	if rep := back.ValidatePDFUA(); len(rep.Issues) != 0 {
		t.Errorf("the saved file is not the tagged document it was: %+v", rep.Issues)
	}
}

// The element of a deleted page is told from one in the document, by what it
// refuses, once the document was saved.
func TestElementOfADeletedPageRefusesContent(t *testing.T) {
	td := taggedBySession(t)
	d := td.d
	mustT(t, d.DeletePage(2))
	saved(t, d)
	objects := len(d.objects)
	p := pageOf(t, d, 1)
	draw := func() error { return p.AddText("more", TextStyle{Size: 12}, removedRect) }
	if _, err := p.TagContent(td.sect, StructP, draw); err == nil {
		t.Error("TagContent under a section that is gone: want an error")
	}
	child := td.sect.AddChild(StructDiv)
	child.SetAlt("of nothing")
	if _, err := p.TagContent(child, StructP, draw); err == nil {
		t.Error("TagContent under a child of a section that is gone: want an error")
	}
	note := NewLinkAnnotation(p, Rectangle{LLX: 50, LLY: 700, URX: 150, URY: 720})
	mustT(t, p.Annotations().Add(note))
	if err := td.link.AddObjectReference(note); err == nil {
		t.Error("AddObjectReference of an element that is gone: want an error")
	}
	if _, tagged := note.annotationBaseRef().dict["/StructParent"]; tagged {
		t.Error("the annotation was given a key of the parent tree by the call that failed")
	}
	if got := len(d.objects) - 1; got != objects { // the annotation alone
		t.Errorf("the calls that failed left %d objects", got-objects)
	}
	// The root is there whatever it is left with.
	if _, err := p.TagContent(nil, StructP, draw); err != nil {
		t.Errorf("TagContent under the root: %v", err)
	}
}

// Until the document is saved a section whose pages are gone is still there,
// and content tagged under it then keeps it.
func TestSectionGivenContentAfterItsPageWentStays(t *testing.T) {
	td := taggedBySession(t)
	d := td.d
	mustT(t, d.DeletePage(2))
	p := pageOf(t, d, 1)
	e, err := p.TagContent(td.sect, StructP, func() error { return p.AddText("more", TextStyle{Size: 12}, removedRect) })
	mustT(t, err)
	e.SetActualText(keptMark + "-late")
	_, err = d.ConvertToPDFUA() // the font of the text just drawn
	mustT(t, err)
	file := saved(t, d)
	checkMarks(t, file, []string{"-figure", "-link", "-annot"}, []string{"-one", "-three", "-late"})
	if !fileHolds(file, removedMark+"-sect") {
		t.Error("the section with content on page 1 is gone")
	}
	checkSavedFile(t, d, file)
	if rep := reopened(t, file).ValidatePDFUA(); len(rep.Issues) != 0 {
		t.Errorf("the saved file is not the tagged document it was: %+v", rep.Issues)
	}
}

// With every page that had content gone the root has no kids, and takes the
// next one.
func TestRootLeftWithNothingTakesContentAgain(t *testing.T) {
	d := pagesWithText(t, 2)
	tc := d.TaggedContent()
	p := pageOf(t, d, 2)
	e, err := p.TagContent(nil, StructP, func() error { return p.AddText("x", TextStyle{Size: 12}, removedRect) })
	mustT(t, err)
	e.SetActualText(removedMark)
	mustT(t, d.DeletePage(2))
	checkMarks(t, saved(t, d), []string{""}, nil)
	if _, ok := d.objects[tc.Root().objID]; !ok {
		t.Fatal("the root element is gone")
	}
	p = pageOf(t, d, 1)
	e, err = p.TagContent(nil, StructP, func() error { return p.AddText("y", TextStyle{Size: 12}, removedRect) })
	mustT(t, err)
	e.SetActualText(keptMark)
	file := saved(t, d)
	checkMarks(t, file, []string{""}, []string{""})
	checkSavedFile(t, d, file)
}

// pageMCIDs is the marked-content ids of a page's content, in order.
func pageMCIDs(t *testing.T, p *Page) []int {
	t.Helper()
	data, err := p.contentStreams()
	mustT(t, err)
	ops, err := parseContentStream(data)
	mustT(t, err)
	var out []int
	for _, op := range ops {
		if op.Operator == "BDC" {
			out = append(out, bdcMCID(p.doc.objects, p.pageResources(), op.Operands))
		}
	}
	return out
}

// A page keeps its marked-content ids and its key of the parent tree when
// the pages before it are deleted, inserted or put in another order: they
// were kept by page number, and the page that took the number of another
// went on from that one's ids under a key of its own.
func TestTaggingFollowsThePageNotItsNumber(t *testing.T) {
	moves := map[string]struct {
		move func(d *Document) error
		now  int // where page 3 is afterwards
	}{
		"deleted before":  {func(d *Document) error { return d.DeletePage(2) }, 2},
		"inserted before": {func(d *Document) error { return d.InsertBlankPage(1, 595, 842) }, 4},
		"reordered":       {func(d *Document) error { return d.Reorder([]int{3, 1, 2}) }, 1},
	}
	for name, m := range moves {
		t.Run(name, func(t *testing.T) {
			td := taggedBySession(t)
			d := td.d
			key := d.pages[2].Value.(pdfDict)["/StructParents"]
			mustT(t, m.move(d))
			p := pageOf(t, d, m.now)
			e, err := p.TagContent(nil, StructP, func() error { return p.AddText("again", TextStyle{Size: 12}, removedRect) })
			mustT(t, err)
			e.SetActualText(keptMark + "-again")

			back := reopened(t, saved(t, d))
			p = pageOf(t, back, m.now)
			if got := pageMCIDs(t, p); !reflect.DeepEqual(got, []int{0, 1}) {
				t.Errorf("the page has the marked-content ids %v, want 0 and 1", got)
			}
			if got := p.pageDict()["/StructParents"]; got != key {
				t.Errorf("the page has the key %v, it had %v", got, key)
			}
			root, _ := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
			parents, _ := resolveRefToDict(back.objects, root["/ParentTree"])
			keys, values := readTree(t, back, parents, "/Nums", true)
			var texts []string
			for i, k := range keys {
				if k != key {
					continue
				}
				arr, _ := resolveRefToArray(back.objects, values[i])
				for _, item := range arr {
					dict, _ := resolveRefToDict(back.objects, item)
					texts = append(texts, dictGetString(dict, "/ActualText"))
				}
			}
			if want := []string{keptMark + "-three", keptMark + "-again"}; !reflect.DeepEqual(texts, want) {
				t.Errorf("the parent tree gives the page the elements %q, want %q", texts, want)
			}
		})
	}
}

// The checks that read the structure do not see what stood for a deleted
// page, saved or not.
func TestChecksDoNotSeeTheElementsOfADeletedPage(t *testing.T) {
	d := pagesWithText(t, 2)
	tc := d.TaggedContent()
	tc.SetTitle("Tagged")
	tc.SetLanguage("en")
	for n := 1; n <= 2; n++ {
		p := pageOf(t, d, n)
		e, err := p.TagContent(nil, StructFigure, func() error { return p.AddText("x", TextStyle{Size: 12}, removedRect) })
		mustT(t, err)
		if n == 1 {
			e.SetAlt("described")
		}
	}
	if figs, err := d.FiguresNeedingAltText(); err != nil || len(figs) != 1 {
		t.Fatalf("before the page is deleted: %d figures without a description (%v), want 1", len(figs), err)
	}
	reported := false
	for _, issue := range d.ValidatePDFUA().Issues {
		reported = reported || issue.Rule == "UA_FIGURE_NO_ALT"
	}
	if !reported {
		t.Fatal("before the page is deleted: want the figure without a description reported")
	}
	for name, check := range map[string]func(d *Document){
		"FiguresNeedingAltText": func(d *Document) {
			if figs, err := d.FiguresNeedingAltText(); err != nil || len(figs) != 0 {
				t.Errorf("%d figures without a description (%v), want none", len(figs), err)
			}
		},
		"ValidatePDFUA": func(d *Document) {
			for _, issue := range d.ValidatePDFUA().Issues {
				if issue.Rule == "UA_FIGURE_NO_ALT" {
					t.Errorf("reported: %+v", issue)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			again := reopened(t, saved(t, d))
			mustT(t, again.DeletePage(2))
			check(again)
		})
	}
}

// A tree whose every element stood for the deleted page is left with a root
// that has no kids, and trees that hold no pairs.
func TestStructureLeftWithNothing(t *testing.T) {
	builtAndOpened(t, func(t *testing.T) *Document {
		d := pagesWithText(t, 2)
		page := d.pages[1]
		page.Value.(pdfDict)["/StructParents"] = 0
		only := asObject(d, pdfDict{
			"/Type": pdfName("/StructElem"), "/S": pdfName("/P"), "/Pg": pdfRef{Num: page.Num}, "/K": 0,
			"/ActualText": removedMark, "/ID": "only",
		})
		// One tree with its kids in an object, the other with its pairs in one and no kids.
		parents := asObject(d, pdfDict{"/Kids": asObject(d, pdfArray{
			asObject(d, pdfDict{"/Limits": pdfArray{0, 0}, "/Nums": pdfArray{0, asObject(d, pdfArray{only})}}),
		})})
		ids := asObject(d, pdfDict{"/Names": asObject(d, pdfArray{"only", only})})
		d.catalog = pdfDict{"/StructTreeRoot": asObject(d, pdfDict{
			"/Type": pdfName("/StructTreeRoot"), "/K": only, "/ParentTree": parents, "/IDTree": ids,
		})}
		return d
	}, func(t *testing.T, d *Document) {
		mustT(t, d.DeletePage(2))
		file := saved(t, d)
		checkMarks(t, file, []string{""}, nil)
		checkSavedFile(t, d, file)
		back := reopened(t, file)
		root, ok := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
		if !ok {
			t.Fatal("no structure tree in the saved file")
		}
		if k, has := root["/K"]; has {
			t.Errorf("the root has the kids %v", k)
		}
		for entry, pairs := range map[string]string{"/ParentTree": "/Nums", "/IDTree": "/Names"} {
			tree, _ := resolveRefToDict(back.objects, root[entry])
			list, ok := resolveRefToArray(back.objects, tree[pairs])
			if !ok || len(list) != 0 || len(tree) != 1 {
				t.Errorf("%s is %v, want one with no pairs and nothing else", entry, tree)
			}
		}
	})
}

// TaggedContent gives a document that has a structure tree a new one; the
// one of the file is not saved beside it.
func TestStructureTreeReplacedIsNotSaved(t *testing.T) {
	d := reopened(t, saved(t, structuredByHand(t)))
	d.TaggedContent().Root().dict["/T"] = keptMark
	file := saved(t, d)
	for _, name := range append(append([]string{}, handRemoved[1:]...), "-first", "-doc") {
		mark := removedMark + name
		if name == "-first" || name == "-doc" {
			mark = keptMark + name
		}
		if name != "-form" && fileHolds(file, mark) {
			t.Errorf("the saved file still holds %q, of the tree that was replaced", mark)
		}
	}
	if !fileHolds(file, keptMark) {
		t.Error("the saved file lost the new tree")
	}
	back := reopened(t, file)
	if n := back.RemoveUnusedObjects(); n != 0 {
		t.Errorf("the saved file has %d objects nothing uses", n)
	}
}

// formOnPages is a document of three pages with a form as another producer
// may write it, and as this library does: fields that are their own widget,
// fields with widgets on several pages, fields under fields.
func formOnPages(t *testing.T) *Document {
	t.Helper()
	d := pagesWithText(t, 3)
	f := d.Form()
	text := func(page int, name, value string) {
		fld, err := f.AddTextField(page, Rectangle{LLX: 50, LLY: 500, URX: 250, URY: 520}, name)
		mustT(t, err)
		mustT(t, fld.SetValue(value))
	}
	text(1, "stays", keptMark+"-own")
	text(2, "goes", removedMark+"-own")
	_, err := f.AddRadioGroup("radio", []RadioItem{
		{PageNum: 1, Rect: Rectangle{LLX: 50, LLY: 300, URX: 70, URY: 320}, Export: keptMark + "-radio"},
		{PageNum: 2, Rect: Rectangle{LLX: 50, LLY: 300, URX: 70, URY: 320}, Export: removedMark + "-radio"},
	})
	mustT(t, err)
	_, err = f.AddRadioGroup("radiogone", []RadioItem{
		{PageNum: 2, Rect: Rectangle{LLX: 150, LLY: 300, URX: 170, URY: 320}, Export: removedMark + "-group"},
	})
	mustT(t, err)

	form, _ := resolveRefToDict(d.objects, d.catalog["/AcroForm"])
	fields, _ := resolveRefToArray(d.objects, form["/Fields"])
	onPage := func(page int, ref pdfRef) {
		dict := d.pages[page-1].Value.(pdfDict)
		list, _ := resolveRefToArray(d.objects, dict["/Annots"])
		dict["/Annots"] = append(append(pdfArray{}, list...), ref)
	}
	widget := func(parent pdfRef, tu string, pages ...int) pdfRef {
		ref := asObject(d, pdfDict{
			"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"), "/Rect": pdfArray{300, 500, 400, 520},
			"/Parent": parent, "/TU": tu,
		})
		for _, p := range pages {
			onPage(p, ref)
		}
		return ref
	}
	field := func(name, value string, entries pdfDict) pdfRef {
		entries["/FT"] = pdfName("/Tx")
		entries["/T"] = name
		entries["/V"] = value
		return asObject(d, entries)
	}
	// A field under a field, each level left with nothing.
	inner := field("inner", removedMark+"-inner", pdfDict{})
	innerDict := d.objects[inner.Num].Value.(pdfDict)
	innerDict["/Kids"] = pdfArray{widget(inner, removedMark+"-innerwidget", 2)}
	// Its widget does not name it: nothing but the form leads to the field.
	delete(d.objects[innerDict["/Kids"].(pdfArray)[0].(pdfRef).Num].Value.(pdfDict), "/Parent")
	outer := asObject(d, pdfDict{"/T": removedMark + "-outer", "/Kids": pdfArray{inner}})
	innerDict["/Parent"] = outer
	// A group that keeps one of its fields.
	left := field("left", keptMark+"-left", pdfDict{})
	d.objects[left.Num].Value.(pdfDict)["/Kids"] = pdfArray{widget(left, keptMark+"-leftwidget", 3)}
	right := field("right", removedMark+"-right", pdfDict{"/Subtype": pdfName("/Widget"), "/Rect": pdfArray{300, 400, 400, 420}})
	onPage(2, right)
	group := asObject(d, pdfDict{"/T": keptMark + "-group", "/Kids": asObject(d, pdfArray{left, right})})
	// A field with no widget, which no page shows.
	hidden := field("hidden", keptMark+"-hidden", pdfDict{"/Kids": pdfArray{}})
	// A field whose widget two pages list.
	twice := field("twice", keptMark+"-twice", pdfDict{"/Subtype": pdfName("/Widget"), "/Rect": pdfArray{300, 300, 400, 320}})
	onPage(2, twice)
	onPage(3, twice)
	// A widget of the page that the form names without /Subtype.
	bare := asObject(d, pdfDict{"/FT": pdfName("/Tx"), "/T": "bare", "/V": removedMark + "-bare", "/Rect": pdfArray{300, 200, 400, 220}})
	onPage(2, bare)

	form["/Fields"] = append(append(pdfArray{}, fields...), outer, group, hidden, twice, bare)
	goes := fields[1]
	form["/CO"] = asObject(d, pdfArray{fields[0], goes, right, left, inner})
	return d
}

var (
	formRemoved = []string{"-own", "-radio", "-group", "-inner", "-innerwidget", "-outer", "-right", "-bare"}
	formKept    = []string{"-own", "-radio", "-left", "-leftwidget", "-group", "-hidden", "-twice"}
)

func TestDeletedPageTakesItsFormFields(t *testing.T) {
	builtAndOpened(t, formOnPages, func(t *testing.T, d *Document) {
		before := saved(t, d)
		for _, name := range formRemoved {
			if !fileHolds(before, removedMark+name) {
				t.Fatalf("the file does not hold %q before the call: the case tests nothing", removedMark+name)
			}
		}
		names := func(d *Document) []string {
			var out []string
			for _, f := range d.Form().Fields() {
				out = append(out, f.FullName())
			}
			return out
		}
		want := []string{"stays", "radio", keptMark + "-group.left", "hidden", "twice"}
		mustT(t, d.DeletePage(2))
		// Before any save: reading the form takes the fields out of it.
		if got := names(d); !reflect.DeepEqual(got, want) {
			t.Errorf("the form has the fields %q after the page was deleted, want %q", got, want)
		}
		file := saved(t, d)
		checkMarks(t, file, formRemoved, formKept)
		checkSavedFile(t, d, file)

		back := reopened(t, file)
		if got := names(back); !reflect.DeepEqual(got, want) {
			t.Errorf("the saved file has the fields %q, want %q", got, want)
		}
		form, _ := resolveRefToDict(back.objects, back.catalog["/AcroForm"])
		order, _ := resolveRefToArray(back.objects, form["/CO"])
		var calc []string
		for _, item := range order {
			dict, _ := resolveRefToDict(back.objects, item)
			calc = append(calc, dictGetString(dict, "/T"))
		}
		if want := []string{"stays", "left"}; !reflect.DeepEqual(calc, want) {
			t.Errorf("the calculation order is %q, want %q", calc, want)
		}
		radio := back.Form().Field("radio").(*RadioButtonField)
		if got := len(radio.node.widgets); got != 1 {
			t.Errorf("the radio group has %d buttons, want the one on page 1", got)
		}
		// Every widget the form has is on a page.
		listed := map[string]bool{}
		for _, p := range back.pages {
			annots, _ := resolveRefToArray(back.objects, p.Value.(pdfDict)["/Annots"])
			for _, a := range annots {
				dict, _ := resolveRefToDict(back.objects, a)
				listed[dictIdentity(dict)] = true
			}
		}
		for _, n := range back.Form().leaves {
			for _, w := range n.widgets {
				if n.fullName != "hidden" && !listed[dictIdentity(w)] {
					t.Errorf("the field %q has a widget no page lists", n.fullName)
				}
			}
		}
	})
}

func TestFormFieldsGoHoweverThePageGoes(t *testing.T) {
	ways := map[string]func(d *Document) error{
		"Reorder": func(d *Document) error { return d.Reorder([]int{3, 1}) },
		"many pages": func(d *Document) error {
			for i := 0; i < 6; i++ {
				if err := d.AddBlankPage(595, 842); err != nil {
					return err
				}
			}
			return d.DeletePages(2, 4, 5, 6, 7, 8)
		},
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			d := formOnPages(t)
			mustT(t, way(d))
			checkMarks(t, saved(t, d), formRemoved, formKept)
		})
	}
}

// A page with no widget of a field leaves the form as it is, to the array:
// the form is not walked for such a page.
func TestDeletingAPageWithoutFieldsLeavesTheForm(t *testing.T) {
	d := formOnPages(t)
	mustT(t, d.Reorder([]int{1, 2, 3, 3}))
	form, _ := resolveRefToDict(d.objects, d.catalog["/AcroForm"])
	fields := form["/Fields"].(pdfArray)
	order := form["/CO"]
	count := len(d.Form().Fields())
	mustT(t, d.DeletePage(4)) // listed twice: it stays
	mustT(t, d.AddBlankPage(595, 842))
	mustT(t, d.DeletePage(4)) // no annotation
	mustT(t, d.AddBlankPage(595, 842))
	note := NewLinkAnnotation(pageOf(t, d, 4), Rectangle{LLX: 50, LLY: 700, URX: 150, URY: 720})
	mustT(t, pageOf(t, d, 4).Annotations().Add(note))
	mustT(t, d.DeletePage(4)) // an annotation that is no widget
	if got := len(d.Form().Fields()); got != count {
		t.Errorf("the form has %d fields, it had %d", got, count)
	}
	now, _ := form["/Fields"].(pdfArray)
	if len(now) != len(fields) || &now[0] != &fields[0] || !reflect.DeepEqual(form["/CO"], order) {
		t.Error("the form was written anew for a page with none of its fields")
	}
}

// The fields of deleted pages are taken out when the form is next read, and
// not by each call: every way of reading it has to do that first.
func TestFieldsOfDeletedPagesGoBeforeTheFormIsRead(t *testing.T) {
	// holds lists the fields and widgets of page 2 the document still has.
	holds := func(d *Document) []string {
		var out []string
		for _, obj := range d.objects {
			dict, _ := obj.Value.(pdfDict)
			for _, key := range []string{"/V", "/T", "/TU"} {
				if text := dictGetString(dict, key); strings.HasPrefix(text, removedMark) {
					out = append(out, text)
				}
			}
		}
		sort.Strings(out)
		return out
	}
	names := func(d *Document) []string {
		var out []string
		for _, f := range d.Form().Fields() {
			out = append(out, f.FullName())
		}
		return out
	}

	t.Run("RemoveUnusedObjects", func(t *testing.T) {
		d := formOnPages(t)
		if len(holds(d)) == 0 {
			t.Fatal("the document has no field of page 2 before the call: the case tests nothing")
		}
		mustT(t, d.DeletePage(2))
		d.RemoveUnusedObjects()
		if got := holds(d); len(got) != 0 {
			t.Errorf("the document still has %q", got)
		}
	})
	t.Run("pages deleted one by one", func(t *testing.T) {
		d := formOnPages(t)
		mustT(t, d.AddBlankPage(595, 842))
		for _, n := range []int{4, 2, 2} { // the blank page, page 2, and what was page 3
			mustT(t, d.DeletePage(n))
		}
		// With page 3 went the other place of the field two pages listed.
		if got, want := names(d), []string{"stays", "radio", "hidden"}; !reflect.DeepEqual(got, want) {
			t.Errorf("the form has the fields %q, want %q", got, want)
		}
		file := saved(t, d)
		checkMarks(t, file, append([]string{"-left", "-leftwidget", "-twice"}, formRemoved...), []string{"-own", "-radio", "-hidden"})
		checkSavedFile(t, d, file)
	})
	t.Run("a page added in its place", func(t *testing.T) {
		// What was recorded for the page deleted is not held against the one
		// that took its number.
		d := formOnPages(t)
		mustT(t, d.DeletePage(2))
		mustT(t, d.InsertBlankPage(2, 595, 842))
		fld, err := d.Form().AddTextField(2, Rectangle{LLX: 50, LLY: 500, URX: 250, URY: 520}, "new")
		mustT(t, err)
		mustT(t, fld.SetValue(keptMark+"-new"))
		want := []string{"stays", "radio", keptMark + "-group.left", "hidden", "twice", "new"}
		if got := names(reopened(t, saved(t, d))); !reflect.DeepEqual(got, want) {
			t.Errorf("the saved file has the fields %q, want %q", got, want)
		}
	})
	t.Run("signatures", func(t *testing.T) {
		d := pagesWithText(t, 2)
		var fields pdfArray
		for n, name := range []string{"kept", "gone"} {
			ref := asObject(d, pdfDict{
				"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"), "/Rect": pdfArray{0, 0, 0, 0},
				"/FT": pdfName("/Sig"), "/T": name, "/V": pdfDict{"/Type": pdfName("/Sig")},
			})
			d.pages[n].Value.(pdfDict)["/Annots"] = pdfArray{ref}
			fields = append(fields, ref)
		}
		if d.catalog == nil {
			d.catalog = pdfDict{}
		}
		d.catalog["/AcroForm"] = pdfDict{"/Fields": fields}
		if got, want := d.SignatureNames(), []string{"kept", "gone"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("the document has the signatures %q before the call, want %q", got, want)
		}
		mustT(t, d.DeletePage(2))
		if got, want := d.SignatureNames(), []string{"kept"}; !reflect.DeepEqual(got, want) {
			t.Errorf("the document has the signatures %q, want %q", got, want)
		}
	})
}

// Reading a document from several goroutines is allowed, and the first read
// of the form after a page was deleted takes its fields out.
func TestFormReadFromSeveralGoroutinesAfterAPageWasDeleted(t *testing.T) {
	d := reopened(t, saved(t, formOnPages(t)))
	mustT(t, d.DeletePage(2))
	counts := make([]int, 8)
	var wg sync.WaitGroup
	for i := range counts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			counts[i] = len(d.Form().Fields()) + len(d.SignatureNames())
		}()
	}
	wg.Wait()
	for i, n := range counts {
		if n != 5 {
			t.Errorf("goroutine %d read %d fields, want 5", i, n)
		}
	}
}
