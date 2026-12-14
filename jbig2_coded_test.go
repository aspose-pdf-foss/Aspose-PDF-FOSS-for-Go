// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

// The streams of these tests are coded here, by the encoding procedures of
// ITU-T T.88, so that a test says which bitmap it expects and where.

// mqEncoder is the arithmetic encoder of ITU-T T.88 Annex E.2. out starts with
// the byte before the coded data, which the procedure reads and may carry into.
type mqEncoder struct {
	a, c uint32
	ct   int
	out  []byte
}

func newMQEncoder() *mqEncoder { return &mqEncoder{a: 0x8000, ct: 12, out: []byte{0}} }

// bit codes decision d in the context cx[label], kept as the decoder keeps it.
func (e *mqEncoder) bit(cx []byte, label, d int) {
	idx, mps := int(cx[label]>>1), int(cx[label]&1)
	st := mqStates[idx]
	qe := uint32(st.qe)
	e.a -= qe
	if d == mps {
		if e.a&0x8000 != 0 {
			e.c += qe
			return
		}
		if e.a < qe {
			e.a = qe
		} else {
			e.c += qe
		}
		idx = int(st.nmps)
	} else {
		if e.a < qe {
			e.c += qe
		} else {
			e.a = qe
		}
		if st.sw == 1 {
			mps = 1 - mps
		}
		idx = int(st.nlps)
	}
	cx[label] = byte(idx<<1 | mps)
	for {
		e.a <<= 1
		e.c <<= 1
		if e.ct--; e.ct == 0 {
			e.byteOut()
		}
		if e.a&0x8000 != 0 {
			return
		}
	}
}

func (e *mqEncoder) byteOut() {
	last := &e.out[len(e.out)-1]
	if *last != 0xff && e.c >= 0x8000000 {
		*last++
		if *last == 0xff {
			e.c &= 0x7ffffff
		}
	}
	if *last == 0xff {
		e.out = append(e.out, byte(e.c>>20))
		e.c &= 0xfffff
		e.ct = 7
		return
	}
	e.out = append(e.out, byte(e.c>>19))
	e.c &= 0x7ffff
	e.ct = 8
}

// bytes ends the coded data with the marker 0xFF 0xAC and returns it.
func (e *mqEncoder) bytes() []byte {
	top := e.c + e.a
	e.c |= 0xffff
	if e.c >= top {
		e.c -= 0x8000
	}
	e.c <<= uint(e.ct)
	e.byteOut()
	e.c <<= uint(e.ct)
	e.byteOut()
	if e.out[len(e.out)-1] != 0xff {
		e.out = append(e.out, 0xff)
	}
	return append(e.out[1:], 0xac)
}

// integer codes v by the integer encoding procedure of Annex A.2; oob codes the
// out-of-band value instead.
func (e *mqEncoder) integer(c *mqIntCtx, v int, oob bool) {
	prev := 1
	put := func(d int) {
		e.bit(c.cx, prev, d)
		if prev < 256 {
			prev = prev<<1 | d
		} else {
			prev = (prev<<1|d)&511 | 256
		}
	}
	sign := 0
	if v < 0 || oob {
		sign, v = 1, -v
	}
	put(sign)
	ranges := []struct{ prefix, bits, low int }{{1, 2, 0}, {2, 4, 4}, {3, 6, 20}, {4, 8, 84}, {5, 12, 340}, {5, 32, 4436}}
	for i, r := range ranges {
		if i < len(ranges)-1 && v >= ranges[i+1].low {
			continue
		}
		for k := 1; k < r.prefix; k++ {
			put(1)
		}
		if i < len(ranges)-1 {
			put(0)
		} else {
			put(1)
		}
		for k := r.bits - 1; k >= 0; k-- {
			put((v - r.low) >> uint(k) & 1)
		}
		return
	}
}

// id codes a symbol ID of codeLen bits (Annex A.3).
func (e *mqEncoder) id(cx []byte, codeLen, id int) {
	prev := 1
	for k := codeLen - 1; k >= 0; k-- {
		d := id >> uint(k) & 1
		e.bit(cx, prev, d)
		prev = prev<<1 | d
	}
}

