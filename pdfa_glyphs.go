// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// PDF/A and PDF/UA rules about the glyphs a document actually draws. A font can
// carry every entry the standards ask for and still fail: its /Widths may
// disagree with the program, or a code may reach no glyph. Only the program can
// tell, so these rules read it, through the machinery the renderer uses to pick
// glyphs. The conditions follow veraPDF's profiles.

// fontWidthTolerance is how far /Widths may stray from the program, in 1/1000 em
// (ISO 19005-1 §6.3.6, as veraPDF applies it).
const fontWidthTolerance = 1.0

// fontIssue is one violation found in a font, named without a PDF/A or PDF/UA
// prefix so either validator can report it under its own codes.
type fontIssue struct{ rule, msg string }

// glyphFont is what the walk over a document's text collects for one font.
type glyphFont struct {
	num      int // object number; 0 for a font written directly into a resource dictionary
	name     string
	dict     pdfDict
	fi       fontInfo
	rf       *renderFont // nil when the font has no program to compare with
	seen     map[uint32]bool
	seenTr3  map[uint32]bool
	notdef   []uint32
	missing  []uint32
	unmapped []uint32
	invalid  []uint32        // codes /ToUnicode maps to 0, U+FEFF or U+FFFE
	nulls    map[uint16]bool // codes /ToUnicode maps to 0, which fontInfo does not keep
	latin    map[uint16]rune // Latin CIDs a CJK ordering table leaves without Unicode
	winAnsi  bool            // /Encoding is, or is based on, WinAnsiEncoding
	private  map[uint32]bool // codes in the Private Use Area, drawn with no /ActualText
	widths   []glyphWidthMismatch
}

type glyphWidthMismatch struct {
	code         uint32
	dict, actual float64
}

// loadEmbeddedFontProgram attaches the font's embedded program to rf, reporting
// whether there was one that parses. Shared by the renderer and the checks here,
// so both pick glyphs the same way.
func loadEmbeddedFontProgram(objects map[int]*pdfObject, rf *renderFont, descriptor pdfDict) bool {
	if stream, ok := resolveRef(objects, descriptor["/FontFile2"]).(*pdfStream); ok {
		if prog, err := parseTTF(decodedStreamData(stream)); err == nil {
			rf.prog = prog
			if prog.unitsPerEm != 0 {
				rf.em = float64(prog.unitsPerEm)
			}
			return true
		}
	}
	// Embedded classic Type1 outlines (/FontFile: eexec-encrypted PostScript
	// charstrings). Glyphs are keyed by name; gid() resolves code → name → GID.
	if stream, ok := resolveRef(objects, descriptor["/FontFile"]).(*pdfStream); ok {
		len1 := dictGetInt(stream.Dict, "/Length1")
		len2 := dictGetInt(stream.Dict, "/Length2")
		if v := resolveRef(objects, stream.Dict["/Length1"]); v != nil {
			len1 = int(operandFloat(v))
		}
		if v := resolveRef(objects, stream.Dict["/Length2"]); v != nil {
			len2 = int(operandFloat(v))
		}
		if t1 := parseType1(decodedStreamData(stream), len1, len2); t1 != nil {
			rf.t1 = t1
			if t1.unitsPerEm != 0 {
				rf.em = t1.unitsPerEm
			}
			return true
		}
	}
	// Embedded CFF outlines (/FontFile3: Type1C, CIDFontType0C, or an OpenType
	// wrapper). The bytes may be a bare CFF or an sfnt with a 'CFF ' table.
	if stream, ok := resolveRef(objects, descriptor["/FontFile3"]).(*pdfStream); ok {
		if cff, err := parseCFFProgram(decodedStreamData(stream)); err == nil {
			rf.cff = cff
			if cff.unitsPerEm != 0 {
				rf.em = cff.unitsPerEm
			}
			return true
		}
	}
	return false
}

// fontDescriptorOf returns a font's descriptor, through the descendant for a
// composite font, along with that descendant.
func fontDescriptorOf(objects map[int]*pdfObject, font pdfDict) (descriptor, cidFont pdfDict) {
	if dictGetName(font, "/Subtype") == "/Type0" {
		if descs, ok := resolveRefToArray(objects, font["/DescendantFonts"]); ok && len(descs) > 0 {
			cidFont, _ = resolveRefToDict(objects, descs[0])
			descriptor, _ = resolveRefToDict(objects, cidFont["/FontDescriptor"])
		}
		return descriptor, cidFont
	}
	descriptor, _ = resolveRefToDict(objects, font["/FontDescriptor"])
	return descriptor, nil
}

// newGlyphFont resolves a font for the walk.
func newGlyphFont(objects map[int]*pdfObject, num int, dict pdfDict) *glyphFont {
	gf := &glyphFont{num: num, dict: dict, fi: resolveFont(objects, dict), seen: map[uint32]bool{}, seenTr3: map[uint32]bool{}}
	gf.name = fontBaseName(objects, dict)
	if gf.name == "" {
		gf.name = fmt.Sprintf("object %d", num)
	}
	if s, ok := resolveRef(objects, dict["/ToUnicode"]).(*pdfStream); ok {
		gf.nulls = memoized(s, "unicodemap-nulls", func(data []byte) map[uint16]bool { return parseUnicodeMap(data).nulls })
	}
	gf.latin = cjkASCIIFallback(gf.fi.cidCMap, gf.fi.cidToUni)
	switch e := resolveRef(objects, dict["/Encoding"]).(type) {
	case pdfName:
		gf.winAnsi = e == "/WinAnsiEncoding"
	case pdfDict:
		gf.winAnsi = dictGetName(resolvedEntries(objects, e), "/BaseEncoding") == "/WinAnsiEncoding"
	}
	if dictGetName(dict, "/Subtype") == "/Type3" {
		return gf
	}
	descriptor, cidFont := fontDescriptorOf(objects, dict)
	rf := &renderFont{fi: gf.fi, isType0: gf.fi.isType0, em: 1000}
	if cidFont != nil {
		rf.cidToGID = parseCIDToGIDMap(objects, cidFont["/CIDToGIDMap"])
	}
	if loadEmbeddedFontProgram(objects, rf, descriptor) {
		gf.rf = rf
	}
	return gf
}

// glyphState says what a code selects in the font's program.
func (f *renderFont) glyphState(code uint32) (gid uint16, present, notdef bool) {
	if f.t1 != nil && code < 256 && !f.isType0 {
		name := f.t1Name(code)
		_, present = f.t1.charstrings[name]
		return f.t1.nameToGID[name], present, name == "" || name == ".notdef"
	}
	gid = f.gid(code)
	if gid == 0 {
		// Selects nothing. Only a composite font calls this .notdef by that fact;
		// a simple font's glyph is named by its encoding (encodedNotdef).
		return 0, false, f.isType0
	}
	switch {
	case f.prog != nil:
		present = int(gid) < len(f.prog.glyphWidths)
	case f.cff != nil:
		present = int(gid) < f.cff.numGlyphs
	}
	return gid, present, false
}

