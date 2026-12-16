// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
)

// parseValue parses one PDF value from the lexer.
func parseValue(l *lexer) (pdfValue, error) {
	tok, err := l.Next()
	if err != nil {
		return nil, err
	}
	return parseValueFromToken(tok, l)
}

func parseValueFromToken(tok token, l *lexer) (pdfValue, error) {
	switch tok.kind {
	case tokEOF:
		return nil, io.EOF
	case tokNull:
		return pdfNull{}, nil
	case tokBool:
		return string(tok.raw) == "true", nil
	case tokInt:
		n, err := strconv.Atoi(string(tok.raw))
		if errors.Is(err, strconv.ErrRange) {
			// Past the range of an int the number is kept as a real, as readers
			// do. A 32-bit build could not open a file whose /Encrypt has
			// /P 4294967292, which is how a 64-bit build writes "all allowed".
			if f, ferr := strconv.ParseFloat(string(tok.raw), 64); ferr == nil {
				return f, nil
			}
		}
		if err != nil {
			return misspeltNumber(tok.raw, l), nil
		}
		// Could be start of a reference "n g R" — peek ahead.
		return tryParseRef(n, l)
	case tokReal:
		f, err := strconv.ParseFloat(string(tok.raw), 64)
		if err != nil {
			return misspeltNumber(tok.raw, l), nil
		}
		return f, nil
	case tokName:
		return pdfName(tok.raw), nil
	case tokString:
		return decodeLiteralString(tok.raw), nil
	case tokHexStr:
		return decodeHexString(tok.raw), nil
	case tokArrayOpen:
		return parseArray(l)
	case tokDictOpen:
		return parseDictOrStream(l)
	case tokKeyword:
		return pdfName(tok.raw), nil // treat unknown keywords as names
	default:
		return nil, fmt.Errorf("unexpected token %q", tok.raw)
	}
}

// misspeltNumber reads a token that begins as a number and is not one: the
// number it misspells in the two ways below, null in any other. It used to
// fail the value, and with the value the object it was in, which the document
// was then read without: a page whose boxes were written "595,276" was not
// among its pages, and a stream whose /Length could not be read was no stream.
//
// A minus sign after the first character is passed over, as Acrobat and
// pdf.js do ("0.00-25614825", a small negative coordinate). A comma between
// two digits of a number with no point is the point, written by a producer
// that formats numbers by the system's locale ("[0 0 595,276 841,89]"); as a
// thousands separator it would be a guess as good, and no file has been seen
// to write one. What is then not a plain decimal number is null: the value
// MuPDF gives such a token, and for a /Length the cue to look for endstream.
func misspeltNumber(raw []byte, l *lexer) pdfValue {
	digit := func(b byte) bool { return b >= '0' && b <= '9' }
	s := make([]byte, 0, len(raw))
	for i, b := range raw {
		switch {
		case digit(b), b == '.', i == 0 && (b == '-' || b == '+'):
		case b == '-':
			continue
		case b == ',' && i > 0 && digit(raw[i-1]) && i+1 < len(raw) && digit(raw[i+1]):
			b = '.'
		default:
			return pdfNull{}
		}
		s = append(s, b)
	}
	// Only a sign, digits and points are left, so what strconv takes is a
	// plain decimal number.
	if n, err := strconv.Atoi(string(s)); err == nil {
		v, _ := tryParseRef(n, l)
		return v
	}
	if f, err := strconv.ParseFloat(string(s), 64); err == nil {
		return f
	}
	return pdfNull{}
}

// tryParseRef tries to parse "n g R"; if next two tokens don't fit, returns n as int.
func tryParseRef(n int, l *lexer) (pdfValue, error) {
	savedPos := l.Pos()
	tok2, err := l.Next()
	if err != nil || tok2.kind != tokInt {
		l.pos = savedPos
		return n, nil
	}
	gen, err2 := strconv.Atoi(string(tok2.raw))
	if err2 != nil {
		l.pos = savedPos
		return n, nil
	}
	tok3, err3 := l.Next()
	if err3 != nil || tok3.kind != tokKeyword || string(tok3.raw) != "R" {
		l.pos = savedPos
		return n, nil
	}
	return pdfRef{Num: n, Gen: gen}, nil
}

func parseArray(l *lexer) (pdfArray, error) {
	if err := l.enterNested(); err != nil {
		return nil, err
	}
	defer l.leaveNested()
	var arr pdfArray
	for {
		at := l.pos
		tok, err := l.Next()
		if err != nil {
			return nil, err
		}
		if tok.kind == tokArrayClose {
			break
		}
		if tok.kind == tokEOF {
			return nil, fmt.Errorf("unexpected EOF in array")
		}
		if endsObject(tok) {
			l.pos = at // an array never closed ends with its object
			break
		}
		v, err := parseValueFromToken(tok, l)
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)
	}
	return arr, nil
}

func parseDictOrStream(l *lexer) (pdfValue, error) {
	d, err := parseDictBody(l)
	if err != nil {
		return nil, err
	}

	// Check if this dict is followed by "stream"
	if l.peekKeyword() == "stream" {
		l.skipToStreamData()
		streamData, err := readStreamData(l, d)
		if err != nil {
			return nil, err
		}
		// Only attempt filter decoding when a /Filter is present.
		// Streams without /Filter may still be encrypted (no filter to detect
		// that), so we must leave Decoded=false in that case so the decryption
		// pass in getObject can process the raw bytes before we mark them clean.
		if _, hasFilter := d["/Filter"]; !hasFilter {
			return &pdfStream{Dict: d, Data: streamData, Decoded: false}, nil
		}
		// Unsupported filter (e.g. DCTDecode/JPEG), or past the budget: the
		// raw bytes stay with the original /Filter, so the writer copies them
		// as they are. The file bytes are kept (as a subslice, so at no cost)
		// because a successful decode does not prove the stream was not
		// encrypted — see pdfStream.raw.
		st := &pdfStream{Dict: d, Data: streamData}
		l.eager.decode(st)
		if st.Decoded {
			st.raw = streamData
		}
		return st, nil
	}
	return d, nil
}

