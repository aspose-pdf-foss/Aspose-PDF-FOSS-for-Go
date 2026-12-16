// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"strings"
	"testing"
)

// In a tagged document the structure tree refers to a picture and describes
// it in words. A picture that is removed leaves neither in the file.

// picturesByHand is a tagged document of two pages as another producer may
// write it. Page 1 draws the pictures /Im0 to /Im6, each tied to its element
// in another way; all but /Im6 are to be removed. An element is named in
// /ID, and its text holds removedMark with the name when that must clear it,
// keptMark when it must not. The data of a picture has the name with "-data".
func picturesByHand(t *testing.T) *Document {
	t.Helper()
	d := NewDocument(300, 400)
	mustT(t, d.AddBlankPage(300, 400))
	one, two := pageOf(t, d, 1).pageDict(), pageOf(t, d, 2).pageDict()
	pg1, pg2 := pdfRef{Num: d.pages[0].Num}, pdfRef{Num: d.pages[1].Num}
	picture := func(mark string, key int) pdfRef {
		return asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 8, "/Height": 8,
			"/ColorSpace": pdfName("/DeviceRGB"), "/BitsPerComponent": 8, "/Filter": pdfName("/DCTDecode"), "/StructParent": key}, Data: markedJPEG(mark)})
	}
	images := pdfDict{
		"/Im0": picture(removedMark+"-around-data", 10),
		"/Im1": picture(removedMark+"-inside-data", 11),
		"/Im2": picture(removedMark+"-objr-data", 12),
		"/Im3": picture(removedMark+"-span-data", 13),
		"/Im4": picture(removedMark+"-list-data", 14),
		"/Im5": picture(keptMark+"-both-data", 15), // page 2 draws it too
		"/Im6": picture(keptMark+"-other-data", 16),
	}
	content := func(s string) pdfRef {
		return asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(s), Decoded: true})
	}
	font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	one["/Resources"] = asObject(d, pdfDict{"/XObject": images, "/Font": pdfDict{"/F1": font}, "/Properties": pdfDict{
		"/L0": asObject(d, pdfDict{"/MCID": 4, "/Alt": removedMark + "-propertylist"}),
		"/L1": asObject(d, pdfDict{"/MCID": 5, "/Alt": keptMark + "-propertylist"}),
	}})
	one["/Contents"] = content(`
/Figure <</MCID 0>> BDC q 50 0 0 50 10 10 cm /Im0 Do Q EMC
q 50 0 0 50 10 70 cm /Figure <</MCID 1>> BDC /Im1 Do EMC Q
q 50 0 0 50 10 130 cm /Im2 Do Q
/P <</MCID 2 /ActualText (` + keptMark + `-words)>> BDC BT /F1 12 Tf 100 20 Td (words) Tj ET EMC
/P <</MCID 3>> BDC
/Span <</ActualText (` + removedMark + `-markedspan)>> BDC q 50 0 0 50 10 190 cm /Im3 Do Q EMC
/Span <</ActualText (` + keptMark + `-markedspan)>> BDC BT /F1 12 Tf 100 200 Td (beside) Tj ET EMC
EMC
/Figure /L0 BDC q 50 0 0 50 10 250 cm /Im4 Do Q EMC
/Figure /L1 BDC q 50 0 0 50 100 250 cm /Im6 Do Q EMC
q 50 0 0 50 10 310 cm /Im5 Do Q
/Figure <</MCID 6>> BDC EMC
/Span <</MCID 7>> BDC EMC
`)
	one["/StructParents"] = 0
	two["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": images["/Im5"]}}
	two["/Contents"] = content("q 50 0 0 50 10 10 cm /Im0 Do Q\n")

	root, doc := asObject(d, pdfDict{}), asObject(d, pdfDict{})
	element := func(parent pdfRef, mark, name string, entries pdfDict) pdfRef {
		e := pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Figure"), "/P": parent, "/ID": name}
		for key, suffix := range redactedEntries {
			e[key] = mark + name + suffix
		}
		for k, v := range entries {
			e[k] = v
		}
		return asObject(d, e)
	}
	object := func(page pdfRef, name string) pdfDict {
		return pdfDict{"/Type": pdfName("/OBJR"), "/Pg": page, "/Obj": images[name]}
	}
	around := element(doc, removedMark, "-around", pdfDict{"/Pg": pg1, "/K": pdfArray{0, object(pg1, "/Im0")}})
	inside := element(doc, removedMark, "-inside", pdfDict{"/Pg": pg1, "/K": 1})
	objr := element(doc, removedMark, "-objr", pdfDict{"/Pg": pg1, "/K": object(pg1, "/Im2")})
	words := element(doc, keptMark, "-words", pdfDict{"/Pg": pg1, "/K": 2})
	span := element(doc, removedMark, "-span", pdfDict{"/Pg": pg1, "/K": pdfArray{3}})
	list := element(doc, removedMark, "-list", pdfDict{"/Pg": pg1, "/K": pdfArray{4}})
	other := element(doc, keptMark, "-other", pdfDict{"/Pg": pg1, "/K": pdfArray{5, object(pg1, "/Im6")}})
	onOne := element(doc, removedMark, "-onone", pdfDict{"/K": object(pg1, "/Im5")})
	onTwo := element(doc, keptMark, "-ontwo", pdfDict{"/K": object(pg2, "/Im5")})
	bare := element(doc, removedMark, "-bare", pdfDict{"/Pg": pg1})
	// Elements of page 1 nothing ties to content: what may be a picture's by
	// its type, and what may not.
	mapped := element(doc, removedMark, "-mapped", pdfDict{"/Pg": pg1, "/S": pdfName("/Drawing")})
	unknown := element(doc, removedMark, "-unknown", pdfDict{"/Pg": pg1, "/S": pdfName("/Thing"), "/K": pdfArray{}})
	blank := element(doc, removedMark, "-blank", pdfDict{"/Pg": pg1, "/K": 6})
	barePara := element(doc, keptMark, "-barepara", pdfDict{"/Pg": pg1, "/S": pdfName("/P")})
	mappedPara := element(doc, keptMark, "-mappedpara", pdfDict{"/Pg": pg1, "/S": pdfName("/Cell")})
	blankSpan := element(doc, keptMark, "-blankspan", pdfDict{"/Pg": pg1, "/S": pdfName("/Span"), "/K": pdfArray{7}})
	bareTwo := element(doc, keptMark, "-baretwo", pdfDict{"/Pg": pg2})
	d.objects[doc.Num].Value = pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Document"), "/P": root, "/ID": "-doc", "/T": removedMark + "-doc",
		"/K": pdfArray{around, inside, objr, words, span, list, other, onOne, onTwo, bare, bareTwo,
			mapped, unknown, blank, barePara, mappedPara, blankSpan}}
	d.objects[root.Num].Value = pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": doc,
		"/RoleMap": pdfDict{"/Drawing": pdfName("/Figure"), "/Cell": pdfName("/TD")}, "/ParentTree": pdfDict{"/Nums": pdfArray{
			0, pdfArray{around, inside, words, span, list, other, blank, blankSpan}, 10, around, 12, objr, 15, onTwo, 16, other}}}
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/StructTreeRoot"] = root
	d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}
	d.RemoveUnusedObjects() // the content the pages were made with
	return d
}

