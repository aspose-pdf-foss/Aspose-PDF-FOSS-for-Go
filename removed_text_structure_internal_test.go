// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

// In a tagged document the structure tree carries text for the content of
// its elements, and marked content carries some in its property list. A call
// that removes or replaces text on a page must take that too, as
// ApplyRedactions does.

// wordsByHand is a tagged document of two pages as another producer may write
// it. Page 1 has a row for each way text is tied to an element, and beside
// the text content that is not text. Everything the page draws with
// removedMark in it is to be removed or replaced; the entries of an element
// hold removedMark and its name when that must clear them, keptMark when it
// must not.
//
// Page 2 draws one of the forms too, and marks its text, which has PAGE2 in
// it, with a property list. With shared its resources are those of page 1,
// one object.
func wordsByHand(t *testing.T, shared bool) *Document {
	t.Helper()
	d := NewDocument(595, 842)
	mustT(t, d.AddBlankPage(595, 842))
	pg1, pg2 := pdfRef{Num: d.pages[0].Num}, pdfRef{Num: d.pages[1].Num}
	stream := func(dict pdfDict, data string) pdfRef {
		return asObject(d, &pdfStream{Dict: dict, Data: []byte(data), Decoded: true})
	}
	font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	form := func(extra pdfDict, data string) pdfRef {
		dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 500, 14}}
		for k, v := range extra {
			dict[k] = v
		}
		return stream(dict, data)
	}
	withFont := func(extra pdfDict) pdfDict {
		extra["/Resources"] = asObject(d, pdfDict{"/Font": pdfDict{"/F1": font}})
		return extra
	}
	text := func(x, y float64, s string) string {
		return fmt.Sprintf("BT /F1 12 Tf %g %g Td (%s) Tj ET\n", x, y, s)
	}
	gone := func(name string) string { return removedMark + name + "-c" }
	stays := func(name string) string { return keptMark + name + "-c" }

	var content strings.Builder
	y, mcid := 810.0, 0
	marked := func(body func(y float64) string) {
		y -= 30
		fmt.Fprintf(&content, "/P <</MCID %d>> BDC\n%sEMC\n", mcid, body(y))
		mcid++
	}
	place := func(name string) func(y float64) string {
		return func(y float64) string { return fmt.Sprintf("q 1 0 0 1 50 %g cm %s Do Q\n", y, name) }
	}
	marked(func(y float64) string { return text(50, y, gone("-para")) }) // 0
	marked(func(y float64) string {                                      // 1: half of it goes
		return text(50, y, stays("-part")) + text(350, y, gone("-part"))
	})
	marked(func(y float64) string { return text(50, y, stays("-stays")) })                                       // 2
	marked(func(y float64) string { return fmt.Sprintf("q 100 0 0 14 50 %g cm /Im0 Do Q\n", y) })                // 3: an image
	marked(place("/FmText"))                                                                                     // 4: a form with text
	marked(place("/FmHeir"))                                                                                     // 5: one that names things in the page's resources
	marked(func(y float64) string { return "" })                                                                 // 6: nothing
	marked(func(y float64) string { return "" })                                                                 // 7: nothing
	marked(func(y float64) string { return place("/FmTagged")(y) })                                              // 8: a form with marked content of its own
	marked(func(y float64) string { return fmt.Sprintf("/Span /L1 BDC\n%sEMC\n", text(50, y, gone("-named"))) }) // 9
	marked(func(y float64) string {                                                                              // 10: lists in place
		return fmt.Sprintf("/Span <</Alt (%s-inline-span) /E (%s-inline-e)>> BDC\n%sEMC\n/Span <</Alt (%s-inlinekept-span)>> BDC\n%sEMC\n",
			removedMark, removedMark, text(50, y, gone("-inline")), keptMark, fmt.Sprintf("50 %g 100 4 re f\n", y+12))
	})
	y -= 30
	content.WriteString(place("/FmWhole")(y)) // the content of an element as an object
	y -= 30
	content.WriteString(place("/FmShared")(y)) // drawn on page 2 as well

	im0 := stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 1, "/Height": 1,
		"/ColorSpace": pdfName("/DeviceGray"), "/BitsPerComponent": 8}, "\x80")
	tagged := form(withFont(pdfDict{"/StructParents": 2}),
		"/P <</MCID 0>> BDC\n"+text(0, 2, gone("-inner"))+"EMC\n/P <</MCID 1>> BDC\n"+text(300, 2, stays("-innerkept"))+"EMC\n")
	whole := form(withFont(pdfDict{"/StructParent": 3}), text(0, 2, gone("-whole")))
	both := form(withFont(pdfDict{"/StructParents": 4}), "/P <</MCID 0>> BDC\n"+text(0, 2, gone("-shared"))+"EMC\n")
	list3 := asObject(d, pdfDict{"/MCID": 0, "/Alt": "PAGE2-list"})
	res := asObject(d, pdfDict{
		"/Font": asObject(d, pdfDict{"/F1": font}),
		"/XObject": asObject(d, pdfDict{
			"/Im0": im0, "/FmText": form(withFont(pdfDict{}), text(0, 2, gone("-form"))),
			"/FmHeir":   form(nil, "/Span /L2 BDC\n"+text(0, 2, gone("-heir"))+"EMC\n"),
			"/FmTagged": tagged, "/FmWhole": whole, "/FmShared": both,
		}),
		"/Properties": asObject(d, pdfDict{
			"/L1": asObject(d, pdfDict{"/ActualText": removedMark + "-named-list", "/Alt": removedMark + "-named-list-alt"}),
			"/L2": asObject(d, pdfDict{"/Alt": removedMark + "-heir-list"}),
			"/L3": list3,
		}),
	})
	page := d.pages[0].Value.(pdfDict)
	page["/Contents"] = stream(pdfDict{}, content.String())
	page["/StructParents"] = 0
	page["/Resources"] = res
	page2 := d.pages[1].Value.(pdfDict)
	page2["/Contents"] = stream(pdfDict{}, "/P /L3 BDC\n"+text(50, 700, "PAGE2-c")+"EMC\n"+place("/FmShared")(600))
	page2["/StructParents"] = 1
	page2["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}, "/XObject": pdfDict{"/FmShared": both}, "/Properties": pdfDict{"/L3": list3}}
	if shared {
		page2["/Resources"] = res
	}

	elem := func(s, mark, name string, entries pdfDict) pdfRef {
		entries["/Type"] = pdfName("/StructElem")
		entries["/S"] = pdfName(s)
		entries["/ID"] = name
		for key, suffix := range redactedEntries {
			if _, has := entries[key]; !has {
				entries[key] = mark + name + suffix
			}
		}
		return asObject(d, entries)
	}
	cleared := func(s, name string, entries pdfDict) pdfRef { return elem(s, removedMark, name, entries) }
	kept := func(s, name string, entries pdfDict) pdfRef { return elem(s, keptMark, name, entries) }
	on1 := func(id int) pdfDict { return pdfDict{"/Pg": pg1, "/K": id} }
	inForm := func(id int) pdfDict {
		return pdfDict{"/K": pdfArray{pdfDict{"/Type": pdfName("/MCR"), "/Pg": pg1, "/Stm": tagged, "/MCID": id}}}
	}
	byID := []pdfRef{
		cleared("/P", "-para", on1(0)), cleared("/P", "-part", on1(1)), kept("/P", "-stays", on1(2)),
		kept("/Figure", "-image", on1(3)), cleared("/P", "-form", on1(4)), cleared("/P", "-heir", on1(5)),
		// Two whose marked content draws nothing: the text of the first has
		// what the page draws elsewhere, written otherwise; the second's not.
		cleared("/P", "-empty", pdfDict{"/Pg": pg1, "/K": 6, "/Alt": "Read: " + strings.ToLower(gone("-para")) + "."}),
		kept("/Figure", "-emptyother", on1(7)),
		cleared("/P", "-around", on1(8)), cleared("/P", "-named", on1(9)), cleared("/P", "-inline", on1(10)),
	}
	inner, innerKept := cleared("/P", "-inner", inForm(0)), kept("/P", "-innerkept", inForm(1))
	wholeElem := cleared("/P", "-whole", pdfDict{"/K": pdfDict{"/Type": pdfName("/OBJR"), "/Pg": pg1, "/Obj": whole}})
	// One that names the page and no content.
	bareOther := kept("/Figure", "-bareother", pdfDict{"/Pg": pg1})
	// One of page 2 that is marked content of a form both pages draw.
	bothElem := cleared("/P", "-both", pdfDict{"/K": pdfDict{"/Type": pdfName("/MCR"), "/Pg": pg2, "/Stm": both, "/MCID": 0}})
	sect := cleared("/Sect", "-sect", pdfDict{"/K": append(append(pdfArray{bareOther, bothElem}, refsOf(byID[:2])...), refsOf(byID[4:])...)})
	aside := kept("/Sect", "-aside", pdfDict{"/K": pdfArray{byID[2], byID[3], innerKept}})
	sect2 := elem("/Sect", "PAGE2", "-page2", pdfDict{"/Pg": pg2, "/K": pdfArray{0}})
	doc := cleared("/Document", "-doc", pdfDict{"/K": pdfArray{sect, aside, inner, wholeElem, sect2}})
	parents := asObject(d, pdfDict{"/Nums": pdfArray{0, pdfArray(refsOf(byID)), 1, pdfArray{sect2}, 2, pdfArray{inner, innerKept}, 3, wholeElem, 4, pdfArray{bothElem}}})
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/StructTreeRoot"] = asObject(d, pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": doc, "/ParentTree": parents})
	d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}
	d.RemoveUnusedObjects() // the content the blank pages had
	return d
}