// encodedNotdef reports whether a simple font's encoding sends a code to no glyph
// name, which is what makes it .notdef: with no /Encoding, the program alone decides
// what a code selects, and an unmapped code is merely absent (ISO 19005-2 §6.2.11.8
// as veraPDF applies it).
func (gf *glyphFont) encodedNotdef(code uint32) bool {
	if gf.fi.isType0 || code > 255 || gf.rf == nil || gf.rf.t1 != nil {
		return false
	}
	if n := gf.fi.glyphNames[byte(code)]; n != "" {
		return n == ".notdef"
	}
	if _, has := gf.dict["/Encoding"]; !has {
		return false
	}
	r := gf.fi.encoding[code]
	return r < 0x20 || r == 0xFFFD // control codes name no glyph either
}

// programWidth returns a glyph's advance according to the program, in 1/1000 em.
func (f *renderFont) programWidth(gid uint16) (float64, bool) {
	var w float64
	var ok bool
	switch {
	case f.prog != nil:
		if ok = int(gid) < len(f.prog.glyphWidths); ok {
			w = float64(f.prog.glyphWidths[gid])
		}
	case f.cff != nil:
		w, ok = f.cff.glyphAdvance(gid)
	case f.t1 != nil:
		w, ok = f.t1.glyphAdvance(gid)
	}
	if !ok || f.em == 0 {
		return 0, false
	}
	return w / f.em * 1000, true
}

// dictWidth returns the width the font dictionary gives a code (a CID for a
// composite font); false when it gives none, which leaves nothing to compare.
func (gf *glyphFont) dictWidth(objects map[int]*pdfObject, code uint32) (float64, bool) {
	if gf.fi.isType0 {
		if w, ok := gf.fi.cidWidths[uint16(code)]; ok {
			return w, true
		}
		return gf.fi.defaultW, true
	}
	if arr, ok := resolveRefToArray(objects, gf.dict["/Widths"]); ok {
		if i := int(code) - resolvedInt(objects, gf.dict, "/FirstChar"); i >= 0 && i < len(arr) {
			return operandFloat(resolveRef(objects, arr[i])), true
		}
	}
	descriptor, _ := fontDescriptorOf(objects, gf.dict)
	if v, ok := descriptor["/MissingWidth"]; ok {
		return operandFloat(resolveRef(objects, v)), true
	}
	return 0, false
}

// hasUnicode reports whether a code can be mapped to Unicode (ISO 14289-1
// §7.21.7). raw is the code as written in the string, cid what it selects.
func (gf *glyphFont) hasUnicode(raw, cid uint32) bool {
	if r, ok := gf.fi.toUnicode[uint16(raw)]; ok && r != 0 {
		return true
	}
	if gf.fi.isType0 {
		return gf.fi.cidToUni[uint16(cid)] != 0 || gf.latin[uint16(cid)] != 0
	}
	if raw > 255 {
		return false
	}
	if n := gf.fi.glyphNames[byte(raw)]; n != "" && cffGlyphNameRune(n) != 0 {
		return true
	}
	// An encoding read back from the program (programEncoding) is not one the
	// dictionary gives; the program-name check below decides for those.
	if r := gf.fi.encoding[raw]; r != 0 && r != 0xFFFD && !gf.fi.programEncoding {
		return true
	}
	// In WinAnsiEncoding every unused code above 040 is a bullet (ISO 32000-1 Annex D).
	if raw > 0o40 && gf.winAnsi {
		return true
	}
	// Nothing in the dictionary: the program's own name for the glyph may do.
	if gf.rf == nil {
		return false
	}
	switch {
	case gf.rf.t1 != nil:
		return cffGlyphNameRune(gf.rf.t1Name(raw)) != 0
	case gf.rf.cff != nil && !gf.rf.cff.isCID:
		if g := gf.rf.gid(raw); int(g) < len(gf.rf.cff.charset) {
			return cffGlyphNameRune(gf.rf.cff.sidName(gf.rf.cff.charset[g])) != 0
		}
	}
	return false
}

// toUnicodeOf returns what /ToUnicode says of a code.
func (gf *glyphFont) toUnicodeOf(raw uint32) []rune {
	if gf.nulls[uint16(raw)] {
		return []rune{0}
	}
	if seq := gf.fi.toUnicodeSeq[uint16(raw)]; seq != nil {
		return seq
	}
	if r, ok := gf.fi.toUnicode[uint16(raw)]; ok {
		return []rune{r}
	}
	return nil
}

func isPrivateUse(r rune) bool {
	return r >= 0xE000 && r <= 0xF8FF || r >= 0xF0000 && r <= 0xFFFFD || r >= 0x100000 && r <= 0x10FFFD
}

// show records every code of a shown string. hasActualText says the string lies
// within a marked-content sequence with /ActualText.
func (gf *glyphFont) show(objects map[int]*pdfObject, s string, tr int, hasActualText bool) {
	visit := func(raw, cid uint32) {
		// Before the check for a code already seen: one occurrence may have
		// /ActualText and another not.
		if !hasActualText && !gf.private[raw] && slices.ContainsFunc(gf.toUnicodeOf(raw), isPrivateUse) {
			if gf.private == nil {
				gf.private = map[uint32]bool{}
			}
			gf.private[raw] = true
		}
		seen := gf.seen
		if tr == 3 {
			seen = gf.seenTr3
		}
		if seen[cid] {
			return
		}
		seen[cid] = true
		if !gf.hasUnicode(raw, cid) {
			gf.unmapped = append(gf.unmapped, raw)
		}
		if slices.ContainsFunc(gf.toUnicodeOf(raw), func(r rune) bool { return r == 0 || r == 0xFEFF || r == 0xFFFE }) {
			gf.invalid = append(gf.invalid, raw)
		}
		if gf.rf == nil {
			return
		}
		gid, present, notdef := gf.rf.glyphState(cid)
		if notdef || gf.encodedNotdef(cid) {
			gf.notdef = append(gf.notdef, raw)
		}
		if tr == 3 {
			return // nothing is painted, so nothing is measured
		}
		if !present {
			gf.missing = append(gf.missing, raw)
			return
		}
		pw, ok := gf.rf.programWidth(gid)
		if !ok {
			return
		}
		if dw, ok := gf.dictWidth(objects, cid); ok && math.Abs(pw-dw) > fontWidthTolerance {
			gf.widths = append(gf.widths, glyphWidthMismatch{code: raw, dict: dw, actual: pw})
		}
	}
	if !gf.fi.isType0 {
		for i := 0; i < len(s); i++ {
			visit(uint32(s[i]), uint32(s[i]))
		}
		return
	}
	if gf.fi.cidCMap != nil {
		b := []byte(s)
		for len(b) > 0 {
			code, cid, n := gf.fi.cidCMap.next(b)
			if n <= 0 {
				return
			}
			visit(code, uint32(cid))
			b = b[n:]
		}
		return
	}
	for i := 0; i+1 < len(s); i += 2 {
		c := uint32(s[i])<<8 | uint32(s[i+1])
		visit(c, c)
	}
}

