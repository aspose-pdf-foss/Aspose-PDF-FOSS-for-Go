// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"testing"
)

// hybridPDF writes a hybrid-reference file (ISO 32000-1 §7.5.8.4): the page
// tree's root (object 2) and the font (object 6) live in an object stream; the
// classic table lists them as free, as it must for readers before PDF 1.5, and
// the cross-reference stream /XRefStm names says where they are.
func hybridPDF(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.5\n")
	off := map[int]int{}
	obj := func(n int, body string) {
		off[n] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	obj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 6 0 R >> >> >>")
	content := "BT /F1 12 Tf 20 100 Td (Hybrid) Tj ET"
	obj(4, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
	members := []string{"<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"}
	header := fmt.Sprintf("2 0 6 %d ", len(members[0])+1)
	body := header + members[0] + " " + members[1]
	obj(5, fmt.Sprintf("<< /Type /ObjStm /N 2 /First %d /Length %d >>\nstream\n%s\nendstream", len(header), len(body), body))

	// The cross-reference stream: type 2 entries for 2 and 6 in stream 5.
	var rows bytes.Buffer
	for _, r := range [][3]int{{2, 5, 0}, {2, 5, 1}} {
		rows.Write([]byte{byte(r[0]), 0, byte(r[1]), byte(r[2])})
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	_, _ = w.Write(rows.Bytes())
	_ = w.Close()
	xrefStm := buf.Len()
	fmt.Fprintf(&buf, "7 0 obj\n<< /Type /XRef /Size 8 /W [1 2 1] /Index [2 1 6 1] /Filter /FlateDecode /Length %d >>\nstream\n%s\nendstream\nendobj\n", z.Len(), z.String())

	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 8\n0000000000 65535 f \n%010d 00000 n \n0000000000 00000 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n0000000000 00000 f \n%010d 00000 n \n",
		off[1], off[3], off[4], off[5], xrefStm)
	fmt.Fprintf(&buf, "trailer\n<< /Size 8 /Root 1 0 R /XRefStm %d >>\nstartxref\n%d\n%%%%EOF\n", xrefStm, xref)
	return buf.Bytes()
}

// pdf-go-47d9: /XRefStm was not read, so in a hybrid-reference file every
// object stored in an object stream stayed free; a corpus file whose page tree
// lives there opened with no pages.
func TestHybridReferenceFileReadsXRefStm(t *testing.T) {
	d, err := OpenStream(bytes.NewReader(hybridPDF(t)))
	if err != nil {
		t.Fatal(err)
	}
	if d.NeedsRepair() {
		t.Errorf("repair %+v: a hybrid file is not damaged", d.RepairReport())
	}
	if n := d.PageCount(); n != 1 {
		t.Fatalf("%d pages, want 1", n)
	}
	text, err := d.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text[0], "Hybrid") {
		t.Errorf("page reads %q", text[0])
	}
}

// pdf-go-47d9: a PDF wrapped in a signed container (.p7m) starts after the
// container's header, and its offsets count from %PDF, as readers take them
// when the header is not at the start. They were taken from the start of the
// file, so the table was rebuilt by scanning, which missed a header written
// "7\n 0 obj", and a corpus file opened with no pages. Read from the header, the
// file's own table works and nothing needs repair.
func TestOffsetsCountFromAMovedHeader(t *testing.T) {
	objs := pageWith("", "", "<< /Font << /F1 5 0 R >> >>", "BT /F1 12 Tf 20 100 Td (Wrapped) Tj ET")
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	pdf := hardeningPDF(objs...)
	wrapped := append([]byte("0\x82\x78\x9c\x06\x09\x2a\x86\x48\x86\xf7\x0d\x01\x07\x02\xa0\x82\x78\x8d0\x82\x78\x89\x02\x01\x01\x31\x0f0\x0d\x06\x09`\x86H\x01e\x03\x04\x02\x01\x05\x000\x82q=\x06\x09*\x86H\x86\xf7\x0d\x01\x07\x01\xa0\x82q.\x04\x82q*"), pdf...)
	wrapped = append(wrapped, "\xa0\x82\x04\xd30\x82\x04\xcf0\x82\x03\xb7"...)
	d, err := OpenStream(bytes.NewReader(wrapped))
	if err != nil {
		t.Fatal(err)
	}
	if n := d.PageCount(); n != 1 {
		t.Fatalf("%d pages, want 1", n)
	}
	if d.NeedsRepair() {
		t.Errorf("repair %+v: the file's own table was not read", d.RepairReport())
	}
	text, err := d.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text[0], "Wrapped") {
		t.Errorf("page reads %q", text[0])
	}
}
