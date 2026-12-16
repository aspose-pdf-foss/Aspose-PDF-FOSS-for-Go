// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// What only a deleted page drew must not stay in the file because a resources
// dictionary it shared with other pages still lists it, and a page taken into
// a document of its own must not bring what such a dictionary lists for the
// pages left behind.

// sharedOthers is what sharedByHand has marked as kept and something other
// than page 1 draws: page 2, or the page template. The rest of sharedKept
// only page 1 draws, outside the redaction, or nothing does.
var sharedOthers = []string{"-image", "-form", "-formimage", "-list", "-direct", "-cell", "-annotimage", "-heirannotimage",
	"-glyphimage", "-maskimage", "-templateimage", "-heirimage", "-inheritedcell", "-part", "-beside"}

// checkOthers reports what of sharedByHand is in the file and nothing but
// page 1 drew, and what of kept is not in it.
func checkOthers(t *testing.T, file []byte, excused, kept []string) {
	t.Helper()
	checkShared(t, file, slices.DeleteFunc(slices.Clone(sharedGone), func(s string) bool { return slices.Contains(excused, s) }), kept)
	for _, s := range sharedKept {
		if !slices.Contains(kept, s) && fileHoldsWhole(file, keptMark+s) {
			t.Errorf("%s, which no page in the file draws, is in it", s)
		}
	}
}

func TestDeletedPageLeavesNothingInSharedResources(t *testing.T) {
	calls := []struct {
		name string
		call func(t *testing.T, d *Document) *Document
	}{
		{"DeletePage", func(t *testing.T, d *Document) *Document { mustT(t, d.DeletePage(1)); return d }},
		{"DeletePage of a page whose forms are held", func(t *testing.T, d *Document) *Document {
			_ = pageOf(t, d, 1).Forms()
			mustT(t, d.DeletePage(1))
			return d
		}},
		{"Reorder", func(t *testing.T, d *Document) *Document { mustT(t, d.Reorder([]int{2, 3})); return d }},
		{"RemoveUnusedObjects after it", func(t *testing.T, d *Document) *Document {
			mustT(t, d.DeletePage(1))
			d.RemoveUnusedObjects()
			return d
		}},
		{"a call that sweeps after it", func(t *testing.T, d *Document) *Document {
			mustT(t, d.DeletePage(1))
			p := pageOf(t, d, 2)
			p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 500, LLY: 10, URX: 510, URY: 20}))
			mustT(t, d.ApplyRedactions())
			return d
		}},
	}
	for _, c := range calls {
		for _, separate := range []bool{false, true} {
			for _, read := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/separate=%v/read=%v", c.name, separate, read), func(t *testing.T) {
					d := sharedByHand(t, separate)
					if read {
						d = reopened(t, saved(t, d))
					}
					p2, p3 := pagePixels(t, d, 2), pagePixels(t, d, 3)
					file := saved(t, c.call(t, d))
					var excused []string
					if separate && read {
						excused = []string{"-direct"} // as many lists as there are pages
					}
					checkOthers(t, file, excused, sharedOthers)
					back := reopened(t, file)
					if !slices.Equal(p2, pagePixels(t, back, 1)) || !strings.Contains(c.name, "sweeps") && !slices.Equal(p3, pagePixels(t, back, 2)) {
						t.Error("a page that stays is drawn otherwise than before")
					}
				})
			}
		}
	}
}

// A document appended after a page of it was deleted does not bring it.
func TestDeletedPageIsNotAppended(t *testing.T) {
	src := sharedByHand(t, false)
	mustT(t, src.DeletePage(1))
	d := NewDocument(595, 842)
	mustT(t, d.Append(src))
	checkOthers(t, saved(t, d), nil, sharedOthers)
}

