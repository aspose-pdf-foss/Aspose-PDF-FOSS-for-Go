// SPDX-License-Identifier: MIT

package asposepdf

import (
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
)

// ttfFont holds the parsed fields required for PDF embedding and text measurement.
type ttfFont struct {
	data []byte // raw TTF bytes (written verbatim into /FontFile2)

	// tables is this font's table directory with file-absolute offsets. For a
	// TTC sub-font the directory does not start at byte 12, so glyph reading must
	// use this captured map rather than re-deriving it from the file head.
	tables map[string]tableRecord

	// From head.
	unitsPerEm uint16
	xMin, yMin int16
	xMax, yMax int16

	// From hhea.
	ascent, descent     int16
	numOfLongHorMetrics uint16

	// From maxp.
	numGlyphs uint16

	// From hmtx.
	glyphWidths []uint16 // advanceWidth per glyphID (FUnits)

	// From cmap.
	runeToGlyph map[rune]uint16   // Unicode subtable (rune → glyph)
	codeToGlyph map[uint16]uint16 // non-Unicode subtable: (1,0) Mac or (3,0) symbol, byte/code → glyph

	// From OS/2.
	capHeight   int16
	weight      uint16
	fsType      uint16 // embedding permissions (OS/2 fsType); see embeddingAllowed
	flagsBold   bool
	flagsItalic bool

	// From post.
	italicAngle  float64
	isFixedPitch bool

	// From name.
	postScriptName string
	family         string // name ID 1 (font family), e.g. "Arial"
	subfamily      string // name ID 2 (subfamily/style), e.g. "Bold Italic"

	// Set for OpenType-CFF fonts (an sfnt with a 'CFF ' table instead of glyf):
	// glyph outlines come from this CFF program. See glyphContours.
	cff *cffFont

	// OpenType Layout (GSUB/GPOS/GDEF), read on the first shaping request
	// and cached — most fonts are drawn without ever needing it. See
	// opentype.go for the reader and shape.go for the engine.
	otOnce sync.Once
	ot     *otLayout
}

// layout returns the font's parsed OpenType Layout tables, or nil when it
// has none (an old TrueType face, or a subset embedded for rendering).
func (f *ttfFont) layout() *otLayout {
	f.otOnce.Do(func() { f.ot = parseOTLayout(f) })
	return f.ot
}

// embeddingAllowed reports whether the font's own licensing bits permit
// embedding it in a document (OS/2 fsType, OpenType spec): bit 1 marks a face
// the vendor forbids embedding, and bit 9 one that may only be embedded as a
// bitmap, which a PDF font program cannot be. Everything else — installable,
// preview-and-print, editable — is allowed. A font with no OS/2 table (fsType
// stays 0) is installable.
func (f *ttfFont) embeddingAllowed() bool {
	const (
		restricted = 0x0002
		bitmapOnly = 0x0200
	)
	return f.fsType&restricted == 0 && f.fsType&bitmapOnly == 0
}

// tableRecord is an entry in the TTF table directory.
type tableRecord struct {
	offset uint32
	length uint32
}

// parseTTF parses a single TrueType font file and returns the ttfFont ready for
// embedding. Only the tables required for CIDFontType2 / Type0 embedding are
// read. A TrueType Collection ('ttcf') is rejected here — a collection cannot be
// embedded as a single /FontFile2; the font repository parses collections for
// rendering via parseFontCollection instead.
func parseTTF(data []byte) (*ttfFont, error) {
	return parseSFNTAt(data, 0)
}

