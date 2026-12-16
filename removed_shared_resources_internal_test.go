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

// A resources dictionary may serve several pages, and forms beside them, and
// lists for each what the others draw. What a call takes off one page must
// not stay in the file because such a dictionary still lists it; what another
// page draws must stay.

// sharedGone is what sharedByHand has under the redaction of page 1 and
// nowhere else, sharedKept what something else in the document draws too.
var (
	sharedGone = []string{"-form", "-outer", "-nested", "-nestedimage", "-image", "-text", "-list", "-direct",
		"-cell", "-cellimage", "-heirimage", "-formcell", "-annotimage", "-appearance", "-appearanceimage",
		"-formlist", "-heirannotimage", "-annotcell", "-partcell"}
	sharedKept = []string{"-image", "-form", "-formimage", "-list", "-direct", "-cell", "-annotimage", "-heirannotimage", "-glyphimage",
		"-maskimage", "-templateimage", "-below", "-same", "-unused", "-heirimage", "-inheritedcell", "-heirannotcell", "-part", "-beside"}
)

// sharedByHand is a document of three pages with one resources dictionary.
// Page 1 draws everything in it from y=300 up, where a redaction lies; page 2
// draws what is marked as kept, each thing in another way; page 3 draws
// nothing of it. With separate, the pages have dictionaries of their own that
// list the same objects.
func sharedByHand(t *testing.T, separate bool) *Document {
	t.Helper()
	d := NewDocument(595, 842)
	mustT(t, d.AddBlankPage(595, 842))
	mustT(t, d.AddBlankPage(595, 842))
	stream := func(dict pdfDict, data string) pdfRef {
		return asObject(d, &pdfStream{Dict: dict, Data: []byte(data), Decoded: true})
	}
	font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")})
	res := asObject(d, pdfDict{})
	ownFonts := pdfDict{"/Font": pdfDict{"/F1": font}}
	text := func(x, y float64, s string) string {
		return fmt.Sprintf("BT /F1 12 Tf %g %g Td (%s) Tj ET\n", x, y, s)
	}
	// form is a form with the given /Resources; nil for none.
	form := func(resources pdfValue, data string) pdfRef {
		dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 300, 14}}
		if resources != nil {
			dict["/Resources"] = resources
		}
		return stream(dict, data)
	}
	picture := func(mark string) pdfRef {
		return asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 8, "/Height": 8,
			"/ColorSpace": pdfName("/DeviceRGB"), "/BitsPerComponent": 8, "/Filter": pdfName("/DCTDecode")}, Data: markedJPEG(mark)})
	}
	pattern := func(resources pdfValue, data string) pdfRef {
		return stream(pdfDict{"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1,
			"/BBox": pdfArray{0, 0, 50, 14}, "/XStep": 50, "/YStep": 14, "/Resources": resources}, data)
	}
	gone := func(s string) string { return removedMark + s }
	kept := func(s string) string { return keptMark + s }
	const unit = "q 100 0 0 14 0 0 cm "

	nested := form(ownFonts, text(0, 2, gone("-nested")))
	nestedImage := picture(gone("-nestedimage"))
	keptImage := picture(kept("-image"))
	keptForm := form(res, text(0, 2, kept("-form"))+unit+"/ImKeptForm Do Q\n")
	// The resources of two forms, of which one paints with the pattern.
	partRes := asObject(d, pdfDict{"/Font": pdfDict{"/F1": font}, "/Pattern": pdfDict{"/PPart": pattern(ownFonts, text(0, 2, gone("-partcell")))}})
	dict := d.objects[res.Num].Value.(pdfDict)
	dict["/Font"] = pdfDict{"/F1": font,
		// A font whose one glyph draws an image of these resources.
		"/T3": asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type3"), "/FontBBox": pdfArray{0, 0, 1000, 1000},
			"/FontMatrix": pdfArray{0.001, 0, 0, 0.001, 0, 0}, "/FirstChar": 65, "/LastChar": 65, "/Widths": pdfArray{1000},
			"/Encoding":  pdfDict{"/Differences": pdfArray{65, pdfName("/a")}},
			"/CharProcs": pdfDict{"/a": stream(pdfDict{}, "1000 0 d0 q 1000 0 0 1000 0 0 cm /ImGlyph Do Q")}})}
	dict["/XObject"] = asObject(d, pdfDict{
		"/FmText": form(ownFonts, text(0, 2, gone("-form"))),
		"/FmOuter": form(pdfDict{"/Font": pdfDict{"/F1": font}, "/XObject": pdfDict{"/A": nested, "/B": nestedImage}},
			text(0, 2, gone("-outer"))+"q 1 0 0 1 150 0 cm /A Do Q\n"+unit+"/B Do Q\n"),
		"/FmNested": nested, "/ImNested": nestedImage, // drawn by FmOuter alone
		"/ImGone":      picture(gone("-image")),
		"/FmHeir":      form(nil, unit+"/ImHeir Do Q\n"),
		"/ImHeir":      picture(gone("-heirimage")),
		"/FmCell":      form(res, "/Pattern cs /PForm scn 0 0 300 14 re f\n"),
		"/ImCell":      picture(gone("-cellimage")),
		"/ImAnnot":     picture(gone("-annotimage")),
		"/ImAppear":    picture(gone("-appearanceimage")),
		"/ImHeirAnnot": picture(gone("-heirannotimage")),
		"/FmList":      form(res, "/Span /LForm BDC\n"+text(0, 2, "under it")+"EMC\n"),
		"/FmPart":      form(partRes, "/Pattern cs /PPart scn 0 7 300 7 re f\n0 g 0 0 9 2 re f\n"),
		"/FmPart2":     form(partRes, text(0, 2, kept("-part"))),
		"/ImKept":      keptImage, "/FmKept": keptForm, "/ImKeptForm": picture(kept("-formimage")),
		"/ImKeptAnnot": picture(kept("-annotimage")), "/ImKeptHeirAnnot": picture(kept("-heirannotimage")),
		"/ImGlyph": picture(kept("-glyphimage")), "/ImMask": picture(kept("-maskimage")), "/ImTemplate": picture(kept("-templateimage")),
		"/ImUnused":   picture(kept("-unused")), // page 1 does not draw it, and no page does
		"/ImKeptHeir": picture(kept("-heirimage")), "/FmKeptHeir": form(nil, unit+"/ImKeptHeir Do Q\n"),
		"/FmInherits": form(ownFonts, "0 0 300 14 re f\n"), // fills with the colour where it is drawn
		"/FmSame":     form(res, text(0, 2, kept("-same"))),
	})
	dict["/Pattern"] = asObject(d, pdfDict{
		"/PGone":      pattern(res, text(0, 2, gone("-cell"))+unit+"/ImCell Do Q\n"),
		"/PForm":      pattern(ownFonts, text(0, 2, gone("-formcell"))),
		"/PKept":      pattern(ownFonts, text(0, 2, kept("-cell"))),
		"/PHeirAnnot": pattern(ownFonts, text(0, 2, kept("-heirannotcell"))),
		"/PInherited": pattern(ownFonts, text(0, 2, kept("-inheritedcell"))),
	})
	dict["/Properties"] = asObject(d, pdfDict{
		"/LGone": asObject(d, pdfDict{"/ActualText": gone("-list")}), "/LForm": asObject(d, pdfDict{"/ActualText": gone("-formlist")}), "/LDirect": pdfDict{"/ActualText": gone("-direct")},
		"/LKept": asObject(d, pdfDict{"/ActualText": kept("-list")}), "/LKeptDirect": pdfDict{"/ActualText": kept("-direct")},
	})
	mask := form(res, unit+"/ImMask Do Q\n")
	d.objects[mask.Num].Value.(*pdfStream).Dict["/Group"] = pdfDict{"/S": pdfName("/Transparency"), "/CS": pdfName("/DeviceGray")}
	dict["/ExtGState"] = pdfDict{"/GMask": pdfDict{"/SMask": pdfDict{"/Type": pdfName("/Mask"), "/S": pdfName("/Luminosity"), "/G": mask}},
		"/GNone": pdfDict{"/SMask": pdfName("/None")}}

	var one strings.Builder
	y := 820.0
	row := func(format string, args ...any) {
		y -= 20
		fmt.Fprintf(&one, "q 1 0 0 1 50 %g cm\n"+format+"\nQ\n", append([]any{y}, args...)...)
	}
	for _, name := range []string{"/FmText", "/FmOuter", "/FmHeir", "/FmCell", "/FmKept", "/FmKeptHeir", "/FmList"} {
		row("%s Do", name)
	}
	for _, name := range []string{"/ImGone", "/ImKept", "/ImKeptForm", "/ImKeptAnnot", "/ImKeptHeirAnnot", "/ImGlyph", "/ImMask", "/ImTemplate", "/ImKeptHeir"} {
		row("100 0 0 14 0 0 cm %s Do", name)
	}
	row("%s", text(0, 2, gone("-text")))
	for _, name := range []string{"/LGone", "/LDirect", "/LKept", "/LKeptDirect"} {
		row("/Span %s BDC\n%sEMC", name, text(0, 2, "under it"))
	}
	for _, name := range []string{"/PGone", "/PKept", "/PInherited"} {
		row("/Pattern cs %s scn 0 0 100 14 re f", name)
	}
	if y < 310 {
		t.Fatalf("the rows reach y=%g", y)
	}
	// /FmPart lies with its upper half under the redaction.
	fmt.Fprintf(&one, "q 1 0 0 1 50 294 cm /FmPart Do Q\n%sq 1 0 0 1 50 100 cm /FmSame Do Q\n", text(50, 200, kept("-below")))

	two := "q 1 0 0 1 50 750 cm /FmPart2 Do Q\nq 1 0 0 1 50 700 cm /FmKept Do Q\nq 1 0 0 1 50 650 cm /FmKeptHeir Do Q\nq 100 0 0 14 50 600 cm /ImKept Do Q\n" +
		"/Span /LKept BDC\n" + text(50, 550, "listed") + "EMC\n/Span /LKeptDirect BDC\n" + text(50, 530, "listed") + "EMC\n" +
		"q /Pattern cs /PKept scn 50 500 100 14 re f Q\nq /Pattern cs /PInherited scn 1 0 0 1 50 450 cm /FmInherits Do Q\n" +
		"BT /T3 12 Tf 50 400 Td (A) Tj ET\nq /GMask gs 50 350 100 14 re f /GNone gs Q\n"
	annotation := func(page int, rect pdfArray, ap pdfRef) {
		pd := d.pages[page].Value.(pdfDict)
		annots, _ := pd["/Annots"].(pdfArray)
		pd["/Annots"] = append(annots, asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Stamp"), "/Rect": rect, "/F": 4,
			"/AP": pdfDict{"/N": ap}}))
	}
	// The resources of two appearances, of which one paints with the pattern.
	annotRes := asObject(d, pdfDict{"/Font": pdfDict{"/F1": font}, "/XObject": pdfDict{"/ImAppear": d.objects[dict["/XObject"].(pdfRef).Num].Value.(pdfDict)["/ImAppear"]},
		"/Pattern": pdfDict{"/PAnnot": pattern(ownFonts, text(0, 2, gone("-annotcell")))}})
	annotation(1, pdfArray{50, 200, 150, 214}, form(annotRes, text(0, 2, kept("-beside"))))
	// Page 1: one wholly under the redaction, which goes, and one half under
	// it, which is redacted into and stays.
	annotation(0, pdfArray{400, 700, 500, 714}, form(res, unit+"/ImAnnot Do Q\n"))
	annotation(0, pdfArray{400, 200, 500, 400}, form(annotRes,
		"q 100 0 0 4 0 9 cm /ImAppear Do Q\nq /Pattern cs /PAnnot scn 0 9 50 4 re f Q\nBT /F1 2 Tf 0 10 Td ("+gone("-appearance")+") Tj ET\n"))
	annotation(0, pdfArray{400, 600, 500, 614}, form(nil, unit+"/ImHeirAnnot Do Q\n"))
	// And one below it, which paints with a pattern of the page.
	annotation(0, pdfArray{400, 50, 500, 64}, form(nil, "/Pattern cs /PHeirAnnot scn 0 0 300 14 re f\n"))
	annotation(1, pdfArray{50, 300, 150, 314}, form(res, unit+"/ImKeptAnnot Do Q\n"))
	annotation(1, pdfArray{50, 250, 150, 264}, form(nil, unit+"/ImKeptHeirAnnot Do Q\n"))
	for i, content := range []string{one.String(), two, text(50, 700, "nothing of it")} {
		page := d.pages[i].Value.(pdfDict)
		page["/Contents"] = stream(pdfDict{}, content)
		page["/Resources"] = res
		if separate {
			own := pdfDict{}
			for key, v := range dict {
				entries, _ := resolveRefToDict(d.objects, v)
				cp := pdfDict{}
				for name, entry := range entries {
					cp[name] = entry
				}
				own[key] = cp
			}
			page["/Resources"] = own
		}
	}
	// A template of a page, which no page tree lists.
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	template := asObject(d, pdfDict{"/Type": pdfName("/Template"), "/MediaBox": pdfArray{0, 0, 200, 200}, "/Resources": res,
		"/Contents": stream(pdfDict{}, unit+"/ImTemplate Do Q\n")})
	d.catalog["/Names"] = pdfDict{"/Templates": pdfDict{"/Names": pdfArray{"one", template}}}
	return d
}

