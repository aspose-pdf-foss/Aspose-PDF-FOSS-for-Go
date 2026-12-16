// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// asObjects returns v with its i-th scalar (number, name or string, counted
// through direct dictionaries and arrays in key order) held as an object of
// its own, or with every one when i is negative; n is how many there are.
func asObjects(d *Document, v pdfValue, i int, keep ...string) (out pdfValue, n int) {
	var walk func(v pdfValue) pdfValue
	walk = func(v pdfValue) pdfValue {
		switch x := v.(type) {
		case pdfDict:
			c := pdfDict{}
			for _, k := range slices.Sorted(maps.Keys(x)) {
				if slices.Contains(keep, k) {
					c[k] = x[k]
				} else {
					c[k] = walk(x[k])
				}
			}
			return c
		case pdfArray:
			c := make(pdfArray, len(x))
			for j, e := range x {
				c[j] = walk(e)
			}
			return c
		case int, float64, pdfName, string:
			n++
			if i < 0 || n-1 == i {
				return pdfRef{Num: d.addObject(v)}
			}
		}
		return v
	}
	return walk(v), n
}

// A number of a /W array may be an indirect object wherever it stands. One
// left unread took the groups after it out of step (49199.pdf).
func TestCIDWidthsAsReferences(t *testing.T) {
	d := NewDocument(100, 100)
	font := func(cid pdfDict) pdfDict {
		return pdfDict{"/Subtype": pdfName("/Type0"), "/Encoding": pdfName("/Identity-V"), "/DescendantFonts": pdfArray{cid}}
	}
	cid := pdfDict{
		"/DW": 900, "/W": pdfArray{1, pdfArray{500, 600.5}, 10, 12, 700, 20, pdfArray{800}},
		"/DW2": pdfArray{700, -900}, "/W2": pdfArray{7, pdfArray{-500, 11, 22}, 20, 21, -300, 55, 66},
	}
	wantW := map[uint16]float64{1: 500, 2: 600.5, 10: 700, 11: 700, 12: 700, 20: 800}
	wantV := map[uint16][3]float64{7: {-500, 11, 22}, 20: {-300, 55, 66}, 21: {-300, 55, 66}}
	_, n := asObjects(d, cid, -1)
	if n != 20 {
		t.Fatalf("%d numbers, want 20", n)
	}
	for i := -1; i <= n; i++ { // -1: all of them; n: none
		v, _ := asObjects(d, cid, i)
		fi := resolveFont(d.objects, font(v.(pdfDict)))
		if !maps.Equal(fi.cidWidths, wantW) || fi.defaultW != 900 {
			t.Errorf("number %d a reference: widths %v, default %v", i, fi.cidWidths, fi.defaultW)
		}
		if !maps.Equal(fi.w2, wantV) || fi.dw2 != [2]float64{700, -900} {
			t.Errorf("number %d a reference: vertical %v, default %v", i, fi.w2, fi.dw2)
		}
	}
}