// wordsRe finds the text wordsByHand has to be removed.
const wordsRe = removedMark + "[-a-zA-Z0-9]*"

// wordsOnPage1 names the calls of wordsCalls that leave page 2 as it is.
var wordsOnPage1 = []string{"Page.ReplaceText", "TextFragment.Text", "TextSegment.Text"}

// wordsCalls are the calls that replace that text, on page 1 or on both.
var wordsCalls = map[string]func(t *testing.T, d *Document){
	"Document.ReplaceText": func(t *testing.T, d *Document) {
		_, err := d.ReplaceText(wordsRe, "new", ReplaceOptions{Regex: true})
		mustT(t, err)
	},
	"Page.ReplaceText": func(t *testing.T, d *Document) {
		_, err := pageOf(t, d, 1).ReplaceText(wordsRe, "new", ReplaceOptions{Regex: true})
		mustT(t, err)
	},
	"ReplaceText by line": func(t *testing.T, d *Document) {
		for _, name := range []string{"-para-c", "-part-c", "-form-c", "-heir-c", "-named-list", "-inline-c", "-inner-c", "-whole-c", "-shared-c"} {
			n, err := d.ReplaceText(removedMark+name, "")
			mustT(t, err)
			if n == 0 {
				t.Fatalf("no text %q", name)
			}
		}
	},
	"ReplaceText re-wrapping": func(t *testing.T, d *Document) {
		_, err := d.ReplaceText(wordsRe, "new", ReplaceOptions{Regex: true, Adjustment: ReplaceAdjustmentWholeWordsHyphenation})
		mustT(t, err)
	},
	"TextFragment.Text": func(t *testing.T, d *Document) {
		for _, f := range wordsFound(t, d, wordsRe) {
			f.Text = "new"
		}
	},
	"TextSegment.Text": func(t *testing.T, d *Document) {
		for _, f := range wordsFound(t, d, wordsRe) {
			f.Segments[0].Text = "new"
		}
	},
}