func parseDictBody(l *lexer) (pdfDict, error) {
	if err := l.enterNested(); err != nil {
		return nil, err
	}
	defer l.leaveNested()
	d := make(pdfDict)
	for {
		at := l.pos
		tok, err := l.Next()
		if err != nil {
			return nil, err
		}
		if tok.kind == tokDictClose {
			break
		}
		if tok.kind == tokEOF {
			return nil, fmt.Errorf("unexpected EOF in dict")
		}
		// A dictionary never closed ends with its object, keeping the entries
		// read so far. Taken as a key that is not a name, "endobj", the header
		// of the next object and its "<<" were skipped as key and value, so
		// the dictionary read on through the objects after it, one level
		// deeper at each, and a file of such objects took seconds and
		// gigabytes to open (GHSA-j4cj-9rcv-35mc point 6). An array did the
		// same (parseArray).
		if endsObject(tok) {
			l.pos = at
			break
		}
		if tok.kind != tokName {
			// A key that is not a name is skipped with the whole value it opens,
			// and the entries after it are kept, as readers do: it used to fail
			// the object, and one stray key in a page's resources lost the page
			// (pdf-go-2a12). A stray "]" opens nothing.
			if tok.kind == tokArrayClose {
				continue
			}
			if _, err := parseValueFromToken(tok, l); err != nil {
				return nil, l.inContext(err, "dict key %q", tok.raw)
			}
			continue
		}
		key := string(tok.raw)
		at = l.pos
		vtok, err := l.Next()
		if err != nil {
			return nil, l.inContext(err, "dict value for %s", key)
		}
		if endsObject(vtok) {
			l.pos = at // the object ends where the value should be
			break
		}
		if vtok.kind == tokDictClose {
			// So does the dictionary: its last key has no value, and is left
			// out. Read as the value, ">>" failed the object, and a document
			// whose information dictionary ended "/Keywords >>" had none.
			break
		}
		val, err := parseValueFromToken(vtok, l)
		if err != nil {
			return nil, l.inContext(err, "dict value for %s", key)
		}
		d[key] = val
	}
	return d, nil
}

// inContext says where in a value err arose, for the outermost levels only:
// said at every level, a value nested to the bound made an error of a line
// per level at each of them, two megabytes of text to refuse a kilobyte, and
// a file of such values took seconds to open (GHSA-j4cj-9rcv-35mc).
func (l *lexer) inContext(err error, format string, args ...any) error {
	if l.depth > 4 {
		return err
	}
	return fmt.Errorf(format+": %w", append(args, err)...)
}

// endsObject reports whether tok is a keyword no value holds: the end of the
// object being read, or the header of the next one.
func endsObject(tok token) bool {
	return tok.kind == tokKeyword && (string(tok.raw) == "endobj" || string(tok.raw) == "obj")
}

// readStreamData reads raw stream bytes for the current stream. It uses the
// integer /Length, direct or where a reference leads (valid per ISO 32000-1
// §7.3.8.2; l.lengthOf), when it is in range and the data end there;
// otherwise it falls back to scanning for the "endstream" keyword. The scan
// cannot tell an end of line before the keyword from data that end in one, so
// it takes away the last bytes of one stream in a hundred or so.
func readStreamData(l *lexer, d pdfDict) ([]byte, error) {
	length := -1
	switch v := d["/Length"].(type) {
	case int:
		length = v
	case float64:
		length = int(v)
	case pdfRef:
		if l.lengthOf != nil {
			length = l.lengthOf(v)
		}
	}

	// A usable /Length is taken verbatim — but only when "endstream"
	// actually follows the claimed data (allowing the optional EOL before it,
	// ISO 32000-1 §7.3.8.1). A wrong /Length that merely fits in the file
	// (e.g. a literal "/Length 1" in front of a 5 KB content stream) would
	// otherwise truncate the stream; verifying the terminator catches that and
	// falls through to the endstream scan, matching Acrobat/MuPDF/pdf.js.
	// length <= len-pos, not pos+length <= len: a /Length near MaxInt64
	// overflowed the sum past the check (GHSA-rfwg-hxcj-7pp5 point 6).
	if length >= 0 && length <= len(l.data)-l.pos && followedByEndstream(l.data, l.pos+length) {
		data := l.data[l.pos : l.pos+length]
		l.pos += length
		return data, nil
	}

	// Otherwise /Length is missing, wrong, out of range or not to be had here:
	// scan for the "endstream" keyword and take everything up to the single
	// end-of-line that precedes it.
	idx := streamEndIndex(l.data[l.pos:])
	if idx < 0 {
		return nil, fmt.Errorf("stream: no endstream marker found")
	}
	dataEnd := l.pos + idx
	if dataEnd > l.pos && l.data[dataEnd-1] == '\n' {
		dataEnd--
	}
	if dataEnd > l.pos && l.data[dataEnd-1] == '\r' {
		dataEnd--
	}
	data := l.data[l.pos:dataEnd]
	l.pos = l.pos + idx // leave the lexer at the "endstream" keyword
	return data, nil
}