// parseFontCollection parses every TrueType-outline sub-font of a file. A plain
// single font yields one element; a TrueType Collection ('ttcf', e.g. macOS
// Helvetica.ttc or Windows cambria.ttc) yields one element per sub-font.
// OpenType/CFF sub-fonts (no glyf outlines) fail the sfnt check and are skipped.
func parseFontCollection(data []byte) ([]*ttfFont, error) {
	if len(data) < 12 {
		return nil, fmt.Errorf("parse ttf: file too small (%d bytes)", len(data))
	}
	if binary.BigEndian.Uint32(data[0:4]) != 0x74746366 { // not 'ttcf' → single font
		f, err := parseSFNTAt(data, 0)
		if err != nil {
			return nil, err
		}
		return []*ttfFont{f}, nil
	}
	numFonts := binary.BigEndian.Uint32(data[8:12])
	dirStart := 12
	if numFonts > 0xFFFF || len(data) < dirStart+int(numFonts)*4 {
		return nil, fmt.Errorf("parse ttc: bad offset table (%d fonts)", numFonts)
	}
	var fonts []*ttfFont
	for i := 0; i < int(numFonts); i++ {
		off := binary.BigEndian.Uint32(data[dirStart+i*4 : dirStart+i*4+4])
		if f, err := parseSFNTAt(data, off); err == nil {
			fonts = append(fonts, f) // CFF/OTTO sub-fonts error out and are skipped
		}
	}
	if len(fonts) == 0 {
		return nil, fmt.Errorf("parse ttc: no TrueType-outline sub-fonts")
	}
	return fonts, nil
}

// parseSFNTAt parses one sfnt (TrueType) font whose table directory starts at
// byte offset off within data. Table records carry file-absolute offsets, so
// the subtable parsers index into the whole slice — which is exactly what lets a
// TTC's shared tables resolve from any sub-font's directory.
func parseSFNTAt(data []byte, off uint32) (*ttfFont, error) {
	if uint64(len(data)) < uint64(off)+12 {
		return nil, fmt.Errorf("parse ttf: sfnt offset %d out of range", off)
	}
	scaler := binary.BigEndian.Uint32(data[off : off+4])
	if scaler != 0x00010000 && scaler != 0x74727565 && scaler != 0x4F54544F { // 'true' / 'OTTO'
		return nil, fmt.Errorf("parse ttf: not a TrueType file (scaler 0x%08X)", scaler)
	}

	numTables := int(binary.BigEndian.Uint16(data[off+4 : off+6]))
	dir := int(off) + 12
	if len(data) < dir+numTables*16 {
		return nil, fmt.Errorf("parse ttf: truncated table directory")
	}
	tables := make(map[string]tableRecord, numTables)
	for i := 0; i < numTables; i++ {
		rec := dir + i*16
		tag := string(data[rec : rec+4])
		tables[tag] = tableRecord{
			offset: binary.BigEndian.Uint32(data[rec+8 : rec+12]),
			length: binary.BigEndian.Uint32(data[rec+12 : rec+16]),
		}
	}

	// Tables needed for glyph metrics and outlines. cmap/OS-2/post/name are
	// optional: a subsetted CIDFontType2 embedded for rendering (see
	// font_subset.go) drops them — its glyphs are selected via /CIDToGIDMap, not
	// a cmap — so requiring them would make embedded subset fonts unparseable.
	required := []string{"head", "hhea", "hmtx", "maxp"}
	for _, tag := range required {
		if _, ok := tables[tag]; !ok {
			return nil, fmt.Errorf("parse ttf: missing required table %q", tag)
		}
	}

	f := &ttfFont{data: data, tables: tables}

	if err := parseHead(f, tables); err != nil {
		return nil, err
	}
	if err := parseHhea(f, tables); err != nil {
		return nil, err
	}
	if err := parseMaxp(f, tables); err != nil {
		return nil, err
	}
	if err := parseHmtx(f, tables); err != nil {
		return nil, err
	}
	// Optional tables — parse only when present.
	if _, ok := tables["cmap"]; ok {
		if err := parseCmap(f, tables); err != nil {
			return nil, err
		}
	}
	if _, ok := tables["OS/2"]; ok {
		if err := parseOS2(f, tables); err != nil {
			return nil, err
		}
	}
	if _, ok := tables["post"]; ok {
		if err := parsePost(f, tables); err != nil {
			return nil, err
		}
	}
	if _, ok := tables["name"]; ok {
		if err := parseName(f, tables); err != nil {
			return nil, err
		}
	}
	// OpenType-CFF: outlines live in a 'CFF ' table, not glyf. Attach the parsed
	// CFF so glyphContours can draw from it.
	if _, ok := tables["CFF "]; ok {
		if cff, err := parseCFF(tableSlice(data, tables, "CFF ")); err == nil {
			f.cff = cff
		}
	}

	return f, nil
}

