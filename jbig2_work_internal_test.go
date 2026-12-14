// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"testing"
)

// What a JBIG2 stream takes to decode is bounded (jbig2_work.go). The streams
// here are a hundred bytes or so and asked for gigabytes, for minutes, or for
// a pixel outside a bitmap; each says what it took before.

// jbig2Allocated is the memory fn allocated, in bytes.
func jbig2Allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// jbig2GenericAT is the data of a generic region segment of w by h at (x, y),
// arithmetic-coded with template 0 and the adaptive pixels at, combined with
// the page by OR.
func jbig2GenericAT(w, h, x, y int, at []jbig2Point, coded []byte) []byte {
	d := append(jbig2RegionInfo(w, h, x, y), 0)
	for _, p := range at {
		d = append(d, byte(int8(p.x)), byte(int8(p.y)))
	}
	return append(d, coded...)
}

func jbig2Generic(w, h, x, y int, coded []byte) []byte {
	return jbig2GenericAT(w, h, x, y, jbig2Template0AT, coded)
}

// jbig2Coded is bm coded as a generic region with template 0.
func jbig2Coded(bm jbig2Bitmap) []byte {
	e, ctx := newMQEncoder(), newJBIG2Ctx(1)
	e.generic(ctx.gb, bm, 0, jbig2Template0AT)
	return e.bytes()
}

// jbig2WhiteSymbols is the data of a symbol dictionary of n symbols, each
// side by side pixels of white, which code to next to nothing.
func jbig2WhiteSymbols(n, side int) []byte {
	d := []byte{0, 0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe}
	d = binary.BigEndian.AppendUint32(d, uint32(n))
	d = binary.BigEndian.AppendUint32(d, uint32(n))
	e, ctx := newMQEncoder(), newJBIG2Ctx(1)
	e.integer(ctx.iadh, side, false)
	for i := 0; i < n; i++ {
		if i == 0 {
			e.integer(ctx.iadw, side, false)
		} else {
			e.integer(ctx.iadw, 0, false)
		}
		for k := 0; k < side*side; k++ {
			e.bit(ctx.gb, 0, 0)
		}
	}
	e.integer(ctx.iadw, 0, true)
	e.integer(ctx.iaex, 0, false)
	e.integer(ctx.iaex, n, false)
	return append(d, e.bytes()...)
}

// jbig2WideSymbols is the data of a symbol dictionary of n symbols 70,000
// wide: no bitmap is, so nothing is made for one but its place in the list.
func jbig2WideSymbols(n int) []byte {
	d := []byte{0, 0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe}
	d = binary.BigEndian.AppendUint32(d, uint32(n))
	d = binary.BigEndian.AppendUint32(d, uint32(n))
	e, ctx := newMQEncoder(), newJBIG2Ctx(1)
	e.integer(ctx.iadh, 1, false)
	e.integer(ctx.iadw, 70000, false)
	for i := 1; i < n; i++ {
		e.integer(ctx.iadw, 0, false)
	}
	return append(d, e.bytes()...)
}

// jbig2EmptyClasses is the data of a symbol dictionary asking for a symbol
// and holding n height classes with none.
func jbig2EmptyClasses(n int) []byte {
	d := []byte{0, 0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe}
	d = binary.BigEndian.AppendUint32(d, 1)
	d = binary.BigEndian.AppendUint32(d, 1)
	e, ctx := newMQEncoder(), newJBIG2Ctx(1)
	e.integer(ctx.iadh, 1, false)
	for i := 0; i < n; i++ {
		e.integer(ctx.iadw, 0, true)
		e.integer(ctx.iadh, 0, false)
	}
	return append(d, e.bytes()...)
}

// jbig2AggregateSymbols is the data of a symbol dictionary of n symbols of
// one pixel, each made by a text region of two instances of the first symbol
// (SDREFAGG, REFAGGNINST 2): for each, the symbols there are so far are
// listed anew.
func jbig2AggregateSymbols(n int) []byte {
	d := []byte{0, 2, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe, 0xff, 0xff, 0xff, 0xff}
	d = binary.BigEndian.AppendUint32(d, uint32(n))
	d = binary.BigEndian.AppendUint32(d, uint32(n))
	codeLen := jbig2Log2(n)
	e, ctx := newMQEncoder(), newJBIG2Ctx(codeLen)
	e.integer(ctx.iadh, 1, false)
	for i := 0; i < n; i++ {
		if i == 0 {
			e.integer(ctx.iadw, 1, false)
		} else {
			e.integer(ctx.iadw, 0, false)
		}
		e.integer(ctx.iaai, 2, false)
		e.integer(ctx.iadt, 0, false)
		e.integer(ctx.iadt, 0, false)
		e.integer(ctx.iafs, 0, false)
		for k := 0; k < 2; k++ {
			e.id(ctx.iaid, codeLen, 0)
			e.integer(ctx.iari, 0, false)
			e.integer(ctx.iads, 0, k == 1)
		}
	}
	return append(d, e.bytes()...)
}

