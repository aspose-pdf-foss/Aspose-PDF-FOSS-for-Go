// SPDX-License-Identifier: MIT

package asposepdf

// CCITTFaxDecode (ITU-T T.4 / T.6) decompresses Group 3/4 fax data, the codec
// PDF uses for 1-bit scanned images and image masks (e.g. logos). This file
// implements Group 4 (pure two-dimensional, /K < 0) — by far the most common in
// PDF — Group 3 1-D (/K = 0) and mixed 1-D/2-D Group 3 (/K > 0), where a tag
// bit before each row says which of the two it is coded in. The uncompressed
// mode extension is not handled. Output is packed 1 bit per pixel, MSB-first,
// one row per scanline, 0 = white unless /BlackIs1 is true.

// ccittParams are the relevant /DecodeParms entries.
type ccittParams struct {
	k         int
	columns   int
	rows      int
	blackIs1  bool
	byteAlign bool
	endOfLine bool // with byteAlign: rows follow EOLs, which the fill bits are in front of
	// limit bounds the decoded bytes (0: maxDecodedStream). A row of white
	// takes a bit or so, so a kilobyte of data could decode to a gigabyte
	// past any limit the other filters keep (GHSA-rjcr-8c3j-4jpm). The
	// changing elements of the row being decoded are held within it too.
	limit int
}

// ccittChangeBytes is what a changing element of a row is counted as against
// the limit: a machine word in the row and one more while the row is the
// reference line of the next. ccittFreeChanges of them are not counted, so
// that a row is not refused for them where the limit has room for the row
// and little more.
const (
	ccittChangeBytes = 16
	ccittFreeChanges = 1 << 12
)

// ccittFilter reads the /DecodeParms (and the image /Height as a fallback for
// /Rows) and runs the decoder.
func ccittFilter(data []byte, parms, streamDict pdfDict, limit int) ([]byte, error) {
	p := ccittParams{columns: 1728, limit: limit}
	if parms != nil {
		if v, ok := parms["/K"]; ok {
			p.k = toInt(v)
		}
		if v, ok := parms["/Columns"]; ok {
			p.columns = toInt(v)
		}
		if v, ok := parms["/Rows"]; ok {
			p.rows = toInt(v)
		}
		p.blackIs1 = toBool(parms["/BlackIs1"])
		p.byteAlign = toBool(parms["/EncodedByteAlign"])
		p.endOfLine = toBool(parms["/EndOfLine"])
	}
	// /EndOfBlock, true unless said otherwise, has the data end where its
	// end-of-block pattern is and overrides /Rows (ISO 32000-1 Table 11), so
	// /Rows does not cut short an image whose /Height is larger; the height
	// of the image is as far as any row is used.
	endOfBlock := true
	if v, ok := parms["/EndOfBlock"].(bool); ok {
		endOfBlock = v
	}
	if streamDict != nil {
		if h := toInt(streamDict["/Height"]); p.rows <= 0 || endOfBlock && h > p.rows {
			p.rows = h
		}
	}
	return ccittDecode(data, p)
}

// toBool coerces a pdfValue to bool (PDF boolean).
func toBool(v pdfValue) bool {
	b, _ := v.(bool)
	return b
}

