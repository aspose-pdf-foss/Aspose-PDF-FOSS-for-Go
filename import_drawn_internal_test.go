// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A page placed in another document as a form must not bring what the
// resources it shares with other pages list for those.

// sharedFixture is sharedByHand, built or read from a file.
func sharedFixture(t *testing.T, separate, read bool) *Document {
	t.Helper()
	d := sharedByHand(t, separate)
	if read {
		d = reopened(t, saved(t, d))
	}
	return d
}

// ofAnnotations is what only the annotations of page 1 draw.
var ofAnnotations = []string{"-annotimage", "-appearance", "-appearanceimage", "-heirannotimage", "-annotcell"}

// othersOnPages is what pages 2 and 3 of it draw, and not their annotations,
// which an import leaves behind.
func othersOnPages(t *testing.T) []string {
	t.Helper()
	return slices.DeleteFunc(slices.Clone(sharedOthers), func(s string) bool {
		return slices.Contains([]string{"-templateimage", "-annotimage", "-heirannotimage", "-beside"}, s)
	})
}

func TestImportTakesWhatThePageDraws(t *testing.T) {
	full := func(t *testing.T, src *Document, n int) Rectangle {
		t.Helper()
		size, err := pageOf(t, src, n).Size()
		mustT(t, err)
		return Rectangle{URX: size.Width, URY: size.Height}
	}
	calls := map[string]func(t *testing.T, target, src *Document, page, n int){
		"ImportPage": func(t *testing.T, target, src *Document, page, n int) {
			form, err := target.ImportPage(src, n)
			mustT(t, err)
			mustT(t, pageOf(t, target, page).AddForm(form, full(t, src, n)))
		},
		"PdfPageStamp": func(t *testing.T, target, src *Document, page, n int) {
			stamp, err := NewPdfPageStamp(src, n)
			mustT(t, err)
			mustT(t, pageOf(t, target, page).AddStamp(stamp))
		},
	}
	for name, call := range calls {
		for _, separate := range []bool{false, true} {
			for _, read := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/separate=%v/read=%v", name, separate, read), func(t *testing.T) {
					src := sharedFixture(t, separate, read)
					for _, p := range src.pages { // an import has the page without its annotations
						delete(p.Value.(pdfDict), "/Annots")
					}
					before := saved(t, src)
					want := [][]byte{nil, pagePixels(t, src, 1), pagePixels(t, src, 2), pagePixels(t, src, 3)}
					target := func(pages int) *Document {
						d := NewDocument(595, 842)
						for range pages - 1 {
							mustT(t, d.AddBlankPage(595, 842))
						}
						return d
					}
					check := func(d *Document, numbers ...int) []byte {
						t.Helper()
						file := saved(t, d)
						checkSavedFile(t, d, file)
						back := reopened(t, file)
						for i, n := range numbers {
							if !slices.Equal(want[n], pagePixels(t, back, i+1)) {
								t.Errorf("page %d is drawn otherwise than in the document it is from", n)
							}
						}
						return file
					}
					two := target(1)
					call(t, two, src, 1, 2)
					checkOthers(t, check(two, 2), nil, othersOnPages(t))
					three := target(1)
					call(t, three, src, 1, 3)
					checkOthers(t, check(three, 3), nil, nil)
					// One after another, in any order, each has what it draws.
					for _, order := range [][]int{{2, 3}, {3, 2}} {
						both := target(2)
						call(t, both, src, 1, order[0])
						call(t, both, src, 2, order[1])
						checkOthers(t, check(both, order...), nil, othersOnPages(t))
					}
					for _, order := range [][]int{{1, 2, 3}, {3, 2, 1}, {2, 1, 2}} {
						all := target(3)
						for i, n := range order {
							call(t, all, src, i+1, n)
						}
						file := check(all, order...)
						for _, s := range sharedGone {
							if !slices.Contains(ofAnnotations, s) && !fileHoldsWhole(file, removedMark+s) {
								t.Errorf("%s, which page 1 draws, is not in the file", s)
							}
						}
					}
					if !bytes.Equal(before, saved(t, src)) {
						t.Error("the import changed the document it is from")
					}
				})
			}
		}
	}
}

// A sheet has every page, and still nothing that no page draws: what a page
// deleted before drew.
func TestImpositionAfterDeletePage(t *testing.T) {
	for name, call := range map[string]func(d *Document) (*Document, error){
		"NUp":     func(d *Document) (*Document, error) { return d.NUp(NUpOptions{Rows: 1, Cols: 2}) },
		"Booklet": func(d *Document) (*Document, error) { return d.Booklet(BookletOptions{}) },
	} {
		for _, read := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/read=%v", name, read), func(t *testing.T) {
				d := sharedFixture(t, false, read)
				mustT(t, d.DeletePage(1))
				sheet, err := call(d)
				mustT(t, err)
				file := saved(t, sheet)
				checkOthers(t, file, nil, othersOnPages(t))
				mustT(t, d.Reorder([]int{1, 2})) // the document itself is whole
				checkOthers(t, saved(t, d), nil, sharedOthers)
			})
		}
	}
}