// sharedRedacted lays the redaction over page 1 from y=300 up and applies it.
func sharedRedacted(t *testing.T, d *Document) {
	t.Helper()
	p := pageOf(t, d, 1)
	p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 0, LLY: 300, URX: 595, URY: 842}))
	// A form the caller holds is dropped like any other.
	_ = p.Forms()
	mustT(t, d.ApplyRedactions())
	if d.unlisted != nil {
		t.Error("the record of what was removed goes on after the call")
	}
}

// checkShared reports each mark of gone found in the file and each of kept
// not found.
func checkShared(t *testing.T, file []byte, gone, kept []string) {
	t.Helper()
	for _, s := range gone {
		if fileHoldsWhole(file, removedMark+s) {
			t.Errorf("%s is still in the file", s)
		}
	}
	for _, s := range kept {
		if !fileHoldsWhole(file, keptMark+s) {
			t.Errorf("%s, which something draws, is not in the file", s)
		}
	}
}

func TestRedactionLeavesNothingInSharedResources(t *testing.T) {
	for _, separate := range []bool{false, true} {
		for _, read := range []bool{false, true} {
			t.Run(fmt.Sprintf("separate=%v/read=%v", separate, read), func(t *testing.T) {
				d := sharedByHand(t, separate)
				if read {
					d = reopened(t, saved(t, d))
				}
				before := saved(t, d)
				for _, s := range sharedGone {
					if !fileHoldsWhole(before, removedMark+s) {
						t.Fatalf("the fixture does not have %s", s)
					}
				}
				p2, p3 := pagePixels(t, d, 2), pagePixels(t, d, 3)
				sharedRedacted(t, d)
				file := saved(t, d)
				gone := sharedGone
				if separate && read {
					// Written in place in each page's dictionary, the list is
					// now as many lists as there are pages.
					gone = slices.DeleteFunc(slices.Clone(gone), func(s string) bool { return s == "-direct" })
				}
				checkShared(t, file, gone, sharedKept)
				back := reopened(t, file)
				if !slices.Equal(p2, pagePixels(t, back, 2)) || !slices.Equal(p3, pagePixels(t, back, 3)) {
					t.Error("a page with no redaction is drawn otherwise than before")
				}
			})
		}
	}
}