// ccittDecode decompresses CCITT fax data into packed 1-bpp rows.
func ccittDecode(data []byte, p ccittParams) ([]byte, error) {
	if p.columns <= 0 {
		p.columns = 1728
	}
	limit := p.limit
	if limit <= 0 {
		limit = maxDecodedStream
	}
	br := &ccittBits{data: data}
	cols := p.columns
	// /Columns is the file's: a row is not allocated before it is known to
	// fit, and neither is a row of an image whose rows cannot all fit. A row
	// was allocated first and counted after, so two bytes of data took what
	// /Columns said, up to all the memory there is (GHSA-fgj2-qh4m-rqwc).
	// (cols+7)/8 overflows for the largest values.
	rowBytes := cols / 8
	if cols%8 != 0 {
		rowBytes++
	}
	if rowBytes > limit || p.rows > limit/rowBytes {
		return nil, errDecodedTooLarge
	}
	var out []byte

	// Reference line: changing-element positions, terminated by two cols. The
	// imaginary line above the first row is all white.
	ref := newCCITTLine(nil, cols)
	var spare []int // the row before the reference line, for the next row's elements
	rowsDone := 0
	for {
		if p.rows > 0 && rowsDone >= p.rows {
			break
		}
		// A row may follow EOL codes (000000000001), the fill bits before one
		// counted as its own, and several in a row: a leading one, and the
		// six that end the data. Without stepping over them the first row
		// meets an EOL where a run is expected and the page comes out black
		// (39646.pdf). Byte-aligned data starts a row on a byte boundary; where
		// it has EOLs the fill is before the EOL, which is found from where
		// the last row ended (aligning first would cut into an EOL that ends
		// on the boundary, and data said to be aligned is not always).
		aligned := !p.byteAlign || rowsDone == 0
		if !aligned && !p.endOfLine {
			br.align()
			aligned = true
		}
		// Mixed Group 3 tags each row, after its EOL when there is one:
		// 1 for a row coded in one dimension, 0 for two.
		k, tagged := p.k, false
		for br.skipEOL() {
			aligned = true
			if p.k > 0 {
				k, tagged = br.bit()-1, true
			}
		}
		if !aligned {
			br.align()
		}
		if p.k > 0 && !tagged {
			k = br.bit() - 1
		}
		// The changing elements are working memory the output does not show,
		// 128 times the data they are read from; they are held within what
		// the limit has left after the row.
		room := limit - len(out) - rowBytes
		cur, ok, err := ccittDecodeRow(br, ref, cols, k, ccittFreeChanges+max(room, 0)/ccittChangeBytes, spare)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		if room < 0 {
			return nil, errDecodedTooLarge
		}
		// Emit the row from its changing elements (runs alternate white→black…),
		// in place at the end of the output.
		out = append(out, make([]byte, rowBytes)...)
		row := out[len(out)-rowBytes:]
		color := byte(0) // 0 = white
		pos := 0
		for _, c := range cur {
			if c > cols {
				c = cols
			}
			if color == 1 {
				ccittSetBits(row, pos, c)
			}
			pos = c
			color ^= 1
			if pos >= cols {
				break
			}
		}
		// PDF convention: a set bit is black only when /BlackIs1; default the
		// packed "1" we wrote for black must become 0 (black) unless BlackIs1.
		if !p.blackIs1 {
			for i := range row {
				row[i] = ^row[i]
			}
		}
		rowsDone++
		spare = ref.at
		ref = newCCITTLine(cur, cols)
		if p.rows <= 0 && br.eof() {
			break
		}
		if rowsDone > 1<<20 { // safety
			break
		}
	}
	return out, nil
}

// ccittDecodeRow decodes one scanline into a slice of changing-element columns:
// with k < 0 by the 2-D modes against the reference line, with k == 0 as
// alternating white and black runs. The EOLs before the row are the caller's.
// A row of more than most changing elements is refused with
// errDecodedTooLarge. The elements are written into buf, which is not the
// reference line's, when it has room.
func ccittDecodeRow(br *ccittBits, ref ccittLine, cols, k, most int, buf []int) ([]int, bool, error) {
	if br.eof() {
		return nil, false, nil
	}
	cur := buf[:0]
	a0 := -1
	color := 0 // 0 white, 1 black

	if k == 0 { // one-dimensional
		pos := 0
		for pos < cols {
			run, ok := ccittRun(br, color)
			if !ok {
				if pos == 0 {
					return nil, false, nil
				}
				break
			}
			pos += run
			if pos > cols {
				pos = cols
			}
			if len(cur) >= most {
				return nil, false, errDecodedTooLarge
			}
			cur = append(cur, pos)
			color ^= 1
		}
		return cur, true, nil
	}

	for a0 < cols {
		mode, ok := ccittMode(br)
		if !ok {
			if len(cur) == 0 {
				return nil, false, nil
			}
			break
		}
		if len(cur)+2 > most {
			return nil, false, errDecodedTooLarge
		}
		b1, b2 := ccittB1B2(ref, a0, color, cols)
		switch mode {
		case modePass:
			a0 = b2
		case modeHoriz:
			r1, ok1 := ccittRun(br, color)
			r2, ok2 := ccittRun(br, color^1)
			if !ok1 || !ok2 {
				return cur, len(cur) > 0, nil
			}
			start := a0
			if start < 0 {
				start = 0
			}
			a1 := start + r1
			a2 := a1 + r2
			if a1 > cols {
				a1 = cols
			}
			if a2 > cols {
				a2 = cols
			}
			cur = append(cur, a1, a2)
			a0 = a2
		case modeV0, modeVR1, modeVR2, modeVR3, modeVL1, modeVL2, modeVL3:
			a1 := b1 + ccittVDelta(mode)
			if a1 < 0 {
				a1 = 0
			}
			if a1 > cols {
				a1 = cols
			}
			cur = append(cur, a1)
			a0 = a1
			color ^= 1
		default:
			return cur, len(cur) > 0, nil
		}
	}
	return cur, true, nil
}