// glyphFontsInUse walks every content stream and returns what each font draws,
// in object-number order.
func (d *Document) glyphFontsInUse() []*glyphFont {
	type key struct {
		num int
		ptr uintptr
	}
	fonts := map[key]*glyphFont{}
	d.forEachContentStream(func(data []byte, res pdfDict) {
		fontRes, ok := resolveRefToDict(d.objects, res["/Font"])
		if !ok {
			return
		}
		ops, err := parseContentStream(data)
		if err != nil {
			return
		}
		type state struct {
			font *glyphFont
			tr   int
		}
		var cur state
		var stack []state
		// Marked content nests apart from q/Q; each entry says whether that
		// sequence has /ActualText, and withText counts those that do, so a
		// show operator does not search the stack: unbalanced BMCs made that
		// quadratic (GHSA-rfwg-hxcj-7pp5 point 8).
		var marked []bool
		withText := 0
		show := func(v pdfValue) {
			if s, ok := v.(string); ok && cur.font != nil {
				cur.font.show(d.objects, s, cur.tr, withText > 0)
			}
		}
		for _, op := range ops {
			switch op.Operator {
			case "q":
				stack = append(stack, cur)
			case "Q":
				if n := len(stack); n > 0 {
					cur, stack = stack[n-1], stack[:n-1]
				}
			case "BMC":
				marked = append(marked, false)
			case "BDC":
				props, _ := resolveBDCProperties(d.objects, res, at(op, 1))
				_, has := props["/ActualText"]
				marked = append(marked, has)
				if has {
					withText++
				}
			case "EMC":
				if n := len(marked); n > 0 {
					if marked[n-1] {
						withText--
					}
					marked = marked[:n-1]
				}
			case "Tr":
				if len(op.Operands) > 0 {
					cur.tr = int(operandFloat(op.Operands[0]))
				}
			case "Tf":
				cur.font = nil
				if len(op.Operands) == 0 {
					continue
				}
				name, ok := op.Operands[0].(pdfName)
				if !ok {
					continue
				}
				val := fontRes[string(name)]
				dict, ok := resolveRefToDict(d.objects, val)
				if !ok {
					continue
				}
				var k key
				if ref, isRef := val.(pdfRef); isRef {
					k.num = ref.Num
				} else {
					k.ptr = reflect.ValueOf(dict).Pointer()
				}
				if fonts[k] == nil {
					fonts[k] = newGlyphFont(d.objects, k.num, dict)
				}
				cur.font = fonts[k]
			case "Tj", "'":
				if len(op.Operands) >= 1 {
					show(op.Operands[0])
				}
			case "\"":
				if len(op.Operands) >= 3 {
					show(op.Operands[2])
				}
			case "TJ":
				if len(op.Operands) >= 1 {
					if arr, ok := op.Operands[0].(pdfArray); ok {
						for _, el := range arr {
							show(el)
						}
					}
				}
			}
		}
	})
	out := slices.Collect(maps.Values(fonts))
	sort.Slice(out, func(i, j int) bool {
		if out[i].num != out[j].num {
			return out[i].num < out[j].num
		}
		return out[i].name < out[j].name
	})
	return out
}

// fontGlyphIssues reports the glyph-level rules for what the document draws.
// wantUnicode adds the PDF/UA rule that every code maps to Unicode.
func (d *Document) fontGlyphIssues(wantUnicode bool) []fontIssue {
	var out []fontIssue
	for _, gf := range d.glyphFontsInUse() {
		if len(gf.notdef) > 0 {
			slices.Sort(gf.notdef)
			out = append(out, fontIssue{"NOTDEF_GLYPH_USED", fmt.Sprintf("font %s draws code %d with no glyph (.notdef), %d distinct codes in all; rendering through .notdef is forbidden", gf.name, gf.notdef[0], len(gf.notdef))})
		}
		if len(gf.missing) > 0 {
			slices.Sort(gf.missing)
			out = append(out, fontIssue{"GLYPH_MISSING", fmt.Sprintf("font %s draws code %d, which its embedded program does not define, %d distinct codes in all", gf.name, gf.missing[0], len(gf.missing))})
		}
		if len(gf.widths) > 0 {
			w := slices.MinFunc(gf.widths, func(a, b glyphWidthMismatch) int { return int(a.code) - int(b.code) })
			out = append(out, fontIssue{"FONT_WIDTH_MISMATCH", fmt.Sprintf("font %s: code %d has width %g in the font dictionary but %.1f in the embedded program, %d distinct codes in all", gf.name, w.code, w.dict, w.actual, len(gf.widths))})
		}
		if wantUnicode && len(gf.unmapped) > 0 {
			slices.Sort(gf.unmapped)
			out = append(out, fontIssue{"NO_UNICODE_MAPPING", fmt.Sprintf("font %s: code %d has no Unicode mapping, %d distinct codes in all", gf.name, gf.unmapped[0], len(gf.unmapped))})
		}
		if wantUnicode && len(gf.invalid) > 0 {
			slices.Sort(gf.invalid)
			out = append(out, fontIssue{"INVALID_UNICODE_VALUE", fmt.Sprintf("font %s: /ToUnicode maps code %d to 0, U+FEFF or U+FFFE, %d distinct codes in all", gf.name, gf.invalid[0], len(gf.invalid))})
		}
	}
	return out
}

var (
	reCMapRegistry   = regexp.MustCompile(`/Registry\s*\(([^)]*)\)`)
	reCMapOrdering   = regexp.MustCompile(`/Ordering\s*\(([^)]*)\)`)
	reCMapSupplement = regexp.MustCompile(`/Supplement\s+(\d+)`)
)

// cmapSystemInfo returns the /CIDSystemInfo a composite font's CMap declares,
// and that CMap's name. ok is false when it cannot be read, or for the Identity
// CMaps, which match anything.
func (d *Document) cmapSystemInfo(font pdfDict) (registry, ordering string, supplement int, ok bool) {
	var cm *cidCMap
	switch v := resolveRef(d.objects, font["/Encoding"]).(type) {
	case pdfName:
		if name := string(v); name == "/Identity-H" || name == "/Identity-V" {
			return "", "", 0, false
		}
		cm = predefinedCMap(strings.TrimPrefix(string(v), "/"))
	case *pdfStream:
		if name := dictGetName(v.Dict, "/CMapName"); name == "/Identity-H" || name == "/Identity-V" {
			return "", "", 0, false
		}
		if info, isDict := resolveRefToDict(d.objects, v.Dict["/CIDSystemInfo"]); isDict {
			info = resolvedEntries(d.objects, info)
			reg, r := info["/Registry"].(string)
			ord, o := info["/Ordering"].(string)
			return reg, ord, dictGetInt(info, "/Supplement"), r && o
		}
		cm = memoized(v, "cidcmap", parseEmbeddedCIDCMap)
	}
	if cm == nil || cm.ordering == "" {
		return "", "", 0, false
	}
	return cm.registry, cm.ordering, cm.supplement, true
}