// setParagraphs replaces every paragraph of page 1 that has text to be
// removed.
func setParagraphs(t *testing.T, d *Document) {
	for range 30 {
		m, err := pageOf(t, d, 1).Paragraphs()
		mustT(t, err)
		var next *MarkupParagraph
		for _, s := range m.Sections {
			for i := range s.Paragraphs {
				if strings.Contains(s.Paragraphs[i].Text, removedMark) {
					next = &s.Paragraphs[i]
				}
			}
		}
		if next == nil {
			return
		}
		mustT(t, next.SetText("new"))
	}
	t.Fatal("the paragraphs do not go")
}

// wordsFound is the fragments of page 1 that match a regular expression.
func wordsFound(t *testing.T, d *Document, re string) []*TextFragment {
	t.Helper()
	a := NewTextFragmentAbsorber(re, SearchOptions{Regex: true})
	mustT(t, a.Visit(pageOf(t, d, 1)))
	if len(a.TextFragments()) == 0 {
		t.Fatalf("no text %q on the page", re)
	}
	return a.TextFragments()
}

// wordsMarks is every text of wordsByHand that goes with the text removed,
// but for the entries of its elements.
var wordsMarks = []string{"-para-c", "-part-c", "-form-c", "-heir-c", "-inner-c", "-whole-c", "-shared-c", "-named-c", "-inline-c",
	"-named-list", "-heir-list", "-inline-span", "-inline-e"}