// ccittLine is a decoded row as the reference line of the next: the columns
// its colour changes at, then cols twice.
type ccittLine struct {
	at []int
	// top[i] is the largest of at[:i+1], kept when at is not in ascending
	// order, which damaged data makes it: the first element past a column
	// is then found in top, where it is at the same index.
	top []int
}

// newCCITTLine makes the reference line of a row's changing elements, in
// their own array where it has room for the two more.
func newCCITTLine(changes []int, cols int) ccittLine {
	l := ccittLine{at: append(changes, cols, cols)}
	for i := 1; i < len(l.at); i++ {
		if l.at[i] < l.at[i-1] {
			l.top = make([]int, len(l.at))
			l.top[0] = l.at[0]
			for j := 1; j < len(l.at); j++ {
				l.top[j] = max(l.top[j-1], l.at[j])
			}
			break
		}
	}
	return l
}

// after returns the index of the first changing element past a0, counted
// from the start of the row, or the number of elements when there is none.
// It was looked for from the start of the row for every code, so a row of n
// changes took n*n/2 steps: data of a megabyte, a few hundred bytes once
// compressed, took hours when the file was opened.
func (l ccittLine) after(a0 int) int {
	s := l.top
	if s == nil {
		s = l.at
	}
	lo, hi := 0, len(s)
	for lo < hi {
		if mid := int(uint(lo+hi) >> 1); s[mid] <= a0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// ccittSetBits sets the bits from to to-1 of a packed row, the first bit of a
// byte being its highest.
func ccittSetBits(row []byte, from, to int) {
	if from >= to {
		return
	}
	first, last := from>>3, (to-1)>>3
	head := byte(0xff) >> uint(from&7)
	tail := byte(0xff) << uint(7-((to-1)&7))
	if first == last {
		row[first] |= head & tail
		return
	}
	row[first] |= head
	for i := first + 1; i < last; i++ {
		row[i] = 0xff
	}
	row[last] |= tail
}

// ccittB1B2 returns b1 (first changing element on the reference line right of a0
// with colour opposite to the current colour) and b2 (the next one).
func ccittB1B2(line ccittLine, a0, color, cols int) (int, int) {
	// Changing elements in ref alternate starting with the first being a white→
	// black transition (index 0 has colour "black to its right"). The colour to
	// the right of ref[i] is (i odd ? white : black); b1 must be a transition to
	// the colour opposite the current coding colour, i.e. its index parity must
	// make the element a changing element of colour != color.
	ref := line.at
	i := line.after(a0)
	// ref[i] is the first changing element strictly right of a0. Ensure its
	// colour (parity) is opposite to current: element index parity even means a
	// transition from white→black (b1 for current white). If parity mismatches,
	// step one more.
	if (i & 1) != color {
		i++
	}
	b1 := cols
	if i < len(ref) {
		b1 = ref[i]
	}
	b2 := cols
	if i+1 < len(ref) {
		b2 = ref[i+1]
	}
	return b1, b2
}

// ccitt 2-D mode constants.
const (
	modePass = iota
	modeHoriz
	modeV0
	modeVR1
	modeVR2
	modeVR3
	modeVL1
	modeVL2
	modeVL3
)

func ccittVDelta(mode int) int {
	switch mode {
	case modeVR1:
		return 1
	case modeVR2:
		return 2
	case modeVR3:
		return 3
	case modeVL1:
		return -1
	case modeVL2:
		return -2
	case modeVL3:
		return -3
	}
	return 0 // V0
}

// ccittMode reads a 2-D mode code.
func ccittMode(br *ccittBits) (int, bool) {
	if br.bit() == 1 {
		return modeV0, true // 1
	}
	// 0…
	if br.bit() == 1 { // 01x
		if br.bit() == 1 {
			return modeVR1, true // 011
		}
		return modeVL1, true // 010
	}
	if br.bit() == 1 { // 001
		return modeHoriz, true
	}
	if br.bit() == 1 { // 0001
		return modePass, true
	}
	if br.bit() == 1 { // 00001x
		if br.bit() == 1 {
			return modeVR2, true // 000011
		}
		return modeVL2, true // 000010
	}
	if br.bit() == 1 { // 000001x
		if br.bit() == 1 {
			return modeVR3, true // 0000011
		}
		return modeVL3, true // 0000010
	}
	return 0, false // extension / EOL / end of data
}

// ccittRun reads a complete run length (makeup codes accumulate, terminating
// code < 64 ends it) for the given colour (0 white, 1 black).
func ccittRun(br *ccittBits, color int) (int, bool) {
	total := 0
	for {
		var v int
		var ok bool
		if color == 0 {
			v, ok = ccittReadCode(br, whiteCodes)
		} else {
			v, ok = ccittReadCode(br, blackCodes)
		}
		if !ok {
			return 0, false
		}
		total += v
		if v < 64 { // terminating code
			return total, true
		}
		// makeup code (>=64): keep reading.
		if total > 1<<20 {
			return 0, false
		}
	}
}

// ccittReadCode matches the bit stream against a Huffman table, reading up to 14
// bits. The table maps key = (nbits<<16 | code) → run length.
func ccittReadCode(br *ccittBits, table map[uint32]int) (int, bool) {
	code := uint32(0)
	for n := 1; n <= 14; n++ {
		if br.eof() {
			return 0, false
		}
		code = code<<1 | uint32(br.bit())
		if v, ok := table[uint32(n)<<16|code]; ok {
			return v, true
		}
	}
	return 0, false
}

// ccittBits is an MSB-first bit reader over the encoded data.
type ccittBits struct {
	data []byte
	pos  int  // byte index
	bitn uint // bits consumed in current byte (0..7)
}

func (b *ccittBits) eof() bool { return b.pos >= len(b.data) }

func (b *ccittBits) bit() int {
	if b.pos >= len(b.data) {
		return 0
	}
	v := int(b.data[b.pos]>>(7-b.bitn)) & 1
	b.bitn++
	if b.bitn == 8 {
		b.bitn = 0
		b.pos++
	}
	return v
}

func (b *ccittBits) align() {
	if b.bitn != 0 {
		b.bitn = 0
		b.pos++
	}
}

// skipEOL consumes a single EOL code at the current position and reports
// whether one was present. An EOL is at least 11 zero bits (fill bits add
// more) terminated by a 1; no valid white/black run code carries 11 leading
// zeros, so the test is unambiguous. If the bits at the cursor are not an EOL,
// the cursor is restored and false is returned.
func (b *ccittBits) skipEOL() bool {
	savePos, saveBit := b.pos, b.bitn
	zeros := 0
	for !b.eof() {
		if b.bit() == 1 {
			if zeros >= 11 {
				return true
			}
			b.pos, b.bitn = savePos, saveBit
			return false
		}
		zeros++
		if zeros > 64 { // runaway guard (padding / trailing zeros)
			b.pos, b.bitn = savePos, saveBit
			return false
		}
	}
	b.pos, b.bitn = savePos, saveBit
	return false
}