// What several pages draw is copied once, though each page's list of it is
// its own, and nothing is copied that the target does not use.
func TestImportsShareWhatTheyDraw(t *testing.T) {
	src := sharedFixture(t, false, true)
	d := NewDocument(595, 842)
	var forms []*XForm
	for _, n := range []int{3, 2, 1, 2, 3, 1} {
		form, err := d.ImportPage(src, n)
		mustT(t, err)
		mustT(t, pageOf(t, d, 1).AddForm(form, Rectangle{URX: 100, URY: 100}))
		forms = append(forms, form)
	}
	if forms[0].formID != forms[4].formID || forms[1].formID != forms[3].formID || forms[2].formID != forms[5].formID {
		t.Error("a page imported again is another form")
	}
	holding := func(mark string) int {
		n := 0
		for _, obj := range d.objects {
			if st, ok := obj.Value.(*pdfStream); ok && bytes.Contains(decodedStreamData(st), []byte(mark)) {
				n++
			}
		}
		return n
	}
	for _, s := range []string{"-formimage", "-glyphimage", "-maskimage", "-cell", "-part"} {
		if n := holding(keptMark + s); n != 1 {
			t.Errorf("%s is in the document %d times", s, n)
		}
	}
	if n := d.RemoveUnusedObjects(); n != 0 {
		t.Errorf("%d objects were copied that nothing uses", n)
	}
}

// Each kind of resource that holds content, however the dictionaries that list
// it are held, for each of the calls.
func TestImportResourcesOfEveryKind(t *testing.T) {
	for name, k := range contentKinds() {
		for _, how := range []string{"objects", "in place", "in a dictionary in place", "in resources in place"} {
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
				if how != "in a dictionary in place" {
					res[k.kind] = asObject(d, entries)
				}
				var shared pdfValue = res // of each page, or of all
				if how != "in resources in place" {
					shared = asObject(d, res)
				}
				draw := func(names ...string) string {
					var content strings.Builder
					for _, n := range names {
						fmt.Fprintf(&content, "q "+k.draw+" Q\n", n)
					}
					return content.String()
				}
				for i, names := range [][]string{{"One", "Both"}, {"Both", "Two"}} {
					page := d.pages[i].Value.(pdfDict)
					page["/Resources"] = deepCopyValue(shared)
					page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(draw(names...)), Decoded: true})
				}
				place := func(target *Document, form *XForm, err error) {
					t.Helper()
					mustT(t, err)
					mustT(t, pageOf(t, target, 1).AddForm(form, Rectangle{URX: 100, URY: 100}))
				}
				check := func(target *Document, gone, kept []string) {
					t.Helper()
					checkShared(t, saved(t, target), gone, kept)
					if n := target.RemoveUnusedObjects(); n != 0 {
						t.Errorf("%d objects were copied that nothing uses", n)
					}
				}
				target := NewDocument(595, 842)
				form, err := target.ImportPage(d, 2)
				place(target, form, err)
				check(target, []string{"-one"}, []string{"-both", "-two"})
				form, err = target.ImportPage(d, 1)
				place(target, form, err)
				check(target, nil, []string{"-both", "-two"})
				if !fileHoldsWhole(saved(t, target), removedMark+"-one") {
					t.Error("what page 1 draws is not in the file")
				}

				inner := asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 9, 9}, "/Resources": shared},
					Data: []byte(draw("Both", "Two")), Decoded: true})
				target = NewDocument(595, 842)
				form, err = target.ImportForm(&XForm{doc: d, formID: inner.Num, bbox: Rectangle{URX: 9, URY: 9}})
				place(target, form, err)
				check(target, []string{"-one"}, []string{"-both", "-two"})

				mustT(t, d.DeletePage(1))
				target, err = d.NUp(NUpOptions{Rows: 1, Cols: 1})
				mustT(t, err)
				check(target, []string{"-one"}, []string{"-both", "-two"})
			})
		}
	}
}

// Lists of resources in the places other than a dictionary of the page's: in a
// form's own, in a font written where it is listed, in an array.
func TestImportCutsListsWhereverTheyAre(t *testing.T) {
	for _, objects := range []bool{false, true} {
		t.Run(fmt.Sprintf("fonts as objects=%v", objects), func(t *testing.T) { testImportCutsLists(t, objects) })
	}
}