// jbig2HalftoneGrid is the data of a halftone region of 8 by 8 with a grid of
// gw by gh cells and nothing coded.
func jbig2HalftoneGrid(gw, gh int, flags byte) []byte {
	d := append(jbig2RegionInfo(8, 8, 0, 0), flags)
	d = binary.BigEndian.AppendUint32(d, uint32(gw))
	d = binary.BigEndian.AppendUint32(d, uint32(gh))
	d = append(d, 0, 0, 0, 0, 0, 0, 0, 0)
	return append(d, 2, 0, 0, 0)
}

func jbig2Stream(segments ...[]byte) []byte { return bytes.Join(segments, nil) }

var jbig2Page8 = jbig2SegmentOf(0, 48, nil, jbig2PageInfo(8, 8))

// jbig2Hostile are streams of an image of 8 by 8 that took what their headers
// said. tooLarge tells that the stream is not decoded, the others are decoded
// to something; most is the memory decoding may allocate.
func jbig2Hostile() []struct {
	name     string
	stream   []byte
	tooLarge bool
	most     uint64
} {
	twoPatterns := jbig2SegmentOf(1, 16, nil, jbig2PatternDict([]jbig2Bitmap{jbig2Picture("#.", ".#"), jbig2Picture("##", "##")}))
	onePattern := jbig2SegmentOf(1, 16, nil, jbig2PatternDict([]jbig2Bitmap{jbig2Picture("#.", ".#")}))

	// 2,001 patterns of 255 by 255: a collective bitmap half a million wide,
	// which no bitmap is. The patterns were made anyway, blank: 136 MB, and
	// 4.4 GB for the 65,537 a dictionary may hold.
	patterns := binary.BigEndian.AppendUint32([]byte{0, 255, 255}, 2000)

	// A symbol dictionary exporting 2^24 symbols and holding none. The list
	// of the exported was allocated for the count: 384 MB, and 96 GB for the
	// largest.
	exports := []byte{0, 0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe}
	exports = binary.BigEndian.AppendUint32(exports, 1<<24)
	exports = binary.BigEndian.AppendUint32(exports, 0)

	// A text region of 2^24 instances of a symbol 2,000 by 2,000 and no data
	// to place them: the arithmetic decoder gives bits without end.
	instances := binary.BigEndian.AppendUint32(append(jbig2RegionInfo(2000, 2000, 0, 0), 0, 0x10), 1<<24)

	// A custom Huffman table of 65,536 lines takes 25 bytes.
	table := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32([]byte{0}, 0), 65536)
	tables := [][]byte{jbig2Page8}
	for i := 0; i < 2000; i++ {
		tables = append(tables, jbig2SegmentOf(uint32(i+1), 53, nil, table))
	}

	wide := jbig2PageInfo(100000, 0)
	binary.BigEndian.PutUint32(wide[4:], 0xffffffff)

	// A Huffman-coded symbol dictionary of 2^20 symbols in one height class
	// of 8,192, each 65,536 wide: the height and the first width are coded,
	// and every width after it reads as no change from the zeros past the end
	// of the data.
	huffSymbols := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32([]byte{0, 1}, 1<<20), 1<<20)
	huffSymbols = append(huffSymbols, jbig2Bits("11111"+fmt.Sprintf("%032b", 8192-76), "111110"+fmt.Sprintf("%032b", 65536-75))...)

	// A text region of 2^24 instances that names no symbol dictionary, its
	// values Huffman-coded: all of them read from zeros.
	huffInstances := binary.BigEndian.AppendUint32(append(jbig2RegionInfo(8, 8, 0, 0), 0, 0x11, 0, 0), 1<<24)
	noSymbols := binary.BigEndian.AppendUint32(append(jbig2RegionInfo(8, 8, 0, 0), 0, 0x10), 1<<24)

	// A symbol dictionary asking for 2^20 new symbols, with data for none,
	// takes 59 bytes and was given 4 MB of contexts for their IDs.
	asking := []byte{0, 0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe}
	asking = binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(asking, 1<<20), 1<<20)
	askings := [][]byte{jbig2Page8}
	for i := 0; i < 1000; i++ {
		askings = append(askings, jbig2SegmentOf(uint32(i+1), 0, nil, asking))
	}

	pixel := jbig2Generic(1, 1, 0, 3000000, nil)
	return []struct {
		name     string
		stream   []byte
		tooLarge bool
		most     uint64
	}{
		{"pattern dictionary whose collective bitmap cannot be made", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 16, nil, patterns)), false, 1 << 20},
		// The values of the cells were put in a table of a word a cell,
		// whether or not a plane of that size could be made: 540 MB.
		{"halftone grid wider than a bitmap", jbig2Stream(jbig2Page8, twoPatterns, jbig2SegmentOf(2, 22, []byte{1}, jbig2HalftoneGrid(70000, 1000, 0))), true, 2 << 20},
		{"halftone grid of 2^20 by 2^20 over one pattern", jbig2Stream(jbig2Page8, onePattern, jbig2SegmentOf(2, 22, []byte{1}, jbig2HalftoneGrid(1<<20, 1<<20, 0))), true, 2 << 20},
		// The skip bitmap of the grid could not be made and was written to:
		// index out of range.
		{"halftone grid wider than a bitmap, with a skip bitmap", jbig2Stream(jbig2Page8, twoPatterns, jbig2SegmentOf(2, 22, []byte{1}, jbig2HalftoneGrid(70000, 10, 8))), false, 2 << 20},
		// The page grew down to the region a row at a time: 400 MB here, and
		// all the memory there is for a region at 2^32.
		{"region three million rows below the page", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 38, nil, pixel)), false, 1 << 20},
		{"regions on a page wider than a bitmap, of unknown height", jbig2Stream(jbig2SegmentOf(0, 48, nil, wide),
			jbig2SegmentOf(1, 38, nil, jbig2Generic(1, 1, 0, 2000, nil)), jbig2SegmentOf(2, 38, nil, jbig2Generic(1, 1, 0, 2000, nil))), false, 1 << 20},
		{"symbol dictionary exporting 2^24 symbols of none", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 0, nil, exports)), false, 1 << 20},
		// 7.5 s and 320 MB, and as much again for every 1,400 bytes more.
		{"symbol dictionary of twenty symbols 4,000 by 4,000", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 0, nil, jbig2WhiteSymbols(20, 4000))), true, 64 << 20},
		// 9 s.
		{"text region of 2^24 instances and no data", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 0, nil, jbig2WhiteSymbols(1, 2000)),
			jbig2SegmentOf(2, 6, []byte{1}, instances)), true, 64 << 20},
		// 26 GB allocated in all, 5 s.
		{"two thousand tables of 65,536 lines", jbig2Stream(tables...), true, 128 << 20},
		// A list that grows is allocated several times over: what these two
		// allocate in all is some five times what the list holds at the end.
		{"symbol dictionary of 2^20 symbols too wide to be made", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 0, nil, jbig2WideSymbols(1<<20))), true, 192 << 20},
		{"Huffman-coded symbol dictionary of 2^20 symbols too large to be made", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 0, nil, huffSymbols)), true, 192 << 20},
		{"text region of 2^24 instances of no symbol", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 6, nil, noSymbols)), true, 16 << 20},
		{"Huffman-coded text region of 2^24 instances of no symbol", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 6, nil, huffInstances)), true, 16 << 20},
		{"a thousand symbol dictionaries asking for 2^20 symbols each", jbig2Stream(askings...), true, 64 << 20},
		{"symbol dictionary of a million height classes and no symbol", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 0, nil, jbig2EmptyClasses(1000000))), true, 16 << 20},
		// The symbols so far were listed anew for each: 10 GB in all.
		{"symbol dictionary of 30,000 aggregate symbols", jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 0, nil, jbig2AggregateSymbols(30000))), true, 64 << 20},
	}
}

