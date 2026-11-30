// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

// The tests below pin GHSA-5497-vcm7-rxqr: crafted font programs, cached
// names and text under /ActualText.

// wrappingTTF is a 768-byte sfnt whose table records all lie at offset
// 0xFFFFFF00 with length 0x200: offset + length wraps a 32-bit sum to 0x100.
func wrappingTTF() []byte {
	tags := []string{"head", "hhea", "maxp", "hmtx", "cmap", "glyf", "loca"}
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(0x00010000))
	binary.Write(&b, binary.BigEndian, uint16(len(tags)))
	binary.Write(&b, binary.BigEndian, [3]uint16{})
	for _, t := range tags {
		b.WriteString(t)
		binary.Write(&b, binary.BigEndian, [3]uint32{0, 0xFFFFFF00, 0x200})
	}
	b.Write(make([]byte, 768-b.Len()))
	return b.Bytes()
}

// wrappingTTC is a collection whose one sub-font sits at 0xFFFFFFF8: the
// sub-font's offset + 12 wraps.
func wrappingTTC() []byte {
	var b bytes.Buffer
	b.WriteString("ttcf")
	binary.Write(&b, binary.BigEndian, uint32(0x00010000))
	binary.Write(&b, binary.BigEndian, uint32(1))
	binary.Write(&b, binary.BigEndian, uint32(0xFFFFFFF8))
	b.Write(make([]byte, 64))
	return b.Bytes()
}

// noPanic runs f and fails the test if it panics.
func noPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: panic: %v", what, r)
		}
	}()
	f()
}

// Point 1: a table directory whose offset + length wraps 32 bits panicked
// every parser of the program; it is now a font that does not parse.
func TestFontTableOffsetWrapRefused(t *testing.T) {
	font := wrappingTTF()
	noPanic(t, "LoadFontFromStream", func() {
		if _, err := NewDocument(200, 200).LoadFontFromStream(bytes.NewReader(font)); err == nil {
			t.Error("LoadFontFromStream accepted a font whose tables lie outside it")
		}
	})
	noPanic(t, "parseFontCollection", func() {
		if _, err := parseFontCollection(wrappingTTC()); err == nil {
			t.Error("a collection whose sub-font lies outside it was accepted")
		}
	})
	objs := pageWith("", "", "<< /Font << /F1 5 0 R >> >>", "BT /F1 12 Tf 50 100 Td (A) Tj ET")
	objs = append(objs,
		"<< /Type /Font /Subtype /TrueType /BaseFont /X /FirstChar 65 /LastChar 65 /Widths [500] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /X /Flags 32 /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile2 7 0 R >>",
		fmt.Sprintf("<< /Length 0 /Length1 %d >> stream\n%s\nendstream", len(font), font))
	for _, step := range []struct {
		name string
		run  func(d *Document)
	}{
		{"ValidatePDFA 2B", func(d *Document) { d.ValidatePDFA(PDFA2B) }},
		{"ValidatePDFA 4", func(d *Document) { d.ValidatePDFA(PDFA4) }},
		{"ConvertToPDFA", func(d *Document) { _, _ = d.ConvertToPDFA(PDFA2B) }},
		{"RenderImage", func(d *Document) { _, _ = mustPage(t, d).RenderImage(RenderOptions{DPI: 36}) }},
		{"ExtractText", func(d *Document) { _, _ = mustPage(t, d).ExtractText() }},
	} {
		d, err := openCrafted(t, hardeningPDF(objs...))
		if err != nil {
			t.Fatal(err)
		}
		noPanic(t, step.name, func() { step.run(d) })
	}
}