// The calls that remove or replace text take the same out, of what is text.
func TestTextRemovalLeavesNothingInSharedResources(t *testing.T) {
	text := []string{"-form", "-outer", "-nested", "-text", "-list", "-direct", "-formlist"}
	calls := []struct {
		name string
		call func(t *testing.T, d *Document)
		lost []string // of sharedKept: what the call removes everywhere
	}{
		{"Page.RemoveAllText", func(t *testing.T, d *Document) { mustT(t, pageOf(t, d, 1).RemoveAllText()) }, []string{"-below", "-same"}},
		{"Document.RemoveAllText", func(t *testing.T, d *Document) { mustT(t, d.RemoveAllText()) },
			[]string{"-below", "-same", "-form", "-list", "-direct", "-part"}},
		{"Page.ReplaceText", func(t *testing.T, d *Document) {
			_ = pageOf(t, d, 1).Forms() // held by the document, and dropped all the same
			_, err := pageOf(t, d, 1).ReplaceText(removedMark, "x")
			mustT(t, err)
		}, nil},
		{"Document.ReplaceText", func(t *testing.T, d *Document) {
			_, err := d.ReplaceText(removedMark, "x")
			mustT(t, err)
		}, nil},
		{"TextFragment", func(t *testing.T, d *Document) {
			for _, f := range wordsFound(t, d, removedMark) {
				f.Text = "x"
			}
			mustT(t, d.ApplyTextChanges())
		}, nil},
	}
	for _, c := range calls {
		for _, separate := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/separate=%v", c.name, separate), func(t *testing.T) {
				d := sharedByHand(t, separate)
				c.call(t, d)
				kept := slices.DeleteFunc(slices.Clone(sharedKept), func(s string) bool { return slices.Contains(c.lost, s) })
				// What is no text of page 1 stays.
				file := saved(t, d)
				checkShared(t, file, text, kept)
				for _, s := range []string{"-image", "-cell", "-annotimage", "-appearance"} {
					if !fileHoldsWhole(file, removedMark+s) {
						t.Errorf("%s, which is not text of the page, went", s)
					}
				}
			})
		}
	}
}

