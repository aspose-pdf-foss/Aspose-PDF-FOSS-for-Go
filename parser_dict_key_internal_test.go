// SPDX-License-Identifier: MIT

package asposepdf

import (
	"strings"
	"testing"
)

// A dictionary entry whose key is not a name used to fail the whole object, so
// a page with one such entry in its resources was dropped and the document
// opened with no pages (pdf-go-2a12, a corpus file). The stray value is skipped
// whole, nested or not, and the entries after it are kept.
func TestParseDictSkipsKeyThatIsNotAName(t *testing.T) {
	for _, tc := range []struct{ src, key string }{
		{"<< << >> /XObject << /Im0 5 0 R >> >>", "/XObject"},
		{"<< [1 2 [3]] /A 1 >>", "/A"},
		{"<< (text) /A 1 >>", "/A"},
		{"<< 7 0 R /A 1 >>", "/A"},
		{"<< 42 /A 1 >>", "/A"},
		{"<< ] /A 1 >>", "/A"},
	} {
		v, err := parseValue(newLexer([]byte(tc.src)))
		if err != nil {
			t.Errorf("%s: %v", tc.src, err)
			continue
		}
		d, ok := v.(pdfDict)
		if !ok {
			t.Errorf("%s: %T, want a dictionary", tc.src, v)
			continue
		}
		if _, ok := d[tc.key]; !ok || len(d) != 1 {
			t.Errorf("%s: got %v, want only %s", tc.src, d, tc.key)
		}
	}
	if d, _ := parseValue(newLexer([]byte("<< << >> /XObject << /Im0 5 0 R >> >>"))); d != nil {
		x, _ := d.(pdfDict)["/XObject"].(pdfDict)
		if r, ok := x["/Im0"].(pdfRef); !ok || r.Num != 5 {
			t.Errorf("/XObject: %v", x)
		}
	}
}

func TestPageWithStrayResourceKeyIsKept(t *testing.T) {
	objs := pageWith("", "", "<< << >> /Font << /F1 5 0 R >> >>", "BT /F1 12 Tf 20 100 Td (Kept) Tj ET")
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	d, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	if n := d.PageCount(); n != 1 {
		t.Fatalf("%d pages, want 1", n)
	}
	text, err := d.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text[0], "Kept") {
		t.Errorf("page reads %q", text[0])
	}
}