// overlappingGSUB is a GSUB table whose script list holds n scripts, each
// pointing at one script table of n languages, each pointing at one
// language system of n features: n³ entries from a few hundred bytes.
func overlappingGSUB(n int) []byte {
	be := func(b *bytes.Buffer, v ...uint16) {
		for _, x := range v {
			binary.Write(b, binary.BigEndian, x)
		}
	}
	// Layout: header 10 | script list | script table | lang sys | feature list | lookup list
	scriptList := 10
	scriptTable := scriptList + 2 + 6*n
	langSys := scriptTable + 4 + 6*n
	featureList := langSys + 6 + 2*n
	lookupList := featureList + 2
	var b bytes.Buffer
	be(&b, 1, 0, uint16(scriptList), uint16(featureList), uint16(lookupList))
	be(&b, uint16(n))
	for i := 0; i < n; i++ {
		b.WriteString("latn")
		be(&b, uint16(scriptTable-scriptList))
	}
	be(&b, 0, uint16(n))
	for i := 0; i < n; i++ {
		b.WriteString("ENG ")
		be(&b, uint16(langSys-scriptTable))
	}
	be(&b, 0, 0xFFFF, uint16(n))
	for i := 0; i < n; i++ {
		be(&b, 0)
	}
	be(&b, 0)          // feature list: none
	be(&b, 1, 4, 1, 0) // lookup list: one lookup at +4: type 1, flag 0, no subtables
	b.Write([]byte{0, 0})
	return b.Bytes()
}

// Found by fuzzing alongside point 1: a layout table whose records point at
// shared bytes is read within a budget, so a font of a few kilobytes no
// longer takes hours to load; such a font is drawn unshaped.
func TestFontLayoutOverlappingOffsetsBounded(t *testing.T) {
	g := overlappingGSUB(2000)
	f := &ttfFont{data: g, tables: map[string]tableRecord{"GSUB": {offset: 0, length: uint32(len(g))}}}
	withinDeadline(t, hardeningDeadline, func() {
		if l := parseOTLayout(f); l != nil {
			t.Error("a layout over the budget was kept")
		}
	})
	small := overlappingGSUB(3)
	f = &ttfFont{data: small, tables: map[string]tableRecord{"GSUB": {offset: 0, length: uint32(len(small))}}}
	if l := parseOTLayout(f); l == nil || l.gsub == nil || len(l.gsub.scripts) == 0 {
		t.Error("a small layout table was not read")
	}
}

// Point 2: CMap and ordering names a file uses that are not bundled are not
// kept, so the caches do not grow with every document opened.
func TestCJKCachesKeepOnlyBundledNames(t *testing.T) {
	cjkCMapMu.Lock()
	cmaps := len(cjkCMapCache)
	cjkCMapMu.Unlock()
	cjkUniMu.Lock()
	unis := len(cjkUniCache)
	cjkUniMu.Unlock()
	for i := 0; i < 500; i++ {
		if predefinedCMap(fmt.Sprintf("NoSuchCMap-%d-H", i)) != nil {
			t.Fatal("an unknown CMap name resolved")
		}
		if cidToUnicodeForOrdering(fmt.Sprintf("NoSuchOrdering%d", i)) != nil {
			t.Fatal("an unknown ordering resolved")
		}
	}
	cjkCMapMu.Lock()
	gotC := len(cjkCMapCache)
	cjkCMapMu.Unlock()
	cjkUniMu.Lock()
	gotU := len(cjkUniCache)
	cjkUniMu.Unlock()
	if gotC != cmaps || gotU != unis {
		t.Errorf("caches grew: CMaps %d → %d, orderings %d → %d", cmaps, gotC, unis, gotU)
	}
	if predefinedCMap("GBK-EUC-H") == nil || cidToUnicodeForOrdering("GB1") == nil {
		t.Error("a bundled CMap or ordering no longer loads")
	}
}

// actualTextPDF draws "Secret" under /ActualText (Secret) and "Keep" after
// it on the same line.
func actualTextPDF() []byte {
	return actualTextPDFWith("(Secret)", "BT /F1 12 Tf 100 100 Td (Secret) Tj ET")
}

