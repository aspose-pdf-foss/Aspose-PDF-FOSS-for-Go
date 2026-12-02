// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// shiftedObjStmPDF writes a three-page document with its catalog and page tree
// packed into object streams, then inserts a comment after the header line, so
// every offset the cross-reference stream gives is wrong and opening has to
// rebuild it by scanning: what a file edited after it was written looks like.
func shiftedObjStmPDF(t *testing.T) []byte {
	t.Helper()
	d := NewDocument(300, 200)
	for i := 2; i <= 3; i++ {
		if err := d.AddBlankPage(300, 200); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 3; i++ {
		p, err := d.Page(i)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.AddTextAt(fmt.Sprintf("Packed page %d", i), TextStyle{Size: 14}, 40, 100); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Optimize(DefaultOptimizationOptions()); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.Bytes()
	if !bytes.Contains(out, []byte("/ObjStm")) || bytes.Contains(out, []byte("/Type /Pages")) {
		t.Fatal("fixture: the page tree is not inside an object stream")
	}
	nl := bytes.IndexByte(out, '\n') + 1
	shifted := append([]byte{}, out[:nl]...)
	shifted = append(shifted, "%"+strings.Repeat("x", 300)+"\n"...)
	return append(shifted, out[nl:]...)
}

// An object stream holding a stale copy of a page, appended after everything
// else and named by no cross-reference stream, must not replace the copy the
// file's cross-reference stream points at: the stream's own header is only a
// guess. Placing objects by their position alone lost 14 of 507 pages of a
// corpus file whose old object streams lay after the objects that replaced them.
func TestReconstructXRefPrefersCrossReferenceStreams(t *testing.T) {
	data := shiftedObjStmPDF(t)
	clean, err := OpenStream(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	page := clean.pages[0].Num
	stale := fmt.Sprintf("%d 0 (stale) ", page)
	data = append(data, fmt.Sprintf("\n900 0 obj\n<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n%s\nendstream\nendobj\n",
		len(fmt.Sprintf("%d 0 ", page)), len(stale), stale)...)
	d, err := OpenStream(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if n := d.PageCount(); n != 3 {
		t.Fatalf("%d pages, want 3", n)
	}
	text, err := d.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text[0], "Packed page 1") {
		t.Errorf("page 1 reads %q", text[0])
	}
}

// GitHub corpus finding (pdf-go-2a12): a file whose cross-reference offsets are
// wrong and whose page tree lives only in object streams opened with no pages,
// as rebuilding the table found only the objects written at the top level.
func TestReconstructXRefRecoversObjectStreamMembers(t *testing.T) {
	d, err := OpenStream(bytes.NewReader(shiftedObjStmPDF(t)))
	if err != nil {
		t.Fatal(err)
	}
	if !d.NeedsRepair() {
		t.Fatal("the fixture did not need its cross-reference table rebuilt")
	}
	if n := d.PageCount(); n != 3 {
		t.Fatalf("%d pages, want 3", n)
	}
	texts, err := d.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	for i, text := range texts {
		if want := fmt.Sprintf("Packed page %d", i+1); !strings.Contains(text, want) {
			t.Errorf("page %d reads %q, want %q", i+1, text, want)
		}
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatalf("save: %v", err)
	}
	back, err := OpenStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if back.NeedsRepair() || back.PageCount() != 3 {
		t.Errorf("saved copy: repair %v, %d pages", back.NeedsRepair(), back.PageCount())
	}
}