// twoSharing is a document of two pages with one resources dictionary that
// lists entries, beside the font /F1.
func twoSharing(t *testing.T, entries pdfDict, one, two string) *Document {
	t.Helper()
	d := NewDocument(595, 842)
	mustT(t, d.AddBlankPage(595, 842))
	entries["/Font"] = pdfDict{"/F1": pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")}}
	res := asObject(d, entries)
	for _, v := range entries {
		// The values given are streams and dictionaries: make them objects.
		if kind, ok := v.(pdfDict); ok {
			for name, entry := range kind {
				if _, ref := entry.(pdfRef); !ref {
					kind[name] = asObject(d, entry)
				}
			}
		}
	}
	for i, content := range []string{one, two} {
		page := d.pages[i].Value.(pdfDict)
		page["/Resources"] = res
		page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(content), Decoded: true})
	}
	return d
}

func plainForm(res pdfDict, data string) *pdfStream {
	return &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 300, 14},
		"/Resources": res}, Data: []byte(data), Decoded: true}
}

func markedImage(mark string) *pdfStream {
	return &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 8, "/Height": 8,
		"/ColorSpace": pdfName("/DeviceRGB"), "/BitsPerComponent": 8, "/Filter": pdfName("/DCTDecode")}, Data: markedJPEG(mark)}
}

// RemoveAllText takes the lists that hold text off a page also when nothing
// names them, and so off the pages that share its resources.
func TestRemoveAllTextTakesSharedListsNothingNames(t *testing.T) {
	d := twoSharing(t, pdfDict{"/Properties": pdfDict{"/L1": pdfDict{"/Alt": removedMark + "-alt"}, "/L2": pdfDict{"/ActualText": removedMark + "-actual"},
		"/L3": pdfDict{"/Alt": keptMark + "-alt"}}}, "BT /F1 12 Tf 50 700 Td (shown) Tj ET\n", "/Span /L3 BDC\n0 0 9 9 re f\nEMC\n")
	mustT(t, pageOf(t, d, 1).RemoveAllText())
	checkShared(t, saved(t, d), []string{"-alt", "-actual"}, []string{"-alt"})
}

// A replacement that fails on page 2 takes out what page 1 lost.
func TestReplaceTextFailingLeavesNothingInSharedResources(t *testing.T) {
	d := twoSharing(t, pdfDict{"/Properties": pdfDict{"/L1": pdfDict{"/ActualText": removedMark + "-list"}}},
		"/Span /L1 BDC\nBT /F1 12 Tf 50 700 Td (shown) Tj ET\nEMC\n", "")
	d.pages[1].Value.(pdfDict)["/Contents"] = 7
	if _, err := d.ReplaceText(removedMark, "x"); err == nil {
		t.Fatal("no error for a page whose /Contents is a number")
	}
	checkShared(t, saved(t, d), []string{"-list"}, nil)
}