// actualTextPDFWith puts show under an /ActualText span of text, with
// "Keep" drawn below it.
func actualTextPDFWith(text, show string) []byte {
	objs := pageWith("", "", "<< /Font << /F1 5 0 R >> >>",
		"/Span << /ActualText "+text+" >> BDC "+show+" EMC BT /F1 12 Tf 100 40 Td (Keep) Tj ET")
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	return hardeningPDF(objs...)
}

// Point 3: text under /ActualText was found at a point of no width where
// its span ends, so removing or replacing it removed no glyph while
// reporting success; the text stayed in the saved file.
func TestActualTextRemovedByEdits(t *testing.T) {
	check := func(t *testing.T, d *Document, want string) {
		t.Helper()
		out := reopenDoc(t, d)
		txt, err := mustPage(t, out).ExtractText()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(txt, "Secret") {
			t.Errorf("the removed text is still on the page: %q", txt)
		}
		if want != "" && !strings.Contains(txt, want) {
			t.Errorf("page reads %q, want %q", txt, want)
		}
		if !strings.Contains(txt, "Keep") {
			t.Errorf("other text lost: %q", txt)
		}
		if found, _ := documentContainsBytes(out, "Secret"); found {
			t.Error("the removed text is still in the saved file")
		}
	}
	t.Run("ReplaceText", func(t *testing.T) {
		d, err := openCrafted(t, actualTextPDF())
		if err != nil {
			t.Fatal(err)
		}
		if n, err := mustPage(t, d).ReplaceText("Secret", ""); err != nil || n != 1 {
			t.Fatalf("replace: %d, %v", n, err)
		}
		check(t, d, "")
	})
	t.Run("ReplaceTextOther", func(t *testing.T) {
		d, err := openCrafted(t, actualTextPDF())
		if err != nil {
			t.Fatal(err)
		}
		if n, err := mustPage(t, d).ReplaceText("Secret", "Open"); err != nil || n != 1 {
			t.Fatalf("replace: %d, %v", n, err)
		}
		check(t, d, "Open")
	})
	t.Run("Fragment", func(t *testing.T) {
		d, err := openCrafted(t, actualTextPDF())
		if err != nil {
			t.Fatal(err)
		}
		f := absorbOne(t, d, "Secret")
		f.Text = ""
		if err := d.ApplyTextChanges(); err != nil {
			t.Fatal(err)
		}
		check(t, d, "")
	})
}

// negativePrivateCFF is a bare CFF whose Top DICT gives the Private DICT a
// size of -5 (found in review of point 1).
func negativePrivateCFF() []byte {
	b := []byte{1, 0, 4, 1} // header
	b = append(b, 0, 0)     // Name INDEX: empty
	dict := []byte{134, 149, 18, 159, 17}
	b = append(b, 0, 1, 1, 1, byte(1+len(dict)))
	b = append(b, dict...)
	b = append(b, 0, 0, 0, 0)          // String, Global Subr INDEX
	b = append(b, 0, 1, 1, 1, 2, 0x0e) // CharStrings at 20: one endchar
	return b
}

func TestCFFNegativePrivateSizeRefused(t *testing.T) {
	cff := negativePrivateCFF()
	noPanic(t, "parseCFF", func() { _, _ = parseCFF(cff) })
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1e300, -1e300} {
		if got := cffInt(v); got > 1<<30 || got < -(1<<30) {
			t.Errorf("cffInt(%v) = %d, want within ±2^30", v, got)
		}
	}
	objs := pageWith("", "", "<< /Font << /F1 5 0 R >> >>", "BT /F1 12 Tf 50 100 Td (A) Tj ET")
	objs = append(objs,
		"<< /Type /Font /Subtype /Type1 /BaseFont /X /FirstChar 65 /LastChar 65 /Widths [500] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /X /Flags 32 /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile3 7 0 R >>",
		fmt.Sprintf("<< /Length 0 /Subtype /Type1C >> stream\n%s\nendstream", cff))
	for _, step := range []struct {
		name string
		run  func(d *Document)
	}{
		{"ValidatePDFA", func(d *Document) { d.ValidatePDFA(PDFA2B) }},
		{"ConvertToPDFA", func(d *Document) { _, _ = d.ConvertToPDFA(PDFA2B) }},
		{"RenderImage", func(d *Document) { _, _ = mustPage(t, d).RenderImage(RenderOptions{DPI: 36}) }},
	} {
		d, err := openCrafted(t, hardeningPDF(objs...))
		if err != nil {
			t.Fatal(err)
		}
		noPanic(t, step.name, func() { step.run(d) })
	}
}

