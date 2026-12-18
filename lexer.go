// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
)

type tokenKind int

const (
	tokInt tokenKind = iota
	tokReal
	tokBool
	tokNull
	tokName
	tokString // literal (...)
	tokHexStr // hex <...>
	tokArrayOpen
	tokArrayClose
	tokDictOpen  // <<
	tokDictClose // >>
	tokKeyword   // obj, endobj, stream, endstream, R, xref, trailer, startxref, f, n
	tokEOF
)

type token struct {
	kind tokenKind
	raw  []byte
}

func (t token) String() string { return string(t.raw) }

type lexer struct {
	data []byte
	pos  int
	// depth counts the arrays and dictionaries being parsed around the
	// current token (enterNested).
	depth int
	// eager, when set, is the budget a stream is decoded within at parse
	// time (eagerBudget); nil leaves the per-stream limit alone.
	eager *eagerBudget
	// lengthOf, when set, returns the number a stream's indirect /Length
	// leads to, -1 for none (rawDocument.lengthOf).
	lengthOf func(pdfRef) int
	// noInlineEnd says that no EI past pos has content after it
	// (parseInlineImage).
	noInlineEnd bool
}

// maxValueNesting bounds how deeply arrays and dictionaries may nest in one
// value. Real files stay within a few dozen levels; without a bound a file
// of a few kilobytes nested a million levels deep exhausted the goroutine
// stack, which ends the process (GHSA-rfwg-hxcj-7pp5 point 1). Every walk
// over parsed values is bounded by it too.
const maxValueNesting = 512

// enterNested counts one more level of nesting, or refuses past the bound.
// The caller defers leaveNested when it succeeds.
func (l *lexer) enterNested() error {
	if l.depth >= maxValueNesting {
		return fmt.Errorf("arrays and dictionaries nested more than %d deep", maxValueNesting)
	}
	l.depth++
	return nil
}

func (l *lexer) leaveNested() { l.depth-- }

func newLexer(data []byte) *lexer { return &lexer{data: data} }
func newLexerAt(data []byte, pos int) *lexer {
	// Clamp a negative or oversized starting offset to a safe value so a
	// malformed xref/startxref pointer can never drive a negative index
	// into l.data (the lexer then simply reads nothing).
	if pos < 0 {
		pos = 0
	}
	if pos > len(data) {
		pos = len(data)
	}
	return &lexer{data: data, pos: pos}
}

func (l *lexer) Pos() int { return l.pos }

func isWhitespace(b byte) bool {
	return b == 0 || b == 9 || b == 10 || b == 12 || b == 13 || b == 32
}

func isDelimiter(b byte) bool {
	return isWhitespace(b) || b == '(' || b == ')' || b == '<' || b == '>' ||
		b == '[' || b == ']' || b == '{' || b == '}' || b == '/' || b == '%'
}

func (l *lexer) skipWS() {
	if l.pos < 0 {
		l.pos = 0
	}
	for l.pos < len(l.data) {
		b := l.data[l.pos]
		if b == '%' {
			// comment — skip to end of line
			for l.pos < len(l.data) && l.data[l.pos] != '\n' && l.data[l.pos] != '\r' {
				l.pos++
			}
		} else if isWhitespace(b) {
			l.pos++
		} else {
			break
		}
	}
}

func (l *lexer) Next() (token, error) {
	l.skipWS()
	if l.pos >= len(l.data) {
		return token{kind: tokEOF, raw: nil}, nil
	}

	b := l.data[l.pos]

	// Array
	if b == '[' {
		l.pos++
		return token{kind: tokArrayOpen, raw: []byte{'['}}, nil
	}
	if b == ']' {
		l.pos++
		return token{kind: tokArrayClose, raw: []byte{']'}}, nil
	}

	// Dictionary << or hex string <...>
	if b == '<' {
		if l.pos+1 < len(l.data) && l.data[l.pos+1] == '<' {
			l.pos += 2
			return token{kind: tokDictOpen, raw: []byte("<<")}, nil
		}
		return l.readHexString()
	}
	if b == '>' {
		if l.pos+1 < len(l.data) && l.data[l.pos+1] == '>' {
			l.pos += 2
			return token{kind: tokDictClose, raw: []byte(">>")}, nil
		}
		return token{}, fmt.Errorf("unexpected '>' at %d", l.pos)
	}

	// Literal string
	if b == '(' {
		return l.readLiteralString()
	}

	// Name
	if b == '/' {
		return l.readName()
	}

	// Number or keyword
	if b == '+' || b == '-' || (b >= '0' && b <= '9') || b == '.' {
		return l.readNumber()
	}

	// Keyword / boolean / null
	return l.readKeyword()
}

func (l *lexer) readName() (token, error) {
	start := l.pos
	l.pos++ // skip '/'
	for l.pos < len(l.data) && !isDelimiter(l.data[l.pos]) {
		l.pos++
	}
	return token{kind: tokName, raw: decodeNameEscapes(l.data[start:l.pos])}, nil
}

