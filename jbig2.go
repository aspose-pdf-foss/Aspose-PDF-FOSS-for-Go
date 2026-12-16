// SPDX-License-Identifier: MIT

package asposepdf

import (
	"encoding/binary"
	"fmt"
)

// JBIG2 (ITU-T T.88) bilevel image decoding for the PDF /JBIG2Decode filter.
// It reads the embedded-organization segment stream: page info, generic
// regions, symbol dictionaries and text regions on the arithmetic (MQ) coding
// path — the combination scanned-document PDFs almost always use — and, in
// the other jbig2_*.go files, their Huffman-coded variants, MMR coding, pattern
// dictionaries with halftone regions, and refinement regions.
//
// jbig2Decode parses globals (from /DecodeParms /JBIG2Globals, may be nil) plus
// the image stream, composes the page bitmap at width×height, and returns it
// packed 1 bit per pixel, MSB-first, rows byte-aligned, with 0 = black so the
// result feeds a 1-bpc DeviceGray image directly (JBIG2 foreground is inverted).

type jbig2Segment struct {
	number uint32
	typ    int
	refs   []uint32
	page   uint32
	data   []byte
}

// jbig2State carries decoding state across segments in stream order.
type jbig2State struct {
	page      jbig2Bitmap
	pageW     int
	pageH     int
	pageDef   int
	pageCombo int
	symbols   map[uint32][]jbig2Bitmap // exported symbols keyed by segment number
	patterns  map[uint32][]jbig2Bitmap // pattern dictionaries keyed by segment number
	tables    map[uint32]*huffTable    // custom Huffman tables (type-53 segments)

	// globals is the state the image's globals stream left, read and never
	// changed: the images naming one globals stream share it.
	globals *jbig2State

	// work is what decoding the stream may still take (jbig2_work.go), and
	// over tells, of the state a globals stream left, that it took more.
	work *codecWork
	over bool
}

func newJBIG2State() *jbig2State {
	return &jbig2State{
		symbols:  map[uint32][]jbig2Bitmap{},
		patterns: map[uint32][]jbig2Bitmap{},
		tables:   map[uint32]*huffTable{},
	}
}

// symbolsOf, patternsOf and tableOf find what a segment exported, among the
// image's own segments first and then among its globals.
func (st *jbig2State) symbolsOf(seg uint32) ([]jbig2Bitmap, bool) {
	if v, ok := st.symbols[seg]; ok || st.globals == nil {
		return v, ok
	}
	return st.globals.symbolsOf(seg)
}

func (st *jbig2State) patternsOf(seg uint32) ([]jbig2Bitmap, bool) {
	if v, ok := st.patterns[seg]; ok || st.globals == nil {
		return v, ok
	}
	return st.globals.patternsOf(seg)
}

func (st *jbig2State) tableOf(seg uint32) (*huffTable, bool) {
	if v, ok := st.tables[seg]; ok || st.globals == nil {
		return v, ok
	}
	return st.globals.tableOf(seg)
}

// jbig2GlobalsState processes the segments of a globals stream, within wk, and
// returns the state they leave, nil when there are none or they cannot be
// read. A state that took more than wk is marked over, and an image naming it
// is not decoded.
func jbig2GlobalsState(globals []byte, wk *codecWork) *jbig2State {
	if len(globals) == 0 {
		return nil
	}
	segs, err := jbig2ParseSegments(globals)
	if err != nil {
		return nil
	}
	st := newJBIG2State()
	st.work = wk
	for _, s := range segs {
		if wk.spent() {
			break
		}
		st.process(s)
	}
	st.work, st.over = nil, wk.spent()
	return st
}

// cost is what keeping the state takes, in bytes, roughly.
func (st *jbig2State) cost() int {
	if st == nil {
		return 0
	}
	bitmaps := func(m map[uint32][]jbig2Bitmap) (n int) {
		for _, list := range m {
			n += 64
			for _, b := range list {
				n += 24 + b.cost()
			}
		}
		return n
	}
	tables := 0
	for _, t := range st.tables {
		tables += 1024 + jbig2LineCost*len(t.lines)
	}
	return bitmaps(st.symbols) + bitmaps(st.patterns) + tables + st.page.cost()
}