// A pair-adjustment subtable (format 2) whose value records have no fields
// passed the size check for any class counts, and 65535² empty records were
// allocated (review of GHSA-5497-vcm7-rxqr).
func TestGPOSPairClassEmptyRecordsRefused(t *testing.T) {
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	b := u16(u16(nil, 2), 16)       // format 2, coverage at 16
	b = u16(u16(b, 0), 0)           // value formats: none
	b = u16(u16(b, 22), 22)         // class defs at 22
	b = u16(u16(b, 0xFFFF), 0xFFFF) // class counts
	b = u16(u16(u16(b, 1), 1), 5)   // coverage: one glyph
	b = u16(u16(u16(b, 1), 5), 0)   // class def format 1, start 5, no glyphs
	var got any
	withinDeadline(t, hardeningDeadline, func() {
		got = (&otParser{left: 1 << 20}).parseGPOSSubtable(2, b)
	})
	if p, ok := got.(*gposPair2); ok && p != nil {
		t.Errorf("subtable kept with %d×%d empty records", p.n1, p.n2)
	}
}

// cmapWithGroups is a cmap table whose subtable records all point at one
// format 12 subtable of n groups, each covering every code point; and a
// format 4 subtable of n segments each covering the whole BMP.
func cmapWithGroups(format, records, n int) []byte {
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	u32 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(b, uint32(v)) }
	head := 4 + 8*records
	b := u16(u16(nil, 0), records)
	for range records {
		if format == 12 {
			b = u32(u16(u16(b, 3), 10), head)
		} else {
			b = u32(u16(u16(b, 3), 0), head) // (3,0): the code map
		}
	}
	if format == 12 {
		b = u32(u32(u32(u16(u16(b, 12), 0), 16+12*n), 0), n)
		for range n {
			b = u32(u32(u32(b, 0), 0x10FFFF), 1)
		}
		return b
	}
	b = u16(u16(u16(u16(u16(u16(u16(b, 4), 16+8*n), 0), 2*n), 0), 0), 0)
	for range n {
		b = u16(b, 0xFFFF) // endCode
	}
	b = u16(b, 0)
	for range n {
		b = u16(b, 0) // startCode
	}
	for range n {
		b = u16(b, 1) // idDelta
	}
	for range n {
		b = u16(b, 0) // idRangeOffset
	}
	return b
}

// A cmap of overlapping ranges, or of records sharing one subtable, is read
// for at most every code point twice (review of GHSA-5497-vcm7-rxqr): each
// group of a crafted format 12 table used to walk all of Unicode, and every
// record of a format 4 code map was read again.
func TestCmapOverlappingRangesBounded(t *testing.T) {
	for _, c := range []struct {
		name               string
		format, records, n int
	}{
		{"format 12 groups", 12, 1, 4000},
		{"format 4 segments", 4, 1, 4000},
		{"format 4 shared records", 4, 4000, 1},
	} {
		b := cmapWithGroups(c.format, c.records, c.n)
		f := &ttfFont{data: b}
		withinDeadline(t, hardeningDeadline, func() {
			_ = parseCmap(f, map[string]tableRecord{"cmap": {offset: 0, length: uint32(len(b))}})
		})
		if len(f.runeToGlyph) == 0 && len(f.codeToGlyph) == 0 {
			t.Errorf("%s: nothing mapped; the budget should leave the first ranges", c.name)
		}
	}
}

