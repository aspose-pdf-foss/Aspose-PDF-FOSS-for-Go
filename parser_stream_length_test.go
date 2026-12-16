// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
)

// TestReadStreamDataWrongLength checks that a direct but wrong /Length does not
// truncate the stream: the reader must verify that "endstream" follows the
// claimed length and, when it does not, fall back to scanning for the
// terminator (ISO 32000-1 §7.3.8.1). 36263.pdf ships a content stream declared
// "/Length 1" in front of ~5.7 KB of operators; trusting the 1 blanked the page.
func TestReadStreamDataWrongLength(t *testing.T) {
	body := []byte("  1.0 1.0 1.0 rg\n  30 30 540 690 re B\n")
	raw := append(append([]byte{}, body...), []byte("\nendstream\nendobj")...)

	l := newLexer(raw) // positioned at the start of the stream data
	got, err := readStreamData(l, pdfDict{"/Length": 1})
	if err != nil {
		t.Fatalf("readStreamData: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Errorf("wrong /Length: got %d bytes %q, want %d bytes", len(got), got, len(body))
	}
}

// TestReadStreamDataCorrectLength confirms the fast path still trusts a correct
// direct /Length verbatim (the "endstream" verification passes).
func TestReadStreamDataCorrectLength(t *testing.T) {
	body := []byte("BT /F1 12 Tf (hi) Tj ET")
	raw := append(append([]byte{}, body...), []byte("\nendstream\nendobj")...)

	l := newLexer(raw)
	got, err := readStreamData(l, pdfDict{"/Length": len(body)})
	if err != nil {
		t.Fatalf("readStreamData: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Errorf("correct /Length: got %q, want %q", got, body)
	}
}

// An indirect /Length says where the data end as a direct one does. Found by
// the keyword alone, data that end in what looks like an end of line lost it.
func TestIndirectStreamLength(t *testing.T) {
	stream := func(length, data string) string {
		return "<</Length " + length + ">>stream\n" + data + "\nendstream"
	}
	const body = "q 1 0 0 RG Q"
	for name, c := range map[string]struct{ stream, length, want string }{
		"a carriage return at the end": {stream("5 0 R", body+"\r"), "13", body + "\r"},
		"an end of line at the end":    {stream("5 0 R", body+"\r\n"), "14", body + "\r\n"},
		"too short":                    {stream("5 0 R", body), "4", body},
		"too long":                     {stream("5 0 R", body), "4000", body},
		"below zero":                   {stream("5 0 R", body), "-1", body},
		"not a number":                 {stream("5 0 R", body), "/Name", body},
		"its own":                      {stream("4 0 R", body), "null", body},
		"of no object":                 {stream("9 0 R", body), "null", body},
		"another stream's":             {stream("5 0 R", body), stream("4 0 R", "12"), body},
	} {
		d, err := OpenStream(bytes.NewReader(hardeningPDF(
			"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]/Contents 4 0 R>>", c.stream, c.length)))
		mustT(t, err)
		if got := decodedStreamData(d.objects[4].Value.(*pdfStream)); string(got) != c.want || d.NeedsRepair() {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Streams each with its length in the next are not followed from one to
// another, and a length that cannot be read is looked for once.
func TestIndirectStreamLengthsInARow(t *testing.T) {
	const n = 200_000
	objs := []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>", "<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]>>"}
	for i := range n {
		objs = append(objs, "<</Length "+strconv.Itoa(i+5)+" 0 R>>stream\nq\nendstream")
	}
	d, err := OpenStream(bytes.NewReader(hardeningPDF(objs...)))
	mustT(t, err)
	if len(d.objects) < n {
		t.Errorf("%d objects read", len(d.objects))
	}

	file := hardeningPDF(objs...)
	start, err := findStartXRef(file)
	mustT(t, err)
	xref, trailer, err := parseXRef(file, start, newOpenBudget(len(file)))
	mustT(t, err)
	raw := newRawDocumentBudget(file, xref, trailer, newOpenBudget(len(file)))
	if got := raw.lengthOf(pdfRef{Num: 4}); got != -1 || len(raw.cache) != 1 {
		t.Errorf("length %d, with %d objects read for it", got, len(raw.cache))
	}

	raw = &rawDocument{data: []byte("5 0 obj 7 endobj 6 0 obj 8 endobj"), xref: &xrefTable{entries: map[int]xrefEntry{5: {}, 6: {Offset: 17}}}, cache: map[int]*pdfObject{}}
	if a, b := raw.lengthOf(pdfRef{Num: 5}), raw.lengthOf(pdfRef{Num: 6}); a != 7 || b != 8 {
		t.Errorf("lengths %d and %d, want 7 and 8", a, b)
	}
	// With no file around it there is the keyword.
	if got, err := readStreamData(newLexer([]byte("q\nendstream endobj")), pdfDict{"/Length": pdfRef{Num: 5}}); err != nil || string(got) != "q" {
		t.Errorf("%q, %v", got, err)
	}

	raw = &rawDocument{data: []byte("5 0 obj\n" + strings.Repeat("[", 10)), xref: &xrefTable{entries: map[int]xrefEntry{5: {}}}}
	for range 3 {
		if got := raw.lengthOf(pdfRef{Num: 5}); got != -1 {
			t.Errorf("length %d", got)
		}
		raw.data = []byte("5 0 obj 7 endobj") // which a second look would see
	}
}