func TestRemovedImageLeavesNothingInATaggedFile(t *testing.T) {
	gone := []string{"-around", "-inside", "-objr", "-span", "-list", "-onone", "-bare", "-mapped", "-unknown", "-blank", "-doc", "-markedspan", "-propertylist",
		"-around-data", "-inside-data", "-objr-data", "-span-data", "-list-data"}
	kept := []string{"-words", "-other", "-ontwo", "-baretwo", "-barepara", "-mappedpara", "-blankspan", "-markedspan", "-propertylist", "-both-data", "-other-data"}
	builtAndOpened(t, picturesByHand, func(t *testing.T, d *Document) {
		before := saved(t, d)
		for _, name := range gone {
			if !fileHolds(before, removedMark+name) {
				t.Fatalf("the file does not hold %q before the call: the case tests nothing", removedMark+name)
			}
		}
		p := pageOf(t, d, 1)
		for i := range 6 {
			mustT(t, imageNamed(t, p, fmt.Sprintf("/Im%d", i)).Remove())
		}
		file := saved(t, d)
		checkMarks(t, file, gone, kept)
		checkSavedFile(t, d, file)

		back := reopened(t, file)
		elems := elementsByID(back)
		for name, want := range map[string]bool{"-around": true, "-inside": true, "-objr": false, "-span": true, "-list": true,
			"-onone": false, "-ontwo": true, "-words": true, "-doc": true} {
			if _, ok := elems[name]; ok != want {
				t.Errorf("the element %q is there: %v, want %v", name, ok, want)
			}
		}
		if ref, _ := elems["-ontwo"]["/K"].(pdfDict); ref["/Obj"] == nil {
			t.Errorf("the element of page 2 has lost its picture: /K %v", elems["-ontwo"]["/K"])
		}
		// Marked content the elements name is there still, with nothing in it.
		data, err := pageOf(t, back, 1).contentStreams()
		mustT(t, err)
		got := strings.Join(strings.Fields(string(data)), " ")
		for id := range 6 {
			if id != 4 && id != 5 && !strings.Contains(got, fmt.Sprintf("/MCID %d", id)) {
				t.Errorf("the marked content %d is gone: %s", id, got)
			}
		}
		keys := map[int]bool{}
		root, _ := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
		parents, _ := resolveRefToDict(back.objects, root["/ParentTree"])
		back.eachNumber(parents, func(key int, _ pdfValue) { keys[key] = true }, map[string]bool{}, 0)
		for key, want := range map[int]bool{0: true, 10: false, 12: false, 15: true, 16: true} {
			if keys[key] != want {
				t.Errorf("the parent tree has the key %d: %v, want %v", key, keys[key], want)
			}
		}
	})
}

