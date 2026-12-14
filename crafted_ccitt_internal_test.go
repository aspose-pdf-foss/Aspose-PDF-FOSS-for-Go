// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"testing"
)

// faxDense is Group 4 data for rows of n columns, white and black by turns
// from pixel to pixel: the first row in horizontal mode, each of the others
// as one V0 code for every change of the row above it.
func faxDense(n, rows int) []byte {
	var sb strings.Builder
	for i := 0; i < n/2; i++ {
		sb.WriteString("001" + "000111" + "010") // horizontal, one white, one black
	}
	for r := 1; r < rows; r++ {
		sb.WriteString(strings.Repeat("1", n))
	}
	return packBits(sb.String())
}

// TestCCITTColumnsPastTheLimit: a row was allocated at the width /Columns
// gives and only then counted against the limit, so two bytes of data and a
// large /Columns took 256 MiB for a row, all the memory there is, or a panic
// (GHSA-fgj2-qh4m-rqwc). A row wider than the limit is refused before
// anything is allocated for it.
func TestCCITTColumnsPastTheLimit(t *testing.T) {
	const limit = 1 << 20
	for _, cols := range []int{8*limit + 1, math.MaxInt32 - 7, math.MaxInt32, math.MaxInt - 7, math.MaxInt} {
		for _, rows := range []int{8, 0} { // with /Rows and without
			t.Run(fmt.Sprintf("%d columns, %d rows", cols, rows), func(t *testing.T) {
				var err error
				spent := allocatedBy(func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("panic: %v", r)
						}
					}()
					_, err = ccittDecode([]byte{0xff}, ccittParams{k: -1, columns: cols, rows: rows, limit: limit})
				})
				if !errors.Is(err, errDecodedTooLarge) {
					t.Errorf("err = %v, want errDecodedTooLarge", err)
				}
				if spent > limit {
					t.Errorf("allocated %d bytes for a row past a limit of %d", spent, limit)
				}
			})
		}
	}
	// The widest row the limit has room for is decoded.
	out, err := ccittDecode([]byte{0xff}, ccittParams{k: -1, columns: 8 * limit, rows: 1, limit: limit})
	if err != nil || len(out) != limit {
		t.Errorf("a row of the limit's size: %d bytes, err %v; want %d bytes", len(out), err, limit)
	}
}

// TestCCITTImageThatCannotFit: rows that fit one by one were decoded until
// the limit was passed, a gigabyte of work for an image that could not come
// out. An image whose rows cannot all fit is refused before any is decoded.
func TestCCITTImageThatCannotFit(t *testing.T) {
	const limit = 32 << 20
	data := bytes.Repeat([]byte{0xff}, 8) // 64 rows, a bit each
	var err error
	spent := allocatedBy(func() {
		_, err = ccittDecode(data, ccittParams{k: -1, columns: 8 << 20, rows: 64, limit: limit})
	})
	if !errors.Is(err, errDecodedTooLarge) {
		t.Errorf("err = %v, want errDecodedTooLarge", err)
	}
	if spent > 1<<20 {
		t.Errorf("allocated %d bytes for an image that cannot fit", spent)
	}
	// 32 rows of a megabyte are exactly the limit.
	out, err := ccittDecode(data, ccittParams{k: -1, columns: 8 << 20, rows: 32, limit: limit})
	if err != nil || len(out) != limit {
		t.Errorf("an image of the limit's size: %d bytes, err %v; want %d bytes", len(out), err, limit)
	}
	// Without /Rows the data says how many rows there are, as before.
	if _, err := ccittDecode(data, ccittParams{k: -1, columns: 8 << 20, limit: limit}); !errors.Is(err, errDecodedTooLarge) {
		t.Errorf("64 rows without /Rows: err = %v, want errDecodedTooLarge", err)
	}
}