// generic codes bm as a generic region without typical prediction (§6.2.5),
// each pixel in the context its template and adaptive pixels give.
func (e *mqEncoder) generic(cx []byte, bm jbig2Bitmap, template int, at []jbig2Point) {
	pixels := append(append([]jbig2Point{}, codingTemplates[template]...), at...)
	for y, row := range bm {
		for x, v := range row {
			label := 0
			for _, p := range jbig2ContextOrder(pixels) {
				bit := 0
				if yy, xx := y+p.y, x+p.x; yy >= 0 && xx >= 0 && xx < len(row) {
					bit = int(bm[yy][xx])
				}
				label = label<<1 | bit
			}
			e.bit(cx, label, int(v))
		}
	}
}

// jbig2ContextOrder is the order the decoder reads a template's pixels in: by
// row, then by column. Any order gives the same coded data as long as the two
// sides agree, since a context is only a label.
func jbig2ContextOrder(pixels []jbig2Point) []jbig2Point {
	out := append([]jbig2Point{}, pixels...)
	for i := 1; i < len(out); i++ {
		for k := i; k > 0 && (out[k].y < out[k-1].y || out[k].y == out[k-1].y && out[k].x < out[k-1].x); k-- {
			out[k], out[k-1] = out[k-1], out[k]
		}
	}
	return out
}

// jbig2Picture reads a bitmap from rows of '#' and '.'.
func jbig2Picture(rows ...string) jbig2Bitmap {
	bm := make(jbig2Bitmap, len(rows))
	for y, r := range rows {
		bm[y] = make([]byte, len(r))
		for x := range r {
			if r[x] == '#' {
				bm[y][x] = 1
			}
		}
	}
	return bm
}

