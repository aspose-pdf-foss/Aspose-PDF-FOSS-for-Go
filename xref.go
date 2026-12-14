// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

// xrefTable holds all cross-reference entries for a document.
type xrefTable struct {
	entries map[int]xrefEntry
}

func newXrefTable() *xrefTable {
	return &xrefTable{entries: make(map[int]xrefEntry)}
}

// parseXRef reads the cross-reference table starting from startxref offset.
// It handles both traditional xref tables and cross-reference streams (PDF 1.5+).
// The streams are decoded within budget.
func parseXRef(data []byte, startOffset int64, budget *openBudget) (*xrefTable, pdfDict, error) {
	table := newXrefTable()
	var trailer pdfDict

	// May be chained via /Prev; process all.
	offsets := []int64{startOffset}
	visited := map[int64]bool{}

	for len(offsets) > 0 {
		off := offsets[len(offsets)-1]
		offsets = offsets[:len(offsets)-1]

		if visited[off] {
			continue
		}
		visited[off] = true

		var t pdfDict
		var err error

		if isXRefStream(data, off) {
			t, err = parseXRefStream(data, off, table, budget)
		} else {
			t, err = parseHybridSection(data, off, table, budget)
		}
		if err != nil {
			return nil, nil, err
		}

		if trailer == nil {
			trailer = t
		}

		if prev, ok := t["/Prev"]; ok {
			var prevOff int64
			switch v := prev.(type) {
			case int:
				prevOff = int64(v)
			case float64:
				prevOff = int64(v)
			}
			if prevOff > 0 {
				offsets = append(offsets, prevOff)
			}
		}
	}

	return table, trailer, nil
}

// entryIsFree reports whether an entry written as in use is a free one: object
// number 0, which heads the list of free entries and is never an object (ISO
// 32000-1 §7.5.4), and an entry at offset 0, where the file's header is. Some
// producers write "0000000000 00000 n" for an object they left out. Read as
// written, it named the first object of the file, whatever its number, under
// a second number.
func entryIsFree(num int, offset int64) bool {
	return num == 0 || offset == 0
}

// isXRefStream checks if the data at offset starts with an indirect object
// (not an "xref" keyword), meaning it's a cross-reference stream.
func isXRefStream(data []byte, offset int64) bool {
	l := newLexerAt(data, int(offset))
	l.skipWS()
	tok, _ := l.Next()
	if tok.kind == tokKeyword && string(tok.raw) == "xref" {
		return false
	}
	return true
}

// sectionIsXRefStream reports whether the bytes at off are really a
// cross-reference stream: an indirect object whose dictionary carries
// /Type /XRef. Unlike isXRefStream — a cheap "not the xref keyword" test
// used while walking a /Prev chain, where anything else is assumed to be a
// stream — this fully parses the object, so a damaged file whose startxref
// is off by a few bytes (landing on an ordinary object, or nothing at all)
// is correctly reported as not a cross-reference stream instead of getting
// one appended on top of a section a strict reader cannot parse. Used by
// appendRevision to decide whether an appended incremental revision should
// use a classic table or a stream, matching the previous section's kind.
func sectionIsXRefStream(data []byte, off int64) bool {
	if off < 0 || off >= int64(len(data)) {
		return false
	}
	obj, err := parseIndirectObjectBudget(data, off, noEagerDecode()) // the dictionary is all that is asked
	if err != nil {
		return false
	}
	st, ok := obj.Value.(*pdfStream)
	if !ok {
		return false
	}
	return dictGetName(st.Dict, "/Type") == "/XRef"
}

// parseXRefTable parses a traditional xref table and returns the trailer dict.
// parseHybridSection reads a classic cross-reference section and, when its
// trailer names a cross-reference stream with /XRefStm, that stream too, as
// one section (ISO 32000-1 §7.5.8.4): a hybrid-reference file lists the
// objects it keeps in object streams as free in the table, so readers before
// PDF 1.5 skip them, and gives their real entries in the stream. The stream's
// entries take the place of free or missing ones in the table; entries of a
// later section, already in table, still win. /XRefStm was not read, so such
// objects stayed free and a corpus file's page tree was lost (pdf-go-47d9). A
// stream that does not parse is ignored, as a pre-1.5 reader would.
func parseHybridSection(data []byte, offset int64, table *xrefTable, budget *openBudget) (pdfDict, error) {
	sec := newXrefTable()
	t, err := parseXRefTable(data, offset, sec)
	if err != nil {
		return nil, err
	}
	if at := int64(toInt(t["/XRefStm"])); at > 0 && at < int64(len(data)) {
		st := newXrefTable()
		if _, err := parseXRefStream(data, at, st, budget); err == nil {
			for num, e := range st.entries {
				if cur, ok := sec.entries[num]; !ok || cur.Free {
					sec.entries[num] = e
				}
			}
		}
	}
	for num, e := range sec.entries {
		if _, ok := table.entries[num]; !ok {
			table.entries[num] = e
		}
	}
	return t, nil
}

