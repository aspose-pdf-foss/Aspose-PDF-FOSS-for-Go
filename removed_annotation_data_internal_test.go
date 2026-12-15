// SPDX-License-Identifier: MIT

package asposepdf

import (
	"reflect"
	"strings"
	"testing"
)

// What a deleted annotation or form field leaves in the structure tree of a
// tagged document: the object reference of the element that stood for it,
// and its entry in the parent tree. removed_page_data_internal_test.go has
// the same for a deleted page.

// annotatedByHand is a tagged document of two pages as another producer may
// write it, with two links and two form fields on page 1 and an element for
// each. What stands for the link and the field that the cases delete carries
// removedMark; the rest carries keptMark.
func annotatedByHand(t *testing.T) *Document {
	t.Helper()
	d := pagesWithText(t, 2)
	page := pageOf(t, d, 1)
	link := func(text string, y float64) pdfRef {
		a := NewLinkAnnotation(page, Rectangle{LLX: 50, LLY: y, URX: 150, URY: y + 20})
		a.SetContents(text)
		mustT(t, page.Annotations().Add(a))
		return pdfRef{Num: a.annotationBaseRef().objID}
	}
	goneLink, keptLink := link(removedMark+"-annot", 700), link(keptMark+"-annot", 650)
	field := func(name, value string, y float64) pdfRef {
		f, err := d.Form().AddTextField(1, Rectangle{LLX: 50, LLY: y, URX: 250, URY: y + 20}, name)
		mustT(t, err)
		mustT(t, f.SetValue(value))
		for num, obj := range d.objects {
			if dict, ok := obj.Value.(pdfDict); ok && dictGetString(dict, "/T") == name {
				return pdfRef{Num: num}
			}
		}
		t.Fatalf("no object for the field %q", name)
		return pdfRef{}
	}
	goneField, keptField := field("fgone", removedMark+"-value", 500), field("fkept", keptMark+"-value", 450)
	for key, ref := range []pdfRef{goneLink, keptLink, goneField, keptField} {
		d.objects[ref.Num].Value.(pdfDict)["/StructParent"] = key + 1
	}
	d.pages[0].Value.(pdfDict)["/StructParents"] = 0

	elem := func(s, text string, entries pdfDict) pdfRef {
		entries["/Type"] = pdfName("/StructElem")
		entries["/S"] = pdfName(s)
		entries["/ActualText"] = text
		return asObject(d, entries)
	}
	objr := func(obj pdfRef) pdfDict { return pdfDict{"/Type": pdfName("/OBJR"), "/Obj": obj} }
	pg := pdfRef{Num: d.pages[0].Num}

	// The link's own element, its one kid written in place of the array,
	// under a section that holds nothing else.
	only := elem("/Link", removedMark+"-only", pdfDict{"/K": objr(goneLink)})
	sect := elem("/Sect", removedMark+"-sect", pdfDict{"/K": pdfArray{only}})
	// An element with content of the page beside a reference to the link.
	mixed := elem("/Link", keptMark+"-mixed", pdfDict{"/Pg": pg, "/K": pdfArray{0, objr(goneLink)}})
	other := elem("/Link", keptMark+"-other", pdfDict{"/K": pdfArray{objr(keptLink)}})
	formGone := elem("/Form", removedMark+"-form", pdfDict{"/K": pdfArray{
		pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg, "/Obj": goneField},
	}})
	formKept := elem("/Form", keptMark+"-form", pdfDict{"/K": pdfArray{objr(keptField)}})
	doc := elem("/Document", keptMark+"-doc", pdfDict{"/K": pdfArray{sect, mixed, other, formGone, formKept}})

	parents := asObject(d, pdfDict{"/Nums": pdfArray{
		0, asObject(d, pdfArray{mixed}), 1, only, 2, other, 3, formGone, 4, formKept,
	}})
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/StructTreeRoot"] = asObject(d, pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": doc, "/ParentTree": parents})
	d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}
	// The page's annotations and the form's fields as objects, as many
	// producers write them: an array rewritten is rewritten there.
	pageDict := d.pages[0].Value.(pdfDict)
	pageDict["/Annots"] = asObject(d, pageDict["/Annots"])
	form, _ := resolveRefToDict(d.objects, d.catalog["/AcroForm"])
	form["/Fields"] = asObject(d, form["/Fields"])
	return d
}

// annotationWith returns the annotation of page 1 with the given contents.
func annotationWith(t *testing.T, d *Document, contents string) (Annotation, int) {
	t.Helper()
	for i, a := range pageOf(t, d, 1).Annotations().All() {
		if dictGetString(a.annotationBaseRef().dict, "/Contents") == contents {
			return a, i
		}
	}
	t.Fatalf("no annotation %q on page 1", contents)
	return nil, 0
}

