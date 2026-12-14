// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"testing"
)

// cutText writes object n as a page's content showing s, its stream ended by
// end where "endstream" belongs; length is the /Length entry as written, the
// right number when empty.
func (f *tableFile) cutText(n int, s, length, end string) {
	content := "BT /F1 12 Tf 20 100 Td (" + s + ") Tj ET"
	if length == "" {
		length = fmt.Sprint(len(content))
	}
	f.off[n] = f.buf.Len()
	fmt.Fprintf(&f.buf, "%d 0 obj\n<< /Length %s >>\nstream\n%s\r\n%s\rendobj\r", n, length, content, end)
}

// cutPages is a file of two pages, "First" and "Second", whose content streams
// end in end1 and end2, with /Length as given (empty: the right number).
func cutPages(length, end1, end2 string) []byte {
	f := newTableFile()
	f.obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	f.obj(2, "<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>")
	f.obj(3, fmt.Sprintf(tablePage, "4 0 R"))
	f.cutText(4, "First", length, end1)
	f.obj(5, fmt.Sprintf(tablePage, "6 0 R"))
	f.cutText(6, "Second", length, end2)
	f.obj(8, "999")
	f.obj(9, tableFont)
	return f.table(10, nil)
}

// Three corpus files, rewritten by one tool, end every stream in "endstrea".
// No "endstream" followed, so every stream object was left out: the pages came
// out empty, their fonts and images gone with their content.
func TestStreamEndingInACutKeyword(t *testing.T) {
	cases := map[string]struct{ length, end1, end2 string }{
		// The length is right: what follows it is the keyword, cut short.
		"every stream": {"", "endstrea", "endstrea"},
		// A whole keyword further on, at another stream's end, is not this
		// stream's: read up to it, the first page drew the second's text too.
		"a whole keyword later in the file": {"", "endstrea", "endstream"},
		// After the right length the cut keyword is enough, whatever follows.
		"right length, no endobj after": {"", "endstrea\n% end", "endstrea\n% end"},
		// No length to go by (an indirect one is not followed while parsing,
		// a wrong one does not lead to a keyword): the cut keyword is looked
		// for as the whole one is.
		"indirect length": {"8 0 R", "endstrea", "endstrea"},
		"wrong length":    {"3", "endstrea", "endstrea"},
		"shorter still":   {"8 0 R", "endstr", "endstre"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, texts := openTexts(t, cutPages(c.length, c.end1, c.end2))
			pagesRead(t, texts, "First", "Second")
		})
	}
}

// In a stream read by scanning, with no length to go by, what merely looks
// like the cut keyword is data.
func TestCutKeywordInStreamDataIsData(t *testing.T) {
	cases := map[string]struct{ text, end string }{
		// A longer word that starts the same, even with "endobj" after it.
		"a longer word": {"endstring endobj First", "endstrea"},
		// The cut keyword itself with no "endobj" after it, in a stream whose
		// own whole keyword has none either: the whole one ends the stream.
		"not followed by endobj": {"endstrea First", "endstream\n% end"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newTableFile()
			f.obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
			f.obj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
			f.obj(3, fmt.Sprintf(tablePage, "4 0 R"))
			f.cutText(4, c.text, "8 0 R", c.end)
			f.obj(8, "999")
			f.obj(9, tableFont)
			_, texts := openTexts(t, f.table(10, nil))
			pagesRead(t, texts, c.text)
		})
	}
}