func TestParagraphLeavesNothingInSharedResources(t *testing.T) {
	d := twoSharing(t, pdfDict{"/Properties": pdfDict{"/L1": pdfDict{"/ActualText": removedMark + "-list"}, "/L2": pdfDict{"/ActualText": keptMark + "-list"}}},
		"/Span /L1 BDC\nBT /F1 12 Tf 50 700 Td (shown) Tj ET\nEMC\n", "/Span /L2 BDC\nBT /F1 12 Tf 50 700 Td (shown) Tj ET\nEMC\n")
	// A page nothing refers to does not count.
	asObject(d, pdfDict{"/Resources": d.pages[0].Value.(pdfDict)["/Resources"],
		"/Contents": asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("/Span /L1 BDC EMC"), Decoded: true})})
	setParagraphs(t, d)
	checkShared(t, saved(t, d), []string{"-list"}, []string{"-list"})
}

func TestTableRemovalLeavesNothingInSharedResources(t *testing.T) {
	for _, replace := range []bool{false, true} {
		d := NewDocument(595, 842)
		mustT(t, d.AddBlankPage(595, 842))
		p := pageOf(t, d, 1)
		table := func() *Table {
			tb := NewTable().SetColumnWidths([]float64{150, 150}).SetDefaultCellBorder(BorderInfo{Sides: BorderSideAll, Width: 1})
			for range 3 {
				row := tb.AddRow()
				row.AddCell("cell")
				row.AddCell("cell")
			}
			return tb
		}
		_, err := p.AddTable(table(), Rectangle{LLX: 50, LLY: 500, URX: 350, URY: 700})
		mustT(t, err)
		ta := NewTableAbsorber()
		mustT(t, ta.Visit(p))
		if len(ta.TableList()) != 1 {
			t.Fatalf("%d tables", len(ta.TableList()))
		}
		box := ta.TableList()[0].Rect
		mustT(t, p.AddImageFromStream(bytes.NewReader(markedJPEG(removedMark+"-image")), Rectangle{LLX: box.LLX + 2, LLY: box.LLY + 2, URX: box.LLX + 12, URY: box.LLY + 12}))
		mustT(t, p.AddImageFromStream(bytes.NewReader(markedJPEG(keptMark+"-image")), Rectangle{LLX: 50, LLY: 100, URX: 90, URY: 140}))
		res := asObject(d, p.pageResources())
		p.pageDict()["/Resources"] = res
		pageOf(t, d, 2).pageDict()["/Resources"] = res
		ta = NewTableAbsorber()
		mustT(t, ta.Visit(p))
		if replace {
			mustT(t, ta.Replace(p, ta.TableList()[0], table()))
		} else {
			mustT(t, ta.Remove(ta.TableList()[0]))
		}
		checkShared(t, saved(t, d), []string{"-image"}, []string{"-image"})
	}
}

// A form the caller holds can be placed again after its text was edited on
// the page, with the form inside it that was edited too.
func TestSharedResourcesOfLiveForms(t *testing.T) {
	d := NewDocument(595, 842)
	mustT(t, d.AddBlankPage(595, 842))
	whole := Rectangle{URX: 300, URY: 40}
	inner := d.CreateForm(300, 40)
	mustT(t, inner.Canvas().AddText(keptMark+"-inner", TextStyle{Size: 12}, whole))
	outer := d.CreateForm(300, 40)
	mustT(t, outer.Canvas().AddForm(inner, whole))
	p := pageOf(t, d, 1)
	mustT(t, p.AddForm(outer, Rectangle{LLX: 50, LLY: 600, URX: 350, URY: 640}))
	res := asObject(d, p.pageResources())
	p.pageDict()["/Resources"] = res
	pageOf(t, d, 2).pageDict()["/Resources"] = res
	for _, f := range wordsFound(t, d, keptMark) {
		f.Text = "new"
	}
	mustT(t, d.ApplyTextChanges())
	if xobjs, _ := resolveRefToDict(d.objects, pageOf(t, d, 2).pageResources()["/XObject"]); len(xobjs) != 0 {
		t.Errorf("page 2, which draws nothing, still lists %v", xobjs)
	}
	saved(t, d) // which drops what nothing uses, and not what the caller holds
	mustT(t, pageOf(t, d, 2).AddForm(outer, Rectangle{LLX: 50, LLY: 600, URX: 350, URY: 640}))
	text, err := pageOf(t, reopened(t, saved(t, d)), 2).ExtractText()
	mustT(t, err)
	if !strings.Contains(text, keptMark+"-inner") {
		t.Errorf("the form placed again shows %q", text)
	}
}