// checkStructureLeft saves d and reads the structure of the saved file: the
// texts of its elements, and the keys of its parent tree.
func checkStructureLeft(t *testing.T, d *Document, removed, kept []string, wantKeys []pdfValue) *Document {
	t.Helper()
	file := saved(t, d)
	checkMarks(t, file, removed, kept)
	checkSavedFile(t, d, file)
	back := reopened(t, file)
	root, ok := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
	if !ok {
		t.Fatal("no structure tree in the saved file")
	}
	parents, _ := resolveRefToDict(back.objects, root["/ParentTree"])
	keys, values := readTree(t, back, parents, "/Nums", true)
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Errorf("the parent tree has the keys %v, want %v", keys, wantKeys)
	}
	for i, v := range values {
		if _, ok := resolveRef(back.objects, v).(pdfNull); ok || resolveRef(back.objects, v) == nil {
			t.Errorf("the parent tree's entry %v names no object", keys[i])
		}
	}
	return back
}

func TestDeletedAnnotationTakesWhatStoodForItInTheStructure(t *testing.T) {
	ways := map[string]func(t *testing.T, d *Document){
		"Delete": func(t *testing.T, d *Document) {
			a, _ := annotationWith(t, d, removedMark+"-annot")
			if !pageOf(t, d, 1).Annotations().Delete(a) {
				t.Fatal("Delete did not find the annotation")
			}
		},
		"DeleteAt": func(t *testing.T, d *Document) {
			_, i := annotationWith(t, d, removedMark+"-annot")
			mustT(t, pageOf(t, d, 1).Annotations().DeleteAt(i))
		},
		"Flatten": func(t *testing.T, d *Document) {
			a, _ := annotationWith(t, d, removedMark+"-annot")
			mustT(t, a.Flatten())
		},
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			builtAndOpened(t, annotatedByHand, func(t *testing.T, d *Document) {
				before := saved(t, d)
				for _, mark := range []string{"-annot", "-only", "-sect"} {
					if !fileHolds(before, removedMark+mark) {
						t.Fatalf("the file does not hold %q before the call: the case tests nothing", removedMark+mark)
					}
				}
				way(t, d)
				back := checkStructureLeft(t, d,
					[]string{"-annot", "-only", "-sect"},
					[]string{"-annot", "-mixed", "-other", "-form", "-value", "-doc"},
					[]pdfValue{0, 2, 3, 4})
				elems := elementsByText(back)
				if k, _ := resolveRefToArray(back.objects, elems[keptMark+"-mixed"]["/K"]); !reflect.DeepEqual(k, pdfArray{0}) {
					t.Errorf("the element with content beside the link has the kids %v, want its content alone", k)
				}
				if k, _ := resolveRefToArray(back.objects, elems[keptMark+"-doc"]["/K"]); len(k) != 4 {
					t.Errorf("the document element has %d kids, want the 4 that stay", len(k))
				}
				if _, ok := elems[removedMark+"-form"]; !ok {
					t.Error("the element of a field that stays is gone")
				}
			})
		})
	}
}

func TestRemovedFieldTakesWhatStoodForItInTheStructure(t *testing.T) {
	ways := map[string]func(t *testing.T, d *Document){
		"RemoveField": func(t *testing.T, d *Document) {
			if !d.Form().RemoveField("fgone") {
				t.Fatal("RemoveField did not find the field")
			}
		},
		"Field.Flatten": func(t *testing.T, d *Document) {
			mustT(t, d.Form().Field("fgone").(*TextBoxField).Flatten())
		},
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			builtAndOpened(t, annotatedByHand, func(t *testing.T, d *Document) {
				way(t, d)
				removed := []string{"-form"}
				if name == "RemoveField" {
					removed = append(removed, "-value") // a flattened field leaves its value drawn on the page
				}
				back := checkStructureLeft(t, d, removed,
					[]string{"-annot", "-mixed", "-other", "-form", "-value", "-doc"},
					[]pdfValue{0, 1, 2, 4})
				if k, _ := resolveRefToArray(back.objects, elementsByText(back)[keptMark+"-doc"]["/K"]); len(k) != 4 {
					t.Errorf("the document element has %d kids, want the 4 that stay", len(k))
				}
			})
		})
	}
	t.Run("Form.Flatten", func(t *testing.T) {
		builtAndOpened(t, annotatedByHand, func(t *testing.T, d *Document) {
			mustT(t, d.Form().Flatten())
			back := checkStructureLeft(t, d, []string{"-form"}, []string{"-annot", "-mixed", "-other", "-doc"}, []pdfValue{0, 1, 2})
			elems := elementsByText(back)
			for text := range elems {
				if strings.HasSuffix(text, "-form") {
					t.Errorf("the element %q of a flattened field stays", text)
				}
			}
		})
	})
}