// followedByEndstream reports whether the "endstream" keyword, whole or cut
// short (cutEndstream), begins at pos, after skipping the optional end-of-line
// (and any stray whitespace) that may separate the stream data from the
// keyword. Used to validate a direct /Length before trusting it.
func followedByEndstream(data []byte, pos int) bool {
	for pos < len(data) && isWhitespace(data[pos]) {
		pos++
	}
	return bytes.HasPrefix(data[pos:], []byte("endstream")) || cutEndstream(data, pos)
}

// cutEndstream reports whether the "endstream" keyword stands at pos cut
// short: "endstr", "endstre" or "endstrea" (or, for that matter, whole) and
// then white space or the end of the file, so not a longer word that starts
// the same. Some tool ends every
// stream it writes in "endstrea" (pdf-go-2ngy: three corpus files, the
// /Length of each stream right); with no "endstream" to find, every stream
// object of such a file was left out.
func cutEndstream(data []byte, pos int) bool {
	const kw = "endstream"
	n := 0
	for n < len(kw) && pos+n < len(data) && data[pos+n] == kw[n] {
		n++
	}
	if n < len("endstr") {
		return false
	}
	return pos+n == len(data) || isWhitespace(data[pos+n])
}

// streamEndIndex returns the offset within data of the "endstream" keyword that
// terminates the stream. Binary stream data (compressed or encrypted bytes) can
// contain a spurious "endstream" byte sequence; an indirect or wrong /Length
// forces us here without a reliable length, so a naive first-match scan can
// truncate the stream mid-data. The real terminator is "endstream" followed by
// the object's "endobj" (optionally separated by whitespace), so prefer the
// first match confirmed that way and fall back to the first match otherwise.
//
// The keyword cut short (cutEndstream) ends the stream too, but only confirmed
// by "endobj": a file that cuts it may still hold a whole "endstream" further
// on, at the end of another object's stream, and reading up to that one took
// the objects in between for stream data.
func streamEndIndex(data []byte) int {
	kw := []byte("endstream")
	first := -1
	for off := 0; ; {
		rel := bytes.Index(data[off:], kw[:len("endstr")])
		if rel < 0 {
			break
		}
		abs := off + rel
		off = abs + 1
		whole := bytes.HasPrefix(data[abs:], kw)
		if !whole && !cutEndstream(data, abs) {
			continue
		}
		if whole && first < 0 {
			first = abs
		}
		j := abs
		for j < len(data) && !isWhitespace(data[j]) && j-abs < len(kw) {
			j++
		}
		for j < len(data) && isWhitespace(data[j]) {
			j++
		}
		if bytes.HasPrefix(data[j:], []byte("endobj")) {
			return abs
		}
	}
	return first
}

// decodeStream decompresses stream data based on /Filter and /DecodeParms.
// maxDecodedStream bounds what one stream decodes to, and maxEagerDecode
// what a stream may decode to while the file is being parsed: a stream of a
// few hundred bytes can inflate to gigabytes (Flate twice over zeros), and
// every stream used to be decoded at open, referenced or not (GHSA-rfwg-
// hxcj-7pp5 point 5). A larger stream stays as stored and is decoded when
// used, as one with a filter this package does not decode is.
// maxDecodedStream also bounds a page's content streams together
// (Page.contentStreams). A variable only so tests can lower it.
var maxDecodedStream = 1 << 30

const maxEagerDecode = 64 << 20

// maxEagerTotal bounds what opening one document decodes in all: past it a
// stream is left as stored and decoded when used, like one past
// maxEagerDecode. Without it a few kilobytes of streams just under the
// per-stream limit kept gigabytes for the life of the document
// (GHSA-rjcr-8c3j-4jpm point 2). A variable only so tests can lower it.
var maxEagerTotal = 256 << 20

// eagerBudget is what is left of maxEagerTotal while a document is opened.
// A nil budget leaves only the per-stream limit.
type eagerBudget struct{ left int }

func newEagerBudget() *eagerBudget { return &eagerBudget{left: maxEagerTotal} }

// noEagerDecode is a budget with nothing in it: a stream parsed with it
// stays as stored. For a reader that wants the dictionary alone.
func noEagerDecode() *eagerBudget { return &eagerBudget{} }

// openBudget is what opening one document may decode, whatever it takes to
// open it: the file's own cross-reference table, the same counted from the
// header, a table rebuilt from the objects found. streams is for the streams
// decoded as they are parsed; past it they stay as stored and are decoded
// when used. structure is for the cross-reference streams and the object
// streams, which the objects are found through and so cannot be left for
// later: a file whose streams used up one budget would otherwise lose its
// objects. Each is maxEagerTotal.
//
// What the structure comes to is bounded by the size of the file as well,
// since all of it is read on open: rows is the entries the cross-reference
// streams may list, xrefRowsFloor and one for every two bytes of the file,
// and packed the bytes of object streams that may be read, however they were
// decoded, packedFloor and packedPerByte for every byte, up to
// maxEagerTotal. A file is the objects it stores, so its tables and object
// streams are not many times its size, while a crafted one of a kilobyte
// listed twenty million entries (9 s and 9 GB to open), and 10 KB held
// object streams of 480 MiB of digits, which parse into gigabytes (20 s).
// Of 10,694 documents the densest has a cross-reference entry for every 20
// bytes, and the object streams largest for their file decode to 10 times
// its size (0.7 MB in all), 5 times in a file over a megabyte.
//
// Every one of these used to be decoded outside the budget, or within one of
// its own: each cross-reference stream of a /Prev chain whole, up to
// maxDecodedStream, each object stream up to maxEagerDecode, and a rebuilt
// table read them all again, so a few kilobytes took seconds and gigabytes
// to open (GHSA-j4cj-9rcv-35mc points 1, 2 and 4).
type openBudget struct {
	streams   *eagerBudget
	structure *eagerBudget
	rows      int
	packed    int
	// bodies holds the object streams decoded so far by their stored data
	// (nil: one that does not decode), so a table rebuilt after the file's
	// own failed, which reads them up to three times over, pays once.
	bodies map[*byte][]byte
}