// wordsMarks1 is what goes when the call leaves page 2 as it is.
var wordsMarks1 = slices.DeleteFunc(slices.Clone(wordsMarks), func(s string) bool { return s == "-shared-c" })

// checkElements reports each element that should have its text and has not
// all of it, and each other one that has any. All are to be there.
func checkElements(t *testing.T, d *Document, kept ...string) {
	t.Helper()
	elems := elementsByID(d)
	if len(elems) != 20 {
		t.Errorf("the tree has %d elements, want 20", len(elems))
	}
	for id, e := range elems {
		for key := range redactedEntries {
			if _, has := e[key]; has != slices.Contains(kept, id) {
				t.Errorf("the element %q has %s: %v, want %v", id, key, has, !has)
			}
		}
	}
}

// checkDrawn reports a reference of the structure tree to a form no page
// draws, but for the elements named.
func checkDrawn(t *testing.T, d *Document, but ...string) {
	t.Helper()
	drawn := map[int]bool{}
	for _, p := range d.Pages() {
		data, err := p.contentStreams()
		mustT(t, err)
		ops, err := parseContentStream(data)
		mustT(t, err)
		forms, _ := resolveRefToDict(d.objects, p.pageResources()["/XObject"])
		for _, op := range ops {
			if ref, ok := forms[doName(op)].(pdfRef); ok {
				drawn[ref.Num] = true
			}
		}
	}
	for id, e := range elementsByID(d) {
		if slices.Contains(but, id) {
			continue
		}
		kids, ok := resolveRefToArray(d.objects, e["/K"])
		if !ok {
			kids = pdfArray{e["/K"]}
		}
		for _, kid := range kids {
			dict, _ := resolveRefToDict(d.objects, kid)
			for _, key := range []string{"/Stm", "/Obj"} {
				if ref, ok := dict[key].(pdfRef); ok && !drawn[ref.Num] {
					t.Errorf("%s of the element %q is object %d, which no page draws", key, id, ref.Num)
				}
			}
		}
	}
}

func wordsDoc(shared bool) func(t *testing.T) *Document {
	return func(t *testing.T) *Document { return wordsByHand(t, shared) }
}

func TestReplacingTextTakesWhatTheStructureHasOfIt(t *testing.T) {
	for name, call := range wordsCalls {
		t.Run(name, func(t *testing.T) {
			builtAndOpened(t, wordsDoc(false), func(t *testing.T, d *Document) {
				before := saved(t, d)
				for _, mark := range wordsMarks {
					if !fileHolds(before, removedMark+mark) {
						t.Fatalf("the file does not hold %q before the call", mark)
					}
				}
				call(t, d)
				file := saved(t, d)
				marks := wordsMarks
				if slices.Contains(wordsOnPage1, name) {
					marks = wordsMarks1
				}
				checkMarks(t, file, marks, []string{"-part-c", "-stays-c", "-innerkept-c", "-inlinekept-span"})
				checkSavedFile(t, d, file)
				back := reopened(t, file)
				checkElements(t, back, "-stays", "-image", "-innerkept", "-aside", "-emptyother", "-bareother", "-page2")
				checkDrawn(t, back)
				for _, mark := range []string{"PAGE2-c", "PAGE2-list"} {
					if !fileHolds(file, mark) {
						t.Errorf("the saved file lost %q", mark)
					}
				}
			})
		})
	}
}

// SetText takes whole paragraphs: here all the rows of the page are lines
// of a few.
func TestSettingAParagraphTakesWhatTheStructureHasOfIt(t *testing.T) {
	builtAndOpened(t, wordsDoc(false), func(t *testing.T, d *Document) {
		setParagraphs(t, d)
		file := saved(t, d)
		checkMarks(t, file, wordsMarks1, []string{"-image", "-emptyother", "-inlinekept-span"})
		checkSavedFile(t, d, file)
		back := reopened(t, file)
		checkElements(t, back, "-image", "-emptyother", "-bareother", "-page2")
		checkDrawn(t, back)
	})
}