// decodeNameEscapes decodes "#xx" hex escapes in a PDF name token's raw
// bytes (leading "/" included) per ISO 32000-1 §7.3.5: "#" followed by
// two hex digits represents the byte they encode, so "/A#20B" and the
// name "A B" are the same name and must compare/round-trip equal — a
// writer that escapes a caller-supplied name this way (writeValue's
// pdfName case, writer.go) is otherwise reading back something
// different than what it wrote. A malformed "#" not followed by two
// hex digits (e.g. one at the very end of the name) is kept literal
// rather than erroring, matching this parser's general tolerance for
// non-conformant input. Returns raw unchanged (zero-copy, no
// allocation) when it contains no '#' at all — the overwhelmingly
// common case, so every other name token stays exactly as fast as
// before this fix.
func decodeNameEscapes(raw []byte) []byte {
	if !bytes.ContainsRune(raw, '#') {
		return raw
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '#' && i+2 < len(raw) && isHexDigit(raw[i+1]) && isHexDigit(raw[i+2]) {
			out = append(out, byte(hexVal(raw[i+1])<<4|hexVal(raw[i+2])))
			i += 2
			continue
		}
		out = append(out, raw[i])
	}
	return out
}

func (l *lexer) readNumber() (token, error) {
	start := l.pos
	isReal := false
	if l.data[l.pos] == '+' || l.data[l.pos] == '-' {
		l.pos++
	}
	for l.pos < len(l.data) && !isDelimiter(l.data[l.pos]) {
		if l.data[l.pos] == '.' {
			isReal = true
		}
		l.pos++
	}
	kind := tokInt
	if isReal {
		kind = tokReal
	}
	return token{kind: kind, raw: l.data[start:l.pos]}, nil
}

func (l *lexer) readKeyword() (token, error) {
	start := l.pos
	for l.pos < len(l.data) && !isDelimiter(l.data[l.pos]) {
		l.pos++
	}
	if l.pos == start {
		// The current byte is a delimiter that Next did not special-case — a
		// stray ')', '{', '}', '%', or undecodable binary. Consume it as a
		// one-byte token so the lexer always advances; otherwise the caller
		// (parseContentStream) re-reads the same position forever. 33150.pdf has
		// a page whose content stream fails to inflate, leaving raw bytes that
		// reach here and previously hung the renderer.
		l.pos++
		return token{kind: tokKeyword, raw: l.data[start:l.pos]}, nil
	}
	raw := l.data[start:l.pos]
	switch string(raw) {
	case "true", "false":
		return token{kind: tokBool, raw: raw}, nil
	case "null":
		return token{kind: tokNull, raw: raw}, nil
	default:
		return token{kind: tokKeyword, raw: raw}, nil
	}
}

func (l *lexer) readLiteralString() (token, error) {
	start := l.pos
	l.pos++ // skip '('
	depth := 1
	for l.pos < len(l.data) && depth > 0 {
		b := l.data[l.pos]
		if b == '\\' {
			l.pos += 2
			continue
		}
		if b == '(' {
			depth++
		} else if b == ')' {
			depth--
		}
		l.pos++
	}
	// A backslash may be the last byte of the data.
	l.pos = min(l.pos, len(l.data))
	return token{kind: tokString, raw: l.data[start:l.pos]}, nil
}

func (l *lexer) readHexString() (token, error) {
	start := l.pos
	l.pos++ // skip '<'
	for l.pos < len(l.data) && l.data[l.pos] != '>' {
		l.pos++
	}
	if l.pos < len(l.data) {
		l.pos++ // skip '>'
	}
	return token{kind: tokHexStr, raw: l.data[start:l.pos]}, nil
}

// peekKeyword looks ahead without consuming — used to detect "stream" after a dict.
func (l *lexer) peekKeyword() string {
	saved := l.pos
	l.skipWS()
	start := l.pos
	for l.pos < len(l.data) && !isDelimiter(l.data[l.pos]) {
		l.pos++
	}
	kw := string(l.data[start:l.pos])
	l.pos = saved
	return kw
}

// skipLine advances past the current line (skips to after the next \n).
func (l *lexer) skipLine() {
	for l.pos < len(l.data) && l.data[l.pos] != '\n' && l.data[l.pos] != '\r' {
		l.pos++
	}
	if l.pos < len(l.data) && l.data[l.pos] == '\r' {
		l.pos++
	}
	if l.pos < len(l.data) && l.data[l.pos] == '\n' {
		l.pos++
	}
}

// skipToStreamData advances past the "stream\n" (or "stream\r\n") marker.
func (l *lexer) skipToStreamData() {
	idx := bytes.Index(l.data[l.pos:], []byte("stream"))
	if idx < 0 {
		return
	}
	l.pos += idx + len("stream")
	// Per ISO 32000-1 §7.3.8.1 "stream" is followed by CRLF or a single LF.
	// Tolerate non-conformant producers that insert spaces/tabs before that EOL
	// (seen in the wild as "stream \r\n"): skipping them keeps the data start
	// aligned so the filter (e.g. FlateDecode) sees a valid header. This only
	// fires when whitespace precedes the EOL, so conformant streams whose data
	// happens to begin with a space (after the real CRLF) are unaffected.
	for l.pos < len(l.data) && (l.data[l.pos] == ' ' || l.data[l.pos] == '\t') {
		l.pos++
	}
	if l.pos < len(l.data) && l.data[l.pos] == '\r' {
		l.pos++
	}
	if l.pos < len(l.data) && l.data[l.pos] == '\n' {
		l.pos++
	}
}
