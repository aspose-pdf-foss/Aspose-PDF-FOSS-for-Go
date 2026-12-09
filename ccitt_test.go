// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"testing"
)

// TestCCITTTablesBuilt spot-checks a few well-known T.4 run-length codes.
func TestCCITTTablesBuilt(t *testing.T) {
	// White run 0 = 00110101 (8 bits, 0x35).
	if v, ok := whiteCodes[uint32(8)<<16|0x35]; !ok || v != 0 {
		t.Errorf("white 0x35/8 = %d,%v want 0,true", v, ok)
	}
	// Black run 2 = 11 (2 bits, 0x3).
	if v, ok := blackCodes[uint32(2)<<16|0x03]; !ok || v != 2 {
		t.Errorf("black 0x03/2 = %d,%v want 2,true", v, ok)
	}
	// Shared makeup 1792 = 00000001000 (11 bits, 0x08) in both tables.
	if v, ok := whiteCodes[uint32(11)<<16|0x08]; !ok || v != 1792 {
		t.Errorf("white makeup 0x08/11 = %d,%v want 1792,true", v, ok)
	}
}

// TestCCITTWhiteMakeupCodes verifies every white make-up code (64..1728) against
// the canonical ITU-T T.4 Table 2 bit patterns. The 1280..1728 entries were
// transcribed wrong originally (0x91..0x97), which only surfaced when a scan used
// a horizontal-mode wide white run — V0-coded all-white rows never hit them — so
// most of the page silently failed to decode. Pin the whole sub-table here.
func TestCCITTWhiteMakeupCodes(t *testing.T) {
	want := map[int]string{
		64: "11011", 128: "10010", 192: "010111", 256: "0110111",
		320: "00110110", 384: "00110111", 448: "01100100", 512: "01100101",
		576: "01101000", 640: "01100111", 704: "011001100", 768: "011001101",
		832: "011010010", 896: "011010011", 960: "011010100", 1024: "011010101",
		1088: "011010110", 1152: "011010111", 1216: "011011000", 1280: "011011001",
		1344: "011011010", 1408: "011011011", 1472: "010011000", 1536: "010011001",
		1600: "010011010", 1664: "011000", 1728: "010011011",
	}
	for run, bits := range want {
		var code uint32
		for _, c := range bits {
			code = code<<1 | uint32(c-'0')
		}
		key := uint32(len(bits))<<16 | code
		if v, ok := whiteCodes[key]; !ok || v != run {
			t.Errorf("white makeup %q (run %d) = %d,%v want %d,true", bits, run, v, ok, run)
		}
	}
}

