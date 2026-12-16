// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"strings"
)

// contentOperators are the operators ISO 32000 defines (ISO 32000-1 Annex A).
// ISO 32000-2 adds none.
var contentOperators = func() map[string]bool {
	out := map[string]bool{}
	for _, op := range strings.Fields(`b B b* B* BDC BI BMC BT BX c cm CS cs d d0 d1 Do DP EI EMC ET EX f F f* G g gs h
		i ID j J K k l m M MP n q Q re RG rg ri s S SC sc SCN scn sh T* Tc Td TD Tf Tj TJ TL Tm Tr Ts Tw Tz v w W W* y ' "`) {
		out[op] = true
	}
	return out
}()

// undefinedOperator returns the first word of a content stream that stands
// where an operator does and is none, or "".
//
// It reads the tokens and not what parseContentStream makes of them, which
// takes for a number whatever begins as one: "+Inf", or the "1e-07" of a
// program that writes its numbers with an exponent.
func undefinedOperator(data []byte) string {
	l := newLexer(data)
	for {
		tok, err := l.Next()
		if err != nil {
			return ">" // alone, the one thing the lexer refuses
		}
		switch tok.kind {
		case tokEOF:
			return ""
		case tokKeyword:
			word := string(tok.raw)
			if word == "BI" {
				parseInlineImage(l)
			} else if !contentOperators[word] {
				return word
			}
		case tokInt, tokReal:
			number := strings.TrimLeft(string(tok.raw), "+-.0123456789")
			if number != "" && !contentOperators[number] {
				return string(tok.raw)
			}
		case tokDictClose:
			return ">>"
		case tokArrayOpen:
			if _, err := parseContentArray(l); err != nil {
				return ""
			}
		case tokDictOpen:
			if _, err := parseDictBody(l); err != nil {
				return ""
			}
		}
	}
}

// pdfaCheckOperators reports an operator PDF does not define in what the pages
// draw. No part allows one, between BX and EX either, which elsewhere tell a
// reader to pass over what it does not know (ISO 19005-1 §6.2.10, ISO 19005-2
// and 19005-4 §6.2.2).
func (d *Document) pdfaCheckOperators(r *PDFAValidationReport) {
	s := &paintScan{d: d, seen: map[*pdfStream]bool{}, check: undefinedOperator}
	for i := range d.pages {
		page, err := d.Page(i + 1)
		if err != nil {
			continue
		}
		if op := s.page(page); op != "" {
			if len(op) > 32 {
				op = op[:32]
			}
			r.add("UNDEFINED_OPERATOR", fmt.Sprintf("page %d draws with %q, which is not an operator PDF defines; PDF/A allows none, between BX and EX either", i+1, op))
			return
		}
	}
}