func testImportCutsLists(t *testing.T, objects bool) {
	src := NewDocument(595, 842)
	mustT(t, src.AddBlankPage(595, 842))
	lists := func(mark string) pdfDict {
		return pdfDict{"/XObject": pdfDict{"/ImGone": asObject(src, markedImage(removedMark+mark)), "/ImKept": asObject(src, markedImage(keptMark+mark))}}
	}
	const draw = "q 50 0 0 14 0 0 cm /ImKept Do Q\n"
	glyph := asObject(src, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte("1000 0 d0 1000 0 0 1000 0 0 cm /ImKept Do")})
	byRef := lists("-fontref")
	byRef["/XObject"] = asObject(src, byRef["/XObject"])
	type3 := func(res pdfDict) pdfDict {
		return pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type3"), "/FontBBox": pdfArray{0, 0, 1000, 1000}, "/FontMatrix": pdfArray{0.001, 0, 0, 0.001, 0, 0},
			"/FirstChar": 65, "/LastChar": 65, "/Widths": pdfArray{1000}, "/Encoding": pdfDict{"/Differences": pdfArray{65, pdfName("/a")}},
			"/CharProcs": pdfDict{"/a": glyph}, "/Resources": res}
	}
	form := asObject(src, plainForm(lists("-ownlist"), draw))
	// A form whose resources are an object that nothing else names.
	withObject := plainForm(nil, draw)
	withObject.Dict["/Resources"] = asObject(src, lists("-object"))
	pictured := markedImage(keptMark + "-pictured")
	pictured.Dict["/Vendor"] = pdfArray{1, pdfDict{"/Resources": lists("-array")}}
	fonts := pdfDict{"/T3": type3(lists("-font")), "/T3Ref": type3(byRef)}
	var listed pdfValue = fonts
	if objects {
		listed = asObject(src, pdfDict{"/T3": asObject(src, fonts["/T3"]), "/T3Ref": asObject(src, fonts["/T3Ref"])})
	}
	mask := plainForm(lists("-mask"), draw)
	mask.Dict["/Group"] = pdfDict{"/S": pdfName("/Transparency"), "/CS": pdfName("/DeviceGray")}
	entries := pdfDict{"/ExtGState": pdfDict{"/GS": pdfDict{"/SMask": pdfDict{"/S": pdfName("/Luminosity"), "/G": asObject(src, mask)}}}, "/XObject": pdfDict{"/Fm": form, "/FmObject": asObject(src, withObject), "/Im": asObject(src, pictured)},
		"/Font": listed}
	space := asObject(src, pdfArray{pdfName("/ICCBased"), asObject(src, &pdfStream{Decoded: true, Data: []byte(keptMark + "-profile"), Dict: pdfDict{"/N": 3}})})
	for _, p := range src.pages {
		page := p.Value.(pdfDict)
		page["/Resources"] = entries
		page["/Group"] = pdfDict{"/S": pdfName("/Transparency"), "/CS": space}
		page["/Contents"] = asObject(src, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte("q 1 0 0 1 50 700 cm /Fm Do Q q 1 0 0 1 50 650 cm /FmObject Do Q " +
			"q 50 0 0 50 50 500 cm /Im Do Q BT /T3 20 Tf 50 400 Td (A) Tj /T3Ref 20 Tf 50 0 Td (A) Tj ET /GS gs 0 0 50 14 re f")})
	}
	src.RemoveUnusedObjects()
	before := saved(t, src)
	d := NewDocument(595, 842)
	mustT(t, d.AddBlankPage(595, 842))
	for i := 1; i <= 2; i++ {
		form, err := d.ImportPage(src, i)
		mustT(t, err)
		mustT(t, pageOf(t, d, i).AddForm(form, Rectangle{URX: 595, URY: 842}))
		if n := len(d.objects) - len(d.reachableIDs(false)); n != 0 {
			t.Errorf("after page %d, %d objects were copied that nothing uses", i, n)
		}
		if !slices.Equal(pagePixels(t, src, i), pagePixels(t, d, i)) {
			t.Errorf("page %d is drawn otherwise than in the document it is from", i)
		}
	}
	file := saved(t, d)
	checkSavedFile(t, d, file)
	// What is in the array is not drawn at all.
	checkShared(t, file, []string{"-ownlist", "-object", "-font", "-fontref", "-array", "-mask"}, []string{"-mask", "-ownlist", "-object", "-font", "-fontref", "-pictured", "-profile"})
	n, t3 := 0, 0
	for _, obj := range d.objects {
		if st, ok := obj.Value.(*pdfStream); ok && dictGetName(st.Dict, "/Subtype") == "/Form" {
			n++
		}
		if dict, ok := obj.Value.(pdfDict); ok && dictGetName(dict, "/Subtype") == "/Type3" {
			t3++
		}
	}
	if n != 5 || objects && t3 != 2 {
		t.Errorf("%d forms and %d Type3 fonts, want the two pages, the two forms they draw, the mask and the two fonts", n, t3)
	}
	if !bytes.Equal(before, saved(t, src)) {
		t.Error("the import changed the document it is from")
	}
}