// So can a form not placed yet whose canvas draws what a page lost.
func TestSharedResourcesOfAWaitingCanvas(t *testing.T) {
	d := twoSharing(t, pdfDict{"/XObject": pdfDict{"/Fm1": plainForm(nil, "BT /F1 12 Tf 0 2 Td ("+keptMark+"-form) Tj ET")}}, "q 1 0 0 1 50 700 cm /Fm1 Do Q\n", "")
	shared := d.pages[0].Value.(pdfDict)["/Resources"].(pdfRef)
	res := d.objects[shared.Num].Value.(pdfDict)
	d.objects[res["/XObject"].(pdfDict)["/Fm1"].(pdfRef).Num].Value.(*pdfStream).Dict["/Resources"] = pdfDict{"/Font": res["/Font"]}
	waiting := d.CreateForm(300, 40)
	canvas := waiting.Canvas().pageDict()
	canvas["/Resources"] = shared
	canvas["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("/Fm1 Do"), Decoded: true})
	mustT(t, pageOf(t, d, 1).RemoveAllText())
	mustT(t, pageOf(t, d, 2).AddForm(waiting, Rectangle{LLX: 50, LLY: 600, URX: 350, URY: 640}))
	text, err := pageOf(t, reopened(t, saved(t, d)), 2).ExtractText()
	mustT(t, err)
	if !strings.Contains(text, keptMark+"-form") {
		t.Errorf("the form placed after the call shows %q", text)
	}
}

// A page whose content cannot be read keeps all that its resources list.
func TestSharedResourcesOfUnreadableContent(t *testing.T) {
	for name, broken := range map[string]*pdfStream{
		"not decoded": {Dict: pdfDict{"/Filter": pdfName("/NoSuchDecode")}, Data: []byte("q Q")},
		"not parsed":  {Dict: pdfDict{}, Data: []byte("q Q << /A"), Decoded: true},
	} {
		t.Run(name, func(t *testing.T) {
			d := twoSharing(t, pdfDict{"/XObject": pdfDict{"/Im1": markedImage(keptMark + "-image")}},
				"q 100 0 0 14 50 700 cm /Im1 Do Q\n/Span /L1 BDC 50 600 9 9 re f EMC\n", "")
			shared := d.pages[0].Value.(pdfDict)["/Resources"].(pdfRef)
			d.objects[shared.Num].Value.(pdfDict)["/Properties"] = pdfDict{"/L1": pdfDict{"/Alt": keptMark + "-direct"}}
			d.pages[1].Value.(pdfDict)["/Contents"] = pdfArray{asObject(d, broken)}
			sharedRedacted(t, d)
			checkShared(t, saved(t, d), nil, []string{"-image", "-direct"})
		})
	}
}

// A page that selects a pattern keeps it, also when it paints nothing with it:
// to some readers a name that is not there is an error.
func TestSharedPatternSelectedElsewhere(t *testing.T) {
	cell := &pdfStream{Dict: pdfDict{"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1, "/BBox": pdfArray{0, 0, 9, 9},
		"/XStep": 9, "/YStep": 9, "/Resources": pdfDict{}}, Data: []byte("0 0 5 5 re f % " + keptMark + "-cell"), Decoded: true}
	d := twoSharing(t, pdfDict{"/Pattern": pdfDict{"/P1": cell}}, "/Pattern cs /P1 scn 50 700 100 14 re f\n", "/Pattern cs /P1 scn\n")
	sharedRedacted(t, d)
	checkShared(t, saved(t, d), nil, []string{"-cell"})
}

// When a later page fails, what the pages before it lost is still taken out.
func TestSharedResourcesWhenALaterPageFails(t *testing.T) {
	d := twoSharing(t, pdfDict{"/XObject": pdfDict{"/Im1": markedImage(removedMark + "-image"),
		"/FmNoBox": &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form")}, Data: []byte("0 0 9 9 re f"), Decoded: true}}},
		"q 100 0 0 14 50 700 cm /Im1 Do Q\n", "/FmNoBox Do\n")
	for n := 1; n <= 2; n++ {
		p := pageOf(t, d, n)
		p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 0, LLY: 0, URX: 595, URY: 842}))
	}
	if err := d.ApplyRedactions(); err == nil {
		t.Fatal("a form with no /BBox was redacted")
	}
	checkShared(t, saved(t, d), []string{"-image"}, nil)
}