// compositeFontsInUse lists the used Type0 fonts in object-number order, with
// their descendants.
func (d *Document) compositeFontsInUse() (fonts []pdfDict, cidFonts []pdfDict) {
	used := d.pdfaUsedFonts()
	for _, id := range slices.Sorted(maps.Keys(d.objects)) {
		font, ok := d.objects[id].Value.(pdfDict)
		if !ok || !used[id] || dictGetName(font, "/Subtype") != "/Type0" {
			continue
		}
		if _, cid := fontDescriptorOf(d.objects, font); cid != nil {
			fonts, cidFonts = append(fonts, font), append(cidFonts, cid)
		}
	}
	return fonts, cidFonts
}

// fontDictIssues reports what the used fonts' dictionaries get wrong, as far as
// PDF/A and PDF/UA share the rules. part is the PDF/A part; 2 for PDF/UA, which
// follows PDF/A-2 here.
func (d *Document) fontDictIssues(part int) []fontIssue {
	var out []fontIssue
	used := d.pdfaUsedFonts()
	for _, id := range slices.Sorted(maps.Keys(used)) {
		obj := d.objects[id]
		if obj == nil {
			continue
		}
		if font, ok := obj.Value.(pdfDict); ok && dictGetName(font, "/Type") != "/Font" {
			out = append(out, fontIssue{"FONT_NO_TYPE", fmt.Sprintf("font %s (object %d) has no /Type /Font", fontBaseName(d.objects, font), id)})
		}
	}
	fonts, cids := d.compositeFontsInUse()
	for i, font := range fonts {
		name := fontBaseName(d.objects, font)
		enc, isName := resolveRef(d.objects, font["/Encoding"]).(pdfName)
		if part == 1 && isName && enc != "/Identity-H" && enc != "/Identity-V" {
			out = append(out, fontIssue{"CMAP_NOT_EMBEDDED", fmt.Sprintf("font %s uses the CMap %s, which is not embedded; PDF/A-1 requires every CMap but Identity to be", name, enc)})
		}
		reg, ord, sup, ok := d.cmapSystemInfo(font)
		if !ok {
			continue
		}
		info, _ := resolveRefToDict(d.objects, cids[i]["/CIDSystemInfo"])
		info = resolvedEntries(d.objects, info)
		fReg, _ := info["/Registry"].(string)
		fOrd, _ := info["/Ordering"].(string)
		if fReg != reg || fOrd != ord || (part > 1 && dictGetInt(info, "/Supplement") > sup) {
			out = append(out, fontIssue{"CIDSYSTEMINFO_MISMATCH", fmt.Sprintf("font %s: CIDFont is %s-%s-%d, its CMap %s-%s-%d", name, fReg, fOrd, dictGetInt(info, "/Supplement"), reg, ord, sup)})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(used)) {
		obj := d.objects[id]
		if obj == nil {
			continue
		}
		if font, ok := obj.Value.(pdfDict); ok {
			out = append(out, d.simpleFontIssues(font, part)...)
		}
	}
	return out
}

// simpleFontIssues covers /CharSet on a Type1 subset and the encoding rules for
// a TrueType font.
func (d *Document) simpleFontIssues(font pdfDict, part int) []fontIssue {
	var out []fontIssue
	descriptor, _ := resolveRefToDict(d.objects, font["/FontDescriptor"])
	name := fontBaseName(d.objects, font)
	switch dictGetName(font, "/Subtype") {
	case "/Type1", "/MMType1":
		if part == 4 || !reSubsetName.MatchString(strings.TrimPrefix(name, "/")) {
			return nil // PDF/A-4 has no rule on /CharSet
		}
		want := d.programGlyphNames(descriptor)
		if want == nil {
			return nil
		}
		cs, has := resolveRef(d.objects, descriptor["/CharSet"]).(string)
		if !has && part > 1 {
			return nil
		}
		if !has || !slices.Equal(parseCharSet(cs), want) {
			out = append(out, fontIssue{"CHARSET_INCOMPLETE", fmt.Sprintf("Type1 subset %s: /CharSet does not list exactly the glyphs of the embedded program", name)})
		}
	case "/TrueType":
		symbolic := dictGetInt(descriptor, "/Flags")&4 != 0
		_, hasEnc := font["/Encoding"]
		if symbolic && hasEnc {
			out = append(out, fontIssue{"TRUETYPE_ENCODING", fmt.Sprintf("symbolic TrueType font %s has an /Encoding; it must have none", name)})
		}
		if part == 4 {
			if st, ok := resolveRef(d.objects, descriptor["/FontFile2"]).(*pdfStream); ok {
				data := decodedStreamData(st)
				if !ttfHasCmap(data, 1, 0) && ((symbolic && !ttfHasCmap(data, 3, 0)) || (!symbolic && !ttfHasCmap(data, 3, 1))) {
					out = append(out, fontIssue{"TRUETYPE_CMAPS", fmt.Sprintf("TrueType font %s lacks the cmap subtable PDF/A-4 requires: (1,0), or (3,0) if symbolic, (3,1) if not", name)})
				}
			}
		}
		if part != 1 {
			return out
		}
		if !symbolic && !d.plainTrueTypeEncoding(font) {
			out = append(out, fontIssue{"TRUETYPE_ENCODING", fmt.Sprintf("non-symbolic TrueType font %s needs MacRomanEncoding or WinAnsiEncoding with no /Differences in PDF/A-1", name)})
		}
		if st, ok := resolveRef(d.objects, descriptor["/FontFile2"]).(*pdfStream); ok && symbolic && ttfCmapCount(decodedStreamData(st)) > 1 {
			out = append(out, fontIssue{"TRUETYPE_CMAPS", fmt.Sprintf("symbolic TrueType font %s must have exactly one cmap subtable in PDF/A-1", name)})
		}
	}
	return out
}

// plainTrueTypeEncoding reports whether a font's encoding is a bare
// MacRomanEncoding or WinAnsiEncoding.
func (d *Document) plainTrueTypeEncoding(font pdfDict) bool {
	base := func(n string) bool { return n == "/MacRomanEncoding" || n == "/WinAnsiEncoding" }
	switch v := resolveRef(d.objects, font["/Encoding"]).(type) {
	case pdfName:
		return base(string(v))
	case pdfDict:
		_, diff := v["/Differences"]
		return !diff && base(dictGetName(resolvedEntries(d.objects, v), "/BaseEncoding"))
	}
	return false
}

// ttfCmapCount returns the number of encoding records in an sfnt's cmap table.
func ttfCmapCount(data []byte) int {
	b := tableSlice(data, tableDir(data), "cmap")
	if len(b) < 4 {
		return 0
	}
	return int(binary.BigEndian.Uint16(b[2:4]))
}

var reSubsetName = regexp.MustCompile(`^[A-Z]{6}\+`)

// programGlyphNames returns the sorted glyph names of a Type1 or Type1C program,
// without .notdef; nil when the descriptor has no such program.
func (d *Document) programGlyphNames(descriptor pdfDict) []string {
	rf := &renderFont{em: 1000}
	if !loadEmbeddedFontProgram(d.objects, rf, descriptor) {
		return nil
	}
	var names []string
	switch {
	case rf.t1 != nil:
		names = slices.Clone(rf.t1.glyphNames)
	case rf.cff != nil && !rf.cff.isCID:
		for gid := 1; gid < rf.cff.numGlyphs && gid < len(rf.cff.charset); gid++ {
			names = append(names, rf.cff.sidName(rf.cff.charset[gid]))
		}
	default:
		return nil
	}
	names = slices.DeleteFunc(names, func(n string) bool { return n == ".notdef" || n == "" })
	sort.Strings(names)
	return names
}

// parseCharSet splits a /CharSet string ("/a/b/c") into sorted glyph names,
// without .notdef.
func parseCharSet(s string) []string {
	names := strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == ' ' || r == '\t' || r == '\r' || r == '\n' })
	names = slices.DeleteFunc(names, func(n string) bool { return n == ".notdef" })
	sort.Strings(names)
	return names
}