// A composite glyph naming a component past the font's glyph count is
// subset without it (review of GHSA-5497-vcm7-rxqr): the component used to
// be kept and its loca entry read out of range.
func TestSubsetCompositeComponentOutOfRange(t *testing.T) {
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	// Glyph 1: composite, one component (glyph 500), byte arguments.
	g := u16(nil, 0xFFFF)
	g = u16(u16(u16(u16(g, 0), 0), 10), 10)
	g = append(u16(u16(g, 0), 500), 0, 0)
	glyf := append([]byte(nil), g...)
	loca := []uint32{0, 0, uint32(len(glyf))}
	keep := map[uint16]bool{0: true, 1: true}
	noPanic(t, "expandComposites", func() { _ = expandComposites(glyf, loca, keep) })
	if keep[500] {
		t.Error("a component the font lacks was kept")
	}
	var out []byte
	noPanic(t, "rebuildGlyf", func() {
		out, _ = rebuildGlyf(glyf, loca, []uint16{0, 1}, map[uint16]uint16{0: 0, 1: 1})
	})
	if len(out) >= 14 && binary.BigEndian.Uint16(out[12:14]) != 0 {
		t.Errorf("component index %d left in the subset, want 0", binary.BigEndian.Uint16(out[12:14]))
	}
}

// A span whose glyphs are drawn in pieces — on two lines, or apart on one
// — has its text laid along each piece, so removing it removes every glyph
// (review of GHSA-5497-vcm7-rxqr point 3: it was laid on the straight line
// from the first glyph to the last, missing what lay off it). With fewer
// characters than pieces, the glyphs' own text is found instead.
func TestActualTextPiecesRemoved(t *testing.T) {
	for _, c := range []struct{ name, text, show, query string }{
		{"two lines", "(Secret)", "BT /F1 12 Tf 14 TL 100 100 Td (Sec) Tj T* (ret) Tj ET", `Sec\s*ret`},
		{"apart on a line", "(Secret)", "BT /F1 12 Tf 100 100 Td [(Sec) -8000 (ret)] TJ ET", `Sec\s*ret`},
		{"lines backwards", "(Secret)", "BT /F1 12 Tf 100 60 Td (ret) Tj 0 40 Td (Sec) Tj ET", `(Sec|ret)`},
		{"fewer characters", "(S)", "BT /F1 12 Tf 14 TL 100 100 Td (Sec) Tj T* (ret) Tj ET", `Sec|ret`},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, err := openCrafted(t, actualTextPDFWith(c.text, c.show))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mustPage(t, d).ReplaceText(c.query, "", ReplaceOptions{Regex: true}); err != nil {
				t.Fatal(err)
			}
			out := reopenDoc(t, d)
			txt, err := mustPage(t, out).ExtractText()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(txt, "Keep") {
				t.Errorf("other text lost: %q", txt)
			}
			for _, part := range []string{"Sec", "ret"} {
				if found, _ := documentContainsBytes(out, part); found {
					t.Errorf("%q is still drawn in the saved file; page reads %q", part, txt)
				}
			}
		})
	}
}

// A name table repeating one long record is decoded once per name (review
// of GHSA-5497-vcm7-rxqr): every record used to be decoded, gigabytes for a
// table of under a megabyte.
func TestNameTableRepeatedRecordsBounded(t *testing.T) {
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	const n = 5400
	storage := 6 + 12*n
	b := u16(u16(u16(nil, 0), n), storage)
	for range n {
		b = u16(u16(u16(u16(u16(u16(b, 3), 1), 0x409), 4), 0xFFFC), 0) // full name
	}
	b = append(b, bytes.Repeat([]byte{0, 'A', 0, ' '}, 0xFFFC/4)...)
	f := &ttfFont{data: b}
	withinDeadline(t, 500*time.Millisecond, func() {
		_ = parseName(f, map[string]tableRecord{"name": {offset: 0, length: uint32(len(b))}})
	})
	if !strings.HasPrefix(f.postScriptName, "A-A-") {
		t.Errorf("PostScript name %.20q, want the full name with dashes", f.postScriptName)
	}
}