const (
	packedFloor   = 16 << 20
	packedPerByte = 32
	xrefRowsFloor = 1 << 19
)

// newOpenBudget returns the budget for opening a file of size bytes.
func newOpenBudget(size int) *openBudget {
	packed := maxEagerTotal
	if size < (packed-packedFloor)/packedPerByte {
		packed = packedFloor + packedPerByte*size
	}
	return &openBudget{
		streams:   newEagerBudget(),
		structure: newEagerBudget(),
		rows:      xrefRowsFloor + size/2,
		packed:    packed,
		bodies:    map[*byte][]byte{},
	}
}

// decode decodes st within the budget, leaving it as stored (Decoded
// false) when it does not fit or cannot be decoded.
func (b *eagerBudget) decode(st *pdfStream) {
	if st.Decoded {
		return
	}
	if _, ok := st.Dict["/Filter"]; !ok {
		return
	}
	limit := maxEagerDecode
	if b != nil {
		limit = min(limit, b.left)
	}
	if limit <= 0 {
		return
	}
	decoded, spent, err := decodeStreamSpent(st.Dict, st.Data, limit)
	// What decoding cost is charged whether or not it gave anything: a stream
	// decoding past the limit cost the limit to find out, so attempts on
	// streams too large stop once the budget is spent (GHSA-6246-g7hc-m9qm
	// point 1), and one whose later filter fails cost what the earlier ones
	// produced.
	if b != nil {
		b.left -= spent
	}
	if err != nil {
		return
	}
	st.Data, st.Decoded = decoded, true
}

// errDecodedTooLarge reports a stream decoding past its limit.
var errDecodedTooLarge = fmt.Errorf("decoded stream larger than the limit")

func decodeStream(d pdfDict, raw []byte) ([]byte, error) {
	return decodeStreamLimit(d, raw, maxDecodedStream)
}

// decodeStreamLimit is decodeStream refusing output past limit bytes, the
// filters of the chain taken together.
func decodeStreamLimit(d pdfDict, raw []byte, limit int) ([]byte, error) {
	data, _, err := decodeStreamSpent(d, raw, limit)
	return data, err
}

// decodeStreamSpent is decodeStreamLimit reporting what the decoding cost:
// the bytes its filters produced, and limit when they would have passed it.
// The limit is for the chain, not for each filter: a chain of filters each
// just within it cost the limit once per filter, and a chain whose later
// filter failed cost what the earlier ones produced while nothing was charged
// for it, so any number of such streams were decoded on open
// (GHSA-j4cj-9rcv-35mc).
func decodeStreamSpent(d pdfDict, raw []byte, limit int) (data []byte, spent int, err error) {
	data, spent, err = decodeStreamChain(d, raw, limit)
	if errors.Is(err, errDecodedTooLarge) {
		spent = limit
	}
	return data, spent, err
}

func decodeStreamChain(d pdfDict, raw []byte, limit int) ([]byte, int, error) {
	filterVal, ok := d["/Filter"]
	if !ok {
		return raw, 0, nil // uncompressed
	}
	// An indirect /Filter (e.g. /Filter 11 0 R) can't be resolved here — error
	// so the stream stays raw (Decoded=false) until resolveIndirectStreamFilters
	// materialises the reference after all objects are parsed. Returning raw
	// with nil error would wrongly mark the stream as decoded.
	if hasIndirectFilter(filterVal) {
		return nil, 0, fmt.Errorf("indirect /Filter reference")
	}
	// Likewise an indirect /DecodeParms (or /DP), e.g. /DecodeParms [107 0 R]:
	// decoding here would run with empty params (wrong /Columns, /K, /BlackIs1
	// for CCITT) and mis-mark the stream Decoded, blocking the post-pass that
	// would resolve the reference and decode correctly (39952.pdf).
	if hasIndirectParms(d["/DecodeParms"]) || hasIndirectParms(d["/DP"]) {
		return nil, 0, fmt.Errorf("indirect /DecodeParms reference")
	}

	filters := toFilterList(filterVal)
	params := toParamsList(d["/DecodeParms"], len(filters))

	data, spent := raw, 0
	for i, f := range filters {
		var err error
		room := limit - spent
		if room <= 0 {
			return nil, spent, errDecodedTooLarge
		}
		if f == "/CCITTFaxDecode" || f == "/CCF" {
			data, err = ccittFilter(data, params[i], d, room)
			if err != nil {
				return nil, spent, err
			}
			spent += len(data)
			continue
		}
		if f == "/LZWDecode" || f == "/LZW" {
			// Handled here rather than in applyFilter because /EarlyChange
			// lives in DecodeParms; the predictor block below still applies.
			data, err = lzwDecodeLimit(data, lzwEarlyChange(params[i]), room)
		} else {
			data, err = applyFilterLimit(f, data, room)
		}
		if err != nil {
			return nil, spent, err
		}
		spent += len(data)
		if params[i] != nil {
			if data, err = reversePredictor(params[i], data); err != nil {
				return nil, spent, err
			}
		}
	}
	return data, spent, nil
}