// With no structure tree the marked content has text all the same.
func TestReplacingTextTakesTheTextOfItsMarkedContent(t *testing.T) {
	calls := maps.Clone(wordsCalls)
	calls["MarkupParagraph.SetText"] = setParagraphs
	calls["Document.RemoveAllText"] = func(t *testing.T, d *Document) { mustT(t, d.RemoveAllText()) }
	calls["TableAbsorber.Remove"] = func(t *testing.T, d *Document) {
		for n := range 2 {
			mustT(t, removeTableContent(&AbsorbedTable{page: pageOf(t, d, n+1), Rect: Rectangle{LLX: 10, LLY: 10, URX: 590, URY: 830}}))
		}
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			untagged := func(t *testing.T) *Document {
				d := wordsByHand(t, false)
				delete(d.catalog, "/StructTreeRoot")
				d.RemoveUnusedObjects()
				return d
			}
			builtAndOpened(t, untagged, func(t *testing.T, d *Document) {
				call(t, d)
				file := saved(t, d)
				marks := wordsMarks
				if slices.Contains(append(wordsOnPage1, "MarkupParagraph.SetText"), name) {
					marks = wordsMarks1
				}
				checkMarks(t, file, marks, nil)
				checkSavedFile(t, d, file)
			})
		})
	}
}

func TestRemoveAllTextTakesWhatTheStructureHasOfIt(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("document, shared resources %v", shared), func(t *testing.T) {
			builtAndOpened(t, wordsDoc(shared), func(t *testing.T, d *Document) {
				mustT(t, d.RemoveAllText())
				file := saved(t, d)
				checkMarks(t, file, wordsMarks, []string{"-image", "-inlinekept-span"})
				checkSavedFile(t, d, file)
				back := reopened(t, file)
				checkElements(t, back, "-image")
				checkDrawn(t, back)
				for _, mark := range []string{"PAGE2", keptMark + "-stays", keptMark + "-innerkept"} {
					if fileHolds(file, mark) {
						t.Errorf("the saved file still holds %q", mark)
					}
				}
			})
		})
	}
	t.Run("page", func(t *testing.T) {
		builtAndOpened(t, wordsDoc(false), func(t *testing.T, d *Document) {
			mustT(t, pageOf(t, d, 1).RemoveAllText())
			file := saved(t, d)
			checkMarks(t, file, wordsMarks1, []string{"-image"})
			checkSavedFile(t, d, file)
			back := reopened(t, file)
			checkElements(t, back, "-image", "-page2")
			checkDrawn(t, back)
			for _, mark := range []string{"PAGE2-c", "PAGE2-list", removedMark + "-shared-c"} {
				if !fileHolds(file, mark) {
					t.Errorf("the saved file lost %q of page 2", mark)
				}
			}
		})
	})
}

// A table's content is removed as under a redaction, pictures too.
func TestRemovingATableTakesWhatTheStructureHasOfIt(t *testing.T) {
	remove := func(t *testing.T, d *Document, lly float64) *Document {
		mustT(t, removeTableContent(&AbsorbedTable{page: pageOf(t, d, 1), Rect: Rectangle{LLX: 10, LLY: lly, URX: 590, URY: 830}}))
		file := saved(t, d)
		checkSavedFile(t, d, file)
		checkDrawn(t, reopened(t, file))
		return reopened(t, file)
	}
	t.Run("one row", func(t *testing.T) {
		builtAndOpened(t, wordsDoc(false), func(t *testing.T, d *Document) {
			checkElements(t, remove(t, d, 770), "-part", "-stays", "-image", "-form", "-heir", "-around", "-named", "-inline",
				"-inner", "-innerkept", "-whole", "-aside", "-both", "-page2")
		})
	})
	t.Run("all", func(t *testing.T) {
		builtAndOpened(t, wordsDoc(false), func(t *testing.T, d *Document) {
			back := remove(t, d, 10)
			checkElements(t, back, "-page2")
			file := saved(t, d)
			checkMarks(t, file, wordsMarks1, nil)
		})
	})
}