func jbig2Drawn(bm jbig2Bitmap) string {
	var b strings.Builder
	for _, row := range bm {
		for _, v := range row {
			b.WriteByte(".#"[v])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// jbig2Unpacked is the page jbig2Decode returned, as a bitmap again.
func jbig2Unpacked(packed []byte, w, h int) jbig2Bitmap {
	bm := newJBIG2Bitmap(w, h)
	rowBytes := (w + 7) / 8
	for y := range bm {
		for x := range bm[y] {
			bm[y][x] = 1 ^ packed[y*rowBytes+x/8]>>uint(7-x%8)&1
		}
	}
	return bm
}

// jbig2SegmentOf is a segment of an embedded stream, on page 1, naming the
// segments it refers to (each numbered below 256).
func jbig2SegmentOf(number uint32, typ byte, refs []byte, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, number)
	b = append(b, typ, byte(len(refs))<<5)
	b = append(b, refs...)
	b = append(b, 1)
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

func jbig2PageInfo(w, h int) []byte {
	d := make([]byte, 19)
	binary.BigEndian.PutUint32(d[0:], uint32(w))
	binary.BigEndian.PutUint32(d[4:], uint32(h))
	return d
}

// jbig2RegionInfo is the region segment information field: a region of w by h
// at (x, y), combined with the page by OR.
func jbig2RegionInfo(w, h, x, y int) []byte {
	d := make([]byte, 17)
	binary.BigEndian.PutUint32(d[0:], uint32(w))
	binary.BigEndian.PutUint32(d[4:], uint32(h))
	binary.BigEndian.PutUint32(d[8:], uint32(x))
	binary.BigEndian.PutUint32(d[12:], uint32(y))
	return d
}

var jbig2Template0AT = []jbig2Point{{3, -1}, {-3, -1}, {2, -2}, {-2, -2}}

// jbig2SymbolDict is the data of a symbol dictionary segment holding symbols,
// all of one height, arithmetic-coded with template 0 and exported whole.
func jbig2SymbolDict(symbols []jbig2Bitmap) []byte {
	d := []byte{0, 0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe}
	d = binary.BigEndian.AppendUint32(d, uint32(len(symbols)))
	d = binary.BigEndian.AppendUint32(d, uint32(len(symbols)))
	e, ctx := newMQEncoder(), newJBIG2Ctx(1)
	e.integer(ctx.iadh, len(symbols[0]), false)
	width := 0
	for _, s := range symbols {
		e.integer(ctx.iadw, len(s[0])-width, false)
		width = len(s[0])
		e.generic(ctx.gb, s, 0, jbig2Template0AT)
	}
	e.integer(ctx.iadw, 0, true)
	e.integer(ctx.iaex, 0, false)
	e.integer(ctx.iaex, len(symbols), false)
	return append(d, e.bytes()...)
}

// jbig2Placed is a symbol instance of a text region: symbol id with its top
// left corner at (s, t).
type jbig2Placed struct{ id, s, t int }

// jbig2TextRegion is the data of a text region segment of w by h at the page's
// origin, arithmetic-coded in strips one row high. Instances are given strip by
// strip, left to right.
func jbig2TextRegion(w, h int, symbols []jbig2Bitmap, placed []jbig2Placed) []byte {
	d := append(jbig2RegionInfo(w, h, 0, 0), 0, 0x10) // reference corner: top left
	d = binary.BigEndian.AppendUint32(d, uint32(len(placed)))
	codeLen := 0
	for len(symbols) > 1<<uint(codeLen) {
		codeLen++
	}
	e, ctx := newMQEncoder(), newJBIG2Ctx(codeLen)
	e.integer(ctx.iadt, 0, false)
	stripT, firstS := 0, 0
	for i := 0; i < len(placed); {
		p := placed[i]
		e.integer(ctx.iadt, p.t-stripT, false)
		e.integer(ctx.iafs, p.s-firstS, false)
		stripT, firstS = p.t, p.s
		for curS := p.s; ; {
			e.id(ctx.iaid, codeLen, placed[i].id)
			curS += len(symbols[placed[i].id][0]) - 1
			if i++; i == len(placed) || placed[i].t != stripT {
				e.integer(ctx.iads, 0, true)
				break
			}
			e.integer(ctx.iads, placed[i].s-curS, false)
			curS = placed[i].s
		}
	}
	return append(d, e.bytes()...)
}

// A symbol ID takes ceil(log2(symbols)) bits, so a text region over a single
// symbol codes none: reading one there put every later decision of the
// arithmetic decoder out of step, and a page set with one symbol came out blank
// or with its symbols misplaced.
func TestJBIG2TextRegionSymbolIDLength(t *testing.T) {
	all := []jbig2Bitmap{
		jbig2Picture("####", "#..#", "#..#", "####", "#...", "#..."),
		jbig2Picture("#...#", ".#.#.", "..#..", ".#.#.", "#...#", "....."),
		jbig2Picture("..##..", ".#..#.", "#....#", "######", "#....#", "#....#"),
		jbig2Picture("#######", "...#...", "...#...", "...#...", "...#...", "...#..."),
		jbig2Picture("#......#", "##....##", "#.#..#.#", "#..##..#", "#......#", "#......#"),
	}
	const w, h = 40, 24
	for _, n := range []int{1, 2, 3, 5} { // IDs of 0, 1, 2 and 3 bits
		t.Run(fmt.Sprintf("%d symbols", n), func(t *testing.T) {
			symbols := all[:n]
			placed := []jbig2Placed{
				{0, 2, 1}, {(n - 1) % n, 14, 1}, {1 % n, 27, 1},
				{2 % n, 5, 9}, {0, 20, 9},
				{4 % n, 1, 17}, {3 % n, 12, 17}, {1 % n, 22, 17}, {(n - 1) % n, 31, 17},
			}
			want := newJBIG2Bitmap(w, h)
			for _, p := range placed {
				jbig2Blit(want, symbols[p.id], p.s, p.t, 0)
			}
			stream := jbig2SegmentOf(0, 48, nil, jbig2PageInfo(w, h))
			stream = append(stream, jbig2SegmentOf(1, 0, nil, jbig2SymbolDict(symbols))...)
			stream = append(stream, jbig2SegmentOf(2, 6, []byte{1}, jbig2TextRegion(w, h, symbols, placed))...)

			packed, err := jbig2Decode(stream, nil, w, h)
			if err != nil {
				t.Fatal(err)
			}
			if got := jbig2Unpacked(packed, w, h); jbig2Drawn(got) != jbig2Drawn(want) {
				t.Errorf("page:\n%swant:\n%s", jbig2Drawn(got), jbig2Drawn(want))
			}
		})
	}
}

// jbig2Bits packs codes written as strings of 0 and 1 (spaces ignored), padded
// with zero bits to a whole byte.
func jbig2Bits(codes ...string) []byte {
	s := strings.ReplaceAll(strings.Join(codes, ""), " ", "")
	out := make([]byte, (len(s)+7)/8)
	for i := range s {
		if s[i] == '1' {
			out[i/8] |= 0x80 >> uint(i%8)
		}
	}
	return out
}

// jbig2PatternDict is the data of a pattern dictionary segment holding patterns
// of one size, arithmetic-coded with template 0.
func jbig2PatternDict(patterns []jbig2Bitmap) []byte {
	pw, ph := len(patterns[0][0]), len(patterns[0])
	d := []byte{0, byte(pw), byte(ph)}
	d = binary.BigEndian.AppendUint32(d, uint32(len(patterns)-1))
	collective := newJBIG2Bitmap(pw*len(patterns), ph)
	for i, p := range patterns {
		jbig2Blit(collective, p, i*pw, 0, 0)
	}
	e, ctx := newMQEncoder(), newJBIG2Ctx(1)
	e.generic(ctx.gb, collective, 0, []jbig2Point{{-pw, 0}, {-3, -1}, {2, -2}, {-2, -2}})
	return append(d, e.bytes()...)
}

// jbig2Halftone is the data of a halftone region segment of w by h at (x, y):
// a grid of gw by gh cells, each as large as a pattern of pw by ph, its
// grayscale image coded by MMR when mmr is set.
func jbig2Halftone(w, h, x, y, gw, gh, pw int, mmr bool, coded []byte) []byte {
	d := jbig2RegionInfo(w, h, x, y)
	if mmr {
		d = append(d, 1)
	} else {
		d = append(d, 0)
	}
	d = binary.BigEndian.AppendUint32(d, uint32(gw))
	d = binary.BigEndian.AppendUint32(d, uint32(gh))
	d = append(d, 0, 0, 0, 0, 0, 0, 0, 0)               // the grid starts at the region's origin
	d = binary.BigEndian.AppendUint16(d, uint16(pw)<<8) // and runs along x, a pattern apart
	d = append(d, 0, 0)
	return append(d, coded...)
}

// The bitplanes of an MMR-coded halftone follow one another, each ended by an
// EOFB and padded to a whole byte (ITU-T T.88 §6.2.6, Annex C.5). The EOFB was
// left in the data, so every plane after the first was read from the middle of
// it and the cells took the wrong patterns.
func TestJBIG2HalftoneMMRPlanes(t *testing.T) {
	patterns := []jbig2Bitmap{
		jbig2Picture("..", ".."),
		jbig2Picture("#.", ".."),
		jbig2Picture("#.", ".#"),
		jbig2Picture("##", "##"),
	}
	// The cells' values, 4 by 2:  0 0 1 1
	//                             3 3 2 2
	// Gray-coded, the high plane is 0000 / 1111 and the low one 0011 / 0011.
	const eofb = "000000000001 000000000001"
	high := []string{
		"1",                // row 0: white to the end, as the line above
		"001 00110101 011", // row 1: horizontal mode, 0 white, 4 black
	}
	low := []string{
		"000010 1", // row 0: black starts 2 left of the end, runs to the end
		"1 1",      // row 1: as the row above
	}
	want := jbig2Picture(
		"..........",
		"......#.#.",
		"..........",
		"..#####.#.",
		"..####.#.#",
		"..........",
	)
	for name, coded := range map[string][]byte{
		"each plane ended by an EOFB":  append(jbig2Bits(append(high, eofb)...), jbig2Bits(append(low, eofb)...)...),
		"planes padded to a byte only": append(jbig2Bits(high...), jbig2Bits(low...)...),
	} {
		t.Run(name, func(t *testing.T) {
			stream := jbig2SegmentOf(0, 48, nil, jbig2PageInfo(10, 6))
			stream = append(stream, jbig2SegmentOf(1, 16, nil, jbig2PatternDict(patterns))...)
			stream = append(stream, jbig2SegmentOf(2, 22, []byte{1}, jbig2Halftone(8, 4, 2, 1, 4, 2, 2, true, coded))...)
			packed, err := jbig2Decode(stream, nil, 10, 6)
			if err != nil {
				t.Fatal(err)
			}
			if got := jbig2Unpacked(packed, 10, 6); jbig2Drawn(got) != jbig2Drawn(want) {
				t.Errorf("page:\n%swant:\n%s", jbig2Drawn(got), jbig2Drawn(want))
			}
		})
	}
}

// A halftone over a single pattern has no bitplanes (HBPP = ceil(log2(1)) = 0):
// every cell takes that pattern and nothing is read for it. The data here would
// read as a plane of ones, which names a pattern the dictionary does not have.
func TestJBIG2HalftoneOfOnePattern(t *testing.T) {
	pattern := jbig2Picture("#.", ".#")
	want := jbig2Picture(
		"......",
		".#.#.#",
		"..#.#.",
		".#.#.#",
		"..#.#.",
	)
	for name, mmr := range map[string]bool{"arithmetic": false, "MMR": true} {
		t.Run(name, func(t *testing.T) {
			coded := jbig2Bits("001 00110101 10", "1 1") // 3 black, twice
			if !mmr {
				e, ctx := newMQEncoder(), newJBIG2Ctx(1)
				e.generic(ctx.gb, jbig2Picture("###", "###"), 0, jbig2Template0AT)
				coded = e.bytes()
			}
			stream := jbig2SegmentOf(0, 48, nil, jbig2PageInfo(6, 5))
			stream = append(stream, jbig2SegmentOf(1, 16, nil, jbig2PatternDict([]jbig2Bitmap{pattern}))...)
			stream = append(stream, jbig2SegmentOf(2, 22, []byte{1}, jbig2Halftone(5, 4, 1, 1, 3, 2, 2, mmr, coded))...)
			packed, err := jbig2Decode(stream, nil, 6, 5)
			if err != nil {
				t.Fatal(err)
			}
			if got := jbig2Unpacked(packed, 6, 5); jbig2Drawn(got) != jbig2Drawn(want) {
				t.Errorf("page:\n%swant:\n%s", jbig2Drawn(got), jbig2Drawn(want))
			}
		})
	}
}

// The encoder above against the decoder: what one codes the other reads back,
// for integers across every range of the procedure and for a bitmap.
func TestJBIG2TestEncoderRoundTrip(t *testing.T) {
	values := []int{0, 1, -1, 3, 4, -19, 20, 83, -84, 339, 340, 4435, 4436, -70000, 2}
	bm := jbig2Picture("#..#.##.#...", ".##.#..#.###", "###...##..#.", "#.#.#.#.#.#.", "............", "############")
	e, ctx := newMQEncoder(), newJBIG2Ctx(3)
	for i, v := range values {
		e.integer(ctx.iadt, v, false)
		if i%4 == 3 {
			e.integer(ctx.iadt, 0, true)
		}
		e.id(ctx.iaid, 3, i%8)
	}
	e.generic(ctx.gb, bm, 0, jbig2Template0AT)
	coded := e.bytes()
	if !bytes.HasSuffix(coded, []byte{0xff, 0xac}) {
		t.Errorf("coded data ends % x, want the marker ff ac", coded[len(coded)-2:])
	}

	d, ctx := newMQDecoder(coded, 0, len(coded)), newJBIG2Ctx(3)
	for i, v := range values {
		if got, oob := d.decodeInt(ctx.iadt); got != v || oob {
			t.Fatalf("integer %d: read %d (out of band: %v), want %d", i, got, oob, v)
		}
		if i%4 == 3 {
			if _, oob := d.decodeInt(ctx.iadt); !oob {
				t.Fatalf("after integer %d: want the out-of-band value", i)
			}
		}
		if got := d.decodeIAID(ctx.iaid, 3); got != i%8 {
			t.Fatalf("ID %d: read %d", i, got)
		}
	}
	got := decodeGenericBitmap(nil, len(bm[0]), len(bm), 0, false, nil, jbig2Template0AT, d, ctx.gb)
	if jbig2Drawn(got) != jbig2Drawn(bm) {
		t.Errorf("bitmap:\n%swant:\n%s", jbig2Drawn(got), jbig2Drawn(bm))
	}
}