// reversePredictor undoes the predictor a stream was coded with before it was
// compressed (ISO 32000-1 §7.4.4.4): /Predictor 2, the TIFF one, and 10-15,
// the PNG ones. The TIFF predictor was not undone at all, so an image coded
// with it came out as the differences between its pixels, and was written
// that way, without its /DecodeParms, when the document was saved.
func reversePredictor(parms pdfDict, data []byte) ([]byte, error) {
	predictor := dictGetInt(parms, "/Predictor")
	if predictor != 2 && predictor < 10 {
		return data, nil
	}
	columns := dictGetInt(parms, "/Columns")
	if columns == 0 {
		columns = 1
	}
	colors := dictGetInt(parms, "/Colors")
	if colors == 0 {
		colors = 1
	}
	bpc := dictGetInt(parms, "/BitsPerComponent")
	if bpc == 0 {
		bpc = 8
	}
	// Values a file can make negative, zero or overflowing (/Columns -2
	// divided by zero) are refused (GHSA-rfwg-hxcj-7pp5 point 6).
	// The bits of a row are their product, which with each in its range
	// still passed an int on a 32-bit build: a negative row size and a panic
	// when the file was opened, or a row of no size the TIFF predictor never
	// got past. A row past 2^31 bits is refused on every build.
	tooWide := columns > 0 && colors > 0 && bpc > 0 && int64(columns)*int64(colors)*int64(bpc) > math.MaxInt32-7
	if columns < 1 || columns > 1<<24 || colors < 1 || colors > 32 || bpc < 1 || bpc > 16 || tooWide {
		kind := "PNG"
		if predictor == 2 {
			kind = "TIFF"
		}
		return nil, fmt.Errorf("%s predictor: /Columns %d /Colors %d /BitsPerComponent %d out of range", kind, columns, colors, bpc)
	}
	rowBytes := (columns*colors*bpc + 7) / 8
	if predictor == 2 {
		return applyTIFFPredictor(data, columns, colors, bpc), nil
	}
	// The sample to the left is a whole pixel back, its size rounded up to
	// bytes: two for three colours of four bits, which rounding down made one.
	return applyPNGPredictor(data, rowBytes, (colors*bpc+7)/8)
}

// applyTIFFPredictor reverses TIFF predictor 2: each sample was stored as its
// difference from the same component of the pixel to its left, row by row.
// Samples of 8 and 16 bits are added as numbers, smaller ones within their
// bits, the bits that pad a row to a whole byte left as they are. A last row
// cut short is undone as far as it goes.
func applyTIFFPredictor(data []byte, columns, colors, bpc int) []byte {
	if len(data) == 0 || bpc != 1 && bpc != 2 && bpc != 4 && bpc != 8 && bpc != 16 {
		return data
	}
	rowBytes := (columns*colors*bpc + 7) / 8
	out := make([]byte, len(data))
	for start := 0; start < len(data); start += rowBytes {
		in := data[start:min(start+rowBytes, len(data))]
		row := out[start : start+len(in)]
		switch bpc {
		case 8:
			for j := range in {
				row[j] = in[j]
				if j >= colors {
					row[j] += row[j-colors]
				}
			}
		case 16:
			copy(row, in)
			for j := 2 * colors; j+1 < len(in); j += 2 {
				v := uint16(in[j])<<8 | uint16(in[j+1])
				v += uint16(row[j-2*colors])<<8 | uint16(row[j-2*colors+1])
				row[j], row[j+1] = byte(v>>8), byte(v)
			}
		default:
			mask := byte(1)<<uint(bpc) - 1
			sample := func(b []byte, k int) byte {
				return b[k*bpc/8] >> uint(8-bpc-k*bpc%8) & mask
			}
			copy(row, in)
			for k := colors; k < columns*colors && (k+1)*bpc <= len(in)*8; k++ {
				v := sample(in, k)
				v = (v + sample(row, k-colors)) & mask
				shift := uint(8 - bpc - k*bpc%8)
				row[k*bpc/8] = row[k*bpc/8]&^(mask<<shift) | v<<shift
			}
		}
	}
	return out
}

// toParamsList returns a slice of DecodeParms dicts (one per filter).
func toParamsList(v pdfValue, n int) []pdfDict {
	params := make([]pdfDict, n)
	switch dv := v.(type) {
	case pdfDict:
		if n > 0 {
			params[0] = dv
		}
	case pdfArray:
		for i, item := range dv {
			if i >= n {
				break
			}
			if d, ok := item.(pdfDict); ok {
				params[i] = d
			}
		}
	}
	return params
}