func TestExtractTakesWhatItsPagesDraw(t *testing.T) {
	// The template is named by the catalog, which is not extracted.
	drawn := slices.DeleteFunc(slices.Clone(sharedOthers), func(s string) bool { return s == "-templateimage" })
	for _, separate := range []bool{false, true} {
		for _, read := range []bool{false, true} {
			t.Run(fmt.Sprintf("separate=%v/read=%v", separate, read), func(t *testing.T) {
				d := sharedByHand(t, separate)
				if read {
					d = reopened(t, saved(t, d))
				}
				before := saved(t, d)
				want := [][]byte{pagePixels(t, d, 1), pagePixels(t, d, 2), pagePixels(t, d, 3)}
				check := func(part *Document, first int, kept []string) {
					t.Helper()
					file := saved(t, part)
					checkOthers(t, file, nil, kept)
					back := reopened(t, file)
					for i := 1; i <= back.PageCount(); i++ {
						if !slices.Equal(want[first+i-2], pagePixels(t, back, i)) {
							t.Errorf("page %d is drawn otherwise than in the document it is from", first+i-1)
						}
					}
				}
				part, err := d.Extract(PageRange{2, 3})
				mustT(t, err)
				check(part, 2, drawn)
				parts, err := d.Split()
				mustT(t, err)
				check(parts[1], 2, drawn)
				check(parts[2], 3, nil)
				first := saved(t, parts[0])
				for _, s := range sharedGone {
					if !fileHoldsWhole(first, removedMark+s) {
						t.Errorf("%s, which page 1 draws, is not in its file", s)
					}
				}
				if back := reopened(t, first); !slices.Equal(want[0], pagePixels(t, back, 1)) {
					t.Error("page 1 is drawn otherwise than in the document it is from")
				}
				// The document they are from is as it was.
				if !bytes.Equal(before, saved(t, d)) {
					t.Error("Extract or Split changed the document")
				}
			})
		}
	}
}

// Extract of all the pages there are is not all there was when some were
// deleted before it.
func TestExtractOfEveryPageAfterDeletePage(t *testing.T) {
	d := sharedByHand(t, false)
	mustT(t, d.DeletePage(1))
	part, err := d.Extract(PageRange{1, 2})
	mustT(t, err)
	checkOthers(t, saved(t, part), nil, slices.DeleteFunc(slices.Clone(sharedOthers), func(s string) bool { return s == "-templateimage" }))
	// With every page, what the resources list stays, drawn or not.
	part, err = sharedByHand(t, false).Extract(PageRange{1, 1}, PageRange{2, 3})
	mustT(t, err)
	checkShared(t, saved(t, part), nil, []string{"-unused"})
	one := twoSharing(t, pdfDict{"/XObject": pdfDict{"/Im1": markedImage(keptMark + "-unused")}}, "", "")
	mustT(t, one.DeletePage(2))
	res := one.pages[0].Value.(pdfDict)["/Resources"].(pdfRef)
	saved(t, one)
	one.objects[res.Num].Value.(pdfDict)["/XObject"] = pdfDict{"/Im1": asObject(one, markedImage(keptMark+"-unused"))}
	parts, err := one.Split()
	mustT(t, err)
	checkShared(t, saved(t, parts[0]), nil, []string{"-unused"})
	// A page taken twice is one page.
	part, err = sharedByHand(t, false).Extract(PageRange{3, 3}, PageRange{3, 3}, PageRange{3, 3})
	mustT(t, err)
	checkOthers(t, saved(t, part), nil, nil)
}

// contentKind is a kind of resource that holds content: the entry of the
// resources that lists it, what draws it by name, and one with a mark in it.
type contentKind struct {
	kind, draw string
	make       func(d *Document, mark string) pdfValue
}