// A list an import took whole serves the next ones, whatever they draw of it.
// Each page selects the font, which an import takes only when selected.
func TestImportsUseTheWholeListThereIs(t *testing.T) {
	const a, b = "BT /F1 12 Tf ET q 50 0 0 50 10 10 cm /ImA Do Q ", "q 50 0 0 50 100 10 cm /ImB Do Q"
	src := twoSharing(t, pdfDict{"/XObject": pdfDict{"/ImA": markedImage(keptMark + "-a"), "/ImB": markedImage(keptMark + "-b")}}, a+b, a)
	mustT(t, src.AddBlankPage(595, 842))
	third := src.pages[2].Value.(pdfDict)
	third["/Resources"] = src.pages[0].Value.(pdfDict)["/Resources"]
	third["/Contents"] = asObject(src, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte(b + " " + a)})
	for _, order := range [][]int{{1, 2, 3}, {2, 1, 3}, {2, 3, 1}} {
		d := NewDocument(595, 842)
		lists := map[pdfValue]int{}
		for _, n := range order {
			form, err := d.ImportPage(src, n)
			mustT(t, err)
			lists[resolveRef(d.objects, pdfRef{Num: form.formID}).(*pdfStream).Dict["/Resources"]]++
			mustT(t, pageOf(t, d, 1).AddForm(form, Rectangle{URX: 595, URY: 842}))
		}
		if want := 1 + min(order[0]-1, 1); len(lists) != want {
			t.Errorf("in the order %v, the forms have %d dictionaries of resources, want %d", order, len(lists), want)
		}
	}
	// What was dropped from the document since is copied again.
	d := NewDocument(595, 842)
	for _, n := range []int{1, 2, 1, 3} {
		mustT(t, d.AddBlankPage(595, 842))
		form, err := d.ImportPage(src, n)
		mustT(t, err)
		mustT(t, pageOf(t, d, 2).AddForm(form, Rectangle{URX: 595, URY: 842}))
		if !slices.Equal(pagePixels(t, src, n), pagePixels(t, reopened(t, saved(t, d)), 2)) {
			t.Errorf("page %d is drawn otherwise after the ones imported before were deleted", n)
		}
		mustT(t, d.DeletePage(2))
		saved(t, d)
	}
}

// A redaction in the target takes out of the resources copied there what
// nothing draws any more. The next page imported may draw it.
func TestImportAfterARedactionInTheTarget(t *testing.T) {
	for _, how := range []string{"one object", "a list in an object", "a list in resources in place"} {
		t.Run(how, func(t *testing.T) {
			const content = "q 50 0 0 50 10 10 cm /Im1 Do Q q 1 0 0 1 10 400 cm /Fm Do Q"
			src := twoSharing(t, pdfDict{"/XObject": pdfDict{"/Im1": markedImage(keptMark + "-image"), "/Fm": plainForm(nil, "0 0 50 14 re f")}}, content, content)
			page := src.pages[0].Value.(pdfDict)
			res := page["/Resources"].(pdfRef)
			dict := src.objects[res.Num].Value.(pdfDict)
			// The form keeps the dictionary in use when its page has another.
			form := dict["/XObject"].(pdfDict)["/Fm"].(pdfRef)
			var own pdfValue = res
			if how != "one object" {
				dict["/XObject"] = asObject(src, dict["/XObject"])
			}
			if how == "a list in resources in place" {
				own = pdfDict{"/XObject": dict["/XObject"]}
				for _, p := range src.pages {
					p.Value.(pdfDict)["/Resources"] = pdfDict{"/XObject": dict["/XObject"]}
				}
			}
			src.objects[form.Num].Value.(*pdfStream).Dict["/Resources"] = own
			d := NewDocument(595, 842)
			mustT(t, d.AddBlankPage(595, 842))
			place := func(page, n int) {
				form, err := d.ImportPage(src, n)
				mustT(t, err)
				mustT(t, pageOf(t, d, page).AddForm(form, Rectangle{URX: 595, URY: 842}))
			}
			place(1, 1)
			p := pageOf(t, d, 1)
			p.Annotations().Add(NewRedactAnnotation(p, Rectangle{URX: 70, URY: 70}))
			mustT(t, d.ApplyRedactions())
			if fileHolds(saved(t, d), keptMark+"-image") {
				t.Fatal("the redacted image is in the file")
			}
			place(2, 2)
			back := reopened(t, saved(t, d))
			if !slices.Equal(pagePixels(t, src, 2), pagePixels(t, back, 2)) {
				t.Error("the page is drawn otherwise than in the document it is from")
			}
			if n := len(d.objects) - len(d.reachableIDs(false)); n != 0 {
				t.Errorf("%d objects were copied that nothing uses", n)
			}
		})
	}
}