// What a simple font's dictionaries say, each entry an object of its own.
func TestSimpleFontEntriesAsReferences(t *testing.T) {
	d := NewDocument(100, 100)
	dict := pdfDict{
		"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Face"),
		"/FirstChar": 65, "/LastChar": 67, "/Widths": pdfArray{500, 600, 700, 800},
		"/Encoding":       pdfDict{"/BaseEncoding": pdfName("/MacRomanEncoding"), "/Differences": pdfArray{66, pdfName("/Omega")}},
		"/FontDescriptor": pdfDict{"/MissingWidth": 333, "/Ascent": 750, "/Descent": -250, "/ItalicAngle": -12, "/Flags": 2},
	}
	check := func(what string, dict pdfDict) {
		t.Helper()
		fi := resolveFont(d.objects, dict)
		if fi.name != "/Face" || !fi.known || !fi.positioned || !fi.italic || !fi.serif || fi.ascent != 750 || fi.descent != -250 {
			t.Errorf("%s: %q known %v positioned %v italic %v serif %v %v %v", what, fi.name, fi.known, fi.positioned, fi.italic, fi.serif, fi.ascent, fi.descent)
		}
		// D is past /LastChar, though /Widths goes on.
		for c, w := range map[byte]float64{'A': 500, 'B': 600, 'C': 700, 'D': 333, '0': 333} {
			if fi.widths[c] != w {
				t.Errorf("%s: width of %c = %v, want %v", what, c, fi.widths[c], w)
			}
		}
		if fi.encoding['A'] != 'A' || fi.encoding['B'] != 'Ω' && fi.encoding['B'] != 'Ω' || fi.encoding[0x80] != 'Ä' || fi.glyphNames['B'] != "Omega" {
			t.Errorf("%s: encoding %q %q %q, name %q", what, fi.encoding['A'], fi.encoding['B'], fi.encoding[0x80], fi.glyphNames['B'])
		}
	}
	// The elements of /Differences stay direct: no file of the corpus has one
	// as a reference, and the array as a whole often is.
	_, n := asObjects(d, dict, -1, "/Differences")
	for i := -1; i <= n; i++ {
		v, _ := asObjects(d, dict, i, "/Differences")
		check(fmt.Sprintf("entry %d", i), v.(pdfDict))
	}
	for _, k := range []string{"/Widths", "/Encoding", "/FontDescriptor"} {
		c := maps.Clone(dict)
		c[k] = pdfRef{Num: d.addObject(dict[k])}
		check(k, c)
	}
	c := maps.Clone(dict)
	enc := maps.Clone(dict["/Encoding"].(pdfDict))
	enc["/Differences"] = pdfRef{Num: d.addObject(enc["/Differences"])}
	c["/Encoding"] = enc
	check("/Differences", c)

	// Without /LastChar the array says how far the widths go.
	c = maps.Clone(dict)
	delete(c, "/LastChar")
	if fi := resolveFont(d.objects, c); fi.widths['D'] != 800 || fi.widths['E'] != 333 {
		t.Errorf("no /LastChar: widths of D and E %v %v", fi.widths['D'], fi.widths['E'])
	}
}

func TestCIDOrderingAsReference(t *testing.T) {
	d := NewDocument(100, 100)
	dict := pdfDict{"/Subtype": pdfName("/Type0"), "/Encoding": pdfName("/Identity-H"), "/DescendantFonts": pdfArray{pdfDict{
		"/CIDSystemInfo": pdfDict{"/Registry": "Adobe", "/Ordering": pdfRef{Num: d.addObject("Japan1")}, "/Supplement": 2}}}}
	if fi := resolveFont(d.objects, dict); fi.ordering != "Japan1" || fi.cidToUni[843] != 'あ' {
		t.Errorf("ordering %q, CID 843 reads %q", fi.ordering, fi.cidToUni[843])
	}
}

// resolvedEntries must not write into the file's own dictionary.
func TestResolvedEntriesLeavesTheDictionary(t *testing.T) {
	d := NewDocument(100, 100)
	ref := pdfRef{Num: d.addObject(pdfName("/Face"))}
	dict := pdfDict{"/BaseFont": ref, "/Missing": pdfRef{Num: 9999}, "/FirstChar": 1}
	got := resolvedEntries(d.objects, dict)
	if dict["/BaseFont"] != ref || got["/BaseFont"] != pdfName("/Face") || got["/FirstChar"] != 1 || len(got) != 3 {
		t.Errorf("got %v from %v", got, dict)
	}
}