func TestJBIG2HostileStreamsAreBounded(t *testing.T) {
	for _, c := range jbig2Hostile() {
		t.Run(c.name, func(t *testing.T) {
			var err error
			var got uint64
			withinDeadline(t, hardeningDeadline, func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("panic: %v", r)
					}
				}()
				got = jbig2Allocated(func() { _, err = jbig2Decode(c.stream, nil, 8, 8) })
			})
			if got > c.most {
				t.Errorf("%d bytes of stream: %d bytes allocated, want at most %d", len(c.stream), got, c.most)
			}
			if tooLarge := errors.Is(err, errDecodedTooLarge); tooLarge != c.tooLarge {
				t.Errorf("error %v, want too large: %v", err, c.tooLarge)
			}
		})
	}
}

// A segment header may name 2^29 segments it refers to. The list was allocated
// for the count, 2 GB, before the data was found too short for it.
func TestJBIG2ReferredToListLongerThanTheData(t *testing.T) {
	hdr := binary.BigEndian.AppendUint32(nil, 1)
	hdr = append(hdr, 0, 0xff, 0xff, 0xff, 0xff)
	hdr = append(hdr, make([]byte, 64)...)
	var err error
	got := jbig2Allocated(func() { _, err = jbig2ParseSegments(append(append([]byte(nil), jbig2Page8...), hdr...)) })
	if err == nil {
		t.Error("no error for a list longer than the data")
	}
	if got > 1<<20 {
		t.Errorf("%d bytes allocated for a header of %d", got, len(hdr))
	}
}

