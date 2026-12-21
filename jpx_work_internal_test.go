// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"
)

// jpxHeader describes a hand-made codestream: w x h pixels in one tile, comps
// components with a sampling step, the coding style and the tile's data.
type jpxHeader struct {
	w, h, offset int
	comps        int
	step         byte
	layers       int
	levels       byte
	xcb, ycb     byte // exponents less 2, as stored
	precincts    []byte
	main         []byte // more segments for the main header
	tileParts    int    // how many times the tile-part is there
	data         []byte
}

func (c jpxHeader) bytes() []byte {
	var b []byte
	u16 := func(v int) { b = binary.BigEndian.AppendUint16(b, uint16(v)) }
	u32 := func(v int) { b = binary.BigEndian.AppendUint32(b, uint32(v)) }
	u16(0xff4f)
	u16(0xff51)
	u16(38 + 3*c.comps)
	u16(0)
	for _, v := range []int{c.offset + c.w, c.offset + c.h, c.offset, c.offset, c.w, c.h, c.offset, c.offset} {
		u32(v)
	}
	u16(c.comps)
	b = append(b, bytes.Repeat([]byte{7, max(c.step, 1), max(c.step, 1)}, c.comps)...)
	u16(0xff52)
	u16(12 + len(c.precincts))
	b = append(b, byte(min(len(c.precincts), 1)), 0)
	u16(max(c.layers, 1))
	b = append(b, 0, c.levels, c.xcb, c.ycb, 0, 1)
	b = append(b, c.precincts...)
	u16(0xff5c)
	u16(3 + 1 + 3*int(c.levels))
	b = append(b, 0x40)
	b = append(b, bytes.Repeat([]byte{0x40}, 1+3*int(c.levels))...)
	b = append(b, c.main...)
	for range max(c.tileParts, 1) {
		u16(0xff90)
		u16(10)
		u16(0)
		u32(14 + len(c.data))
		b = append(b, 0, 1)
		u16(0xff93)
		b = append(b, c.data...)
	}
	u16(0xffd9)
	return b
}

// jpxTook is what decoding b took of the work it may.
func jpxTook(t *testing.T, b []byte) (took, limit int) {
	t.Helper()
	ctx := &jpxContext{}
	if _, err := jpxParseCodestream(ctx, b); err != nil {
		t.Fatal(err)
	}
	limit = jpxWorkLimit(ctx.SIZ.samples(), len(b))
	return limit - ctx.work.left, limit
}

// Each stream here sizes by its header, or runs by a few bytes of data, far
// more than an image of its size is. What the first takes without a limit is
// 1.4 GB.
func TestJPXWorkIsLimited(t *testing.T) {
	for name, c := range map[string]jpxHeader{
		"a code-block for every sample":       {w: 2048, h: 2048, comps: 1, xcb: 4, ycb: 4, precincts: []byte{0}},
		"layers of a tile without samples":    {w: 1, h: 1, offset: 1, comps: 64, step: 2, layers: 65535, levels: 32, xcb: 4, ycb: 4, data: []byte{0}},
		"levels of components without sample": {w: 1, h: 1, offset: 1, comps: 16384, step: 2, levels: 32, xcb: 4, ycb: 4},
		"an image of 2^30 samples":            {w: 1 << 14, h: 1 << 14, comps: 4, xcb: 4, ycb: 4},
	} {
		t.Run(name, func(t *testing.T) {
			b := c.bytes()
			var err error
			at := time.Now()
			n := allocatedDuring(func() { _, _, _, _, err = jpxDecode(b) })
			if !errors.Is(err, errDecodedTooLarge) {
				t.Errorf("%v, want %v", err, errDecodedTooLarge)
			}
			if d := time.Since(at); n > 200<<20 || d > 10*time.Second {
				t.Errorf("%d MiB and %v", n>>20, d)
			}
		})
	}
}

// A packet goes through the code-blocks of its own precinct, not of the level.
func TestJPXPacketsOfManyPrecincts(t *testing.T) {
	b := jpxHeader{w: 1024, h: 1024, comps: 1, precincts: []byte{0x22}, data: make([]byte, 60000)}.bytes()
	took, _ := jpxTook(t, b)
	blocks := 256 * 256
	if most := blocks*(jpxWorkCodeblock+1) + 60000*(jpxWorkPacket+1) + 1024*1024*10 + 4096; took > most {
		t.Errorf("took %d, want at most %d", took, most)
	}
	at := time.Now()
	if _, _, _, _, err := jpxDecode(b); err != nil {
		t.Error(err)
	}
	if d := time.Since(at); d > 5*time.Second {
		t.Errorf("%v for 65,536 precincts of one code-block", d)
	}
}