// fixFontDicts repairs the font dictionaries where nothing about the document's
// appearance depends on it: the /Type of a used font, a Type1 subset's /CharSet,
// and a CIDFont whose /Supplement is ahead of its CMap's.
func (d *Document) fixFontDicts(part int) {
	used := d.pdfaUsedFonts()
	for _, id := range slices.Sorted(maps.Keys(used)) {
		obj := d.objects[id]
		if obj == nil {
			continue
		}
		font, ok := obj.Value.(pdfDict)
		if !ok {
			continue
		}
		font["/Type"] = pdfName("/Font")
		if st := dictGetName(font, "/Subtype"); st != "/Type1" && st != "/MMType1" {
			continue
		}
		descriptor, ok := resolveRefToDict(d.objects, font["/FontDescriptor"])
		if !ok || !reSubsetName.MatchString(strings.TrimPrefix(fontBaseName(d.objects, font), "/")) {
			continue
		}
		_, has := descriptor["/CharSet"]
		if !has && part > 1 {
			continue
		}
		if names := d.programGlyphNames(descriptor); names != nil {
			descriptor["/CharSet"] = "/" + strings.Join(names, "/")
		}
	}
	fonts, cids := d.compositeFontsInUse()
	for i, font := range fonts {
		reg, ord, sup, ok := d.cmapSystemInfo(font)
		if !ok {
			continue
		}
		info, _ := resolveRefToDict(d.objects, cids[i]["/CIDSystemInfo"])
		info = resolvedEntries(d.objects, info)
		if info["/Registry"] == reg && info["/Ordering"] == ord && dictGetInt(info, "/Supplement") > sup {
			// A font of a later supplement holds every CID of the earlier one.
			cids[i]["/CIDSystemInfo"] = pdfDict{"/Registry": reg, "/Ordering": ord, "/Supplement": sup}
		}
	}
}

// pdfaCheckFontConformance reports the font rules that need the embedded program
// or the fonts' dictionaries.
func (d *Document) pdfaCheckFontConformance(format PDFAFormat, r *PDFAValidationReport) {
	for _, is := range d.fontDictIssues(format.part()) {
		r.add(is.rule, is.msg)
	}
	// Every level but b asks that text maps to Unicode: ISO 19005-2 §6.2.11.7.2 for
	// a and u, ISO 19005-1 §6.3.8 for 1a.
	for _, is := range d.fontGlyphIssues(format.conformance() == "A" || format.conformance() == "U") {
		if format.part() == 1 && (is.rule == "NOTDEF_GLYPH_USED" || is.rule == "INVALID_UNICODE_VALUE") {
			continue // PDF/A-1 has neither rule
		}
		r.add(is.rule, is.msg)
	}
	if format.part() > 1 && format.conformance() == "A" {
		for _, gf := range d.glyphFontsInUse() {
			if len(gf.private) > 0 {
				codes := slices.Sorted(maps.Keys(gf.private))
				r.add("PRIVATE_USE_NO_ACTUALTEXT", fmt.Sprintf("font %s: code %d maps to the Private Use Area with no /ActualText, %d distinct codes in all (ISO 19005-2 §6.2.11.7.3)", gf.name, codes[0], len(codes)))
			}
		}
	}
}

// signatureStale reports a signature whose /ByteRange no longer spans the file
// (ISO 19005-2 §6.4.3): one the document was converted out from under, or that
// never covered the whole of the file it came from.
func (d *Document) signatureStale() bool {
	found := false
	d.pdfaWalkDicts(func(dict pdfDict) {
		if found || !isSignatureDict(dict) {
			return
		}
		br, ok := resolveRef(d.objects, dict["/ByteRange"]).(pdfArray)
		if !ok || len(br) != 4 {
			return
		}
		if d.signaturesRewritten || (d.source != nil && int(operandFloat(br[2])+operandFloat(br[3])) != len(d.source)) {
			found = true
		}
	})
	return found
}

// hasSignature reports whether the document carries a signature value.
func (d *Document) hasSignature() bool {
	found := false
	d.pdfaWalkDicts(func(dict pdfDict) {
		found = found || isSignatureDict(dict)
	})
	return found
}

// fixOutOfRangeNumbers repairs integers a producer wrote as unsigned 32-bit values
// (a /Descent of 4294967076 means -220), which PDF/A's limits rule out, and
// makes a real closer to zero than they allow the 0 it is written as
// (realString), so that the report of a conversion is of the file a save
// writes (GitHub issue #35). A document only validated keeps such a real and
// has it reported: the file it was opened from holds it. Numbers in content
// streams are not touched.
func (d *Document) fixOutOfRangeNumbers() {
	wrap := func(v pdfValue) pdfValue {
		if f, ok := v.(float64); ok && nearZero(f) {
			return 0
		}
		if n, ok := pdfIntValue(v); ok && n > math.MaxInt32 && n <= math.MaxUint32 {
			return int(n - 1<<32)
		}
		// Where an int is 32 bits such an integer was read as a real, and is
		// written as the integer it was (writtenAsInteger).
		if f, ok := v.(float64); ok && f == math.Trunc(f) && f > math.MaxInt32 && writtenAsInteger(f) {
			return int(int64(f) - 1<<32)
		}
		return v
	}
	var walk func(v pdfValue)
	walk = func(v pdfValue) {
		switch x := v.(type) {
		case pdfDict:
			for k, e := range x {
				x[k] = wrap(e)
				walk(e)
			}
		case pdfArray:
			for i, e := range x {
				x[i] = wrap(e)
				walk(e)
			}
		case *pdfStream:
			walk(x.Dict)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(d.objects)) {
		walk(d.objects[id].Value)
	}
	walk(d.catalog) // written as an object of its own, and checked as the rest are
}

func pdfIntValue(v pdfValue) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	}
	return 0, false
}