// tableSlice returns the bytes of the named table or nil if absent.
func tableSlice(data []byte, tables map[string]tableRecord, tag string) []byte {
	t, ok := tables[tag]
	if !ok {
		return nil
	}
	// In 64 bits: offset + length taken from the file can pass 2^32 and
	// wrap below len(data) (GHSA-5497-vcm7-rxqr).
	end := uint64(t.offset) + uint64(t.length)
	if end > uint64(len(data)) {
		return nil
	}
	return data[t.offset:end]
}

func parseHead(f *ttfFont, tables map[string]tableRecord) error {
	b := tableSlice(f.data, tables, "head")
	if len(b) < 54 {
		return fmt.Errorf("parse ttf head: too small")
	}
	f.unitsPerEm = binary.BigEndian.Uint16(b[18:20])
	if f.unitsPerEm == 0 {
		return fmt.Errorf("parse ttf head: unitsPerEm is zero")
	}
	f.xMin = int16(binary.BigEndian.Uint16(b[36:38]))
	f.yMin = int16(binary.BigEndian.Uint16(b[38:40]))
	f.xMax = int16(binary.BigEndian.Uint16(b[40:42]))
	f.yMax = int16(binary.BigEndian.Uint16(b[42:44]))
	return nil
}

func parseHhea(f *ttfFont, tables map[string]tableRecord) error {
	b := tableSlice(f.data, tables, "hhea")
	if len(b) < 36 {
		return fmt.Errorf("parse ttf hhea: too small")
	}
	f.ascent = int16(binary.BigEndian.Uint16(b[4:6]))
	f.descent = int16(binary.BigEndian.Uint16(b[6:8]))
	f.numOfLongHorMetrics = binary.BigEndian.Uint16(b[34:36])
	return nil
}

func parseMaxp(f *ttfFont, tables map[string]tableRecord) error {
	b := tableSlice(f.data, tables, "maxp")
	if len(b) < 6 {
		return fmt.Errorf("parse ttf maxp: too small")
	}
	f.numGlyphs = binary.BigEndian.Uint16(b[4:6])
	return nil
}

func parseHmtx(f *ttfFont, tables map[string]tableRecord) error {
	b := tableSlice(f.data, tables, "hmtx")
	if f.numGlyphs == 0 {
		return fmt.Errorf("parse ttf hmtx: numGlyphs is zero")
	}
	if f.numOfLongHorMetrics == 0 {
		return fmt.Errorf("parse ttf hmtx: numOfLongHorMetrics is zero")
	}
	if f.numOfLongHorMetrics > f.numGlyphs {
		return fmt.Errorf("parse ttf hmtx: numOfLongHorMetrics (%d) exceeds numGlyphs (%d)", f.numOfLongHorMetrics, f.numGlyphs)
	}
	// The hmtx table has numOfLongHorMetrics 4-byte records (advanceWidth uint16, lsb int16),
	// followed by (numGlyphs - numOfLongHorMetrics) 2-byte records (lsb only); the missing
	// advanceWidth inherits the advanceWidth of the last long record.
	if len(b) < int(f.numOfLongHorMetrics)*4 {
		return fmt.Errorf("parse ttf hmtx: too small")
	}
	widths := make([]uint16, f.numGlyphs)
	var lastAdvance uint16
	for i := uint16(0); i < f.numOfLongHorMetrics; i++ {
		off := int(i) * 4
		w := binary.BigEndian.Uint16(b[off : off+2])
		widths[i] = w
		lastAdvance = w
	}
	for i := f.numOfLongHorMetrics; i < f.numGlyphs; i++ {
		widths[i] = lastAdvance
	}
	f.glyphWidths = widths
	return nil
}