// The length of a segment's data is a 32-bit number: one past 2^31 was
// negative as an int of 32 bits, passed for a length that fits, and cut the
// data backwards.
func TestJBIG2SegmentLongerThanTheData(t *testing.T) {
	for _, n := range []uint32{0x80000000, 0xfffffff0, 0x7fffffff, 100} {
		seg := binary.BigEndian.AppendUint32(nil, 1)
		seg = append(seg, 38, 0, 1)
		seg = binary.BigEndian.AppendUint32(seg, n)
		seg = append(seg, 1, 2, 3, 4, 5)
		segs, err := jbig2ParseSegments(seg)
		if err != nil || len(segs) != 1 || len(segs[0].data) != 5 {
			t.Errorf("length %#x: %d segments, %v; want one of the 5 bytes there are", n, len(segs), err)
		}
	}
}

// An adaptive template pixel is where the segment puts it. The standard keeps
// it on the row decoded or above; one below the last row was read outside the
// bitmap. Such a pixel is not decoded yet when it is read, as one to the right
// on the row decoded is not, so the two give the same picture.
func TestJBIG2AdaptivePixelBelowTheRow(t *testing.T) {
	coded := []byte{0x5a, 0xc3, 0x17, 0x99, 0x2e, 0x71, 0x08, 0xd4, 0x63, 0xb0, 0x4f, 0x21}
	decode := func(first jbig2Point) []byte {
		at := append([]jbig2Point{first}, jbig2Template0AT[1:]...)
		var out []byte
		withinDeadline(t, hardeningDeadline, func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("adaptive pixel at %v: panic: %v", first, r)
				}
			}()
			out, _ = jbig2Decode(jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 38, nil, jbig2GenericAT(8, 8, 0, 0, at, coded))), nil, 8, 8)
		})
		return out
	}
	want := decode(jbig2Point{3, 0})
	if blank, _ := jbig2Decode(jbig2Page8, nil, 8, 8); bytes.Equal(want, blank) {
		t.Fatal("the region draws nothing, the test shows nothing")
	}
	for _, below := range []jbig2Point{{3, 1}, {3, 127}, {-2, 5}} {
		if got := decode(below); !bytes.Equal(got, want) {
			t.Errorf("adaptive pixel at %v: %x, want %x", below, got, want)
		}
	}
}