func (b jbig2Bitmap) cost() int {
	if len(b) == 0 {
		return 0
	}
	return len(b) * (24 + len(b[0]))
}

// jbig2Decode decodes an image stream over the state its globals left (nil
// for none), which it does not change, within what an image of its size may
// take.
func jbig2Decode(stream []byte, globals *jbig2State, width, height int) ([]byte, error) {
	return jbig2DecodeWithin(&codecWork{left: jbig2WorkLimit(width, height)}, stream, globals, width, height)
}

// jbig2DecodeWithin is jbig2Decode within wk. A stream that takes more is not
// decoded: the page as far as it got is not the image.
func jbig2DecodeWithin(wk *codecWork, stream []byte, globals *jbig2State, width, height int) ([]byte, error) {
	if globals != nil && globals.over {
		return nil, errDecodedTooLarge
	}
	segs, err := jbig2ParseSegments(stream)
	if err != nil {
		return nil, err
	}
	st := newJBIG2State()
	st.work = wk
	if g := globals; g != nil {
		st.globals = g
		st.pageW, st.pageH, st.pageDef, st.pageCombo = g.pageW, g.pageH, g.pageDef, g.pageCombo
		if len(g.page) > 0 { // globals that draw: a page of the image's own
			st.page = wk.bitmap(len(g.page[0]), len(g.page))
			for i := range st.page {
				copy(st.page[i], g.page[i])
			}
		}
	}
	for _, s := range segs {
		if wk.spent() {
			break
		}
		st.process(s)
	}

	if st.page == nil {
		// No page-info segment produced a bitmap; fall back to the PDF size.
		st.ensurePage(width, height)
	}
	if wk.spent() {
		return nil, wk.err()
	}
	return jbig2Pack(st.page, width, height), nil
}

// jbig2DecodeImage decodes a /JBIG2Decode image, mask or stencil stream to
// width x height. The globals stream it names is processed once in a call
// that reads content, however many images name it (call_work.go): it was
// parsed and processed again for every one of them.
func jbig2DecodeImage(objects map[int]*pdfObject, stream *pdfStream, width, height int) ([]byte, error) {
	var globals *jbig2State
	if g := jbig2GlobalsStream(objects, stream.Dict); g != nil {
		var ok bool
		globals, ok = madeOnce(g, "jbig2globals", func() (*jbig2State, int, int) {
			data := decodedStreamData(g)
			wk := codecWorkFor(g, jbig2GlobalsLimit(len(data)))
			st := jbig2GlobalsState(data, wk)
			wk.settle(g)
			return st, st.cost(), st.cost() + len(data)
		})
		if !ok {
			return nil, errRepeatedWork
		}
	}
	wk := codecWorkFor(stream, jbig2WorkLimit(width, height))
	out, err := jbig2DecodeWithin(wk, stream.Data, globals, width, height)
	wk.settle(stream)
	if notDecodedForLimit(err) {
		stream.lazy.notRead(stream) // its globals may be what took too much
	}
	return out, err
}

// jbig2GlobalsStream resolves the optional /JBIG2Globals stream referenced from an
// image's /DecodeParms (a dict, an indirect ref, or an array of them), nil when
// absent.
func jbig2GlobalsStream(objects map[int]*pdfObject, dict pdfDict) *pdfStream {
	var dps []pdfValue
	switch v := resolveRef(objects, dict["/DecodeParms"]).(type) {
	case pdfDict:
		dps = []pdfValue{v}
	case pdfArray:
		dps = v
	default:
		return nil
	}
	for _, dpv := range dps {
		dp, ok := resolveRef(objects, dpv).(pdfDict)
		if !ok {
			continue
		}
		if g, ok := resolveRef(objects, dp["/JBIG2Globals"]).(*pdfStream); ok {
			return g
		}
	}
	return nil
}