// TestCCITTDecodeHorizWideWhite decodes a single 1728-column Group 4 row coded in
// horizontal mode with a full-width white run via make-up 1728 — one of the codes
// that was wrong (0x97 instead of 0x9B). Before the fix this run failed to match
// and the row (and everything after it) was lost. White packs as 1, so the whole
// 216-byte row must be 0xFF.
func TestCCITTDecodeHorizWideWhite(t *testing.T) {
	// Horiz(001) + white run 1728 (makeup 010011011 + term 0 00110101) + black 0
	// (0000110111). a1=1728, a2=1728 → whole row white.
	bitstr := "001" + "010011011" + "00110101" + "0000110111"
	var data []byte
	var cur byte
	n := 0
	for _, c := range bitstr {
		cur = cur<<1 | byte(c-'0')
		if n++; n == 8 {
			data = append(data, cur)
			cur, n = 0, 0
		}
	}
	if n > 0 {
		data = append(data, cur<<(8-uint(n)))
	}
	out, err := ccittDecode(data, ccittParams{k: -1, columns: 1728, rows: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 216 {
		t.Fatalf("got %d bytes, want 216 (one 1728-px row)", len(out))
	}
	for i, b := range out {
		if b != 0xFF {
			t.Errorf("byte %d = %#02x, want 0xff (all white)", i, b)
		}
	}
}

// TestCCITTDecodeAllWhite decodes a Group 4 stream of all-white rows: each row
// is a single V0 mode bit ('1'). With /BlackIs1 false, white packs as 1 bits, so
// every output byte is 0xFF.
func TestCCITTDecodeAllWhite(t *testing.T) {
	// 8 columns, 8 rows → 8 V0 bits = one 0xFF byte.
	out, err := ccittDecode([]byte{0xFF}, ccittParams{k: -1, columns: 8, rows: 8})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 8 {
		t.Fatalf("got %d bytes, want 8", len(out))
	}
	for i, b := range out {
		if b != 0xFF {
			t.Errorf("row %d = %#02x, want 0xff (all white)", i, b)
		}
	}
}

// faxEOL is the end-of-line code.
const faxEOL = "000000000001"

// faxRuns codes a row in one dimension from its runs, white first.
func faxRuns(runs ...int) string {
	white := []string{"00110101", "000111", "0111", "1000", "1011", "1100", "1110", "1111", "10011"}
	black := []string{"0000110111", "010", "11", "10", "011", "0011", "0010", "00011", "000101"}
	s := ""
	for i, run := range runs {
		if i%2 == 0 {
			s += white[run]
		} else {
			s += black[run]
		}
	}
	return s
}

// The rows the tests below share, eight columns wide, black as 1:
// 00011000, 01111110 and 11111111 in one dimension, and the first two in two
// dimensions, the second against the first.
var (
	faxRowA   = faxRuns(3, 2, 3)            // 0x18
	faxRowB   = faxRuns(1, 6, 1)            // 0x7e
	faxRowC   = faxRuns(0, 8)               // 0xff
	faxRowA2D = "001" + "1000" + "11" + "1" // horizontal 3 white 2 black, then V0 to the end
	faxRowB2D = "000010" + "000011" + "1"   // VL2 to 1, VR2 to 7, V0 to the end
	faxRowsAB = []byte{0x18, 0x7e}
)

// TestCCITTMixedGroup3 decodes /K > 0 data, where a tag bit before each row
// says how it is coded: 1 in one dimension, 0 in two against the row above.
// Such data was refused, so the image was lost.
func TestCCITTMixedGroup3(t *testing.T) {
	// The third row in two dimensions against 01111110: VR3 to 4, VL2 to 5,
	// V0 to the end, which is 00001000.
	third := "0000011" + "000010" + "1"
	for _, c := range []struct{ name, bits string }{
		{"tags after EOLs", faxEOL + "1" + faxRowA + faxEOL + "0" + faxRowB2D + faxEOL + "0" + third + faxEOL + "1" + faxRowC},
		{"tags alone", "1" + faxRowA + "0" + faxRowB2D + "0" + third + "1" + faxRowC},
		{"fill bits before an EOL", faxEOL + "1" + faxRowA + "000" + faxEOL + "0" + faxRowB2D + "00000" + faxEOL + "0" + third + "0" + faxEOL + "1" + faxRowC},
	} {
		out, err := ccittDecode(packBits(c.bits), ccittParams{k: 4, columns: 8, rows: 4, blackIs1: true})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if want := []byte{0x18, 0x7e, 0x08, 0xff}; !bytes.Equal(out, want) {
			t.Errorf("%s: got % x, want % x", c.name, out, want)
		}
	}
}

// TestCCITTByteAlignedRows decodes /EncodedByteAlign data in the forms found:
// rows padded to a byte and no EOL; EOLs with fill bits before them so that
// each ends on a byte boundary; EOLs right where the last row ended, though
// the data is said to be aligned; and /EndOfLine set on data without one.
// Aligning before looking for the EOL cut into it, and every row after the
// first was lost or misread.
func TestCCITTByteAlignedRows(t *testing.T) {
	for _, k := range []int{0, -1} {
		a, b := faxRowA, faxRowB
		if k < 0 {
			a, b = faxRowA2D, faxRowB2D
		}
		pad := func(s string) string { // to a whole byte
			for len(s)%8 != 0 {
				s += "0"
			}
			return s
		}
		eolAtByte := func(s string) string { // fill bits, then an EOL ending on a byte boundary
			for (len(s)+len(faxEOL))%8 != 0 {
				s += "0"
			}
			return s + faxEOL
		}
		for _, c := range []struct {
			name      string
			bits      string
			endOfLine bool
		}{
			{"rows padded to bytes", pad(a) + b, false},
			{"EOLs ending on byte boundaries", eolAtByte(eolAtByte("")+a) + b, true},
			{"EOLs where the row ended", faxEOL + a + faxEOL + b + faxEOL, true},
			{"said to have EOLs, has none", pad(a) + b, true},
		} {
			parms := pdfDict{"/K": k, "/Columns": 8, "/Rows": 2, "/BlackIs1": true, "/EncodedByteAlign": true, "/EndOfLine": c.endOfLine}
			out, err := ccittFilter(packBits(c.bits), parms, nil, 0)
			if err != nil {
				t.Fatalf("K %d, %s: %v", k, c.name, err)
			}
			if !bytes.Equal(out, faxRowsAB) {
				t.Errorf("K %d, %s: got % x, want % x", k, c.name, out, faxRowsAB)
			}
		}
	}
}

// TestCCITTRowsAndHeight checks how many rows are decoded. /EndOfBlock, true
// by default, overrides /Rows, so an image higher than its /Rows says is
// decoded to its /Height; it was cut at /Rows.
func TestCCITTRowsAndHeight(t *testing.T) {
	data := packBits(faxRowA + faxRowB + faxRowC)
	for _, c := range []struct {
		name   string
		parms  pdfDict
		height int
		want   int
	}{
		{"rows below the height", pdfDict{"/Rows": 1}, 3, 3},
		{"rows below the height, no end-of-block pattern", pdfDict{"/Rows": 1, "/EndOfBlock": false}, 3, 1},
		{"no rows", pdfDict{}, 2, 2},
		{"rows alone", pdfDict{"/Rows": 2}, 0, 2},
		{"rows above the height", pdfDict{"/Rows": 3}, 1, 3},
	} {
		c.parms["/Columns"], c.parms["/BlackIs1"] = 8, true
		dict := pdfDict{}
		if c.height > 0 {
			dict["/Height"] = c.height
		}
		out, err := ccittFilter(data, c.parms, dict, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if want := []byte{0x18, 0x7e, 0xff}[:c.want]; !bytes.Equal(out, want) {
			t.Errorf("%s: got % x, want % x", c.name, out, want)
		}
	}
}

// TestCCITTGroup3EOL verifies the Group 3 1-D decoder consumes EOL codes
// (000000000001, optionally fill-bit padded) that delimit each line. A scan
// (39646.pdf, /K absent -> Group 3 1-D) begins with an EOL where a white run
// is expected; without EOL skipping the first row aborts and the page decodes
// all black. Here: EOL + white run 2 (0111) + black run 1 (010) fills a
// 3-column row, then EOL again.
func TestCCITTGroup3EOL(t *testing.T) {
	// Bit string: EOL(000000000001) white2(0111) black1(010) EOL(000000000001)
	bits := "000000000001" + "0111" + "010" + "000000000001"
	data := packBits(bits)
	out, err := ccittDecode(data, ccittParams{k: 0, columns: 3, rows: 1, blackIs1: true})
	if err != nil {
		t.Fatalf("ccittDecode: %v", err)
	}
	// 3 columns -> 1 row byte. white,white,black with BlackIs1 -> bits 0,0,1 =
	// 0b001 in the top 3 bits = 0x20.
	if len(out) != 1 || out[0] != 0x20 {
		t.Errorf("decoded = % x, want 20 (white white black)", out)
	}
}

// packBits packs an MSB-first bit string ("0110...") into bytes, zero-padding
// the final byte.
func packBits(s string) []byte {
	out := make([]byte, (len(s)+7)/8)
	for i, c := range s {
		if c == '1' {
			out[i/8] |= 0x80 >> uint(i%8)
		}
	}
	return out
}