// What drawnWalk takes for drawn, for content with each way to draw.
func TestDrawnWalk(t *testing.T) {
	d := NewDocument(100, 100)
	names := map[int]string{}
	thing := func(name string) pdfRef {
		ref := asObject(d, pdfDict{"/Name": name})
		names[ref.Num] = name
		return ref
	}
	stream := func(dict pdfDict, data string) pdfRef {
		return asObject(d, &pdfStream{Dict: dict, Data: []byte(data), Decoded: true})
	}
	form := func(name, data string, res pdfValue) pdfRef {
		dict := pdfDict{"/Subtype": pdfName("/Form")}
		if res != nil {
			dict["/Resources"] = res
		}
		ref := stream(dict, data)
		names[ref.Num] = name
		return ref
	}
	cell := func(name, data string, res pdfValue) pdfRef {
		ref := form(name, data, res)
		d.objects[ref.Num].Value.(*pdfStream).Dict = pdfDict{"/PatternType": 1, "/Resources": res}
		return ref
	}
	type3 := func(data string, res pdfValue) pdfRef {
		font := pdfDict{"/Subtype": pdfName("/Type3"), "/CharProcs": pdfDict{"/a": stream(pdfDict{}, data)}}
		if res != nil {
			font["/Resources"] = res
		}
		return asObject(d, font)
	}
	own := func(name string) pdfDict { return pdfDict{"/XObject": pdfDict{"/X": thing(name)}} }
	mask := func(group pdfRef) pdfDict { return pdfDict{"/SMask": pdfDict{"/G": group}} }
	loop := form("loop", "/Loop Do /A Do", nil)
	// Forms inside one another, more of them than are followed.
	deep := form("deepest", "", own("deep"))
	for range maxFormRedactDepth + 2 {
		deep = form("", "/X Do", pdfDict{"/XObject": pdfDict{"/X": deep}})
	}
	res := pdfDict{
		"/XObject": pdfDict{"/A": thing("a"), "/B": thing("b"), "/Own": form("own", "/X Do /A Do", own("x")), "/Heir": form("heir", "/B Do", nil),
			"/Loop": loop, "/Deep": deep, "/Bad": form("bad", "<< /A", own("inbad")), "/Colour": form("colour", "0 0 1 1 re f", own("no")),
			"/Coded": asObject(d, &pdfStream{Dict: pdfDict{"/Subtype": pdfName("/Form"), "/Filter": pdfName("/NoSuchDecode"), "/Resources": own("incoded")}})},
		"/Pattern":    pdfDict{"/P": cell("p", "/X Do", own("incell")), "/S": cell("s", "", pdfDict{})},
		"/Properties": pdfDict{"/L": thing("l"), "/M": thing("m")},
		"/Font":       pdfDict{"/T": type3("/X Do", own("inglyph")), "/U": type3("/B Do", nil), "/F": pdfDict{"/Subtype": pdfName("/Type1")}},
		"/ExtGState": pdfDict{"/G": mask(form("group", "/X Do", own("inmask"))), "/H": mask(form("group", "/B Do", nil)),
			"/Fo": pdfDict{"/Font": pdfArray{type3("/X Do", own("instatefont")), 12}}, "/N": pdfDict{"/SMask": pdfName("/None")}},
	}
	for _, c := range []struct {
		content, want string
		selected      bool // a pattern counts from where it is selected
	}{
		{"", "", false},
		{"/P scn", "incell p", true},
		{"/P SCN", "incell p", true},
		{"/P scn /S scn 0 0 1 1 re f", "incell p s", true},
		{"/A Do", "a", false},
		{"/None Do", "", false},
		{"/Own Do", "own x", false},
		{"/Heir Do", "b heir", false},
		{"/Loop Do", "a loop", false},
		{"/Deep Do", "deep deepest", false}, // too deep to see that it is not drawn
		{"/Bad Do", "bad inbad", false},
		{"/Coded Do", "incoded", false},
		{"/L BMC", "", false},
		{"/Span /L BDC", "l", false},
		{"/Span /M DP", "m", false},
		{"/Span <</MCID 1>> BDC", "", false},
		{"/F 1 Tf /T 1 Tf", "inglyph", false},
		{"/U 1 Tf", "b", false},
		{"/G gs", "inmask", false},
		{"/H gs", "b", false},
		{"/Fo gs", "instatefont", false},
		{"/N gs", "", false},
		{"/P scn", "", false},
		{"/P scn 0 0 1 1 re f", "incell p", false},
		{"/P SCN 0 0 1 1 re S", "incell p", false},
		{"/P scn 0 g 0 0 1 1 re f", "", false},
		{"/P SCN 0 G 0 0 1 1 re S", "", false},
		{"q /P scn Q 0 0 1 1 re f", "", false},
		{"/P scn q 0 g Q 0 0 1 1 re f", "incell p", false},
		{"/P scn /S scn 0 0 1 1 re f", "s", false},
		{"/P scn /Colour Do", "colour incell p", false},
		{"/A Do << /B", "a b bad colour deep deepest group heir inbad incell incoded inglyph inmask instatefont l loop m no own p s x", false},
	} {
		w := newDrawnWalk(d.objects)
		w.painted = !c.selected
		w.content([]byte(c.content), res, 0)
		found := map[string]bool{}
		for key := range w.drawn {
			if name := names[key.num]; name != "" {
				found[name] = true
			}
		}
		if got := strings.Join(slices.Sorted(maps.Keys(found)), " "); got != c.want {
			t.Errorf("%q draws %q, want %q", c.content, got, c.want)
		}
	}
}