// jbig2ParseSegments reads the embedded-organization segment headers (ITU-T T.88
// §7.2) and slices out each segment's data.
func jbig2ParseSegments(data []byte) ([]jbig2Segment, error) {
	var segs []jbig2Segment
	p := 0
	for p+11 <= len(data) {
		segNum := binary.BigEndian.Uint32(data[p:])
		p += 4
		flags := data[p]
		p++
		typ := int(flags & 0x3f)
		pageAssoc4 := flags&0x40 != 0

		if p >= len(data) {
			break
		}
		rtFlags := data[p]
		var refCount int
		if rtFlags>>5 == 7 {
			if p+4 > len(data) {
				break
			}
			refCount = int(binary.BigEndian.Uint32(data[p:]) & 0x1fffffff)
			p += 4
			p += (refCount + 8) / 8 // retention flag bytes
			// The count is the header's and each segment named takes a byte
			// at least: the list was allocated for the count first, 2 GB for
			// the largest, and found short afterwards.
			if p > len(data) || refCount > len(data)-p {
				return segs, fmt.Errorf("jbig2: truncated referred-to segment list")
			}
		} else {
			refCount = int(rtFlags >> 5)
			p++
		}

		var refSize int
		switch {
		case segNum <= 256:
			refSize = 1
		case segNum <= 65536:
			refSize = 2
		default:
			refSize = 4
		}
		refs := make([]uint32, 0, refCount)
		for i := 0; i < refCount; i++ {
			if p+refSize > len(data) {
				return segs, fmt.Errorf("jbig2: truncated referred-to segment list")
			}
			var r uint32
			switch refSize {
			case 1:
				r = uint32(data[p])
			case 2:
				r = uint32(binary.BigEndian.Uint16(data[p:]))
			default:
				r = binary.BigEndian.Uint32(data[p:])
			}
			refs = append(refs, r)
			p += refSize
		}

		var page uint32
		if pageAssoc4 {
			if p+4 > len(data) {
				break
			}
			page = binary.BigEndian.Uint32(data[p:])
			p += 4
		} else {
			if p >= len(data) {
				break
			}
			page = uint32(data[p])
			p++
		}

		if p+4 > len(data) {
			break
		}
		dataLen := binary.BigEndian.Uint32(data[p:])
		p += 4
		if dataLen == 0xffffffff {
			// Unknown-length segment (T.88 §7.2.7): only valid for an immediate
			// generic region. The coded data ends with a terminator (0xFF 0xAC for
			// arithmetic, 0x00 0x00 for MMR) followed by the 4-byte row count,
			// which in practice equals the declared region height — so scan for
			// terminator+height (same approach as pdf.js) to find the segment end.
			if typ != 38 && typ != 36 && typ != 39 {
				return segs, fmt.Errorf("jbig2: unknown-length segment of type %d", typ)
			}
			if p+18 > len(data) {
				return segs, fmt.Errorf("jbig2: truncated unknown-length segment")
			}
			height := binary.BigEndian.Uint32(data[p+4:])
			mmr := data[p+17]&1 != 0
			var pattern [6]byte
			if !mmr {
				pattern[0], pattern[1] = 0xff, 0xac
			}
			binary.BigEndian.PutUint32(pattern[2:], height)
			found := -1
			for i := p; i+6 <= len(data); i++ {
				if data[i] == pattern[0] && data[i+1] == pattern[1] &&
					data[i+2] == pattern[2] && data[i+3] == pattern[3] &&
					data[i+4] == pattern[4] && data[i+5] == pattern[5] {
					found = i
					break
				}
			}
			if found < 0 {
				return segs, fmt.Errorf("jbig2: unknown-length segment end not found")
			}
			dataLen = uint32(found + 6 - p)
		}
		// Compared as it is: as an int a length past 2^31 is negative where
		// an int has 32 bits, and passed for one that fits.
		if dataLen > uint32(len(data)-p) {
			dataLen = uint32(len(data) - p) // tolerate a short final segment
		}
		segs = append(segs, jbig2Segment{
			number: segNum, typ: typ, refs: refs, page: page,
			data: data[p : p+int(dataLen)],
		})
		p += int(dataLen)
	}
	return segs, nil
}

func (st *jbig2State) ensurePage(w, h int) {
	if st.page != nil {
		return
	}
	st.pageW, st.pageH = w, h
	st.page = st.work.bitmap(w, h)
	if st.pageDef != 0 {
		for i := range st.page {
			for j := range st.page[i] {
				st.page[i][j] = 1
			}
		}
	}
}