// A packet is charged the code-blocks of its precinct, though its data be one
// byte: here a 1 for a packet that holds something and a 0 for "none of them".
func TestJPXWorkOfLayers(t *testing.T) {
	layers := func(n int) int {
		took, _ := jpxTook(t, jpxHeader{w: 1024, h: 1024, comps: 1, layers: n, data: bytes.Repeat([]byte{0x80}, n)}.bytes())
		return took
	}
	if got, least := layers(200)-layers(100), 100*(256*256+jpxWorkPacket); got < least || got > least+1000 {
		t.Errorf("a hundred layers over 65,536 code-blocks took %d, want %d", got, least)
	}
}

// A code-block is charged its passes before they are run, and an entry of a
// list of quantizations each time a tile-part copies the list.
func TestJPXWorkOfPassesAndTileParts(t *testing.T) {
	sb := &jpxSubband{typ: "LL", tbx1: 64, tby1: 64, resolution: &jpxResolution{}}
	sb.codeblocks = []*jpxCodeblock{{tbx1_: 64, tby1_: 64, subbandType: "LL",
		data: []jpxChunk{{data: []byte{1, 2}, end: 1, codingpasses: 40}, {data: []byte{1, 2}, start: 1, end: 2, codingpasses: 9}}}}
	run := func(left int) (w *codecWork, panicked any) {
		w = &codecWork{left: left}
		defer func() { panicked = recover() }()
		jpxCopyCoefficients(w, make([]float32, 64*64), 64, 64, sb, 1, 8, true, false, false)
		return w, nil
	}
	const want = 64 * 64 * (jpxWorkModelState + 49)
	if w, p := run(want); p != nil || w.left != 0 {
		t.Errorf("with what it takes: %d left, %v", w.left, p)
	}
	if w, p := run(want - 1); p == nil || !w.over {
		t.Errorf("with less than it takes: %v", p)
	}

	// Nine components, the last with a quantization of its own.
	c := jpxHeader{w: 4, h: 4, comps: 9, xcb: 4, ycb: 4, main: []byte{0xff, 0x5d, 0, 5, 8, 0x40, 0x40}}
	one, _ := jpxTook(t, c.bytes())
	c.tileParts = 11
	if eleven, _ := jpxTook(t, c.bytes()); eleven-one != 10*(jpxWorkTilePart+9*8) {
		t.Errorf("ten more tile-parts took %d, want %d", eleven-one, 10*(jpxWorkTilePart+9*8))
	}
	// A quantization for a component the image does not have is not kept.
	c.main[4] = 200
	c.tileParts = 1
	if none, _ := jpxTook(t, c.bytes()); one-none != 9*8 {
		t.Errorf("a list of nine took %d, want %d", one-none, 9*8)
	}
}

func TestJPXCodingStyleIsChecked(t *testing.T) {
	ok := jpxHeader{w: 8, h: 8, comps: 1, levels: 1, xcb: 4, ycb: 4}
	with := func(f func(*jpxHeader)) jpxHeader { c := ok; f(&c); return c }
	for name, c := range map[string]struct {
		h    jpxHeader
		want string
	}{
		"as it is":                        {ok, ""},
		"32 levels":                       {with(func(c *jpxHeader) { c.levels = 32 }), ""},
		"33 levels":                       {with(func(c *jpxHeader) { c.levels = 33 }), "jpx: 33 levels"},
		"code-blocks of 2^10 by 2^2":      {with(func(c *jpxHeader) { c.xcb, c.ycb = 8, 0 }), ""},
		"code-blocks of 2^2 by 2^10":      {with(func(c *jpxHeader) { c.xcb, c.ycb = 0, 8 }), ""},
		"code-blocks of 2^11 wide":        {with(func(c *jpxHeader) { c.xcb, c.ycb = 9, 0 }), "code-blocks of 2^11 by 2^2"},
		"code-blocks of 2^11 high":        {with(func(c *jpxHeader) { c.xcb, c.ycb = 0, 9 }), "code-blocks of 2^2 by 2^11"},
		"code-blocks of 2^13 samples":     {with(func(c *jpxHeader) { c.xcb, c.ycb = 5, 4 }), "code-blocks of 2^7 by 2^6"},
		"one-sample precincts at level 0": {with(func(c *jpxHeader) { c.precincts = []byte{0x00, 0x11} }), ""},
		"precincts one sample wide above": {with(func(c *jpxHeader) { c.precincts = []byte{0x11, 0x10} }), "precincts of one sample at level 1"},
		"precincts one sample high above": {with(func(c *jpxHeader) { c.precincts = []byte{0x11, 0x01} }), "precincts of one sample at level 1"},
	} {
		t.Run(name, func(t *testing.T) {
			px, _, _, _, err := jpxDecode(c.h.bytes())
			if c.want == "" && (err != nil || len(px) != 64) || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("%d samples, %v, want %q", len(px), err, c.want)
			}
		})
	}
}