// parseCmap captures the best Unicode subtable (→ runeToGlyph) and, separately,
// a (1,0) Mac or (3,0) symbol subtable as a direct code→glyph map (→
// codeToGlyph). It never fails: a font with only a non-Unicode cmap (common for
// embedded subsets) stays usable — glyph selection falls back to the code map.
func parseCmap(f *ttfFont, tables map[string]tableRecord) error {
	b := tableSlice(f.data, tables, "cmap")
	if len(b) < 4 {
		return nil
	}
	numSubtables := int(binary.BigEndian.Uint16(b[2:4]))
	if len(b) < 4+numSubtables*8 {
		return nil
	}

	bestUniPri, bestUniOff, bestUniFmt := -1, uint32(0), uint16(0)
	codeMap := map[uint16]uint16{}
	// Codes a well-formed table maps are at most every Unicode scalar
	// value once; a crafted one repeats them through overlapping ranges or
	// subtable records sharing one table (GHSA-5497-vcm7-rxqr).
	steps := cmapStepBudget
	seen := map[uint32]bool{}

	for i := 0; i < numSubtables; i++ {
		off := 4 + i*8
		pid := binary.BigEndian.Uint16(b[off : off+2])
		eid := binary.BigEndian.Uint16(b[off+2 : off+4])
		so := binary.BigEndian.Uint32(b[off+4 : off+8])
		if uint64(so)+4 > uint64(len(b)) {
			continue
		}
		format := binary.BigEndian.Uint16(b[so : so+2])

		unicode := pid == 0 || (pid == 3 && eid == 1) || (pid == 3 && eid == 10)
		if unicode && (format == 4 || format == 12) {
			pri := 0
			switch {
			case format == 12 && pid == 0:
				pri = 1000
			case format == 12:
				pri = 900
			case format == 4 && pid == 0:
				pri = 500
			default:
				pri = 400
			}
			if pri > bestUniPri {
				bestUniPri, bestUniOff, bestUniFmt = pri, so, format
			}
			continue
		}
		// (1,0) Mac or (3,0) symbol — a direct code→glyph subtable.
		if ((pid == 1 && eid == 0) || (pid == 3 && eid == 0)) && !seen[so] {
			seen[so] = true
			switch format {
			case 0:
				parseCmapFormat0(b[so:], codeMap)
			case 6:
				parseCmapFormat6(b[so:], codeMap)
			case 4:
				tmp := map[rune]uint16{}
				_ = parseCmapFormat4(b[so:], tmp, &steps)
				for r, g := range tmp {
					codeMap[uint16(r)] = g
				}
			}
		}
	}

	if bestUniPri >= 0 {
		m := make(map[rune]uint16)
		switch bestUniFmt {
		case 4:
			_ = parseCmapFormat4(b[bestUniOff:], m, &steps)
		case 12:
			_ = parseCmapFormat12(b[bestUniOff:], m, &steps)
		}
		if len(m) > 0 {
			f.runeToGlyph = m
		}
	}
	if len(codeMap) > 0 {
		f.codeToGlyph = codeMap
	}
	return nil
}

// cmapStepBudget bounds the codes one cmap table is read for: every
// Unicode scalar value twice over.
const cmapStepBudget = 2 * 0x110000

// parseCmapFormat0 reads a byte-encoding table (256 entries) into m.
func parseCmapFormat0(b []byte, m map[uint16]uint16) {
	if len(b) < 6+256 {
		return
	}
	for c := 0; c < 256; c++ {
		if g := uint16(b[6+c]); g != 0 {
			m[uint16(c)] = g
		}
	}
}

// parseCmapFormat6 reads a trimmed table mapping a contiguous code range into m.
func parseCmapFormat6(b []byte, m map[uint16]uint16) {
	if len(b) < 10 {
		return
	}
	first := binary.BigEndian.Uint16(b[6:8])
	count := int(binary.BigEndian.Uint16(b[8:10]))
	for i := 0; i < count; i++ {
		o := 10 + i*2
		if o+2 > len(b) {
			break
		}
		if g := binary.BigEndian.Uint16(b[o : o+2]); g != 0 {
			m[first+uint16(i)] = g
		}
	}
}