func (st *jbig2State) process(s jbig2Segment) {
	switch s.typ {
	case 48: // page info
		st.handlePageInfo(s)
	case 53: // custom Huffman table
		st.handleTableSegment(s)
	case 0: // symbol dictionary
		st.handleSymbolDict(s)
	case 4, 6, 7: // text region (intermediate/immediate/immediate lossless)
		st.handleTextRegion(s)
	case 16: // pattern dictionary
		st.handlePatternDict(s)
	case 20, 22, 23: // halftone region
		st.handleHalftoneRegion(s)
	case 36, 38, 39: // generic region
		st.handleGenericRegion(s)
	case 40, 42, 43: // generic refinement region
		st.handleRefinementRegion(s)
	default:
		// page end / end of stripe / extension: ignore.
	}
}

// gatherCustomTables collects the custom Huffman tables (type-53) referred to by
// a segment, in reference order, for selectors flagged "custom".
func (st *jbig2State) gatherCustomTables(refs []uint32) *customTables {
	c := &customTables{}
	for _, r := range refs {
		if t, ok := st.tableOf(r); ok {
			c.tables = append(c.tables, t)
		}
	}
	return c
}

func (st *jbig2State) handlePageInfo(s jbig2Segment) {
	d := s.data
	if len(d) < 17 {
		return
	}
	w := int(binary.BigEndian.Uint32(d[0:]))
	h := int(binary.BigEndian.Uint32(d[4:]))
	flags := d[16]
	st.pageDef = int(flags>>2) & 1
	st.pageCombo = int(flags>>3) & 3
	if h <= 0 || h == int(int32(-1)) || uint32(h) == 0xffffffff {
		h = 0 // unknown height; grown lazily during compositing
	}
	st.pageW = w
	st.pageH = h
	if w > 0 && h > 0 && w < 1<<20 && h < 1<<20 {
		st.page = st.work.bitmap(w, h)
		if st.pageDef != 0 {
			for i := range st.page {
				for j := range st.page[i] {
					st.page[i][j] = 1
				}
			}
		}
	}
}

// gatherInputSymbols collects the exported symbols of all referred-to symbol
// dictionaries, in reference order.
func (st *jbig2State) gatherInputSymbols(refs []uint32) []jbig2Bitmap {
	var in []jbig2Bitmap
	for _, r := range refs {
		// A segment may name a dictionary any number of times, and each
		// naming adds its symbols to the list.
		if syms, ok := st.symbolsOf(r); ok && st.work.take(jbig2RowCost*len(syms)) {
			in = append(in, syms...)
		}
	}
	return in
}