// Text drawn again as it was, in another colour or place, loses nothing the
// structure tree stands for, beside text that is replaced too.
func TestRestyledTextKeepsItsStructureText(t *testing.T) {
	red := &Color{R: 1, A: 1}
	all := []string{"-para", "-part", "-stays", "-image", "-form", "-heir", "-empty", "-emptyother", "-bareother", "-both", "-around", "-named", "-inline",
		"-inner", "-innerkept", "-whole", "-sect", "-aside", "-doc", "-page2"}
	t.Run("alone", func(t *testing.T) {
		builtAndOpened(t, wordsDoc(false), func(t *testing.T, d *Document) {
			for i, f := range wordsFound(t, d, "ZQ[-a-zA-Z0-9]*") {
				if i%2 == 0 {
					f.TextState.ForegroundColor = red
				} else {
					f.Position.XIndent += 3
				}
			}
			file := saved(t, d)
			checkMarks(t, file, []string{"-no-such"}, []string{"-stays-c"})
			checkElements(t, reopened(t, file), all...)
			if !fileHolds(file, removedMark+"-inline-span") {
				t.Error("the marked content lost its text")
			}
		})
	})
	t.Run("beside replaced text", func(t *testing.T) {
		builtAndOpened(t, wordsDoc(false), func(t *testing.T, d *Document) {
			for _, f := range wordsFound(t, d, "ZQ[-a-zA-Z0-9]*") {
				if strings.HasSuffix(f.Text, "-inner-c") {
					f.Text = "new"
				} else {
					f.TextState.ForegroundColor = red
				}
			}
			file := saved(t, d)
			checkMarks(t, file, []string{"-inner"}, nil)
			checkSavedFile(t, d, file)
			back := reopened(t, file)
			shown, err := pageOf(t, back, 1).ExtractText()
			mustT(t, err)
			for _, mark := range []string{keptMark + "-stays-c", keptMark + "-innerkept-c", removedMark + "-para-c", removedMark + "-whole-c"} {
				if !strings.Contains(shown, mark) {
					t.Errorf("the page lost %q", mark)
				}
			}
			checkElements(t, back, slices.DeleteFunc(slices.Clone(all), func(s string) bool { return s == "-inner" || s == "-around" || s == "-sect" || s == "-doc" })...)
			// A form copied with nothing lost: its element stays with the
			// original, which says the same.
			checkDrawn(t, back, "-whole")
		})
	})
}

// noBBox gives page 2 a form with text that no rewriter can place.
func noBBox(t *testing.T) *Document {
	d := wordsByHand(t, false)
	xobjects := d.pages[1].Value.(pdfDict)["/Resources"].(pdfDict)["/XObject"].(pdfDict)
	old, _ := resolveRef(d.objects, xobjects["/FmShared"]).(*pdfStream)
	dict := maps.Clone(old.Dict)
	delete(dict, "/BBox")
	xobjects["/FmShared"] = asObject(d, &pdfStream{Dict: dict, Data: []byte(strings.Replace(string(old.Data), removedMark, "PAGE2 "+removedMark, 1)), Decoded: true})
	return d
}

// A call that fails on a later page has changed the earlier ones: what the
// structure tree has of them goes. Text edits are undone, and it stays.
func TestTextCallsThatFailOnALaterPage(t *testing.T) {
	t.Run("ReplaceText", func(t *testing.T) {
		builtAndOpened(t, noBBox, func(t *testing.T, d *Document) {
			if _, err := d.ReplaceText(wordsRe, "new", ReplaceOptions{Regex: true}); err == nil {
				t.Fatal("no error: the case tests nothing")
			}
			file := saved(t, d)
			checkMarks(t, file, wordsMarks1, []string{"-stays-c"})
			checkElements(t, reopened(t, file), "-stays", "-image", "-innerkept", "-aside", "-emptyother", "-bareother", "-page2")
		})
	})
	t.Run("RemoveAllText", func(t *testing.T) {
		builtAndOpened(t, func(t *testing.T) *Document {
			d := wordsByHand(t, false)
			// Forms nested deeper than the call follows them.
			dict := func(inner pdfDict) pdfDict {
				return pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 9, 9}, "/Resources": inner}
			}
			at := asObject(d, &pdfStream{Dict: dict(pdfDict{}), Data: []byte("n"), Decoded: true})
			for range maxTextRemoveDepth + 2 {
				at = asObject(d, &pdfStream{Dict: dict(pdfDict{"/XObject": pdfDict{"/F": at}}), Data: []byte("/F Do"), Decoded: true})
			}
			d.pages[1].Value.(pdfDict)["/Resources"].(pdfDict)["/XObject"].(pdfDict)["/Deep"] = at
			return d
		}, func(t *testing.T, d *Document) {
			if err := d.RemoveAllText(); err == nil {
				t.Fatal("no error: the case tests nothing")
			}
			file := saved(t, d)
			checkMarks(t, file, wordsMarks1, []string{"-image"})
			checkElements(t, reopened(t, file), "-image", "-page2")
		})
	})
	t.Run("ApplyTextChanges", func(t *testing.T) {
		builtAndOpened(t, noBBox, func(t *testing.T, d *Document) {
			first := saved(t, d)
			a := NewTextFragmentAbsorber(wordsRe, SearchOptions{Regex: true})
			mustT(t, a.VisitDocument(d))
			for _, f := range a.TextFragments() {
				f.Text = "new"
			}
			if err := d.ApplyTextChanges(); err == nil {
				t.Fatal("no error: the case tests nothing")
			}
			if d.redacting != nil {
				t.Error("the record of the call is still there")
			}
			a.Reset()
			d.boundFragments = nil
			if again := saved(t, d); !bytes.Equal(first, again) {
				t.Error("the document is not as it was")
			}
		})
	})
}