func parseXRefTable(data []byte, offset int64, table *xrefTable) (pdfDict, error) {
	l := newLexerAt(data, int(offset))

	tok, err := l.Next()
	if err != nil || string(tok.raw) != "xref" {
		return nil, fmt.Errorf("expected 'xref' at offset %d", offset)
	}

	for {
		l.skipWS()
		// peek: "trailer" or a subsection start
		kw := l.peekKeyword()
		if kw == "trailer" {
			break
		}

		// subsection: "startObj count"
		tok1, _ := l.Next()
		tok2, _ := l.Next()
		if tok1.kind != tokInt || tok2.kind != tokInt {
			return nil, fmt.Errorf("invalid xref subsection header")
		}
		startObj, _ := strconv.Atoi(string(tok1.raw))
		count, _ := strconv.Atoi(string(tok2.raw))

		// Skip past the newline that ends the subsection header line.
		l.skipLine()

		for i := 0; i < count; i++ {
			// Each entry is exactly 20 bytes per spec.
			// Be lenient: read up to the next end-of-line so 20- or 21-byte
			// variants and any of the three line-ending conventions (LF, CR,
			// or CRLF — classic-Mac CR-only xrefs occur in the wild) work.
			lineStart := l.pos
			for l.pos < len(data) && l.data[l.pos] != '\n' && l.data[l.pos] != '\r' {
				l.pos++
			}
			entry := string(data[lineStart:l.pos])
			if l.pos < len(data) && l.data[l.pos] == '\r' {
				l.pos++ // skip CR
			}
			if l.pos < len(data) && l.data[l.pos] == '\n' {
				l.pos++ // skip LF (handles both CRLF and lone LF)
			}

			parts := strings.Fields(entry)
			if len(parts) < 3 {
				continue
			}
			offset, _ := strconv.ParseInt(parts[0], 10, 64)
			// gen, _ := strconv.Atoi(parts[1])
			flag := parts[2]
			objNum := startObj + i

			if _, exists := table.entries[objNum]; exists {
				continue // later xref tables take precedence; skip older
			}

			if flag == "f" || entryIsFree(objNum, offset) {
				table.entries[objNum] = xrefEntry{Free: true}
			} else {
				table.entries[objNum] = xrefEntry{Offset: offset}
			}
		}
	}

	// Read trailer dict
	tok, err = l.Next() // consume "trailer"
	if err != nil || string(tok.raw) != "trailer" {
		return nil, fmt.Errorf("expected 'trailer'")
	}
	l.skipWS()
	val, err := parseValue(l)
	if err != nil {
		return nil, fmt.Errorf("trailer dict: %w", err)
	}
	d, ok := val.(pdfDict)
	if !ok {
		return nil, fmt.Errorf("trailer is not a dict")
	}
	return d, nil
}