// A redaction that takes a picture off one page leaves what another page has
// of it.
func TestRedactedImageKeepsItsElementOnAnotherPage(t *testing.T) {
	builtAndOpened(t, picturesByHand, func(t *testing.T, d *Document) {
		p := pageOf(t, d, 1)
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 5, LLY: 305, URX: 65, URY: 365})))
		mustT(t, d.ApplyRedactions())
		file := saved(t, d)
		checkMarks(t, file, []string{"-onone", "-doc"}, []string{"-ontwo", "-other", "-words", "-both-data"})
		checkSavedFile(t, d, file)
		if e := elementsByID(reopened(t, file)); e["-onone"] != nil || e["-ontwo"] == nil {
			t.Errorf("elements: on page 1 %v, on page 2 %v", e["-onone"], e["-ontwo"])
		}
	})
}

// An image that is not removed leaves the structure as it was.
func TestFailedImageRemovalLeavesTheStructure(t *testing.T) {
	d := picturesByHand(t)
	info := imageNamed(t, pageOf(t, d, 1), "/Im0")
	info.inForm = true
	if info.Remove() == nil {
		t.Fatal("no error")
	}
	checkMarks(t, saved(t, d), nil, []string{"-words"})
	if !fileHolds(saved(t, d), removedMark+"-around") {
		t.Error("the text of the element went though the image stays")
	}
	if d.redacting != nil || d.unlisted != nil {
		t.Error("the record is still open")
	}
}

func TestRemovedImageOfATreeBuiltHere(t *testing.T) {
	d := NewDocument(300, 300)
	tc := d.TaggedContent()
	p := pageOf(t, d, 1)
	figure := func(x float64, mark, name string) *StructElement {
		e, err := p.TagContent(nil, StructFigure, func() error {
			return p.AddImageFromStream(strings.NewReader(string(markedJPEG(mark+name+"-data"))), Rectangle{LLX: x, LLY: 10, URX: x + 50, URY: 60})
		})
		mustT(t, err)
		e.SetAlt(mark + name)
		return e
	}
	gone := figure(10, removedMark, "-gone")
	figure(110, keptMark, "-kept")
	infos, err := p.ImageInfos()
	mustT(t, err)
	mustT(t, infos[0].Remove())
	file := saved(t, d)
	checkMarks(t, file, []string{"-gone", "-gone-data"}, []string{"-kept", "-kept-data"})
	checkSavedFile(t, d, file)
	if !gone.inDocument() {
		t.Error("the element left the document, and only its text was to go")
	}
	// A description of its own for what takes the place of the image.
	gone.SetAlt(keptMark + "-later")
	_, err = p.TagContent(tc.Root(), StructP, func() error {
		return p.AddText("after", TextStyle{Size: 12}, Rectangle{LLX: 50, LLY: 100, URX: 200, URY: 120})
	})
	mustT(t, err)
	checkMarks(t, saved(t, d), nil, []string{"-later", "-kept"})
}

// A canvas is on no page: what is taken off it takes nothing from elements
// that name no page.
func TestRemovalOnACanvasLeavesTheStructure(t *testing.T) {
	for name, remove := range map[string]func(c *Page) error{
		"image": func(c *Page) error {
			infos, err := c.ImageInfos()
			if err != nil {
				return err
			}
			return infos[0].Remove()
		},
		"text": func(c *Page) error { return c.RemoveAllText() },
	} {
		t.Run(name, func(t *testing.T) {
			d := NewDocument(300, 300)
			figure := d.TaggedContent().Root().AddChild(StructFigure)
			figure.SetAlt(keptMark + "-figure")
			c := d.CreateForm(200, 200).Canvas()
			mustT(t, c.AddImageFromStream(strings.NewReader(string(markedJPEG("picture"))), Rectangle{URX: 50, URY: 50}))
			mustT(t, c.AddText("words", TextStyle{Size: 12}, Rectangle{LLX: 50, LLY: 100, URX: 200, URY: 120}))
			mustT(t, remove(c))
			checkMarks(t, saved(t, d), nil, []string{"-figure"})
		})
	}
}