// A page of unknown height grows with the regions put on it (ITU-T T.88
// §7.4.8.2): that is kept, within what a bitmap may be.
func TestJBIG2PageOfUnknownHeightGrows(t *testing.T) {
	top := jbig2Picture("#.......", ".#......", "..#.....", "...#....")
	bottom := jbig2Picture("....#...", ".....#..", "......#.", ".......#")
	info := jbig2PageInfo(8, 0)
	binary.BigEndian.PutUint32(info[4:], 0xffffffff)
	stream := jbig2Stream(jbig2SegmentOf(0, 48, nil, info),
		jbig2SegmentOf(1, 38, nil, jbig2Generic(8, 4, 0, 0, jbig2Coded(top))),
		jbig2SegmentOf(2, 38, nil, jbig2Generic(8, 4, 0, 4, jbig2Coded(bottom))))
	packed, err := jbig2Decode(stream, nil, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	want := jbig2Drawn(append(append(jbig2Bitmap{}, top...), bottom...))
	if got := jbig2Drawn(jbig2Unpacked(packed, 8, 8)); got != want {
		t.Errorf("page:\n%swant:\n%s", got, want)
	}
}

// A page that grows stays a bitmap that could have been made whole: 65,536
// rows at most.
func TestJBIG2PageGrowsToABitmapAtMost(t *testing.T) {
	st := newJBIG2State()
	st.pageW, st.page = 8, jbig2Bitmap{}
	dot := jbig2Picture("#")
	st.composite(dot, 3, 59999, 0)
	if len(st.page) != 60000 || st.page[59999][3] != 1 {
		t.Fatalf("page of %d rows after a region at row 59,999, want 60,000", len(st.page))
	}
	st.composite(dot, 3, 119999, 0)
	if len(st.page) != 60000 {
		t.Errorf("page of %d rows after a region at row 119,999, want the 60,000 it had", len(st.page))
	}
	st.composite(dot, 5, 65535, 0)
	if len(st.page) != 65536 || st.page[65535][5] != 1 {
		t.Errorf("page of %d rows after a region at row 65,535, want 65,536", len(st.page))
	}
}

// A pattern dictionary whose collective bitmap could not be made has no
// patterns, and a halftone region naming it draws nothing.
func TestJBIG2PatternsNeedTheirCollectiveBitmap(t *testing.T) {
	st := newJBIG2State()
	st.handlePatternDict(jbig2Segment{number: 1, data: binary.BigEndian.AppendUint32([]byte{0, 255, 255}, 2000)})
	if got, ok := st.patternsOf(1); ok || len(got) != 0 {
		t.Errorf("%d patterns made of no collective bitmap", len(got))
	}
	want := []jbig2Bitmap{jbig2Picture("#.", ".#"), jbig2Picture("##", "##"), jbig2Picture("..", "#.")}
	st.handlePatternDict(jbig2Segment{number: 2, data: jbig2PatternDict(want)})
	got, _ := st.patternsOf(2)
	if len(got) != len(want) {
		t.Fatalf("%d patterns, want %d", len(got), len(want))
	}
	for i := range want {
		if jbig2Drawn(got[i]) != jbig2Drawn(want[i]) {
			t.Errorf("pattern %d:\n%swant:\n%s", i, jbig2Drawn(got[i]), jbig2Drawn(want[i]))
		}
	}
}

// What is charged: a bitmap its pixels and rows, a list of symbols gathered
// from the dictionaries a segment names, once for each time it names one, and
// a blit the pixels it draws.
func TestJBIG2WorkCharges(t *testing.T) {
	wk := &jbig2Work{left: 1000}
	if b := wk.bitmap(10, 10); len(b) != 10 || len(b[0]) != 10 || wk.left != 1000-10*(jbig2RowCost+10) {
		t.Errorf("bitmap of 10 by 10: %d rows, %d left", len(b), wk.left)
	}
	if b := wk.bitmap(100, 100); len(b) != 0 || !wk.spent() {
		t.Errorf("bitmap past what is left: %d rows, spent %v", len(b), wk.spent())
	}
	if wk.take(1) {
		t.Error("work taken after it ran out")
	}
	for _, c := range []struct{ w, h int }{{0, 5}, {5, 0}, {-1, 5}, {1<<16 + 1, 1}, {1, 1<<16 + 1}, {1 << 16, 1 << 16}} {
		wk := &jbig2Work{left: 1 << 30}
		if b := wk.bitmap(c.w, c.h); len(b) != 0 || wk.left != 1<<30 || wk.spent() {
			t.Errorf("bitmap of %d by %d: %d rows, %d taken", c.w, c.h, len(b), 1<<30-wk.left)
		}
	}
	if b := (*jbig2Work)(nil).bitmap(3, 2); len(b) != 2 || len(b[1]) != 3 {
		t.Errorf("bitmap with no limit: %v", b)
	}

	st := newJBIG2State()
	st.symbols[1] = make([]jbig2Bitmap, 10)
	st.work = &jbig2Work{left: 25 * jbig2RowCost}
	if got := st.gatherInputSymbols([]uint32{1, 1, 1}); len(got) != 20 || !st.work.spent() {
		t.Errorf("%d symbols gathered with room for 25, spent %v", len(got), st.work.spent())
	}

	// The table of a text region's symbol IDs has a line a symbol.
	wk = &jbig2Work{left: 1000*jbig2LineCost - 1}
	if table := buildSymbolIDTable(wk, newJBIG2Reader(make([]byte, 64), 0), 1000); len(table.lines) != 0 || !wk.spent() {
		t.Errorf("table of 1,000 symbol IDs with room for 999: %d lines, spent %v", len(table.lines), wk.spent())
	}
	wk = &jbig2Work{left: 1000 * jbig2LineCost}
	if table := buildSymbolIDTable(wk, newJBIG2Reader(make([]byte, 64), 0), 1000); len(table.lines) != 1000 || wk.left != 0 {
		t.Errorf("table of 1,000 symbol IDs with room for them: %d lines, %d left", len(table.lines), wk.left)
	}

	dst, src := newJBIG2Bitmap(8, 8), jbig2Picture("###", "###")
	wk = &jbig2Work{left: 100}
	wk.blit(dst, src, 6, 7, 0) // one row of two pixels falls on dst
	if wk.left != 100-1*(2+1) || dst[7][6] != 1 || dst[7][7] != 1 {
		t.Errorf("blit at the corner: %d left, row %v", wk.left, dst[7])
	}
	wk.blit(dst, src, 100, 100, 0)
	if wk.left != 97 {
		t.Errorf("blit outside: %d taken", 97-wk.left)
	}
	wk.left = 2
	wk.blit(dst, src, 0, 0, 0)
	if !wk.spent() || dst[0][0] != 0 {
		t.Errorf("blit past what is left: spent %v, pixel %d", wk.spent(), dst[0][0])
	}
}

// What the limits leave room for was measured on the 9,678 JBIG2 streams in
// the 270 files of the test corpus that hold any. A stream takes 3.3 a pixel
// at the median and, of images of a megapixel or more, 9.3 at most (a page
// drawn as several full-page regions); smaller ones take up to 35.6 a pixel,
// under 4 MB, which the floor covers. The most any takes of its limit is
// 0.38: 410 million for 7,437 by 10,524 pixels, where the limit is the cap.
// A globals stream takes at most 1,181 for each of its bytes and 0.12 of its
// limit. All the streams of one file take at most 0.27 of what a call may
// decode.
func TestJBIG2WorkLimit(t *testing.T) {
	for _, c := range []struct{ w, h, want int }{
		{0, 0, jbig2WorkFloor},
		{-5, 100, jbig2WorkFloor},
		{100, 50, jbig2WorkFloor + jbig2WorkPerPixel*5000},
		{1 << 14, 1 << 14, maxDecodedStream},
		{1 << 20, 1 << 20, jbig2WorkFloor},
	} {
		if got := jbig2WorkLimit(c.w, c.h); got != c.want {
			t.Errorf("limit for %d by %d: %d, want %d", c.w, c.h, got, c.want)
		}
	}
	if got, want := jbig2GlobalsLimit(1000), jbig2WorkFloor+jbig2WorkPerByte*1000; got != want {
		t.Errorf("limit for globals of 1000 bytes: %d, want %d", got, want)
	}
	if got := jbig2GlobalsLimit(1 << 30); got != maxDecodedStream {
		t.Errorf("limit for globals of 2^30 bytes: %d", got)
	}
}

// jbig2BlitEvery is jbig2Blit as it was: every pixel of src gone through.
func jbig2BlitEvery(dst, src jbig2Bitmap, x0, y0, op int) {
	if len(src) == 0 || len(dst) == 0 {
		return
	}
	for sy := range src {
		dy := y0 + sy
		if dy < 0 || dy >= len(dst) {
			continue
		}
		for sx := range src[sy] {
			dx := x0 + sx
			if dx < 0 || dx >= len(dst[0]) {
				continue
			}
			s, d := src[sy][sx], &dst[dy][dx]
			switch op {
			case 1:
				*d &= s
			case 2:
				*d ^= s
			case 3:
				*d = 1 ^ (*d ^ s)
			case 4:
				*d = s
			default:
				*d |= s
			}
		}
	}
}

func TestJBIG2BlitDrawsTheOverlap(t *testing.T) {
	rng := rand.New(rand.NewSource(35))
	random := func(w, h int) jbig2Bitmap {
		b := newJBIG2Bitmap(w, h)
		for _, row := range b {
			for x := range row {
				row[x] = byte(rng.Intn(2))
			}
		}
		return b
	}
	const most = int(^uint(0) >> 1)
	far := []int{most, -most - 1, most - 3, -most + 3, 1 << 20, -1 << 20}
	for i := 0; i < 4000; i++ {
		dw, dh, sw, sh := 1+rng.Intn(9), 1+rng.Intn(9), 1+rng.Intn(9), 1+rng.Intn(9)
		x, y := rng.Intn(24)-12, rng.Intn(24)-12
		if i%10 == 0 {
			x = far[rng.Intn(len(far))]
		}
		if i%15 == 0 {
			y = far[rng.Intn(len(far))]
		}
		op := rng.Intn(6)
		got, src := random(dw, dh), random(sw, sh)
		want := newJBIG2Bitmap(dw, dh)
		for r := range got {
			copy(want[r], got[r])
		}
		wk := &jbig2Work{left: 1 << 30}
		wk.blit(got, src, x, y, op)
		// What is charged: a step for each pixel of src that falls on dst
		// and one for each of its rows that does. Placed that far off, none.
		charge := 0
		if x > -1<<30 && x < 1<<30 && y > -1<<30 && y < 1<<30 {
			jbig2BlitEvery(want, src, x, y, op)
			for sy := 0; sy < sh; sy++ {
				on := 0
				for sx := 0; sx < sw; sx++ {
					if x+sx >= 0 && x+sx < dw && y+sy >= 0 && y+sy < dh {
						on++
					}
				}
				if on > 0 {
					charge += on + 1
				}
			}
		}
		if jbig2Drawn(got) != jbig2Drawn(want) {
			t.Fatalf("%dx%d on %dx%d at (%d,%d), operator %d:\n%swant:\n%s", sw, sh, dw, dh, x, y, op, jbig2Drawn(got), jbig2Drawn(want))
		}
		if took := 1<<30 - wk.left; took != charge {
			t.Fatalf("%dx%d on %dx%d at (%d,%d): %d taken, want %d", sw, sh, dw, dh, x, y, took, charge)
		}
	}
}

// jbig2DecodeByLines is huffTable.decode as it was: the lines gone through at
// every bit read.
func jbig2DecodeByLines(t *huffTable, r *jbig2Reader) (int, bool) {
	code, length := 0, 0
	for length < 32 {
		code = code<<1 | r.readBit()
		length++
		for _, l := range t.lines {
			if l.prefLen == length && l.code == code {
				if l.isOOB {
					return 0, true
				}
				off := r.readBits(l.rangeLen)
				if l.isLower {
					return l.rangeLow - off, false
				}
				return l.rangeLow + off, false
			}
		}
	}
	return 0, false
}

// jbig2CodesByLength is newHuffTable's assignment as it was: for each length
// in turn, every line gone through.
func jbig2CodesByLength(lines []huffLine) []int {
	maxLen := 0
	for _, l := range lines {
		maxLen = max(maxLen, l.prefLen)
	}
	lenCount := make([]int, maxLen+1)
	for _, l := range lines {
		if l.prefLen > 0 {
			lenCount[l.prefLen]++
		}
	}
	codes := make([]int, len(lines))
	firstCode := make([]int, maxLen+2)
	for curLen := 1; curLen <= maxLen; curLen++ {
		firstCode[curLen] = (firstCode[curLen-1] + lenCount[curLen-1]) << 1
		cur := firstCode[curLen]
		for i := range lines {
			if lines[i].prefLen == curLen {
				codes[i] = cur
				cur++
			}
		}
	}
	return codes
}

// A prefix is found by its length and code, where the lines were gone through
// for it. The tables here are the standard ones and random ones, sound or not:
// complete, with unused codes, with more lines of a length than it has codes,
// with prefixes longer than decode reads.
func TestJBIG2HuffmanTableLookup(t *testing.T) {
	rng := rand.New(rand.NewSource(2088))
	var tables []*huffTable
	for n := 1; n <= 15; n++ {
		tables = append(tables, jbig2StdTables[n])
	}
	for i := 0; i < 300; i++ {
		lines := make([]huffLine, 1+rng.Intn(40))
		longest := []int{4, 8, 33, 40}[rng.Intn(4)]
		for k := range lines {
			lines[k] = huffLine{prefLen: rng.Intn(longest + 1), rangeLen: rng.Intn(6), rangeLow: rng.Intn(200) - 100,
				isLower: rng.Intn(8) == 0, isOOB: rng.Intn(12) == 0}
		}
		want := jbig2CodesByLength(lines)
		table := newHuffTable(lines)
		for k := range lines {
			if lines[k].prefLen > 0 && table.lines[k].code != want[k] {
				t.Fatalf("table %d, line %d of length %d: code %d, want %d", i, k, lines[k].prefLen, table.lines[k].code, want[k])
			}
		}
		tables = append(tables, table)
	}
	for i, table := range tables {
		data := make([]byte, 64)
		rng.Read(data)
		if i%3 == 0 {
			data = make([]byte, 16) // all zeros: what is read past the end of the data
		}
		a, b := newJBIG2Reader(data, 0), newJBIG2Reader(data, 0)
		for k := 0; k < 60; k++ {
			gv, goob := table.decode(a)
			wv, woob := jbig2DecodeByLines(table, b)
			if gv != wv || goob != woob || a.bytePos != b.bytePos || a.bitPos != b.bitPos {
				t.Fatalf("table %d, value %d: %d (oob %v) at %d.%d, want %d (oob %v) at %d.%d", i, k, gv, goob, a.bytePos, a.bitPos, wv, woob, b.bytePos, b.bitPos)
			}
		}
	}
}

// A text region of n instances over m symbols took n times m steps to read
// its symbol IDs, each looked for among the lines of a table of a line a
// symbol.
func TestJBIG2HuffmanTableOfManyLines(t *testing.T) {
	lines := make([]huffLine, 1<<16)
	for i := range lines {
		lines[i] = huffLine{prefLen: 16, rangeLow: i}
	}
	table := newHuffTable(lines)
	data := make([]byte, 1<<18)
	rand.New(rand.NewSource(7)).Read(data)
	r := newJBIG2Reader(data, 0)
	withinDeadline(t, hardeningDeadline, func() {
		for r.bytePos < len(data) {
			want := int(binary.BigEndian.Uint16(data[r.bytePos:]))
			if got, _ := table.decode(r); got != want {
				t.Errorf("value %d, want %d", got, want)
				return
			}
		}
	})
}

// jbig2ImageFile is a file of one page whose objects 5 and up are images of 8
// by 8 with the given JBIG2 streams, the last of them the globals of the
// others when globals is set.
func jbig2ImageFile(globals bool, streams ...[]byte) []byte {
	objs := pageWith("", "", "<< >>", "")
	for i, s := range streams {
		dict := "/Type /XObject /Subtype /Image /Width 8 /Height 8 /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /JBIG2Decode"
		if globals && i < len(streams)-1 {
			dict += fmt.Sprintf(" /DecodeParms << /JBIG2Globals %d 0 R >>", 4+len(streams))
		}
		if globals && i == len(streams)-1 {
			dict = ""
		}
		objs = append(objs, streamObject(dict, s))
	}
	return hardeningPDF(objs...)
}

// What decoding a JBIG2 stream takes is charged to the call's allowance for
// decoding, an eighth of it, as a bitmap holds a byte a pixel where the image
// holds a bit. A file of many small streams that each take what a stream may
// is held to the allowance together; a stream it leaves undecoded is one the
// call did not read.
func TestJBIG2WorkIsChargedToTheCall(t *testing.T) {
	picture := jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 38, nil, jbig2Generic(8, 8, 0, 0, jbig2Coded(jbig2Picture(
		"#.......", ".#......", "..#.....", "...#....", "....#...", ".....#..", "......#.", ".......#")))))
	heavy := jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 0, nil, jbig2WhiteSymbols(2, 1000)))
	d, err := openCrafted(t, jbig2ImageFile(false, picture, heavy, heavy, picture))
	if err != nil {
		t.Fatal(err)
	}
	stream := func(n int) *pdfStream { return d.objects[n].Value.(*pdfStream) }
	want, err := jbig2Decode(picture, nil, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	// Outside a call the limit of a stream holds alone.
	tooHeavy := jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 0, nil, jbig2WhiteSymbols(20, 1000)))
	if other, err := openCrafted(t, jbig2ImageFile(false, tooHeavy)); err != nil {
		t.Fatal(err)
	} else if _, err := jbig2DecodeImage(other.objects, other.objects[5].Value.(*pdfStream), 8, 8); !errors.Is(err, errDecodedTooLarge) {
		t.Errorf("twenty symbols of 1,000 by 1,000 for an image of 8 by 8: %v, want %v", err, errDecodedTooLarge)
	}

	l := d.holdDecoded()
	defer l.release()
	start := l.left
	got, err := jbig2DecodeImage(d.objects, stream(5), 8, 8)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("image in a call: %x, %v; want %x", got, err, want)
	}
	// The page, the region and what is drawn of it: 8 rows of 8 each.
	if took, most := start-l.left, 3*8*(jbig2RowCost+8)/jbig2WorkShare+1; took <= 0 || took > most {
		t.Errorf("a picture of 8 by 8 took %d of the allowance, want 1 to %d", took, most)
	}

	start = l.left
	if _, err := jbig2DecodeImage(d.objects, stream(6), 8, 8); err != nil {
		t.Fatalf("two symbols of 1,000 by 1,000: %v", err)
	}
	heavyTook := start - l.left
	if least := 2 * 1000 * 1000 / jbig2WorkShare; heavyTook < least {
		t.Errorf("two symbols of 1,000 by 1,000 took %d of the allowance, want %d at least", heavyTook, least)
	}

	// With less left than the stream takes, it is not decoded, and what it
	// was given goes back.
	l.left = heavyTook / 2
	if _, err := jbig2DecodeImage(d.objects, stream(7), 8, 8); !errors.Is(err, errLazyBudget) {
		t.Errorf("stream past what the call has left: %v, want %v", err, errLazyBudget)
	}
	if l.left > heavyTook/2 || l.left < 0 {
		t.Errorf("allowance %d after a stream it did not cover, was %d", l.left, heavyTook/2)
	}
	if n := l.unread(); n != 1 {
		t.Errorf("%d streams recorded as not read, want 1", n)
	}
	l.left = 0
	if _, err := jbig2DecodeImage(d.objects, stream(8), 8, 8); !errors.Is(err, errLazyBudget) {
		t.Errorf("stream with nothing left: %v, want %v", err, errLazyBudget)
	}
	if n := l.unread(); n != 2 {
		t.Errorf("%d streams recorded as not read, want 2", n)
	}
}