// The limits of ISO 19005-2 §6.1.13 on a real, which part 3 keeps: no larger
// than the largest single-precision number, and no closer to zero than the
// smallest (veraPDF 6.1.13-2 and 6.1.13-5).
const (
	pdfaMaxReal = 3.403e38
	pdfaMinReal = 1.175e-38
)

// The limits of ISO 19005-2 §6.1.13 on a page boundary, in units, in either
// direction (veraPDF 6.1.13-11).
const (
	pdfaMinPageSide = 3
	pdfaMaxPageSide = 14400
)

// pdfaPageBoxes are the page boundaries of ISO 32000-1 §14.11.2.
var pdfaPageBoxes = []string{"/MediaBox", "/CropBox", "/BleedBox", "/TrimBox", "/ArtBox"}

// pdfaCheckPageBoxes reports a page boundary shorter than 3 units or longer
// than 14,400 in either direction, which parts 2 and 3 forbid (ISO 19005-2
// §6.1.13): NewDocument(20000, 200) was called conformant (GitHub issue #33).
// Every boundary a page has counts, by the distance between its edges
// whichever way round they are written; a media or crop box a page inherits
// is in its dictionary since the file was opened. Part 1 sets no such limit
// that veraPDF checks, and part 4 none at all.
func (d *Document) pdfaCheckPageBoxes(format PDFAFormat, r *PDFAValidationReport) {
	if format.part() != 2 && format.part() != 3 {
		return
	}
	bad := func(side float64) bool { return !(side >= pdfaMinPageSide && side <= pdfaMaxPageSide) }
	for i, p := range d.Pages() {
		dict := p.pageDict()
		for _, name := range pdfaPageBoxes {
			arr, ok := resolveRefToArray(d.objects, dict[name])
			if !ok {
				continue
			}
			box, err := rectFromArray(arr)
			if err != nil {
				continue
			}
			if w, h := box.URX-box.LLX, box.URY-box.LLY; bad(w) || bad(h) {
				r.add("PAGE_SIZE_OUT_OF_RANGE", fmt.Sprintf("page %d: %s is %s by %s units; %s allows %d to %d in each direction",
					i+1, name, formatFloat(w), formatFloat(h), format, pdfaMinPageSide, pdfaMaxPageSide))
				return
			}
		}
	}
}

// The limits of ISO 19005-1 §6.1.12 and ISO 19005-2 §6.1.13 that count
// something, as veraPDF 1.30 applies them (6.1.12-4 to -10; 6.1.13-4 and -7
// to -10). Part 4 has none of them.
const (
	pdfaMaxName     = 127   // bytes of a name, its solidus aside
	pdfaMaxQNesting = 28    // q operators open at once in a content stream
	pdfaMaxCID      = 65535 // a CID an embedded CMap maps a code to
	pdfaMaxDeviceN1 = 8     // colourants of a DeviceN space, part 1
	pdfaMaxDeviceN  = 32    // and parts 2 and 3
	pdfaMaxArray1   = 8191  // elements of an array, part 1 alone
	pdfaMaxDict1    = 4095  // entries of a dictionary, part 1 alone
)

// pdfaMaxObjects is the most indirect objects a conforming file holds; a
// variable so that a test need not make eight million.
var pdfaMaxObjects = 8388607

// objectsWritten is the number of indirect objects a save writes: the
// document's own (a source file's cross-reference and object streams are not
// kept), the page tree's root, the catalog, the information dictionary and
// an encryption dictionary, and with object streams those streams and the
// cross-reference stream, and the outline and named-destination trees a save
// builds (GitHub issue #36: they were counted only once a save had left them
// in memory, where it no longer leaves them).
func (d *Document) objectsWritten() int {
	n, packable := 0, 0
	for id, obj := range d.objects {
		if st, ok := obj.Value.(*pdfStream); ok {
			if t := dictGetName(st.Dict, "/Type"); t == "/XRef" || t == "/ObjStm" {
				continue
			}
		}
		n++
		if objectPackable(id, obj.Value, 0) {
			packable++
		}
	}
	n, packable = n+2, packable+2 // the page tree's root and the catalog
	if w := d.writerObjectCount(); w > 0 {
		n, packable = n+w, packable+w
	}
	if d.info != nil {
		n, packable = n+1, packable+1
	}
	if d.preserved != nil || d.encrypt != nil {
		n++
	}
	if d.compressObjects && !d.isPDFA1() {
		n += (packable+objStmCapacity-1)/objStmCapacity + 1
	}
	return n
}

// deviceNColorants is the number of colourants of the DeviceN space v is, or
// an Indexed space rests on; 0 for any other space. A name is looked up among
// the colour spaces of res. The space under a Pattern space does not count:
// veraPDF passes a pattern over 33 colourants.
func (d *Document) deviceNColorants(v pdfValue, res pdfDict, depth int) int {
	if depth > maxColorSpaceDepth {
		return 0
	}
	switch t := resolveRef(d.objects, v).(type) {
	case pdfName:
		if csd, ok := resolveRefToDict(d.objects, res["/ColorSpace"]); ok && csd[string(t)] != nil {
			return d.deviceNColorants(csd[string(t)], nil, depth+1)
		}
	case pdfArray:
		if len(t) < 2 {
			return 0
		}
		switch operandName(t[0]) {
		case "/DeviceN":
			names, _ := resolveRefToArray(d.objects, t[1])
			return len(names)
		case "/Indexed", "/I":
			return d.deviceNColorants(t[1], res, depth+1)
		}
	}
	return 0
}