// An image page 1 loses stays listed for what draws it without being on a
// page, and for nothing that merely refers to it.
func TestDrawnElsewhere(t *testing.T) {
	const draw = "q 100 0 0 14 0 0 cm /Im1 Do Q"
	for name, c := range map[string]struct {
		kept bool
		add  func(d *Document, shared pdfRef, form pdfRef)
	}{
		"nothing": {false, func(*Document, pdfRef, pdfRef) {}},
		"resources of the form dictionary": {false, func(d *Document, shared, _ pdfRef) {
			d.catalog["/AcroForm"] = pdfDict{"/Fields": pdfArray{}, "/DR": pdfDict{"/XObject": maps.Clone(d.objects[shared.Num].Value.(pdfDict)["/XObject"].(pdfDict))}}
		}},
		"form that lists it in place": {false, func(d *Document, shared, _ pdfRef) {
			list := maps.Clone(d.objects[shared.Num].Value.(pdfDict)["/XObject"].(pdfDict))
			page := d.pages[1].Value.(pdfDict)
			page["/Resources"] = pdfDict{"/XObject": pdfDict{"/Fm2": asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"),
				"/Resources": pdfDict{"/XObject": list}}, Data: []byte("0 0 9 9 re f"), Decoded: true})}}
		}},
		"private data of a stream": {true, func(d *Document, _, form pdfRef) {
			st := d.objects[d.pages[1].Value.(pdfDict)["/Contents"].(pdfRef).Num].Value.(*pdfStream)
			st.Dict["/PieceInfo"] = pdfDict{"/A": form}
		}},
		"page with its content in two streams": {true, func(d *Document, _, _ pdfRef) {
			part := func(s string) pdfRef { return asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(s), Decoded: true}) }
			d.pages[1].Value.(pdfDict)["/Contents"] = pdfArray{part("q 100 0 0 14 0 0 cm /Im1 Do"), part("Q")}
		}},
		"form two pages give other resources": {true, func(d *Document, shared, _ pdfRef) {
			heir := asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 300, 14}, "/Heir": true},
				Data: []byte(draw), Decoded: true})
			mustT(t, d.AddBlankPage(595, 842))
			image := d.objects[shared.Num].Value.(pdfDict)["/XObject"].(pdfDict)["/Im1"]
			for i, im := range []pdfValue{image, asObject(d, markedImage("another"))} {
				page := d.pages[i+1].Value.(pdfDict)
				page["/Resources"] = pdfDict{"/XObject": pdfDict{"/Fm1": heir, "/Im1": im}}
				page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("/Fm1 Do"), Decoded: true})
			}
		}},
		"icon of a button": {true, func(d *Document, _, form pdfRef) {
			d.pages[1].Value.(pdfDict)["/Annots"] = pdfArray{asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"),
				"/Rect": pdfArray{0, 0, 9, 9}, "/MK": pdfDict{"/I": form}})}
		}},
		"named appearance": {true, func(d *Document, _, form pdfRef) {
			d.catalog["/Names"] = asObject(d, pdfDict{"/AP": pdfDict{"/Names": pdfArray{"one", form}}})
		}},
		"named appearance in the catalog": {true, func(d *Document, _, form pdfRef) {
			d.catalog["/Names"] = pdfDict{"/AP": pdfDict{"/Names": pdfArray{"one", form}}}
		}},
		"unlisted annotation": {true, func(d *Document, _, form pdfRef) {
			d.catalog["/PieceInfo"] = pdfDict{"/A": asObject(d, pdfDict{"/AP": pdfDict{"/N": form}})}
		}},
		"unlisted page": {true, func(d *Document, shared, _ pdfRef) {
			d.catalog["/PieceInfo"] = pdfDict{"/A": asObject(d, pdfDict{"/Resources": shared,
				"/Contents": asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(draw), Decoded: true})})}
		}},
		"form listed and not drawn": {false, func(d *Document, shared, form pdfRef) {
			d.objects[shared.Num].Value.(pdfDict)["/XObject"].(pdfDict)["/Fm1"] = form
		}},
		"form listed in an object of its own": {false, func(d *Document, shared, form pdfRef) {
			res := d.objects[shared.Num].Value.(pdfDict)
			list := res["/XObject"].(pdfDict)
			list["/Fm1"] = form
			res["/XObject"] = asObject(d, list)
		}},
		"soft mask not used": {false, func(d *Document, shared, form pdfRef) {
			d.objects[shared.Num].Value.(pdfDict)["/ExtGState"] = pdfDict{"/G1": pdfDict{"/SMask": asObject(d, pdfDict{"/S": pdfName("/Alpha"), "/G": form})}}
		}},
		"structure tree": {false, func(d *Document, _, form pdfRef) {
			d.catalog["/StructTreeRoot"] = asObject(d, pdfDict{"/K": pdfDict{"/S": pdfName("/Figure"), "/K": pdfArray{
				pdfDict{"/Type": pdfName("/OBJR"), "/Obj": form}, pdfDict{"/Type": pdfName("/MCR"), "/Stm": form, "/MCID": 0}}}})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			d := twoSharing(t, pdfDict{"/XObject": pdfDict{"/Im1": markedImage(removedMark + "-image")}}, "q 1 0 0 1 50 700 cm "+draw+" Q\n", "")
			if d.catalog == nil {
				d.catalog = pdfDict{}
			}
			shared := d.pages[1].Value.(pdfDict)["/Resources"].(pdfRef)
			c.add(d, shared, asObject(d, plainForm(nil, draw)))
			for _, obj := range d.objects {
				if st, ok := obj.Value.(*pdfStream); ok && dictGetName(st.Dict, "/Subtype") == "/Form" && st.Dict["/Heir"] == nil {
					st.Dict["/Resources"] = shared
				}
			}
			sharedRedacted(t, d)
			if got := fileHoldsWhole(saved(t, d), removedMark+"-image"); got != c.kept {
				t.Errorf("the file holds the image: %v, want %v", got, c.kept)
			}
		})
	}
}

func pagePixels(t *testing.T, d *Document, n int) []byte {
	t.Helper()
	img, err := pageOf(t, d, n).RenderImage(RenderOptions{DPI: 72})
	mustT(t, err)
	var out []byte
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			out = append(out, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return out
}