func contentKinds() map[string]contentKind {
	const text = "BT /F1 12 Tf 0 2 Td (%s) Tj ET"
	stream := func(dict pdfDict, data string) *pdfStream {
		return &pdfStream{Dict: dict, Data: []byte(data), Decoded: true}
	}
	font := pdfDict{"/Font": pdfDict{"/F1": pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")}}}
	return map[string]contentKind{
		"form": {"/XObject", "/%s Do", func(_ *Document, mark string) pdfValue { return plainForm(font, fmt.Sprintf(text, mark)) }},
		"tiling pattern": {"/Pattern", "/Pattern cs /%s scn 0 0 9 9 re f", func(_ *Document, mark string) pdfValue {
			return stream(pdfDict{"/PatternType": 1, "/PaintType": 1, "/TilingType": 1, "/BBox": pdfArray{0, 0, 9, 9}, "/XStep": 9, "/YStep": 9,
				"/Resources": font}, fmt.Sprintf(text, mark))
		}},
		"property list": {"/Properties", "/Span /%s BDC EMC", func(_ *Document, mark string) pdfValue { return pdfDict{"/ActualText": mark} }},
		"soft mask": {"/ExtGState", "/%s gs 0 0 9 9 re f", func(d *Document, mark string) pdfValue {
			return pdfDict{"/SMask": pdfDict{"/S": pdfName("/Luminosity"), "/G": asObject(d, plainForm(font, fmt.Sprintf(text, mark)))}}
		}},
		"shading": {"/Shading", "/%s sh", func(d *Document, mark string) pdfValue {
			return stream(pdfDict{"/ShadingType": 4, "/ColorSpace": pdfName("/DeviceGray"), "/BitsPerCoordinate": 8, "/BitsPerComponent": 8,
				"/BitsPerFlag": 8, "/Decode": pdfArray{0, 9, 0, 9, 0, 1}}, mark)
		}},
		"Type3 font": {"/Font", "BT /%s 12 Tf (a) Tj ET", func(d *Document, mark string) pdfValue {
			return pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type3"), "/FontBBox": pdfArray{0, 0, 9, 9}, "/FontMatrix": pdfArray{1, 0, 0, 1, 0, 0},
				"/FirstChar": 97, "/LastChar": 97, "/Widths": pdfArray{9}, "/Encoding": pdfDict{"/Differences": pdfArray{97, pdfName("/a")}},
				"/CharProcs": pdfDict{"/a": asObject(d, stream(pdfDict{}, "9 0 d0 0 0 9 9 re f % "+mark))}}
		}},
	}
}

// Each kind of resource that holds content, drawn by the deleted page alone
// and by the other page too.
func TestDeletedPageResourcesOfEveryKind(t *testing.T) {
	for name, k := range contentKinds() {
		for _, how := range []string{"objects", "in place", "in a dictionary in place", "inherited"} {
			t.Run(name+"/"+how, func(t *testing.T) {
				d := NewDocument(595, 842)
				mustT(t, d.AddBlankPage(595, 842))
				value := func(v pdfValue) pdfValue {
					if _, ok := v.(*pdfStream); ok || how == "objects" {
						return asObject(d, v)
					}
					return v
				}
				entries := pdfDict{"/One": value(k.make(d, removedMark+"-one")), "/Both": value(k.make(d, keptMark+"-both")), "/Two": value(k.make(d, keptMark+"-two"))}
				res := pdfDict{k.kind: entries}
				if how == "in place" {
					res[k.kind] = asObject(d, entries)
				}
				var shared pdfValue = res
				if how != "inherited" {
					shared = asObject(d, res)
				}
				for i, names := range [][]string{{"One", "Both"}, {"Both", "Two"}} {
					var content strings.Builder
					for _, n := range names {
						fmt.Fprintf(&content, "q "+k.draw+" Q\n", n)
					}
					page := d.pages[i].Value.(pdfDict)
					page["/Resources"] = shared // "inherited": one dictionary in place, as a file with it on the page tree is read
					page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(content.String()), Decoded: true})
				}
				part, err := d.Extract(PageRange{2, 2})
				mustT(t, err)
				checkShared(t, saved(t, part), []string{"-one"}, []string{"-both", "-two"})
				mustT(t, d.DeletePage(1))
				checkShared(t, saved(t, d), []string{"-one"}, []string{"-both", "-two"})
			})
		}
	}
}