// The images of the test corpus, 7,694 of them, take up to 0.95 of the limit.
func TestJPXWorkLimit(t *testing.T) {
	for _, c := range []struct{ samples, size, want int }{
		{0, 0, jpxWorkFloor},
		{1000, 100, jpxWorkFloor + 1000*jpxWorkPerSample},
		{1 << 30, 100, jpxWorkMost + 100*jpxWorkPerByte},
	} {
		if got := jpxWorkLimit(c.samples, c.size); got != c.want {
			t.Errorf("%d samples in %d bytes: %d, want %d", c.samples, c.size, got, c.want)
		}
	}
	if got := jpxWorkLimit(1<<30, 1<<30); got <= jpxWorkMost {
		t.Errorf("2^30 samples in 2^30 bytes: %d", got)
	}
	// An image of 64x64 without data: its samples, one subband, one code-block.
	if took, _ := jpxTook(t, jpxHeader{w: 64, h: 64, comps: 1, xcb: 4, ycb: 4}.bytes()); took != 64*64*(jpxWorkSample+1)+jpxWorkBand+jpxWorkCodeblock+jpxWorkTilePart {
		t.Errorf("an image without data took %d", took)
	}
	// n things of each, where n times each is 0 in an int.
	func() {
		w := &codecWork{left: 1000}
		defer func() {
			if recover() == nil || !w.over {
				t.Error("a product past the size of an int was covered")
			}
		}()
		w.need(int(^uint(0)>>2)+1, 4)
	}()
	for _, code := range []string{jpxTiledRGB, jpxOddGray, jpxRGBA, jpxPrecincts, jpxOnePixel} {
		if took, limit := jpxTook(t, jpxStream(t, code)); took <= 0 || took > limit/100 {
			t.Errorf("a small image took %d of %d", took, limit)
		}
	}
}

// What a JPEG 2000 image takes is charged to the call, as for JBIG2.
func TestJPXWorkIsChargedToTheCall(t *testing.T) {
	dict := "/Type /XObject /Subtype /Image /ColorSpace /DeviceRGB /BitsPerComponent 8 /Width 20 /Height 14 /Filter /JPXDecode"
	data := jpxStream(t, jpxTiledRGB)
	objs := pageWith("", "", "<< /XObject << /I 5 0 R >> >>", "q 10 0 0 10 0 0 cm /I Do Q")
	d := openHardening(t, hardeningPDF(append(objs, streamObject(dict, data))...))
	took, _ := jpxTook(t, data)
	l := d.holdDecoded()
	defer l.release()
	infos, err := d.Pages()[0].ImageInfos()
	if err != nil || len(infos) != 1 {
		t.Fatalf("%d images, %v", len(infos), err)
	}
	start := l.left
	if _, err := infos[0].extractSamples(); err != nil {
		t.Fatal(err)
	}
	if got := start - l.left; got < took/codecWorkShare || got > took/codecWorkShare+1 {
		t.Errorf("%d of the allowance, want %d", got, took/codecWorkShare)
	}
	if n := l.unread(); n != 0 {
		t.Errorf("%d streams recorded as not read, want 0", n)
	}
	l.left = took / codecWorkShare / 2
	if _, err := infos[0].extractSamples(); !errors.Is(err, errLazyBudget) {
		t.Errorf("past what the call has left: %v, want %v", err, errLazyBudget)
	}
	if n := l.unread(); n != 1 {
		t.Errorf("%d streams recorded as not read, want 1", n)
	}
}