// TestCCITTColumnsAtOpen is the file of the report: an image of two data
// bytes whose /Columns is large. Opening it crashed.
func TestCCITTColumnsAtOpen(t *testing.T) {
	for _, cols := range []string{"2147483647", "1099511627776", "9223372036854775807", "100000000000000000000000000000"} {
		t.Run(cols, func(t *testing.T) {
			objs := pageWith("", "", "<< /XObject << /Im0 5 0 R >> >>", "q 160 0 0 80 20 60 cm /Im0 Do Q")
			objs = append(objs, streamObject("/Type /XObject /Subtype /Image /Width 16 /Height 8 /ColorSpace /DeviceGray "+
				"/BitsPerComponent 1 /Filter /CCITTFaxDecode /DecodeParms << /K -1 /Columns "+cols+" /Rows 8 >>", []byte{0xff, 0xff}))
			file := hardeningPDF(objs...)
			spent := allocatedBy(func() {
				d, err := openCrafted(t, file)
				if err != nil {
					t.Fatalf("open: %v", err)
				}
				withinDeadline(t, hardeningDeadline, func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("panic: %v", r)
						}
					}()
					d.Pages()[0].RenderImage(RenderOptions{DPI: 10})
					d.ExtractImages()
					var out bytes.Buffer
					if _, err := d.WriteTo(&out); err != nil {
						t.Errorf("save: %v", err)
					}
				})
			})
			if spent > 64<<20 {
				t.Errorf("opening, rendering and saving a %d-byte file allocated %d MiB", len(file), spent>>20)
			}
		})
	}
}

// TestCCITTColumnsOfAnInlineMask: an inline image mask is decoded when the
// page is drawn, by the same decoder with the same /Columns.
func TestCCITTColumnsOfAnInlineMask(t *testing.T) {
	for _, cols := range []string{"2147483647", "1099511627776", "9223372036854775807"} {
		t.Run(cols, func(t *testing.T) {
			content := "q 100 0 0 100 0 0 cm BI /W 16 /H 8 /IM true /BPC 1 /F /CCF /DP << /K -1 /Columns " + cols + " >> ID \xff\xff\nEI Q"
			d, err := openCrafted(t, hardeningPDF(pageWith("", "", "<< >>", content)...))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			spent := allocatedBy(func() {
				withinDeadline(t, hardeningDeadline, func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("panic: %v", r)
						}
					}()
					d.Pages()[0].RenderImage(RenderOptions{DPI: 10})
				})
			})
			if spent > 64<<20 {
				t.Errorf("rendering allocated %d MiB", spent>>20)
			}
		})
	}
}

// ccittAfterLinear is the search the decoder made for every code: the first
// changing element past a0, looked for from the start of the row.
func ccittAfterLinear(at []int, a0 int) int {
	i := 0
	for i < len(at) && at[i] <= a0 {
		i++
	}
	return i
}

// TestCCITTReferenceLineLookup: finding the first changing element past a0
// by halving gives what the search from the start of the row gave, for rows
// in order and, as damaged data makes them, out of order.
func TestCCITTReferenceLineLookup(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for trial := 0; trial < 2000; trial++ {
		const cols = 40
		changes := make([]int, rng.Intn(30))
		for i := range changes {
			changes[i] = rng.Intn(cols + 1)
		}
		if trial%2 == 0 {
			sort.Ints(changes)
		}
		line := newCCITTLine(changes, cols)
		if ordered := sort.IntsAreSorted(line.at); ordered != (line.top == nil) {
			t.Fatalf("%v: in order %v, top %v", line.at, ordered, line.top)
		}
		for a0 := -1; a0 <= cols+1; a0++ {
			if got, want := line.after(a0), ccittAfterLinear(line.at, a0); got != want {
				t.Fatalf("%v after %d: index %d, want %d", line.at, a0, got, want)
			}
		}
	}
}