// Globals that take more than they may leave a state no image is decoded
// over, and both are recorded as not read.
func TestJBIG2GlobalsPastTheLimit(t *testing.T) {
	picture := jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 38, nil, jbig2Generic(8, 8, 0, 0, jbig2Coded(jbig2Picture("#......."))))) // one row coded, the rest as it comes
	globals := jbig2SegmentOf(9, 0, nil, jbig2WhiteSymbols(40, 4000))

	st := jbig2GlobalsState(globals, &jbig2Work{left: jbig2GlobalsLimit(len(globals))})
	if st == nil || !st.over {
		t.Fatal("globals of forty symbols 4,000 by 4,000 are within the limit")
	}
	if _, err := jbig2Decode(picture, st, 8, 8); !errors.Is(err, errDecodedTooLarge) {
		t.Errorf("image over globals past the limit: %v", err)
	}
	if ok := jbig2GlobalsState(jbig2Page8, &jbig2Work{left: jbig2GlobalsLimit(len(jbig2Page8))}); ok == nil || ok.over {
		t.Error("globals of a page are past the limit")
	}

	d, err := openCrafted(t, jbig2ImageFile(true, picture, picture, globals))
	if err != nil {
		t.Fatal(err)
	}
	l := d.holdDecoded()
	defer l.release()
	withinDeadline(t, hardeningDeadline, func() {
		for n := 5; n <= 6; n++ {
			if _, err := jbig2DecodeImage(d.objects, d.objects[n].Value.(*pdfStream), 8, 8); !errors.Is(err, errDecodedTooLarge) {
				t.Errorf("image %d over globals past the limit: %v", n, err)
			}
		}
	})
	if n := l.unread(); n != 3 {
		t.Errorf("%d streams recorded as not read, want the globals and two images", n)
	}
	if n := l.makes["jbig2globals"]; n != 1 {
		t.Errorf("globals processed %d times, want once", n)
	}
}