// A shading pattern has /Shading and /ExtGState too, and there they are not
// lists of resources; nor is a resource that happens to be named like one.
func TestDeletedPageLeavesSharedShadingsWhole(t *testing.T) {
	d := NewDocument(200, 200)
	mustT(t, d.AddBlankPage(200, 200))
	function := func(c0, c1 float64) pdfRef {
		return asObject(d, pdfDict{"/FunctionType": 2, "/Domain": pdfArray{0, 1}, "/C0": pdfArray{c0, 0.0, 0.0}, "/C1": pdfArray{0.0, c1, 0.0}, "/N": 1})
	}
	shading := func() pdfRef {
		return asObject(d, pdfDict{"/ShadingType": 2, "/ColorSpace": pdfName("/DeviceRGB"), "/Coords": pdfArray{0, 0, 200, 0}, "/Function": function(1, 1)})
	}
	// The masks of the pattern and of the graphics state each draw an image of
	// the shared resources.
	group := func(image string) pdfRef {
		return asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 200},
			"/Group": pdfDict{"/S": pdfName("/Transparency"), "/CS": pdfName("/DeviceGray")}}, Data: []byte("q 200 0 0 200 0 0 cm " + image + " Do Q"), Decoded: true})
	}
	ofPattern, ofState := group("/Im1"), group("/Im2")
	mask := func(group pdfRef) pdfRef {
		return asObject(d, pdfDict{"/SMask": asObject(d, pdfDict{"/S": pdfName("/Luminosity"), "/G": group})})
	}
	res := asObject(d, pdfDict{
		"/XObject":   pdfDict{"/Im1": asObject(d, markedImage(keptMark+"-patternimage")), "/Im2": asObject(d, markedImage(keptMark+"-stateimage"))},
		"/Pattern":   pdfDict{"/P1": asObject(d, pdfDict{"/PatternType": 2, "/Shading": shading(), "/ExtGState": mask(ofPattern)})},
		"/Shading":   pdfDict{"/Shading": shading()},
		"/ExtGState": pdfDict{"/ExtGState": mask(ofState)},
	})
	for _, g := range []pdfRef{ofPattern, ofState} {
		d.objects[g.Num].Value.(*pdfStream).Dict["/Resources"] = res
	}
	for i, content := range []string{"/P1 gs /Shading sh", "/Pattern cs /P1 scn 0 0 200 90 re f\nq 0 100 200 50 re W n /Shading sh Q\n/ExtGState gs 0 160 200 40 re f\n"} {
		page := d.pages[i].Value.(pdfDict)
		page["/Resources"] = res
		page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(content), Decoded: true})
	}
	want := pagePixels(t, d, 2)
	n := len(d.objects)
	mustT(t, d.DeletePage(1))
	file := saved(t, d)
	checkShared(t, file, nil, []string{"-patternimage", "-stateimage"})
	if !slices.Equal(want, pagePixels(t, reopened(t, file), 1)) {
		t.Error("the page that stays is drawn otherwise than before")
	}
	if len(d.objects) != n-2 {
		t.Errorf("%d objects of %d left, want all but the page and its content", len(d.objects), n)
	}
}

// An annotation deleted by itself leaves nothing in the resources its
// appearance shared with the pages, and takes no more than it drew.
func TestDeletedAnnotationLeavesNothingInSharedResources(t *testing.T) {
	const draw = "q 100 0 0 14 0 0 cm /%s Do Q\n"
	build := func(t *testing.T, how string) *Document {
		d := twoSharing(t, pdfDict{"/XObject": pdfDict{
			"/One": markedImage(removedMark + "-one"), "/Off": markedImage(removedMark + "-off"),
			"/Both": markedImage(keptMark + "-both"), "/None": markedImage(keptMark + "-none")}}, "", fmt.Sprintf(draw, "Both"))
		page := d.pages[0].Value.(pdfDict)
		appearance := func(names ...string) pdfRef {
			form := plainForm(nil, "")
			delete(form.Dict, "/Resources")
			if how != "inherited" {
				form.Dict["/Resources"] = page["/Resources"]
			}
			for _, n := range names {
				form.Data = fmt.Appendf(form.Data, draw, n)
			}
			return asObject(d, form)
		}
		page["/Annots"] = pdfArray{asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Stamp"), "/F": 4,
			"/Rect": pdfArray{50, 700, 350, 714}, "/P": pdfRef{Num: d.pages[0].Num}, "/AS": pdfName("/On"),
			"/AP": pdfDict{"/N": pdfDict{"/On": appearance("One", "Both"), "/Off": appearance("Off")}}})}
		return d
	}
	for _, how := range []string{"shared", "inherited"} {
		t.Run(how, func(t *testing.T) {
			d := build(t, how)
			mustT(t, pageOf(t, d, 1).Annotations().DeleteAt(0))
			checkShared(t, saved(t, d), []string{"-one", "-off"}, []string{"-both", "-none"})
		})
	}
	t.Run("one appearance", func(t *testing.T) {
		d := build(t, "shared")
		annot := d.objects[d.pages[0].Value.(pdfDict)["/Annots"].(pdfArray)[0].(pdfRef).Num].Value.(pdfDict)
		annot["/AP"] = pdfDict{"/N": annot["/AP"].(pdfDict)["/N"].(pdfDict)["/On"]}
		mustT(t, pageOf(t, d, 1).Annotations().DeleteAt(0))
		checkShared(t, saved(t, d), []string{"-one"}, []string{"-both", "-none"})
	})
	t.Run("flattened", func(t *testing.T) {
		d := build(t, "shared")
		mustT(t, pageOf(t, d, 1).Annotations().Flatten())
		file := saved(t, d)
		checkShared(t, file, []string{"-off"}, []string{"-both", "-none"})
		if !fileHoldsWhole(file, removedMark+"-one") {
			t.Error("the image the page draws now is not in the file")
		}
	})
}