// TestCCITTDenseRowsDecodeInLinearTime: each code of a row searched the row
// above from its start, so a row of n changes took n*n/2 steps: 80,000
// changes half a second a row, 400,000 a quarter of a minute, from data that
// compresses to a few hundred bytes and is decoded when the file is opened.
func TestCCITTDenseRowsDecodeInLinearTime(t *testing.T) {
	const n, rows = 400000, 6
	data := faxDense(n, rows)
	withinDeadline(t, hardeningDeadline, func() {
		out, err := ccittDecode(data, ccittParams{k: -1, columns: n, rows: rows})
		if err != nil || len(out) != rows*n/8 {
			t.Errorf("%d bytes, err %v; want %d bytes", len(out), err, rows*n/8)
			return
		}
		for i, b := range out {
			if b != 0xaa { // white, black, white, black: white is 1
				t.Errorf("byte %d = %#x, want 0xaa", i, b)
				return
			}
		}
	})
}

// TestCCITTChangingElementsWithinTheLimit: a row is decoded to the columns
// its colour changes at, a machine word for each and as many again while it
// is the row above the next, where the row itself takes a bit a column. A
// megabyte of data made 128 of them, counted by no limit. They are held
// within what the limit has left.
func TestCCITTChangingElementsWithinTheLimit(t *testing.T) {
	const limit = 1 << 20
	// 400,000 changes: 6.4 MB of them for a row of 50 KB.
	if _, err := ccittDecode(faxDense(400000, 1), ccittParams{k: -1, columns: 400000, rows: 1, limit: limit}); !errors.Is(err, errDecodedTooLarge) {
		t.Errorf("400,000 changes under a limit of %d: err = %v, want errDecodedTooLarge", limit, err)
	}
	// In one dimension too.
	runs := packBits(strings.Repeat("000111"+"010", 200000))
	if _, err := ccittDecode(runs, ccittParams{k: 0, columns: 400000, rows: 1, limit: limit}); !errors.Is(err, errDecodedTooLarge) {
		t.Errorf("400,000 runs under a limit of %d: err = %v, want errDecodedTooLarge", limit, err)
	}
	// 4,000 changes a row are well within it.
	out, err := ccittDecode(faxDense(4000, 3), ccittParams{k: -1, columns: 4000, rows: 3, limit: limit})
	if err != nil || len(out) != 1500 {
		t.Errorf("4,000 changes: %d bytes, err %v; want 1500", len(out), err)
	}
}

// TestCCITTRowWithMoreChangesThanTheRowAbove: the changing elements of a row
// are written into the array of the row two above, not of the row above,
// which the row is still being read against. Here the second row has four
// changes before it comes to the first of the row above it.
func TestCCITTRowWithMoreChangesThanTheRowAbove(t *testing.T) {
	data := packBits("001" + "001000" + "11" + "1" + // 12 white, 2 black, V0 to the end
		"001" + "000111" + "010" + "001" + "000111" + "010" + // white, black, white, black
		"1" + "1" + "1") // V0 to 12, to 14 and to the end
	want := []byte{0x00, 0x0c, 0x50, 0x0c}
	got, err := ccittDecode(data, ccittParams{k: -1, columns: 16, rows: 2, blackIs1: true})
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("decoded % x, err %v; want % x", got, err, want)
	}
	// The planes of a JBIG2 halftone are read by the same rows.
	pos := 0
	plane := jbig2MMRDecodeAdvance(nil, data, &pos, 16, 2)
	for y := range plane {
		for x, v := range plane[y] {
			if bit := want[y*2+x/8] >> uint(7-x%8) & 1; v != bit {
				t.Fatalf("halftone plane: pixel %d of row %d = %d, want %d", x, y, v, bit)
			}
		}
	}
	if len(plane) != 2 {
		t.Errorf("halftone plane of %d rows, want 2", len(plane))
	}
}

// TestCCITTSetBits: a run is written a byte at a time where it was written
// bit by bit.
func TestCCITTSetBits(t *testing.T) {
	for from := 0; from <= 40; from++ {
		for to := 0; to <= 40; to++ {
			got, want := make([]byte, 5), make([]byte, 5)
			got[2], want[2] = 0x24, 0x24 // bits already set stay
			ccittSetBits(got, from, to)
			for x := from; x < to; x++ {
				want[x>>3] |= 0x80 >> uint(x&7)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("bits %d to %d: % x, want % x", from, to, got, want)
			}
		}
	}
}