// A tree built in this session: the element with nothing but the reference
// goes, and the bookkeeping the parent tree is written from forgets the key.
func TestDeletedAnnotationTakesItsElementOfATreeBuiltHere(t *testing.T) {
	d := pagesWithText(t, 1)
	tc := d.TaggedContent()
	tc.SetTitle("Tagged")
	tc.SetLanguage("en")
	p := pageOf(t, d, 1)
	link := func(text string, y float64) *LinkAnnotation {
		a := NewLinkAnnotation(p, Rectangle{LLX: 50, LLY: y, URX: 150, URY: y + 20})
		a.SetContents(text)
		mustT(t, p.Annotations().Add(a))
		return a
	}
	// A link with text of its own, one with none under a section of its
	// own, and one that stays.
	texted, err := p.TagContent(nil, StructLink, func() error {
		return p.AddText("shown", TextStyle{Size: 12}, Rectangle{LLX: 50, LLY: 400, URX: 400, URY: 500})
	})
	mustT(t, err)
	texted.SetActualText(keptMark + "-texted")
	first := link(removedMark+"-first", 700)
	mustT(t, texted.AddObjectReference(first))
	sect := tc.Root().AddChild(StructSect)
	sect.dict["/T"] = removedMark + "-sect"
	bare := sect.AddChild(StructLink)
	bare.SetActualText(removedMark + "-bare")
	second := link(removedMark+"-second", 650)
	mustT(t, bare.AddObjectReference(second))
	other := tc.Root().AddChild(StructLink)
	other.SetActualText(keptMark + "-other")
	mustT(t, other.AddObjectReference(link(keptMark+"-third", 600)))
	rep, err := d.ConvertToPDFUA()
	mustT(t, err)
	if !rep.Conformant {
		t.Fatalf("the document is not PDF/UA to begin with: %+v", rep.Issues)
	}
	before := saved(t, d)
	for _, mark := range []string{"-first", "-second", "-bare", "-sect"} {
		if !fileHolds(before, removedMark+mark) {
			t.Fatalf("the file does not hold %q before the call: the case tests nothing", removedMark+mark)
		}
	}

	for _, a := range []Annotation{first, second} {
		if !p.Annotations().Delete(a) {
			t.Fatal("Delete did not find the annotation")
		}
	}
	if rep := d.ValidatePDFUA(); !rep.Conformant {
		t.Errorf("the document is not PDF/UA after the links were deleted: %+v", rep.Issues)
	}
	back := checkStructureLeft(t, d,
		[]string{"-first", "-second", "-bare", "-sect"},
		[]string{"-texted", "-other", "-third"},
		[]pdfValue{0, 3})
	if k, _ := resolveRefToArray(back.objects, elementsByText(back)[keptMark+"-texted"]["/K"]); !reflect.DeepEqual(k, pdfArray{0}) {
		t.Errorf("the link with text of its own has the kids %v, want its text alone", k)
	}

	// The handles: what was taken out refuses, what stays goes on.
	again := link(keptMark+"-again", 550)
	if err := bare.AddObjectReference(again); err == nil {
		t.Error("an element taken out of the tree took an annotation")
	}
	if sect.inDocument() || !texted.inDocument() || !other.inDocument() {
		t.Errorf("in the document: the section %v, the link with text %v, the other link %v; want false, true, true",
			sect.inDocument(), texted.inDocument(), other.inDocument())
	}
	mustT(t, texted.AddObjectReference(again))
	checkStructureLeft(t, d, nil, []string{"-texted", "-other", "-third", "-again"}, []pdfValue{0, 3, 4})
	if rep := d.ValidatePDFUA(); !rep.Conformant {
		t.Errorf("the document is not PDF/UA after a link was added: %+v", rep.Issues)
	}
}

// Flattening draws an annotation on its page and deletes it: what it used
// and the page does not draw is not saved, as for an annotation deleted.
func TestFlattenedAnnotationLeavesNothingBehind(t *testing.T) {
	builtAndOpened(t, func(t *testing.T) *Document {
		d := pagesWithText(t, 1)
		p := pageOf(t, d, 1)
		a := NewFileAttachmentAnnotation(p, Point{X: 100, Y: 100})
		mustT(t, a.SetFileFromStream(strings.NewReader("data "+removedMark+"-file"), "a.txt"))
		mustT(t, p.Annotations().Add(a))
		_, err := d.Form().AddCheckbox(1, Rectangle{LLX: 50, LLY: 300, URX: 70, URY: 320}, "check")
		mustT(t, err)
		// The form as an object, with a packet of field data a form
		// flattened no longer has a use for.
		form, _ := resolveRefToDict(d.objects, d.catalog["/AcroForm"])
		form["/XFA"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("<xfa>" + removedMark + "-xfa</xfa>"), Decoded: true})
		d.catalog["/AcroForm"] = asObject(d, form)
		return d
	}, func(t *testing.T, d *Document) {
		before := saved(t, d)
		for _, mark := range []string{"-file", "-xfa"} {
			if !fileHolds(before, removedMark+mark) {
				t.Fatalf("the file does not hold %q before the call: the case tests nothing", removedMark+mark)
			}
		}
		mustT(t, pageOf(t, d, 1).Annotations().Flatten())
		file := saved(t, d)
		checkMarks(t, file, []string{"-file"}, nil)
		checkSavedFile(t, d, file)
		if got := len(reopened(t, file).Form().Fields()); got != 1 {
			t.Errorf("the form has %d fields after the annotations were flattened, want the checkbox", got)
		}

		mustT(t, d.Form().Flatten())
		file = saved(t, d)
		checkMarks(t, file, []string{"-file", "-xfa"}, nil)
		checkSavedFile(t, d, file)
	})
}