// Groups that cover the same CIDs: the last one counts, as it did when each
// was written over the one before.
func TestCIDGroupsTheLastCounts(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for round := range 300 {
		var arr pdfArray
		want := map[uint16]float64{}
		put := func(c int, w float64) {
			if c >= 0 && c <= 0xFFFF {
				want[uint16(c)] = w
			}
		}
		base := []int{0, 0, 65500, -20}[rnd.Intn(4)]
		for range rnd.Intn(12) {
			first := base + rnd.Intn(50)
			if rnd.Intn(2) == 0 {
				list := make(pdfArray, rnd.Intn(20))
				for j := range list {
					list[j] = rnd.Intn(1000)
					put(first+j, float64(list[j].(int)))
				}
				arr = append(arr, first, list)
				continue
			}
			last, w := first+rnd.Intn(30)-3, rnd.Intn(1000)
			for c := first; c <= last; c++ {
				put(c, float64(w))
			}
			arr = append(arr, first, last, w)
		}
		if got := parseCIDWidthArray(nil, arr); !maps.Equal(got, want) {
			t.Fatalf("round %d: %v gives %v, want %v", round, arr, got, want)
		}
	}
	// What is not a number is stepped over, and an array cut short ends there.
	for _, tc := range []struct {
		arr  pdfArray
		want map[uint16]float64
	}{
		{pdfArray{pdfName("/X"), 5, pdfArray{100}}, map[uint16]float64{5: 100}},
		{pdfArray{4, pdfName("/X"), 5, pdfArray{100}}, map[uint16]float64{5: 100}},
		{pdfArray{5, pdfArray{100}, 7, 8}, map[uint16]float64{5: 100}},
		{pdfArray{5, pdfArray{100}, 7}, map[uint16]float64{5: 100}},
		{pdfArray{1 << 30, pdfArray{100}, 0, 1 << 30, 7}, parseCIDWidthArray(nil, pdfArray{0, 65535, 7})},
	} {
		if got := parseCIDWidthArray(nil, tc.arr); !maps.Equal(got, tc.want) {
			t.Errorf("%v gives %v, want %v", tc.arr, got, tc.want)
		}
	}
	if n := len(parseCIDWidthArray(nil, pdfArray{0, 65535, 7})); n != 65536 {
		t.Errorf("a group over every CID sets %d", n)
	}
}

// Each group of a few bytes may cover all 65,536 CIDs, and each used to be
// written out: a megabyte of them took minutes.
func TestManyGroupsOverAllCIDs(t *testing.T) {
	d := NewDocument(100, 100)
	list := make(pdfArray, 65536*3)
	for i := range list {
		list[i] = 500
	}
	ref := pdfRef{Num: d.addObject(list)}
	for name, group := range map[string]pdfArray{"ranges": {0, 65535, 500}, "lists": {0, ref}} {
		arr := slices.Repeat(group, 100000)
		t0 := time.Now()
		if n := len(parseCIDWidthArray(d.objects, arr)); n != 65536 {
			t.Errorf("/W, %s: %d CIDs", name, n)
		}
		if e := time.Since(t0); e > 3*time.Second {
			t.Errorf("/W, %s: %v", name, e)
		}
	}
	for name, group := range map[string]pdfArray{"ranges": {0, 65535, -500, 1, 2}, "lists": {0, ref}} {
		arr := slices.Repeat(group, 100000)
		t0 := time.Now()
		if n := len(parseCIDVerticalArray(d.objects, arr)); n != 65536 {
			t.Errorf("/W2, %s: %d CIDs", name, n)
		}
		if e := time.Since(t0); e > 3*time.Second {
			t.Errorf("/W2, %s: %v", name, e)
		}
	}
}

// A redaction takes the glyphs under it by the widths the font states, and
// leaves the others where they were, whichever way the numbers are written.
func TestRedactWithWidthsAsReferences(t *testing.T) {
	// Twenty glyphs of CIDs 1 to 20, all 1 em but the first three.
	w := pdfArray{1, pdfArray{500, 500}, 3, 3, 2000, 4, 20, 1000}
	show := "<"
	for c := 1; c <= 20; c++ {
		show += fmt.Sprintf("%04X", c)
	}
	for _, all := range []bool{false, true} {
		d := NewDocument(400, 600)
		var widths pdfValue = w
		if all {
			widths, _ = asObjects(d, w, -1)
		}
		cmap := "1 beginbfrange\n<0001> <0014> <0041>\nendbfrange\n"
		font := d.addObject(pdfDict{
			"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type0"), "/BaseFont": pdfName("/F"), "/Encoding": pdfName("/Identity-H"),
			"/ToUnicode":       pdfRef{Num: d.addObject(&pdfStream{Dict: pdfDict{}, Data: []byte(cmap), Decoded: true})},
			"/DescendantFonts": pdfArray{pdfDict{"/Subtype": pdfName("/CIDFontType2"), "/BaseFont": pdfName("/F"), "/DW": 100, "/W": widths}},
		})
		p, _ := d.Page(1)
		p.pageDict()["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": pdfRef{Num: font}}}
		if err := p.appendToContentStream([]byte("BT /F1 10 Tf 100 500 Td " + show + "> Tj ET")); err != nil {
			t.Fatal(err)
		}
		// A and B are 5 pt wide, C 20, so D starts at 130 and is 10 wide.
		p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 129, LLY: 495, URX: 151, URY: 515}))
		if err := d.ApplyRedactions(); err != nil {
			t.Fatal(err)
		}
		got, err := p.ExtractText()
		if err != nil {
			t.Fatal(err)
		}
		if got = strings.ReplaceAll(strings.TrimSpace(got), " ", ""); got != "ABCFGHIJKLMNOPQRST" {
			t.Errorf("references %v: left %q", all, got)
		}
		m, err := p.SearchText("F")
		if err != nil || len(m) != 1 || m[0].Rect.LLX < 149.9 || m[0].Rect.LLX > 150.1 {
			t.Errorf("references %v: F found at %+v, %v", all, m, err)
		}
	}
}