// applyPNGPredictor reverses the PNG predictor applied before compression.
// data is the post-zlib bytes; each row is 1 filter-type byte + rowBytes data
// bytes (rowBytes = ceil(Columns·Colors·BitsPerComponent / 8)). bpp is the
// byte distance to the "left" reference sample (Colors·BitsPerComponent/8,
// min 1) — for an RGB8 image that is 3, not 1, per the PNG spec.
func applyPNGPredictor(data []byte, rowBytes, bpp int) ([]byte, error) {
	stride := rowBytes + 1
	// A last row cut short is undone as far as it goes: producers leave out
	// the padding of the last row, and refusing the stream for it lost the
	// whole image, shading or font.
	rows := (len(data) + stride - 1) / stride
	if len(data)%stride == 1 {
		rows-- // a filter type with no row behind it
	}
	if rows == 0 {
		// No row at all: nothing to allocate a row buffer for, which /Columns
		// can make a gigabyte (GHSA-rjcr-8c3j-4jpm point 4).
		return []byte{}, nil
	}
	out := make([]byte, len(data)-(len(data)+stride-1)/stride)
	prev := make([]byte, min(rowBytes, len(out)))

	for i := 0; i < rows; i++ {
		row := data[i*stride : min((i+1)*stride, len(data))]
		filterType := row[0]
		curr := row[1:]
		outRow := out[i*rowBytes : i*rowBytes+len(curr)]

		switch filterType {
		case 0: // None
			copy(outRow, curr)
		case 1: // Sub
			for j := range curr {
				a := byte(0)
				if j >= bpp {
					a = outRow[j-bpp]
				}
				outRow[j] = curr[j] + a
			}
		case 2: // Up
			for j := range curr {
				outRow[j] = curr[j] + prev[j]
			}
		case 3: // Average
			for j := range curr {
				a := byte(0)
				if j >= bpp {
					a = outRow[j-bpp]
				}
				outRow[j] = curr[j] + byte((int(a)+int(prev[j]))/2)
			}
		case 4: // Paeth
			for j := range curr {
				a := byte(0)
				c := byte(0)
				if j >= bpp {
					a = outRow[j-bpp]
					c = prev[j-bpp]
				}
				outRow[j] = curr[j] + paethPredictor(a, prev[j], c)
			}
		default:
			return nil, fmt.Errorf("unknown PNG row filter type %d", filterType)
		}
		copy(prev, outRow)
	}
	return out, nil
}

func paethPredictor(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa := p - int(a)
	if pa < 0 {
		pa = -pa
	}
	pb := p - int(b)
	if pb < 0 {
		pb = -pb
	}
	pc := p - int(c)
	if pc < 0 {
		pc = -pc
	}
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func toFilterList(v pdfValue) []string {
	switch fv := v.(type) {
	case pdfName:
		return []string{string(fv)}
	case pdfArray:
		var list []string
		for _, item := range fv {
			if n, ok := item.(pdfName); ok {
				list = append(list, string(n))
			}
		}
		return list
	}
	return nil
}

func applyFilter(filter string, data []byte) ([]byte, error) {
	return applyFilterLimit(filter, data, maxDecodedStream)
}

func applyFilterLimit(filter string, data []byte, limit int) ([]byte, error) {
	switch filter {
	case "/FlateDecode", "/Fl":
		return flateDecodeLimit(data, limit)
	case "/ASCIIHexDecode", "/AHx":
		return asciiHexDecode(data)
	case "/ASCII85Decode", "/A85":
		return ascii85DecodeLimit(data, limit)
	case "/RunLengthDecode", "/RL":
		return runLengthDecodeLimit(data, limit)
	case "/LZWDecode", "/LZW":
		return lzwDecodeLimit(data, 1, limit) // default /EarlyChange; decodeStream passes the real one
	default:
		return data, fmt.Errorf("unsupported filter: %s", filter)
	}
}

// runLengthDecode decodes RunLengthDecode data (ISO 32000-1 §7.4.5): a length
// byte n < 128 copies the next n+1 bytes literally; n > 128 repeats the next
// byte 257−n times; n == 128 is end-of-data.
func runLengthDecode(data []byte) ([]byte, error) {
	return runLengthDecodeLimit(data, maxDecodedStream)
}

// runLengthDecodeLimit is runLengthDecode stopping with errDecodedTooLarge
// once the output would pass limit bytes: a run expands two bytes into 128,
// so a stream within the limit before this filter is not within it after
// (GHSA-rfwg-hxcj-7pp5).
func runLengthDecodeLimit(data []byte, limit int) ([]byte, error) {
	var out []byte
	i := 0
	for i < len(data) {
		n := int(data[i])
		i++
		switch {
		case n == 128:
			return out, nil
		case n < 128:
			end := i + n + 1
			if end > len(data) {
				end = len(data)
			}
			if len(out)+end-i > limit {
				return nil, errDecodedTooLarge
			}
			out = growBytes(out, end-i, limit)
			out = append(out, data[i:end]...)
			i = end
		default:
			if i >= len(data) {
				return out, nil
			}
			if len(out)+257-n > limit {
				return nil, errDecodedTooLarge
			}
			out = growBytes(out, 257-n, limit)
			for k := 0; k < 257-n; k++ {
				out = append(out, data[i])
			}
			i++
		}
	}
	return out, nil
}

// growBytes makes room in b for extra more bytes, doubling its capacity up
// to limit: append grows a large slice by a quarter, which for a stream
// decoding to its limit allocates several times the limit on the way.
func growBytes(b []byte, extra, limit int) []byte {
	need := len(b) + extra
	if need <= cap(b) {
		return b
	}
	c := min(max(2*cap(b), need, 512), max(limit, need))
	nb := make([]byte, len(b), c)
	copy(nb, b)
	return nb
}

// hasIndirectFilter reports whether a value is (or, for an array, contains) an
// unresolved indirect reference. Used to detect indirect /Filter, /DecodeParms
// and /DP entries that must be resolved by the post-parse pass before decoding.
func hasIndirectFilter(v pdfValue) bool {
	switch fv := v.(type) {
	case pdfRef:
		return true
	case pdfArray:
		for _, el := range fv {
			if _, ok := el.(pdfRef); ok {
				return true
			}
		}
	}
	return false
}

// hasIndirectParms is hasIndirectFilter for /DecodeParms and /DP, looking
// into the dictionaries as well: a parameter may itself be an indirect
// reference (/Columns 14 0 R), and decoding with its default in its place
// gives other data, which then passed for the stream's. /JBIG2Globals is a
// stream, so always a reference.
func hasIndirectParms(v pdfValue) bool {
	if hasIndirectFilter(v) {
		return true
	}
	inDict := func(el pdfValue) bool {
		d, _ := el.(pdfDict)
		for key, pv := range d {
			if _, isRef := pv.(pdfRef); isRef && key != "/JBIG2Globals" {
				return true
			}
		}
		return false
	}
	if arr, ok := v.(pdfArray); ok {
		return slices.ContainsFunc(arr, inDict)
	}
	return inDict(v)
}

func flateDecode(data []byte) ([]byte, error) {
	return flateDecodeLimit(data, maxDecodedStream)
}

func flateDecodeLimit(data []byte, limit int) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	out, rerr := readAllLimit(r, limit+1)
	if len(out) > limit {
		return nil, errDecodedTooLarge
	}
	if rerr != nil && len(out) > 0 {
		// Tolerate a truncated stream or a bad trailing Adler-32 checksum (common
		// in real-world PDFs with a wrong /Length): keep the bytes we inflated.
		// Throwing them away would blank the whole page. The zlib header was
		// valid, so this is genuine DEFLATE output — unlike a header failure,
		// which we still reject (e.g. an undecrypted/random stream).
		return out, nil
	}
	if rerr != nil && string(data[min(2, len(data)):]) == "\x00\x00\x00\x01" {
		// Nothing, written as a header and the checksum of nothing with no
		// DEFLATE block between (46873.pdf). Refused, it was read as it is,
		// six bytes of content.
		return []byte{}, nil
	}
	return out, rerr
}