// parseXRefStream parses a cross-reference stream object (PDF 1.5+). Its data
// is decoded here, within what its entries need and within budget (nil: the
// per-stream limit alone): it used to be decoded whole as the object was
// parsed, up to maxEagerDecode, or past that when used, up to
// maxDecodedStream, and charged to nothing, once for every section of a /Prev
// chain, so a file of 1.5 KB took 2 GB to open (GHSA-j4cj-9rcv-35mc point 1).
// The entries it lists are charged to the budget's rows, and a stream listing
// more than are left is refused, so the table is rebuilt from the objects
// the file does hold.
func parseXRefStream(data []byte, offset int64, table *xrefTable, budget *openBudget) (pdfDict, error) {
	obj, err := parseIndirectObjectBudget(data, offset, noEagerDecode())
	if err != nil {
		return nil, fmt.Errorf("xref stream object: %w", err)
	}
	s, ok := obj.Value.(*pdfStream)
	if !ok {
		return nil, fmt.Errorf("xref stream is not a stream")
	}

	d := s.Dict

	// Parse /W field: [w1 w2 w3] — widths of each field in bytes
	wVal, ok := d["/W"]
	if !ok {
		return nil, fmt.Errorf("xref stream missing /W")
	}
	wArr, ok := wVal.(pdfArray)
	if !ok || len(wArr) != 3 {
		return nil, fmt.Errorf("xref stream /W must be array of 3")
	}
	w := [3]int{toInt(wArr[0]), toInt(wArr[1]), toInt(wArr[2])}
	// A field is read into 8 bytes; a wider or negative one indexed out of
	// range (GHSA-rfwg-hxcj-7pp5 point 6).
	for _, n := range w {
		if n < 0 || n > 8 {
			return nil, fmt.Errorf("xref stream /W field width %d out of range 0..8", n)
		}
	}
	entrySize := w[0] + w[1] + w[2]
	if entrySize == 0 {
		return d, nil
	}

	// Parse /Index field: [start count start count ...]; default [0 /Size]
	size := dictGetInt(d, "/Size")
	var indexes []int
	if idxVal, ok := d["/Index"]; ok {
		if arr, ok := idxVal.(pdfArray); ok {
			for _, v := range arr {
				indexes = append(indexes, toInt(v))
			}
		}
	}
	if len(indexes) == 0 {
		indexes = []int{0, size}
	}

	var structure *eagerBudget
	if budget != nil {
		rows := 0
		for i := 1; i < len(indexes) && rows <= budget.rows; i += 2 {
			if n := indexes[i]; n > 0 {
				rows += min(n, budget.rows+1)
			}
		}
		if rows > budget.rows {
			return nil, fmt.Errorf("xref stream: more entries than a file of %d bytes holds", len(data))
		}
		budget.rows -= rows
		structure = budget.structure
	}
	streamData, err := xrefStreamData(s, entrySize, indexes, structure)
	if err != nil {
		return nil, fmt.Errorf("xref stream: %w", err)
	}
	pos := 0

	for i := 0; i+1 < len(indexes); i += 2 {
		startObj := indexes[i]
		count := indexes[i+1]

		for j := 0; j < count; j++ {
			if pos+entrySize > len(streamData) {
				return nil, fmt.Errorf("xref stream data truncated")
			}
			raw := streamData[pos : pos+entrySize]
			pos += entrySize

			objNum := startObj + j
			if _, exists := table.entries[objNum]; exists {
				continue
			}

			f1 := readField(raw, 0, w[0])
			f2 := readField(raw, w[0], w[1])
			f3 := readField(raw, w[0]+w[1], w[2])

			entryType := 1 // default when w[0]==0
			if w[0] > 0 {
				entryType = f1
			}

			switch entryType {
			case 0: // free
				table.entries[objNum] = xrefEntry{Free: true}
			case 1: // uncompressed
				if entryIsFree(objNum, int64(f2)) {
					table.entries[objNum] = xrefEntry{Free: true}
					break
				}
				table.entries[objNum] = xrefEntry{Offset: int64(f2)}
			case 2: // compressed in object stream
				table.entries[objNum] = xrefEntry{
					Compressed:   true,
					StreamObjNum: f2,
					StreamIndex:  f3,
				}
			}
		}
	}

	return d, nil
}

// xrefStreamSlack is how far past what its entries need a cross-reference
// stream may decode: the rows of a PNG predictor are a byte longer than the
// entries, and a stream with data after its last entry is read as it always
// was, the rest ignored.
const xrefStreamSlack = 64 << 10

// xrefStreamData decodes a cross-reference stream's data: at most the bytes
// its entries take, twice over and xrefStreamSlack more, within budget. A
// stream that lists no entry is not decoded at all.
func xrefStreamData(s *pdfStream, entrySize int, indexes []int, budget *eagerBudget) ([]byte, error) {
	entries := 0
	for i := 1; i < len(indexes); i += 2 {
		if n := indexes[i]; n > 0 {
			entries = min(entries+min(n, maxEagerDecode), maxEagerDecode)
		}
	}
	if entries == 0 || s.Decoded {
		return s.Data, nil
	}
	limit := min(maxEagerDecode, 2*entries*entrySize+xrefStreamSlack)
	if budget != nil {
		limit = min(limit, budget.left)
	}
	if limit <= 0 {
		return nil, fmt.Errorf("past the open budget")
	}
	out, spent, err := decodeStreamSpent(s.Dict, s.Data, limit)
	if budget != nil {
		budget.left -= spent
	}
	return out, err
}

// readField reads an integer of `width` bytes from data starting at offset.
func readField(data []byte, offset, width int) int {
	if width == 0 {
		return 0
	}
	var buf [8]byte
	copy(buf[8-width:], data[offset:offset+width])
	return int(binary.BigEndian.Uint64(buf[:]))
}

func toInt(v pdfValue) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}

// findStartXRef searches backward from end of file for "startxref" and returns the offset.
func findStartXRef(data []byte) (int64, error) {
	// The spec puts startxref near the end, but some files append data after
	// %%EOF (incremental updates, embedded signatures/certificates) that
	// pushes it past the conventional last-1024-byte window. Take the last
	// "startxref" anywhere in the file; the offset is bounds-checked below,
	// and a bad value falls through to xref reconstruction.
	idx := bytes.LastIndex(data, []byte("startxref"))
	if idx < 0 {
		return 0, fmt.Errorf("startxref not found")
	}

	l := newLexerAt(data, idx+len("startxref"))
	tok, err := l.Next()
	if err != nil || tok.kind != tokInt {
		return 0, fmt.Errorf("invalid startxref value")
	}
	off, _ := strconv.ParseInt(string(tok.raw), 10, 64)
	if off < 0 || off >= int64(len(data)) {
		return 0, fmt.Errorf("startxref offset %d out of range", off)
	}
	return off, nil
}