func (st *jbig2State) handleSymbolDict(s jbig2Segment) {
	d := s.data
	if len(d) < 2 {
		return
	}
	flags := binary.BigEndian.Uint16(d[0:])
	p := 2
	sdhuff := flags & 1
	sdrefagg := (flags >> 1) & 1
	template := int(flags>>10) & 3
	rTemplate := int(flags>>12) & 1

	// SDAT adaptive template pixels (only present for the arithmetic path).
	var at []jbig2Point
	if sdhuff == 0 {
		nAT := 4
		if template != 0 {
			nAT = 1
		}
		for i := 0; i < nAT; i++ {
			if p+2 > len(d) {
				return
			}
			at = append(at, jbig2Point{x: int(int8(d[p])), y: int(int8(d[p+1]))})
			p += 2
		}
	}
	// SDRAT refinement adaptive pixels (only when refinement is on and template 0).
	var rat []jbig2Point
	if sdrefagg == 1 && rTemplate == 0 {
		for i := 0; i < 2; i++ {
			if p+2 > len(d) {
				return
			}
			rat = append(rat, jbig2Point{x: int(int8(d[p])), y: int(int8(d[p+1]))})
			p += 2
		}
	}
	if p+8 > len(d) {
		return
	}
	numEx := int(binary.BigEndian.Uint32(d[p:]))
	numNew := int(binary.BigEndian.Uint32(d[p+4:]))
	p += 8
	if numNew < 0 || numNew > 1<<20 {
		return
	}

	input := st.gatherInputSymbols(s.refs)

	if sdhuff == 1 {
		if sdrefagg == 1 {
			return // Huffman + refinement/aggregate: rare; not yet supported.
		}
		custom := st.gatherCustomTables(s.refs)
		dhTable := pickTable(int(flags>>2)&3, map[int]int{0: 4, 1: 5}, custom)
		dwTable := pickTable(int(flags>>4)&3, map[int]int{0: 2, 1: 3}, custom)
		bmTable := pickTable(int(flags>>6)&1, map[int]int{0: 1}, custom)
		r := newJBIG2Reader(d, p)
		st.symbols[s.number] = decodeHuffSymbolDict(st.work, r, dhTable, dwTable, bmTable, jbig2StdTables[1], input, numNew, numEx)
		return
	}

	symCodeLen := jbig2Log2(len(input) + numNew)
	// The contexts of the symbol IDs are sized by the count of new symbols
	// the segment gives, 4 MB for the most, whatever it goes on to hold.
	if !st.work.take(2 << uint(symCodeLen)) {
		return
	}
	ctx := newJBIG2Ctx(symCodeLen)
	dec := newMQDecoder(d, p, len(d))
	exported := dec.decodeSymbolDict(st.work, ctx, symbolDictParams{
		template: template, at: at, refagg: sdrefagg == 1, rTemplate: rTemplate,
		rat: rat, symCodeLen: symCodeLen, numNew: numNew, numEx: numEx,
	}, input)
	st.symbols[s.number] = exported
}

func (st *jbig2State) handleTextRegion(s jbig2Segment) {
	d := s.data
	if len(d) < 17+2 {
		return
	}
	rw := int(binary.BigEndian.Uint32(d[0:]))
	rh := int(binary.BigEndian.Uint32(d[4:]))
	rx := int(binary.BigEndian.Uint32(d[8:]))
	ry := int(binary.BigEndian.Uint32(d[12:]))
	regionCombo := int(d[16]) & 7
	p := 17

	flags := binary.BigEndian.Uint16(d[p:])
	p += 2
	sbhuff := flags & 1
	sbrefine := (flags >> 1) & 1
	logStrips := int(flags>>2) & 3
	refCorner := int(flags>>4) & 3
	transposed := (flags>>6)&1 == 1
	combOp := int(flags>>7) & 3
	defPixel := int(flags>>9) & 1
	dsOffset := int(flags>>10) & 0x1f
	if dsOffset > 15 {
		dsOffset -= 32 // signed 5-bit
	}
	rTemplate := int(flags>>15) & 1

	var huffFlags uint16
	if sbhuff == 1 {
		if p+2 > len(d) {
			return
		}
		huffFlags = binary.BigEndian.Uint16(d[p:])
		p += 2
	}
	var rat []jbig2Point
	if sbrefine == 1 && rTemplate == 0 {
		for i := 0; i < 2; i++ {
			if p+2 > len(d) {
				return
			}
			rat = append(rat, jbig2Point{x: int(int8(d[p])), y: int(int8(d[p+1]))})
			p += 2
		}
	}
	if p+4 > len(d) {
		return
	}
	numInstances := int(binary.BigEndian.Uint32(d[p:]))
	p += 4
	if numInstances < 0 || numInstances > 1<<24 {
		return
	}

	symbols := st.gatherInputSymbols(s.refs)

	if sbhuff == 1 {
		custom := st.gatherCustomTables(s.refs)
		fsTable := pickTable(int(huffFlags)&3, map[int]int{0: 6, 1: 7}, custom)
		dsTable := pickTable(int(huffFlags>>2)&3, map[int]int{0: 8, 1: 9, 2: 10}, custom)
		dtTable := pickTable(int(huffFlags>>4)&3, map[int]int{0: 11, 1: 12, 2: 13}, custom)
		if sbrefine == 1 {
			return // Huffman + refinement text regions: rare; not yet supported.
		}
		r := newJBIG2Reader(d, p)
		symIDTable := buildSymbolIDTable(st.work, r, len(symbols))
		region := decodeHuffTextRegion(st.work, r, symbols, huffTextParams{
			width: rw, height: rh, numInstances: numInstances,
			logStrips: logStrips, refCorner: refCorner, transposed: transposed,
			combOp: combOp, dsOffset: dsOffset, defPixel: defPixel,
			symIDTable: symIDTable, fsTable: fsTable, dsTable: dsTable, dtTable: dtTable,
		})
		st.composite(region, rx, ry, regionCombo)
		return
	}

	symCodeLen := jbig2Log2(len(symbols))
	ctx := newJBIG2Ctx(symCodeLen)
	dec := newMQDecoder(d, p, len(d))
	region := dec.decodeTextRegion(st.work, ctx, symbols, textRegionParams{
		width: rw, height: rh, numInstances: numInstances, symCodeLen: symCodeLen,
		logStrips: logStrips, refCorner: refCorner, transposed: transposed,
		combOp: combOp, dsOffset: dsOffset, defPixel: defPixel,
		refine: sbrefine == 1, rTemplate: rTemplate, rat: rat,
	})
	st.composite(region, rx, ry, regionCombo)
}