// parseCmapFormat4 handles segmented BMP coverage (Unicode code points <= U+FFFF).
func parseCmapFormat4(b []byte, m map[rune]uint16, steps *int) error {
	if len(b) < 14 {
		return fmt.Errorf("too small")
	}
	segCountX2 := int(binary.BigEndian.Uint16(b[6:8]))
	segCount := segCountX2 / 2
	if segCount == 0 {
		return nil
	}
	// Layout after the 14-byte header:
	//   endCode[segCount] (uint16)
	//   reservedPad uint16
	//   startCode[segCount] uint16
	//   idDelta[segCount] int16
	//   idRangeOffset[segCount] uint16
	//   glyphIdArray[...] uint16 (remainder)
	needed := 14 + 8*segCount + 2
	if len(b) < needed {
		return fmt.Errorf("truncated")
	}
	endOff := 14
	startOff := endOff + 2*segCount + 2 // skip endCode + reservedPad
	deltaOff := startOff + 2*segCount
	rangeOff := deltaOff + 2*segCount

	for i := 0; i < segCount; i++ {
		endCode := binary.BigEndian.Uint16(b[endOff+2*i : endOff+2*i+2])
		startCode := binary.BigEndian.Uint16(b[startOff+2*i : startOff+2*i+2])
		idDelta := int16(binary.BigEndian.Uint16(b[deltaOff+2*i : deltaOff+2*i+2]))
		idRangeOffsetPos := rangeOff + 2*i
		idRangeOffset := binary.BigEndian.Uint16(b[idRangeOffsetPos : idRangeOffsetPos+2])

		for c := uint32(startCode); c <= uint32(endCode); c++ {
			if *steps--; *steps < 0 {
				return fmt.Errorf("too many codes")
			}
			var gid uint16
			if idRangeOffset == 0 {
				gid = uint16(int32(c) + int32(idDelta))
			} else {
				off := int(idRangeOffsetPos) + int(idRangeOffset) + int(c-uint32(startCode))*2
				if off+2 > len(b) {
					continue
				}
				val := binary.BigEndian.Uint16(b[off : off+2])
				if val != 0 {
					gid = uint16(int32(val) + int32(idDelta))
				}
			}
			if gid != 0 && c <= 0x10FFFF {
				m[rune(c)] = gid
			}
		}
	}
	return nil
}

// parseCmapFormat12 handles segmented coverage including supplementary planes.
func parseCmapFormat12(b []byte, m map[rune]uint16, steps *int) error {
	if len(b) < 16 {
		return fmt.Errorf("too small")
	}
	numGroups := binary.BigEndian.Uint32(b[12:16])
	if uint64(len(b)) < 16+uint64(numGroups)*12 {
		return fmt.Errorf("truncated")
	}
	for i := uint32(0); i < numGroups; i++ {
		off := 16 + int(i)*12
		startChar := binary.BigEndian.Uint32(b[off : off+4])
		endChar := binary.BigEndian.Uint32(b[off+4 : off+8])
		startGlyphID := binary.BigEndian.Uint32(b[off+8 : off+12])
		for c := startChar; c <= endChar && c <= 0x10FFFF; c++ {
			gid := startGlyphID + (c - startChar)
			if gid >= 0x10000 {
				break // later codes of the group overflow too
			}
			if *steps--; *steps < 0 {
				return fmt.Errorf("too many codes")
			}
			m[rune(c)] = uint16(gid)
		}
	}
	return nil
}

// glyphID returns the glyph index for r, or 0 (.notdef) if unmapped.
func (f *ttfFont) glyphID(r rune) uint16 {
	return f.runeToGlyph[r]
}

func parseOS2(f *ttfFont, tables map[string]tableRecord) error {
	b := tableSlice(f.data, tables, "OS/2")
	if len(b) < 78 {
		return fmt.Errorf("parse ttf OS/2: too small")
	}
	f.weight = binary.BigEndian.Uint16(b[4:6])
	f.fsType = binary.BigEndian.Uint16(b[8:10])
	fsSelection := binary.BigEndian.Uint16(b[62:64])
	f.flagsItalic = fsSelection&0x01 != 0
	f.flagsBold = fsSelection&0x20 != 0
	// sCapHeight is at offset 88 in OS/2 version 2+. Version 0/1 omits it;
	// fall back to ~70% of ascent (PDF FontDescriptor viewers use this for layout).
	if len(b) >= 90 {
		f.capHeight = int16(binary.BigEndian.Uint16(b[88:90]))
	}
	if f.capHeight == 0 {
		f.capHeight = f.ascent * 7 / 10
	}
	return nil
}