// listsByHand is two pages, with no structure tree, that share one
// resources object with property lists that have /Alt and no /ActualText.
// Page 1 names the first for its text, the second for a picture, the third in
// the appearance of an annotation that has no resources; page 2 the fourth
// for its text, and a form with resources of its own.
func listsByHand(t *testing.T) *Document {
	t.Helper()
	d := NewDocument(595, 842)
	mustT(t, d.AddBlankPage(595, 842))
	stream := func(dict pdfDict, data string) pdfRef {
		return asObject(d, &pdfStream{Dict: dict, Data: []byte(data), Decoded: true})
	}
	list := func(alt string) pdfRef { return asObject(d, pdfDict{"/Alt": alt}) }
	form := func(extra pdfDict, data string) pdfRef {
		dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 500, 14}}
		maps.Copy(dict, extra)
		return stream(dict, data)
	}
	fonts := pdfDict{"/F1": asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})}
	list4 := list("fourth")
	res := asObject(d, pdfDict{"/Font": fonts, "/Properties": asObject(d, pdfDict{
		"/L1": list("first"), "/L2": list("second"), "/L3": list("third"), "/L4": list4, "/OC": asObject(d, pdfDict{"/Type": pdfName("/OCG"), "/Name": "layer"})})})
	// Two forms share resources: one has text, the other a picture.
	formRes := asObject(d, pdfDict{"/Font": fonts, "/Properties": asObject(d, pdfDict{"/M1": list("in-form"), "/M2": list("of-picture")})})
	// And one, with no resources of its own, that names a form with text
	// in the resources of what draws it, inside marked content.
	plain := asObject(d, pdfDict{"/Font": fonts})
	nested := form(nil, "/Span <</Alt (of-nested)>> BDC /FmText Do EMC\n")
	show := func(s string) string { return "BT /F1 12 Tf 50 700 Td (" + s + ") Tj ET\n" }
	page := d.pages[0].Value.(pdfDict)
	page["/Resources"] = res
	page["/Contents"] = stream(pdfDict{}, "/Span /L1 BDC\n"+show("one")+"EMC\n/Span /L2 BDC\n50 600 9 9 re f\nEMC\n/OC /OC BDC\nEMC\n")
	page["/Annots"] = pdfArray{asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Square"), "/Rect": pdfArray{50, 500, 90, 520},
		"/AP": pdfDict{"/N": form(nil, "/Span /L3 BDC\n0 0 9 9 re f\nEMC\n")}})}
	page2 := d.pages[1].Value.(pdfDict)
	page2["/Resources"] = pdfDict{"/Font": fonts, "/Properties": pdfDict{"/L4": list4}, "/XObject": pdfDict{
		"/Fm1": form(pdfDict{"/Resources": formRes}, "/Span /M1 BDC\n"+show("two")+"EMC\n"),
		"/Fm2": form(pdfDict{"/Resources": formRes}, "/Span /M2 BDC\n0 0 9 9 re f\nEMC\n"),
		"/Fm3": nested, "/FmText": form(pdfDict{"/Resources": plain}, show("three")),
	}}
	page2["/Contents"] = stream(pdfDict{}, "/Span /L4 BDC\n"+show("four")+"EMC\n/Fm1 Do /Fm2 Do /Fm3 Do\n")
	d.RemoveUnusedObjects()
	return d
}