func (st *jbig2State) handleGenericRegion(s jbig2Segment) {
	d := s.data
	if len(d) < 17+1 {
		return
	}
	rw := int(binary.BigEndian.Uint32(d[0:]))
	rh := int(binary.BigEndian.Uint32(d[4:]))
	rx := int(binary.BigEndian.Uint32(d[8:]))
	ry := int(binary.BigEndian.Uint32(d[12:]))
	regionCombo := int(d[16]) & 7
	p := 17

	gflags := d[p]
	p++
	mmr := gflags & 1
	template := int(gflags>>1) & 3
	tpgdon := (gflags>>3)&1 == 1
	var at []jbig2Point
	if mmr == 0 {
		nAT := 4
		if template != 0 {
			nAT = 1
		}
		for i := 0; i < nAT; i++ {
			if p+2 > len(d) {
				return
			}
			at = append(at, jbig2Point{x: int(int8(d[p])), y: int(int8(d[p+1]))})
			p += 2
		}
	}
	if rw <= 0 || rh <= 0 || rw > 1<<20 || rh > 1<<20 {
		return
	}
	var region jbig2Bitmap
	if mmr == 1 {
		region = jbig2MMRDecode(st.work, d[p:], rw, rh)
	} else {
		ctx := newJBIG2Ctx(1)
		dec := newMQDecoder(d, p, len(d))
		region = decodeGenericBitmap(st.work, rw, rh, template, tpgdon, nil, at, dec, ctx.gb)
	}
	st.composite(region, rx, ry, regionCombo)
}

// handleTableSegment decodes a custom Huffman table segment (ITU-T T.88 §7.4.13 /
// Annex B.2) into a huffTable keyed by segment number.
func (st *jbig2State) handleTableSegment(s jbig2Segment) {
	d := s.data
	if len(d) < 9 {
		return
	}
	flags := d[0]
	oob := flags&1 != 0
	htps := int((flags>>1)&7) + 1 // prefix-size bits
	htrs := int((flags>>4)&7) + 1 // range-size bits
	low := int(int32(binary.BigEndian.Uint32(d[1:])))
	high := int(int32(binary.BigEndian.Uint32(d[5:])))
	r := newJBIG2Reader(d, 9)

	var lines []huffLine
	cur := low
	for cur < high && st.work.take(jbig2LineCost) {
		prefLen := r.readBits(htps)
		rangeLen := r.readBits(htrs)
		lines = append(lines, huffLine{prefLen: prefLen, rangeLen: rangeLen, rangeLow: cur})
		cur += 1 << uint(rangeLen)
		if len(lines) > 1<<16 {
			return
		}
	}
	// Lower and upper range lines.
	lowerLen := r.readBits(htps)
	lines = append(lines, huffLine{prefLen: lowerLen, rangeLen: 32, rangeLow: low - 1, isLower: true})
	upperLen := r.readBits(htps)
	lines = append(lines, huffLine{prefLen: upperLen, rangeLen: 32, rangeLow: high})
	if oob {
		oobLen := r.readBits(htps)
		lines = append(lines, huffLine{prefLen: oobLen, isOOB: true})
	}
	if st.work.spent() {
		return
	}
	st.tables[s.number] = newHuffTable(lines)
}