// pdfaCheckLimits reports the implementation limits a file can exceed (ISO 19005-1
// §6.1.12, ISO 19005-2 §6.1.13), and for part 2 and later a name that is not UTF-8
// (ISO 19005-2 §6.1.8).
//
// The limits that count something came with GitHub issue #34: a name of 128
// bytes and q nested 29 deep went through ConvertToPDFA as conformant. A
// name counts wherever it is written, as a key, a value or an operand; q by
// content stream, a page's streams being one, and not through the forms a
// stream draws; a DeviceN space where content selects it or an image or a
// shading is in it, an inline image as much as an image XObject (GitHub issue
// #36: a space an inline image names among the resources went uncounted); a
// CMap where a font in use names it. Nothing here can be repaired by a
// conversion, so each is reported.
func (d *Document) pdfaCheckLimits(format PDFAFormat, r *PDFAValidationReport) {
	badInt, badReal, badName := false, false, ""
	limited := format.part() != 4 // PDF/A-4 leaves the limits to PDF 2.0, which has none
	longName, longArray, bigDict, deepQ, colorants := 0, 0, 0, 0, 0
	name := func(n string) {
		if limited {
			longName = max(longName, len(strings.TrimPrefix(n, "/")))
		}
	}
	maxColorants := pdfaMaxDeviceN
	if format.part() == 1 {
		maxColorants = pdfaMaxDeviceN1
	}
	// Strings: 65,535 bytes in PDF/A-1 (PDF 1.4's limit), 32,767 in parts 2
	// and 3 (GitHub issue #28: a long /Info title passed).
	maxString, longString := 32767, 0
	if format.part() == 1 {
		maxString = 65535
	}
	str := func(v pdfValue) {
		n := -1
		switch s := v.(type) {
		case string:
			n = len(s)
		case pdfHexString:
			n = len(s)
		}
		if n > maxString && n > longString {
			longString = n
		}
	}
	number := func(v pdfValue) {
		if format.part() == 4 {
			return // PDF/A-4 leaves the limits to PDF 2.0, which has none
		}
		str(v)
		if n, ok := pdfIntValue(v); ok && (n > math.MaxInt32 || n < math.MinInt32) {
			badInt = true
		}
		f, ok := v.(float64)
		if !ok {
			return
		}
		switch a := math.Abs(f); {
		case f == math.Trunc(f) && a > math.MaxInt32 && writtenAsInteger(f):
			// Where an int is 32 bits, an integer past it that was read as a
			// real and is written back as the integer it was.
			badInt = true
		case format.part() == 1:
			badReal = badReal || a > 32767
		default:
			// Parts 2 and 3: a real as large as 1e39, or as close to zero as
			// 1e-43, went unreported.
			badReal = badReal || a > pdfaMaxReal || (a != 0 && a < pdfaMinReal)
		}
	}
	var walk func(v pdfValue)
	walk = func(v pdfValue) {
		number(v)
		switch x := v.(type) {
		case pdfName:
			name(string(x))
		case pdfDict:
			bigDict = max(bigDict, len(x))
			for _, k := range slices.Sorted(maps.Keys(x)) {
				name(k)
				walk(x[k])
			}
			// An image or a shading in a DeviceN space; the colour spaces
			// of a resource dictionary count where content selects them.
			if space, ok := resolveRef(d.objects, x["/ColorSpace"]).(pdfArray); ok {
				colorants = max(colorants, d.deviceNColorants(space, nil, 0))
			}
		case pdfArray:
			longArray = max(longArray, len(x))
			for _, e := range x {
				walk(e)
			}
		case *pdfStream:
			walk(x.Dict)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(d.objects)) {
		walk(d.objects[id].Value)
	}
	walk(d.info)    // written as an object of its own
	walk(d.catalog) // so is the catalog, taken out of the objects on open (GitHub issue #31 point 2)
	// The arrays a save writes of what is not an object in memory: the page
	// tree's one /Kids, and the one /Names of the named destinations.
	longArray = max(longArray, len(d.pages))
	if d.namedDests != nil {
		longArray = max(longArray, 2*d.namedDests.Count())
	}
	maxCID, cidFont := uint32(0), ""
	for _, id := range slices.Sorted(maps.Keys(d.pdfaUsedFonts())) {
		font, ok := d.objects[id].Value.(pdfDict)
		if !ok {
			continue
		}
		if n := fontBaseName(d.objects, font); badName == "" && !utf8.ValidString(n) {
			badName = n
		}
		if cmap, ok := resolveRef(d.objects, font["/Encoding"]).(*pdfStream); ok && dictGetName(font, "/Subtype") == "/Type0" {
			if cm := memoized(cmap, "cidcmap", parseEmbeddedCIDCMap); cm != nil && cm.maxCID > maxCID {
				maxCID, cidFont = cm.maxCID, fontBaseName(d.objects, font)
			}
		}
	}
	d.pdfaWalkDicts(func(dict pdfDict) {
		res, ok := resolveRefToDict(d.objects, dict["/Resources"])
		if !ok || badName != "" {
			return
		}
		for _, cat := range slices.Sorted(maps.Keys(res)) {
			if names, ok := resolveRefToDict(d.objects, res[cat]); ok {
				for _, n := range slices.Sorted(maps.Keys(names)) {
					if !utf8.ValidString(n) {
						badName = n
						return
					}
				}
			}
		}
	})
	if limited {
		content := func(data []byte, res pdfDict) {
			ops, err := parseContentStream(data)
			if err != nil {
				return
			}
			open := 0
			for _, op := range ops {
				switch op.Operator {
				case "q":
					open++
					deepQ = max(deepQ, open)
				case "Q":
					open = max(open-1, 0)
				case "cs", "CS":
					colorants = max(colorants, d.deviceNColorants(at(op, 0), res, 0))
				case "BI":
					if space, ok := inlineImageSpace(op); ok {
						colorants = max(colorants, d.deviceNColorants(space, res, 0))
					}
				}
			}
			// The numbers of every part with limits, not of part 1 alone: parts 2
			// and 3 keep the integer range (ISO 19005-2 §6.1.13), and a line drawn
			// to x = 3e9 was called conformant (GitHub issue #32). number checks a
			// string's length as well.
			for _, op := range ops {
				operands := op.Operands
				if op.Operator == "BI" && len(operands) == 2 {
					// The image's dictionary, then its data: the bytes between ID
					// and EI are not a string object, and no limit is set on them.
					// A 40 KB inline image was reported as STRING_TOO_LONG.
					operands = operands[:1]
				}
				for _, v := range operands {
					walk(v) // into a TJ or dash array, and a dictionary written in the content
				}
			}
		}
		d.forEachContentStream(content)
		// A form or a pattern cell with no /Resources of its own, which that
		// walk leaves out for having no fonts to look for.
		for _, id := range slices.Sorted(maps.Keys(d.objects)) {
			st, ok := d.objects[id].Value.(*pdfStream)
			if !ok || (dictGetName(st.Dict, "/Subtype") != "/Form" && st.Dict["/PatternType"] == nil) {
				continue
			}
			if _, own := resolveRefToDict(d.objects, st.Dict["/Resources"]); !own {
				content(decodedStreamData(st), nil)
			}
		}
	}
	if badInt {
		r.add("NUMBER_OUT_OF_RANGE", "the document has an integer outside the 32-bit range PDF/A allows")
	}
	if badReal && format.part() == 1 {
		r.add("NUMBER_OUT_OF_RANGE", "the document has a real number outside the ±32767 PDF/A-1 allows")
	} else if badReal {
		r.add("NUMBER_OUT_OF_RANGE", fmt.Sprintf("the document has a real number larger than ±3.403e38 or, not being zero, closer to it than ±1.175e-38, the range %s allows", format))
	}
	d.pdfaCheckPageBoxes(format, r)
	if longString > 0 {
		r.add("STRING_TOO_LONG", fmt.Sprintf("the document has a string of %d bytes; %s allows at most %d", longString, format, maxString))
	}
	if longName > pdfaMaxName {
		r.add("NAME_TOO_LONG", fmt.Sprintf("the document has a name of %d bytes; %s allows at most %d", longName, format, pdfaMaxName))
	}
	if deepQ > pdfaMaxQNesting {
		r.add("GRAPHICS_STATE_NESTING_TOO_DEEP", fmt.Sprintf("a content stream nests the q operator %d deep; %s allows at most %d", deepQ, format, pdfaMaxQNesting))
	}
	if limited && colorants > maxColorants {
		r.add("DEVICEN_TOO_MANY_COLORANTS", fmt.Sprintf("a DeviceN colour space has %d colourants; %s allows at most %d", colorants, format, maxColorants))
	}
	if limited && maxCID > pdfaMaxCID {
		r.add("CID_OUT_OF_RANGE", fmt.Sprintf("the CMap of font %s maps a code to CID %d; %s allows at most %d", cidFont, maxCID, format, pdfaMaxCID))
	}
	if format.part() == 1 && longArray > pdfaMaxArray1 {
		r.add("ARRAY_TOO_LONG", fmt.Sprintf("the document has an array of %d elements, or is written with one (the pages of the page tree, the named destinations); %s allows at most %d", longArray, format, pdfaMaxArray1))
	}
	if format.part() == 1 && bigDict > pdfaMaxDict1 {
		r.add("DICTIONARY_TOO_LARGE", fmt.Sprintf("the document has a dictionary of %d entries; %s allows at most %d", bigDict, format, pdfaMaxDict1))
	}
	if n := d.objectsWritten(); limited && n > pdfaMaxObjects {
		r.add("TOO_MANY_OBJECTS", fmt.Sprintf("the document is written with %d indirect objects; %s allows at most %d", n, format, pdfaMaxObjects))
	} else if n := d.sourceObjects; limited && n > pdfaMaxObjects {
		// The file a document was opened from is not the file a save would
		// write: its object streams and cross-reference stream are objects
		// too, and a save packs nothing unless asked.
		r.add("TOO_MANY_OBJECTS", fmt.Sprintf("the file the document was opened from has %d indirect objects, its object streams and cross-reference stream among them; %s allows at most %d", n, format, pdfaMaxObjects))
	}
	if badName != "" && format.part() > 1 {
		r.add("NAME_NOT_UTF8", fmt.Sprintf("the name %q is not valid UTF-8", badName))
	}
}

// pdfaCheckAttachedPDFA reports what PDF/A-2 forbids of attachments: a file that is
// not itself PDF/A-1 or PDF/A-2 (ISO 19005-2 §6.8). This reads the attachment's own
// claim; it does not validate it. PDF/A-3 is the part that allows any file.
func (d *Document) pdfaCheckAttachedPDFA(format PDFAFormat, r *PDFAValidationReport) {
	allowed := []string{"1", "2"}
	if format.part() == 4 {
		allowed = append(allowed, "4")
	}
	// Each file is opened once, whatever names it: one that claims PDF/A was
	// opened again for every file specification naming it
	// (GHSA-47rr-m6qm-r2rh).
	checked := map[*pdfStream]bool{}
	d.pdfaWalkDicts(func(dict pdfDict) {
		ef, ok := resolveRefToDict(d.objects, dict["/EF"])
		if !ok {
			return
		}
		st, ok := resolveRef(d.objects, ef["/F"]).(*pdfStream)
		if !ok || checked[st] {
			return
		}
		checked[st] = true
		if attachmentClaimsPDFA(decodedStreamData(st), allowed) {
			return
		}
		name, _ := resolveRef(d.objects, dict["/F"]).(string)
		r.add("EMBEDDED_FILE_NOT_PDFA", fmt.Sprintf("embedded file %q is not PDF/A-%s, as %s requires; PDF/A-3 and PDF/A-4f allow any file", name, strings.Join(allowed, ", "), format))
	})
}

// pdfaAnnotSubtypesPart1 and pdfaAnnotSubtypesLater are the annotation types the parts
// allow (ISO 19005-1 §6.5.2, ISO 19005-2 §6.3.1); anything else, a producer's private
// type included, is forbidden.
var (
	pdfaAnnotSubtypesPart1 = map[string]bool{
		"/Text": true, "/Link": true, "/FreeText": true, "/Line": true, "/Square": true, "/Circle": true,
		"/Highlight": true, "/Underline": true, "/Squiggly": true, "/StrikeOut": true, "/Stamp": true,
		"/Ink": true, "/Popup": true, "/Widget": true, "/PrinterMark": true, "/TrapNet": true,
	}
	pdfaAnnotSubtypesLater = map[string]bool{
		"/Text": true, "/Link": true, "/FreeText": true, "/Line": true, "/Square": true, "/Circle": true,
		"/Polygon": true, "/PolyLine": true, "/Highlight": true, "/Underline": true, "/Squiggly": true,
		"/StrikeOut": true, "/Stamp": true, "/Caret": true, "/Ink": true, "/Popup": true,
		"/FileAttachment": true, "/Widget": true, "/PrinterMark": true, "/TrapNet": true,
		"/Watermark": true, "/Redact": true,
	}
)

// pdfaAnnotAllowed reports whether format allows an annotation type. Part 4 adds
// Projection to the later parts' list and keeps FileAttachment for 4f; 4e has 3D and
// RichMedia.
func pdfaAnnotAllowed(format PDFAFormat, sub string) bool {
	switch {
	case format.part() == 1:
		return pdfaAnnotSubtypesPart1[sub]
	case format.part() != 4:
		return pdfaAnnotSubtypesLater[sub]
	case sub == "/Projection":
		return true
	case sub == "/FileAttachment":
		return format == PDFA4F
	case sub == "/3D", sub == "/RichMedia":
		return format == PDFA4E
	}
	return pdfaAnnotSubtypesLater[sub]
}

// pdfaCheckAnnotationTypes reports annotation types the part does not allow. A
// conversion cannot repair this without removing what the annotation carries.
func (d *Document) pdfaCheckAnnotationTypes(format PDFAFormat, r *PDFAValidationReport) {
	reported := map[string]bool{}
	d.pdfaEachAnnotation(func(ad pdfDict) {
		sub := dictGetName(ad, "/Subtype")
		bad := !pdfaAnnotAllowed(format, sub)
		if bad && !reported[sub] {
			reported[sub] = true
			r.add("ANNOTATION_TYPE_FORBIDDEN", fmt.Sprintf("the document has a %s annotation, which PDF/A-%d does not allow", sub, format.part()))
		}
	})
}

func attachmentClaimsPDFA(data []byte, allowed []string) bool {
	doc, err := OpenStream(bytes.NewReader(data))
	if err != nil {
		return false
	}
	raw, err := doc.XMPRaw()
	if err != nil {
		return false
	}
	return slices.Contains(allowed, xmpPDFAPart(string(raw)))
}