// A form of another page, made of this one's content and not placed yet, can
// be placed after the page is gone and the document saved.
func TestDeletedPageLeavesAWaitingFormWhole(t *testing.T) {
	d := twoSharing(t, pdfDict{"/XObject": pdfDict{"/Im1": markedImage(keptMark + "-image"), "/Im2": markedImage(removedMark + "-image")}},
		"q 100 0 0 14 50 700 cm /Im1 Do /Im2 Do Q\n", "")
	form := plainForm(nil, "q 100 0 0 14 0 0 cm /Im1 Do Q")
	form.Dict["/Resources"] = d.pages[0].Value.(pdfDict)["/Resources"]
	waiting := d.trackForm(&XForm{doc: d, formID: asObject(d, form).Num, bbox: Rectangle{URX: 300, URY: 14}})
	mustT(t, d.DeletePage(1))
	saved(t, d)
	mustT(t, pageOf(t, d, 1).AddForm(waiting, Rectangle{LLX: 50, LLY: 600, URX: 350, URY: 614}))
	checkShared(t, saved(t, d), []string{"-image"}, []string{"-image"})
}

// So can a form whose canvas, not placed yet, draws what the page drew.
func TestDeletedPageLeavesAWaitingCanvasWhole(t *testing.T) {
	d := twoSharing(t, pdfDict{"/XObject": pdfDict{"/Im1": markedImage(keptMark + "-image")}}, "q 100 0 0 14 50 700 cm /Im1 Do Q\n", "")
	waiting := d.CreateForm(300, 14)
	canvas := waiting.Canvas().pageDict()
	canvas["/Resources"] = d.pages[0].Value.(pdfDict)["/Resources"]
	canvas["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("q 100 0 0 14 0 0 cm /Im1 Do Q"), Decoded: true})
	mustT(t, d.DeletePage(1))
	saved(t, d)
	mustT(t, pageOf(t, d, 1).AddForm(waiting, Rectangle{LLX: 50, LLY: 600, URX: 350, URY: 614}))
	checkShared(t, saved(t, d), nil, []string{"-image"})
}

// An object made after a page was deleted may have the number of a reference
// the page had to no object: it is not what the page listed.
func TestDeletedPageListsNothingMadeLater(t *testing.T) {
	d := twoSharing(t, pdfDict{"/XObject": pdfDict{}}, "", "")
	entries := d.objects[d.pages[0].Value.(pdfDict)["/Resources"].(pdfRef).Num].Value.(pdfDict)["/XObject"].(pdfDict)
	entries["/Im1"] = pdfRef{Num: d.nextID}
	mustT(t, d.DeletePage(1))
	asObject(d, markedImage(keptMark+"-later"))
	checkShared(t, saved(t, d), nil, []string{"-later"})
}

// Pages deleted one after another, with something drawn in between.
func TestPagesDeletedInTurnLeaveNothingInSharedResources(t *testing.T) {
	d := twoSharing(t, pdfDict{"/XObject": pdfDict{"/Im1": markedImage(removedMark + "-first")}}, "q 100 0 0 14 50 700 cm /Im1 Do Q\n", "")
	mustT(t, d.AddBlankPage(595, 842))
	shared := d.pages[0].Value.(pdfDict)["/Resources"]
	d.pages[2].Value.(pdfDict)["/Resources"] = shared
	mustT(t, d.DeletePage(1))
	entries := d.objects[shared.(pdfRef).Num].Value.(pdfDict)["/XObject"].(pdfDict)
	entries["/Im2"] = asObject(d, markedImage(removedMark+"-second"))
	mustT(t, pageOf(t, d, 1).appendToContentStream([]byte("q 100 0 0 14 50 700 cm /Im2 Do Q\n")))
	mustT(t, d.DeletePage(1))
	checkShared(t, saved(t, d), []string{"-first", "-second"}, nil)
}

// What a deleted page leads to on the pages that stay is not its own: a link
// to a page, the other fields of its form.
func TestDeletedPageTakesNothingOfThePagesItLeadsTo(t *testing.T) {
	d := twoSharing(t, pdfDict{}, "", "")
	unused := func(mark string) pdfDict {
		return pdfDict{"/XObject": pdfDict{"/Im1": asObject(d, markedImage(keptMark+mark))}}
	}
	two := d.pages[1].Value.(pdfDict)
	two["/Resources"] = unused("-linked")
	field := asObject(d, pdfDict{"/T": "field", "/FT": pdfName("/Btn")})
	widget := func(page int, ap pdfDict) pdfRef {
		return asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"), "/Rect": pdfArray{0, 0, 9, 9}, "/Parent": field,
			"/P": pdfRef{Num: d.pages[page].Num}, "/AP": pdfDict{"/N": asObject(d, plainForm(ap, "0 0 9 9 re f"))}})
	}
	w1, w2 := widget(0, nil), widget(1, unused("-sibling"))
	d.objects[field.Num].Value.(pdfDict)["/Kids"] = pdfArray{w1, w2}
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/AcroForm"] = pdfDict{"/Fields": pdfArray{field}}
	link := asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Link"), "/Rect": pdfArray{0, 0, 9, 9},
		"/Dest": pdfArray{pdfRef{Num: d.pages[1].Num}, pdfName("/Fit")}})
	d.pages[0].Value.(pdfDict)["/Annots"] = pdfArray{w1, link}
	two["/Annots"] = pdfArray{w2}
	mustT(t, d.DeletePage(1))
	checkShared(t, saved(t, d), nil, []string{"-linked", "-sibling"})
}