// handleRefinementRegion decodes a standalone generic refinement region (ITU-T
// T.88 §7.4.7) that refines the page content already under its rectangle.
func (st *jbig2State) handleRefinementRegion(s jbig2Segment) {
	d := s.data
	if len(d) < 18 {
		return
	}
	rw := int(binary.BigEndian.Uint32(d[0:]))
	rh := int(binary.BigEndian.Uint32(d[4:]))
	rx := int(binary.BigEndian.Uint32(d[8:]))
	ry := int(binary.BigEndian.Uint32(d[12:]))
	p := 17
	gflags := d[p]
	p++
	rTemplate := int(gflags & 1)
	var rat []jbig2Point
	if rTemplate == 0 {
		for i := 0; i < 2; i++ {
			if p+2 > len(d) {
				return
			}
			rat = append(rat, jbig2Point{x: int(int8(d[p])), y: int(int8(d[p+1]))})
			p += 2
		}
	}
	if rw <= 0 || rh <= 0 || rw > 1<<20 || rh > 1<<20 {
		return
	}
	// Reference is the current page content under the region rectangle.
	ref := st.work.bitmap(rw, rh)
	for y := 0; y < rh && y < len(ref); y++ {
		py := ry + y
		if py < 0 || py >= len(st.page) {
			continue
		}
		for x := 0; x < rw; x++ {
			px := rx + x
			if px >= 0 && px < len(st.page[py]) {
				ref[y][x] = st.page[py][px]
			}
		}
	}
	ctx := newJBIG2Ctx(1)
	dec := newMQDecoder(d, p, len(d))
	region := decodeRefinement(st.work, rw, rh, rTemplate, ref, 0, 0, rat, dec, ctx.gr)
	st.composite(region, rx, ry, 4) // replace
}

// composite draws a region bitmap onto the page at (x,y), growing the page if its
// height was left unknown by the page-info segment.
func (st *jbig2State) composite(region jbig2Bitmap, x, y, op int) {
	if len(region) == 0 {
		return
	}
	needH := y + len(region)
	if st.page == nil {
		st.pageH = needH
		st.ensurePage(st.pageW, st.pageH)
	} else if needH > len(st.page) && st.pageFits(needH) {
		rows := st.work.bitmap(st.pageW, needH-len(st.page))
		st.page = append(st.page, rows...)
		st.pageH = len(st.page)
	}
	st.work.blit(st.page, region, x, y, op)
}

// pageFits reports whether the page may grow to rows rows: it stays a bitmap
// that could have been made whole. Where a region is put is the file's, and
// the page grew down to it a row at a time, each of the width the page
// information gives: 4 GB a row for the widest, and three million rows for a
// region of one pixel placed that far down.
func (st *jbig2State) pageFits(rows int) bool {
	return st.pageW > 0 && st.pageW <= 1<<16 && rows <= 1<<16 && !imageTooLarge(st.pageW, rows) &&
		(len(st.page) == 0 || len(st.page[0]) == st.pageW)
}

// jbig2Pack converts the bilevel page bitmap to packed 1-bpp rows (MSB-first),
// cropped/padded to width×height, inverting JBIG2 foreground (1=black) to the
// DeviceGray convention (sample 0 = black).
func jbig2Pack(page jbig2Bitmap, width, height int) []byte {
	if width <= 0 {
		width = 0
		if len(page) > 0 {
			width = len(page[0])
		}
	}
	if height <= 0 {
		height = len(page)
	}
	rowBytes := (width + 7) / 8
	out := make([]byte, rowBytes*height)
	for y := 0; y < height; y++ {
		var row []byte
		if y < len(page) {
			row = page[y]
		}
		for x := 0; x < width; x++ {
			fg := byte(0)
			if x < len(row) {
				fg = row[x]
			}
			if fg == 0 { // background → white → sample bit 1
				out[y*rowBytes+x/8] |= 0x80 >> uint(x%8)
			}
		}
	}
	return out
}