func parsePost(f *ttfFont, tables map[string]tableRecord) error {
	b := tableSlice(f.data, tables, "post")
	if len(b) < 32 {
		return fmt.Errorf("parse ttf post: too small")
	}
	// italicAngle is a Fixed (signed 16.16 fraction) at offset 4.
	raw := int32(binary.BigEndian.Uint32(b[4:8]))
	f.italicAngle = float64(raw) / 65536.0
	// isFixedPitch is a uint32 at offset 12.
	f.isFixedPitch = binary.BigEndian.Uint32(b[12:16]) != 0
	return nil
}

// parseName extracts the PostScript name (nameID 6). Falls back to Full Name
// (nameID 4) with spaces replaced by dashes if nameID 6 is absent.
func parseName(f *ttfFont, tables map[string]tableRecord) error {
	b := tableSlice(f.data, tables, "name")
	if len(b) < 6 {
		return fmt.Errorf("parse ttf name: too small")
	}
	count := int(binary.BigEndian.Uint16(b[2:4]))
	storageOffset := int(binary.BigEndian.Uint16(b[4:6]))
	if len(b) < 6+count*12 {
		return fmt.Errorf("parse ttf name: truncated record array")
	}

	var psName, fullName string
	for i := 0; i < count; i++ {
		rec := b[6+i*12:]
		platformID := binary.BigEndian.Uint16(rec[0:2])
		encodingID := binary.BigEndian.Uint16(rec[2:4])
		nameID := binary.BigEndian.Uint16(rec[6:8])
		length := int(binary.BigEndian.Uint16(rec[8:10]))
		offset := int(binary.BigEndian.Uint16(rec[10:12]))

		// Only the first record of each name is decoded: a crafted table
		// repeats one long record thousands of times.
		switch {
		case nameID == 1 && f.family == "", nameID == 2 && f.subfamily == "",
			nameID == 4 && fullName == "", nameID == 6 && psName == "":
		default:
			continue
		}
		start := storageOffset + offset
		end := start + length
		if end > len(b) {
			continue
		}
		raw := b[start:end]

		var decoded string
		switch {
		case platformID == 3 && encodingID == 1: // Microsoft Unicode BMP (UTF-16BE)
			decoded = decodeUTF16BE(raw)
		case platformID == 0: // Unicode (UTF-16BE)
			decoded = decodeUTF16BE(raw)
		case platformID == 1 && encodingID == 0: // Mac Roman (ASCII-safe subset)
			decoded = string(raw)
		default:
			continue
		}

		if nameID == 6 && psName == "" {
			psName = decoded
		}
		if nameID == 4 && fullName == "" {
			fullName = decoded
		}
		if nameID == 1 && f.family == "" {
			f.family = decoded
		}
		if nameID == 2 && f.subfamily == "" {
			f.subfamily = decoded
		}
	}

	if psName == "" && fullName == "" {
		// Subset fonts embedded in PDFs often strip the name records; the name is
		// cosmetic for rendering (glyphs come from cmap/glyf), so leave it empty.
		// LoadFont — which needs a /BaseFont — rejects nameless fonts itself.
		return nil
	}
	if psName == "" {
		// Fallback: replace spaces with dashes in Full Name.
		psName = strings.ReplaceAll(fullName, " ", "-")
	}
	f.postScriptName = psName
	return nil
}

// decodeUTF16BE decodes a UTF-16BE byte sequence to a Go string.
// Invalid bytes yield U+FFFD.
func decodeUTF16BE(b []byte) string {
	if len(b)%2 != 0 {
		// Trim trailing odd byte.
		b = b[:len(b)-1]
	}
	runes := make([]rune, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u := uint32(b[i])<<8 | uint32(b[i+1])
		// Surrogate pair handling.
		if u >= 0xD800 && u <= 0xDBFF && i+3 < len(b) {
			low := uint32(b[i+2])<<8 | uint32(b[i+3])
			if low >= 0xDC00 && low <= 0xDFFF {
				cp := 0x10000 + ((u - 0xD800) << 10) + (low - 0xDC00)
				runes = append(runes, rune(cp))
				i += 2
				continue
			}
		}
		runes = append(runes, rune(u))
	}
	return string(runes)
}