// A page with resources of its own has nothing to look for on the others,
// entries written in place included: to find nothing draws them, the content
// of every page would be read.
func TestDeletedPageOfItsOwnIsNotLookedFor(t *testing.T) {
	entries := func(d *Document) pdfDict {
		return pdfDict{"/ExtGState": pdfDict{"/G1": pdfDict{"/CA": 1}}, "/Properties": asObject(d, pdfDict{"/L1": pdfDict{"/MCID": 1}}),
			"/XObject": pdfDict{"/Im1": asObject(d, markedImage("image"))}}
	}
	listed := func(d *Document, page pdfDict) int {
		w := listedWalk{objects: d.objects, inUse: d.reachableIDs(false), listed: map[entryKey]takenEntry{}, seen: map[int]bool{}}
		w.value(page["/Resources"], d.nextID, false, 0)
		return len(w.listed)
	}
	d := NewDocument(595, 842)
	mustT(t, d.AddBlankPage(595, 842))
	one, two := d.pages[0].Value.(pdfDict), d.pages[1].Value.(pdfDict)
	one["/Resources"], two["/Resources"] = entries(d), entries(d)
	mustT(t, d.DeletePage(1))
	if n := listed(d, one); n != 0 {
		t.Errorf("%d entries of the page are taken for shared", n)
	}
	if n := listed(d, two); n != 2 { // the image, and the list in an object of its own
		t.Errorf("%d entries of the page that stays, want 2", n)
	}
}

// A font that is not Type3 stays listed: the /DA of an annotation may name it.
func TestDeletedPageLeavesSharedFonts(t *testing.T) {
	d := twoSharing(t, pdfDict{}, "BT /F2 12 Tf 50 700 Td (one) Tj ET\n", "BT /F1 12 Tf 50 700 Td (two) Tj ET\n")
	res := d.objects[d.pages[0].Value.(pdfDict)["/Resources"].(pdfRef).Num].Value.(pdfDict)
	res["/Font"].(pdfDict)["/F2"] = asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/" + keptMark + "-font")})
	mustT(t, d.DeletePage(1))
	if !d.tookOut() {
		t.Error("nothing is recorded of the deleted page")
	}
	checkShared(t, saved(t, d), nil, []string{"-font"})
	if d.tookOut() {
		t.Error("the record of the deleted page goes on after the save")
	}
}