// The other readers of a font dictionary: each gives the same answer when the
// entries are references.
func TestFontReadersWithReferences(t *testing.T) {
	// Unembedding goes by the name and the widths.
	t.Run("unembed", func(t *testing.T) {
		for _, narrow := range []bool{false, true} {
			d := NewDocument(200, 200)
			w, _ := standard14Widths("/Helvetica")
			if narrow {
				w['A'] = 400 // another face under the name
			}
			id := addSimpleEmbeddedFontRange(d, "/ArialMT", 32, 255, w)
			v, _ := asObjects(d, d.objects[id].Value, -1, "/FontDescriptor", "/Type", "/Subtype")
			d.objects[id].Value = v
			p, _ := d.Page(1)
			attachFontToPage(p, id)
			want := 1
			if narrow {
				want = 0
			}
			if got := d.unembedFonts(); got != want {
				t.Errorf("narrow %v: %d fonts unembedded, want %d", narrow, got, want)
			}
		}
	})
	t.Run("cmap and font of one collection", func(t *testing.T) {
		d, _ := dictFontDoc(t, pdfDict{}, "")
		info := pdfDict{"/Registry": "Adobe", "/Ordering": "Japan1", "/Supplement": 2}
		v, _ := asObjects(d, info, -1)
		cid := d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/CIDFontType2"), "/BaseFont": pdfName("/MS-Gothic"), "/CIDSystemInfo": v})
		font := d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type0"), "/BaseFont": pdfRef{Num: d.addObject(pdfName("/MS-Gothic"))},
			"/Encoding": pdfName("/90ms-RKSJ-H"), "/DescendantFonts": pdfArray{pdfRef{Num: cid}}})
		p, _ := d.Page(1)
		pd := p.pageDict()
		pd["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": pdfRef{Num: font}}}
		pd["/Contents"] = pdfRef{Num: d.addObject(buildFlateStream([]byte("BT /F1 12 Tf (Latin) Tj ET")))}
		if fontIssueRules(d.fontDictIssues(2))["CIDSYSTEMINFO_MISMATCH"] {
			t.Errorf("%+v", d.fontDictIssues(2))
		}
		info["/Ordering"] = "GB1"
		v, _ = asObjects(d, info, -1)
		d.objects[cid].Value.(pdfDict)["/CIDSystemInfo"] = v
		issues := d.fontDictIssues(2)
		if !fontIssueRules(issues)["CIDSYSTEMINFO_MISMATCH"] {
			t.Error("another collection passes")
		}
		for _, i := range issues {
			if i.rule == "CIDSYSTEMINFO_MISMATCH" && (!strings.Contains(i.msg, "/MS-Gothic") || !strings.Contains(i.msg, "Adobe-GB1-2")) {
				t.Errorf("message %q", i.msg)
			}
		}
	})
	t.Run("an embedded cmap's collection", func(t *testing.T) {
		d := NewDocument(200, 200)
		v, _ := asObjects(d, pdfDict{"/Registry": "Adobe", "/Ordering": "Korea1", "/Supplement": 1}, -1)
		cmap := d.addObject(&pdfStream{Dict: pdfDict{"/CMapName": pdfName("/Own"), "/CIDSystemInfo": v}, Decoded: true})
		reg, ord, sup, ok := d.cmapSystemInfo(pdfDict{"/Encoding": pdfRef{Num: cmap}})
		if !ok || reg != "Adobe" || ord != "Korea1" || sup != 1 {
			t.Errorf("%q %q %d %v", reg, ord, sup, ok)
		}
	})
	t.Run("a conversion lowers the supplement", func(t *testing.T) {
		d := NewDocument(200, 200)
		v, _ := asObjects(d, pdfDict{"/Registry": "Adobe", "/Ordering": "Japan1", "/Supplement": 6}, -1)
		cid := d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/CIDFontType2"), "/BaseFont": pdfName("/MS-Gothic"), "/CIDSystemInfo": v})
		p, _ := d.Page(1)
		attachFontToPage(p, d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type0"), "/BaseFont": pdfName("/MS-Gothic"),
			"/Encoding": pdfName("/90ms-RKSJ-H"), "/DescendantFonts": pdfArray{pdfRef{Num: cid}}}))
		if err := p.appendToContentStream([]byte("BT /F1 10 Tf (x) Tj ET")); err != nil {
			t.Fatal(err)
		}
		d.fixFontDicts(2)
		got := d.objects[cid].Value.(pdfDict)["/CIDSystemInfo"].(pdfDict)
		if want := (pdfDict{"/Registry": "Adobe", "/Ordering": "Japan1", "/Supplement": 2}); !reflect.DeepEqual(got, want) {
			t.Errorf("%v, want %v", got, want)
		}
	})
	t.Run("the advances a substitute gets", func(t *testing.T) {
		d := NewDocument(200, 200)
		v, _ := asObjects(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/SomeFace"),
			"/FirstChar": 65, "/LastChar": 66, "/Widths": pdfArray{510, 620}, "/Encoding": pdfName("/WinAnsiEncoding")}, -1)
		f := loadStdFont("Arimo-Regular.ttf")
		dict := v.(pdfDict)
		got := d.documentAdvances(dict, resolveFont(d.objects, dict), f, map[uint32]bool{'A': true, 'B': true})
		if want := map[uint16]float64{f.glyphID('A'): 510, f.glyphID('B'): 620}; !reflect.DeepEqual(got, want) {
			t.Errorf("%v, want %v", got, want)
		}
	})
	t.Run("the CID set of a subset", func(t *testing.T) {
		d, cid := cidFontDoc(t, "/ABCDEF+DejaVu")
		desc, _ := resolveRefToDict(d.objects, cid["/FontDescriptor"])
		cid["/BaseFont"] = pdfRef{Num: d.addObject(cid["/BaseFont"])}
		delete(desc, "/CIDSet")
		if !hasPDFARule(d.ValidatePDFA(PDFA1B), "CIDSET_MISSING") {
			t.Error("missing /CIDSet not reported")
		}
		d.fixCIDSets(1)
		if desc["/CIDSet"] == nil {
			t.Error("no /CIDSet written")
		}
	})
	t.Run("the HTML export knows the font", func(t *testing.T) {
		d := NewDocument(200, 200)
		p, _ := d.Page(1)
		attachFontToPage(p, d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"),
			"/BaseFont": pdfRef{Num: d.addObject(pdfName("/SomeFace"))}, "/Encoding": pdfName("/WinAnsiEncoding")}))
		m := newHTMLFontSet(d).pageFonts(p)
		if _, ok := m["SomeFace"]; !ok {
			t.Errorf("fonts %v", m)
		}
	})
	t.Run("a standard font is used again", func(t *testing.T) {
		d := NewDocument(200, 200)
		font := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"),
			"/BaseFont": pdfRef{Num: d.addObject(pdfName("/Helvetica"))}, "/Encoding": pdfName("/WinAnsiEncoding")}
		id := d.addObject(font)
		p, _ := d.Page(1)
		attachFontToPage(p, id)
		if err := p.AddText("x", TextStyle{Font: FontHelvetica, Size: 10}, Rectangle{URX: 100, URY: 100}); err != nil {
			t.Fatal(err)
		}
		if fonts := p.pageResources()["/Font"].(pdfDict); len(fonts) != 1 {
			t.Errorf("a second font was made: %v", fonts)
		}
	})
	t.Run("validators name the font", func(t *testing.T) {
		d := NewDocument(200, 200)
		p, _ := d.Page(1)
		attachFontToPage(p, d.addObject(pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"),
			"/BaseFont": pdfRef{Num: d.addObject(pdfName("/SomeFace"))}, "/Encoding": pdfName("/WinAnsiEncoding")}))
		if err := p.appendToContentStream([]byte("BT /F1 10 Tf (x) Tj ET")); err != nil {
			t.Fatal(err)
		}
		if a := d.ValidatePDFA(PDFA2B); !strings.Contains(fmt.Sprint(a.Issues), "font /SomeFace is not embedded") {
			t.Errorf("PDF/A: %+v", a.Issues)
		}
		if u := d.ValidatePDFUA(); !strings.Contains(fmt.Sprint(u.Issues), "font /SomeFace is not embedded") {
			t.Errorf("PDF/UA: %+v", u.Issues)
		}
	})
	t.Run("the glyph check", func(t *testing.T) {
		d := NewDocument(200, 200)
		dict := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/SomeFace"),
			"/FirstChar": 65, "/LastChar": 66, "/Widths": pdfArray{500, 600}, "/Encoding": pdfDict{"/BaseEncoding": pdfName("/WinAnsiEncoding")}}
		v, _ := asObjects(d, dict, -1, "/Subtype")
		gf := newGlyphFont(d.objects, 7, v.(pdfDict))
		if w, ok := gf.dictWidth(d.objects, 'B'); !ok || w != 600 || gf.name != "/SomeFace" || !gf.winAnsi {
			t.Errorf("width of B %v %v, name %q, WinAnsi %v", w, ok, gf.name, gf.winAnsi)
		}
		if !d.plainTrueTypeEncoding(v.(pdfDict)) {
			t.Error("the base encoding was not read")
		}
	})
	t.Run("a form field's font", func(t *testing.T) {
		d := NewDocument(200, 200)
		dr := pdfDict{"/Font": pdfDict{"/TiBo": pdfDict{"/BaseFont": pdfRef{Num: d.addObject(pdfName("/Times-Bold"))}}}}
		form := &Form{doc: d, root: pdfDict{"/DR": dr}}
		if f := resolveWidgetFont(form, "TiBo"); f != FontTimesBold {
			t.Errorf("font %v", f.BaseFont())
		}
		if name, err := form.ensureFont(FontTimesBold); err != nil || name != "TiBo" {
			t.Errorf("a second resource was made: %q, %v", name, err)
		}
	})
	t.Run("the encoding a substitute gets", func(t *testing.T) {
		d := NewDocument(200, 200)
		enc := pdfDict{"/Differences": pdfRef{Num: d.addObject(pdfArray{65, pdfName("/Lslash")})}}
		dict := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica"), "/Encoding": enc}
		fi := resolveFont(d.objects, dict)
		out := d.buildEmbeddedSimpleFont(dict, fi, loadStdFont("Arimo-Regular.ttf"), true, map[uint32]bool{65: true})
		diffs := out["/Encoding"].(pdfDict)["/Differences"].(pdfArray)
		if i := slices.Index(diffs, pdfValue(pdfName("/Lslash"))); i < 1 || diffs[i-1] != 65 {
			t.Errorf("differences %v", diffs)
		}
	})
}

// Text that starts at one point comes out in the order it was drawn. The sorts
// were unstable, so a line of overprinted text read one way here and another
// way there.
func TestTextAtOnePointKeepsItsOrder(t *testing.T) {
	// Two points in turn: a sort has something to move.
	var frags []textFragment
	var at [2]string
	for i := range 60 {
		s := string(rune('A' + i%26))
		x := float64(50 - 40*(i%2))
		f := textFragment{x: x, y: 100, endX: x, endY: 100, fontSize: 10, height: 10, fontName: fmt.Sprint("F", i)}
		f.text.WriteString(s)
		f.runeX, f.runeY = []float64{x}, []float64{100}
		frags = append(frags, f)
		at[i%2] += s
	}
	want := at[1] + " " + at[0]
	lines := groupFragmentsIntoLines(slices.Clone(frags))
	if len(lines) != 1 || lines[0].Text != want {
		t.Errorf("got %+v\nwant %q", lines, want)
	}
	if got := assembleLine(slices.Clone(frags)); !reflect.DeepEqual(got.Text, want) {
		t.Errorf("one line: got %q\nwant %q", got.Text, want)
	}
}