func TestRemoveAllTextTakesTheListsOfWhatWasText(t *testing.T) {
	run := func(call func(d *Document) error, gone, kept []string) func(*testing.T) {
		return func(t *testing.T) {
			builtAndOpened(t, listsByHand, func(t *testing.T, d *Document) {
				mustT(t, call(d))
				file := saved(t, d)
				checkSavedFile(t, d, file)
				for _, s := range gone {
					if fileHoldsWhole(file, s) {
						t.Errorf("the file still holds %q", s)
					}
				}
				for _, s := range kept {
					if !fileHoldsWhole(file, s) {
						t.Errorf("the file lost %q", s)
					}
				}
				// The form whose text went has the fonts it had, in the
				// object it had them in.
				back := reopened(t, file)
				forms, _ := resolveRefToDict(back.objects, pageOf(t, back, 2).pageResources()["/XObject"])
				if st := resolveXObjectStream(back.objects, pdfDict{"/XObject": forms}, "/FmText"); st == nil {
					t.Error("page 2 has no /FmText")
				} else if _, ref := st.Dict["/Resources"].(pdfRef); !ref {
					t.Error("the resources of a form that lost only text were written into it")
				}
			})
		}
	}
	t.Run("document", run((*Document).RemoveAllText,
		[]string{"first", "fourth", "in-form", "of-nested", "one", "two", "three", "four"}, []string{"second", "third", "of-picture", "layer"}))
	t.Run("page 1", run(func(d *Document) error { return d.Pages()[0].RemoveAllText() },
		[]string{"first", "one"}, []string{"second", "third", "fourth", "in-form", "of-picture", "of-nested", "layer", "two", "three", "four"}))

	// Resources another page uses lose the list neither page names now, and
	// nothing else.
	t.Run("shared", func(t *testing.T) {
		d := listsByHand(t)
		res := d.pages[0].Value.(pdfDict)["/Resources"]
		d.pages[1].Value.(pdfDict)["/Resources"] = res
		mustT(t, d.Pages()[0].RemoveAllText())
		dict, _ := resolveRefToDict(d.objects, res)
		lists, _ := resolveRefToDict(d.objects, dict["/Properties"])
		if got := strings.Join(sortedDictKeys(lists), ""); got != "/L2/L3/L4/OC" {
			t.Errorf("page 2 has the property lists %s, want /L2/L3/L4/OC", got)
		}
	})
}

// Which elements that nothing ties to content stand for what a page lost.
func TestMayStandFor(t *testing.T) {
	d := NewDocument(100, 100)
	d.catalog = pdfDict{"/StructTreeRoot": pdfDict{}}
	m := d.newRedactMarks()
	m.touch(1)
	m.touch(2)
	m.touch(4)
	m.replaces(2, "The Se\u00adcret-word, 42", "...", "Договор")
	m.replaces(4, "--")
	wide := func(s string) string {
		out := "\xfe\xff"
		for _, r := range s {
			out += string([]byte{byte(r >> 8), byte(r)})
		}
		return out
	}
	for _, c := range []struct {
		name string
		page int
		e    pdfDict
		want bool
	}{
		{"a page that lost content", 1, pdfDict{"/Alt": "a cat"}, true},
		{"a page that lost none", 3, pdfDict{"/Alt": "the secret word 42"}, false},
		{"another text", 2, pdfDict{"/Alt": "a cat"}, false},
		{"no text", 2, pdfDict{}, false},
		{"only punctuation", 2, pdfDict{"/Alt": "..."}, false},
		{"the text inside", 2, pdfDict{"/T": "Read: THE SECRET WORD 42!"}, true},
		{"a part of the text", 2, pdfDict{"/ActualText": "Secret"}, true},
		{"in two-byte characters", 2, pdfDict{"/E": wide("the secret word 42")}, true},
		{"in two-byte characters that are not Latin", 2, pdfDict{"/T": wide("Трудовой договор")}, true},
		{"as an object", 2, pdfDict{"/Alt": asObject(d, "the secret word 42")}, true},
		{"replaced punctuation", 4, pdfDict{"/Alt": "a cat"}, false},
	} {
		if got := m.mayStandFor(d.objects, c.page, c.e); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