// readAllLimit reads r to its end or to most bytes, whichever comes first.
// It doubles its buffer and never grows it past most, so what it allocates
// stays within about twice most on every Go version: io.ReadAll grows by a
// quarter at a time before Go 1.26, and reading up to the decode limit
// allocated several times the limit.
func readAllLimit(r io.Reader, most int) ([]byte, error) {
	b := make([]byte, 0, min(512, most))
	for {
		if len(b) == cap(b) {
			if cap(b) >= most {
				return b, nil
			}
			nb := make([]byte, len(b), min(2*cap(b), most))
			copy(nb, b)
			b = nb
		}
		n, err := r.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err == io.EOF {
			return b, nil
		}
		if err != nil {
			return b, err
		}
	}
}

func asciiHexDecode(data []byte) ([]byte, error) {
	// Remove whitespace and '>' terminator
	var clean strings.Builder
	for _, b := range data {
		if b == '>' {
			break
		}
		if !isWhitespace(b) {
			clean.WriteByte(b)
		}
	}
	s := clean.String()
	if len(s)%2 != 0 {
		s += "0"
	}
	return hex.DecodeString(s)
}

// validateASCII85 checks that every byte in data belongs to the ASCII85
// alphabet (ISO 32000-1 §7.4.3). Valid bytes are:
//   - '!' (0x21) … 'u' (0x75) — data alphabet
//   - 'z' (0x7A)              — shorthand for four zero bytes
//   - '~' (0x7E)              — start of end-of-data marker (~>)
//   - whitespace / NUL        — silently ignored per spec
//
// Any other byte signals that data is not valid ASCII85 (e.g. encrypted
// stream bytes) and causes an error so the decoder returns Decoded=false.
func validateASCII85(data []byte) error {
	for i, b := range data {
		switch {
		case b >= '!' && b <= 'u':
			// data alphabet — ok
		case b == 'z' || b == '~':
			// shorthand zero group or terminator — ok
		case b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v' || b == 0:
			// whitespace / NUL — ignored per spec
		default:
			return fmt.Errorf("ascii85: invalid byte 0x%02x at offset %d", b, i)
		}
	}
	return nil
}

func ascii85Decode(data []byte) ([]byte, error) {
	return ascii85DecodeLimit(data, maxDecodedStream)
}

// ascii85DecodeLimit is ascii85Decode stopping with errDecodedTooLarge once
// the output passes limit bytes: each z stands for four.
func ascii85DecodeLimit(data []byte, limit int) ([]byte, error) {
	if err := validateASCII85(data); err != nil {
		return nil, err
	}
	// Find end marker ~>
	end := bytes.Index(data, []byte("~>"))
	if end >= 0 {
		data = data[:end]
	}
	var out []byte
	var buf [5]byte
	var n int
	for _, b := range data {
		if isWhitespace(b) {
			continue
		}
		if len(out)+4 > limit {
			return nil, errDecodedTooLarge
		}
		out = growBytes(out, 4, limit)
		if b == 'z' && n == 0 {
			out = append(out, 0, 0, 0, 0)
			continue
		}
		buf[n] = b - '!'
		n++
		if n == 5 {
			val := uint32(buf[0])*52200625 + uint32(buf[1])*614125 +
				uint32(buf[2])*7225 + uint32(buf[3])*85 + uint32(buf[4])
			out = append(out, byte(val>>24), byte(val>>16), byte(val>>8), byte(val))
			n = 0
		}
	}
	if n > 0 {
		// Partial group
		for i := n; i < 5; i++ {
			buf[i] = 84 // '~' - '!'
		}
		val := uint32(buf[0])*52200625 + uint32(buf[1])*614125 +
			uint32(buf[2])*7225 + uint32(buf[3])*85 + uint32(buf[4])
		b := [4]byte{byte(val >> 24), byte(val >> 16), byte(val >> 8), byte(val)}
		out = append(out, b[:n-1]...)
	}
	return out, nil
}

// decodeLiteralString decodes a PDF literal string token (including its
// outer parentheses) into raw bytes, per ISO 32000-1 §7.3.4.2. It handles
// the named escapes (\n \r \t \b \f \( \) \\), octal escapes \ddd (1–3
// octal digits, the byte value mod 256), and the backslash-before-EOL line
// continuation (the backslash and the line break are dropped). A backslash
// before any other character is dropped, keeping that character.
func decodeLiteralString(raw []byte) string {
	if len(raw) < 2 {
		return ""
	}
	inner := raw[1 : len(raw)-1]
	var buf bytes.Buffer
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c != '\\' || i+1 >= len(inner) {
			buf.WriteByte(c)
			continue
		}
		i++
		e := inner[i]
		switch e {
		case 'n':
			buf.WriteByte('\n')
		case 'r':
			buf.WriteByte('\r')
		case 't':
			buf.WriteByte('\t')
		case 'b':
			buf.WriteByte('\b')
		case 'f':
			buf.WriteByte('\f')
		case '(':
			buf.WriteByte('(')
		case ')':
			buf.WriteByte(')')
		case '\\':
			buf.WriteByte('\\')
		case '\n':
			// Line continuation: backslash + LF — emit nothing.
		case '\r':
			// Line continuation: backslash + CR, optionally CRLF.
			if i+1 < len(inner) && inner[i+1] == '\n' {
				i++
			}
		case '0', '1', '2', '3', '4', '5', '6', '7':
			// Octal escape: this digit plus up to two more octal digits.
			val := int(e - '0')
			for k := 0; k < 2 && i+1 < len(inner) && inner[i+1] >= '0' && inner[i+1] <= '7'; k++ {
				i++
				val = val*8 + int(inner[i]-'0')
			}
			buf.WriteByte(byte(val))
		default:
			buf.WriteByte(e)
		}
	}
	return buf.String()
}

func decodeHexString(raw []byte) string {
	// raw includes < and >
	if len(raw) < 2 {
		return ""
	}
	inner := raw[1 : len(raw)-1]
	var clean strings.Builder
	for _, b := range inner {
		if !isWhitespace(b) {
			clean.WriteByte(b)
		}
	}
	s := clean.String()
	if len(s)%2 != 0 {
		s += "0"
	}
	decoded, _ := hex.DecodeString(s)
	return string(decoded)
}

// parseIndirectObject parses "n g obj <value> endobj" starting at the given offset.
func parseIndirectObject(data []byte, offset int64) (*pdfObject, error) {
	return parseIndirectObjectBudget(data, offset, nil)
}

// parseIndirectObjectBudget is parseIndirectObject decoding a stream
// within budget (eagerBudget).
func parseIndirectObjectBudget(data []byte, offset int64, budget *eagerBudget) (*pdfObject, error) {
	return parseIndirectObjectIn(data, offset, budget, nil)
}

// parseIndirectObjectIn is parseIndirectObjectBudget for an object of a file
// whose other objects can be read: lengthOf is for the lexer.
func parseIndirectObjectIn(data []byte, offset int64, budget *eagerBudget, lengthOf func(pdfRef) int) (*pdfObject, error) {
	l := newLexerAt(data, int(offset))
	l.eager, l.lengthOf = budget, lengthOf

	tok1, err := l.Next()
	if err != nil || tok1.kind != tokInt {
		return nil, fmt.Errorf("expected obj number at %d", offset)
	}
	num, _ := strconv.Atoi(string(tok1.raw))

	tok2, err := l.Next()
	if err != nil || tok2.kind != tokInt {
		return nil, fmt.Errorf("expected gen number at %d", offset)
	}
	gen, _ := strconv.Atoi(string(tok2.raw))

	tok3, err := l.Next()
	if err != nil || tok3.kind != tokKeyword || string(tok3.raw) != "obj" {
		return nil, fmt.Errorf("expected 'obj' keyword at %d", offset)
	}

	val, err := parseValue(l)
	if err != nil {
		return nil, fmt.Errorf("object %d value: %w", num, err)
	}
	// An empty body ("N 0 obj endobj", seen in damaged files) reaches
	// parseValue as the "endobj" keyword, which the tolerant keyword fallback
	// turns into a bare name. Readers treat an empty object as null — store it
	// that way so the writer round-trips it as "null" instead of "endobj".
	if n, ok := val.(pdfName); ok && string(n) == "endobj" {
		val = pdfNull{}
	}

	return &pdfObject{Num: num, Gen: gen, Value: val}, nil
}

// toFloat converts a pdfValue numeric (int or float64) to float64.
func toFloat(v pdfValue) (float64, error) {
	switch n := v.(type) {
	case int:
		return float64(n), nil
	case float64:
		return n, nil
	}
	return 0, fmt.Errorf("expected number, got %T", v)
}

func dictGetName(d pdfDict, key string) string {
	if n, ok := d[key].(pdfName); ok {
		return string(n)
	}
	return ""
}

// dictGetString returns the string value of key from d.
// Handles plain string values and pdfName values (e.g. /V on a checkbox or radio field).
func dictGetString(d pdfDict, key string) string {
	switch v := d[key].(type) {
	case string:
		return v
	case pdfName:
		return string(v)
	}
	return ""
}

func dictGetInt(d pdfDict, key string) int {
	switch n := d[key].(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}
