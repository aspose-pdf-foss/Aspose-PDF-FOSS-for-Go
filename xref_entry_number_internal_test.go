// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tableFile writes a file object by object and then a cross-reference table
// whose entries the test decides.
type tableFile struct {
	buf bytes.Buffer
	off map[int]int
}

func newTableFile() *tableFile {
	f := &tableFile{off: map[int]int{}}
	f.buf.WriteString("%PDF-1.4\n")
	return f
}

func (f *tableFile) obj(n int, body string) {
	f.off[n] = f.buf.Len()
	fmt.Fprintf(&f.buf, "%d 0 obj\n%s\nendobj\n", n, body)
}

func (f *tableFile) text(n int, s string) {
	content := "BT /F1 12 Tf 20 100 Td (" + s + ") Tj ET"
	f.obj(n, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
}

// entryAt is an in-use entry at offset.
func entryAt(offset int) string { return fmt.Sprintf("%010d 00000 n \n", offset) }

// table ends the file with a classic table of size entries: entry 0 free, the
// others at their objects, free when the file has none, except those set.
func (f *tableFile) table(size int, set map[int]string) []byte {
	at := f.buf.Len()
	fmt.Fprintf(&f.buf, "xref\n0 %d\n", size)
	for n := range size {
		switch off, ok := f.off[n]; {
		case set[n] != "":
			f.buf.WriteString(set[n])
		case n == 0:
			f.buf.WriteString("0000000000 65535 f \n")
		case ok:
			f.buf.WriteString(entryAt(off))
		default:
			f.buf.WriteString("0000000000 00001 f \n")
		}
	}
	fmt.Fprintf(&f.buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", size, at)
	return f.buf.Bytes()
}

// stream ends the file with a cross-reference stream instead, as object num:
// one-byte types and three-byte offsets, set giving the offset of the entries
// it names.
func (f *tableFile) stream(num int, set map[int]int) []byte {
	at := f.buf.Len()
	var rows bytes.Buffer
	for n := range num + 1 {
		off, ok := f.off[n]
		if v, forced := set[n]; forced {
			off, ok = v, true
		}
		switch {
		case n == num:
			off = at
		case !ok:
			rows.Write([]byte{0, 0, 0, 0})
			continue
		}
		rows.Write([]byte{1, byte(off >> 16), byte(off >> 8), byte(off)})
	}
	fmt.Fprintf(&f.buf, "%d 0 obj\n<< /Type /XRef /Size %d /W [1 3 0] /Root 1 0 R /Length %d >>\nstream\n%s\nendstream\nendobj\n",
		num, num+1, rows.Len(), rows.String())
	fmt.Fprintf(&f.buf, "startxref\n%d\n%%%%EOF\n", at)
	return f.buf.Bytes()
}

const tablePage = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 9 0 R >> >> /Contents %s >>"

const tableFont = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"

// openTexts opens data and returns the document with the text of its pages.
func openTexts(t *testing.T, data []byte) (*Document, []string) {
	t.Helper()
	d, err := OpenStream(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	texts, err := d.ExtractText()
	if err != nil {
		t.Fatalf("text: %v", err)
	}
	for i := range texts {
		texts[i] = strings.Join(strings.Fields(texts[i]), " ")
	}
	return d, texts
}

func pagesRead(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("pages read %q, the file has %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("page %d reads %q, the file has %q", i+1, got[i], want[i])
		}
	}
}

// Some producers write "0000000000 00000 n" for an object they left out, and
// for entry 0. Read as written, each such entry named the first object of the
// file, here the page's content, under one more number: the page drew its
// text once for /Contents 4 and again for /Contents 6.
func TestEntryAtOffsetZeroIsFree(t *testing.T) {
	build := func() *tableFile {
		f := newTableFile()
		f.text(4, "First")
		f.obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
		f.obj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
		f.obj(3, fmt.Sprintf(tablePage, "[4 0 R 6 0 R]"))
		f.obj(9, tableFont)
		return f
	}
	files := map[string][]byte{
		"table":  build().table(10, map[int]string{0: entryAt(0), 6: entryAt(0)}),
		"stream": build().stream(10, map[int]int{0: 0, 6: 0}),
	}
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			d, texts := openTexts(t, data)
			pagesRead(t, texts, "First")
			if d.NeedsRepair() {
				t.Errorf("the file reads as written, yet it was repaired: %+v", d.RepairReport())
			}
			for _, n := range []int{0, 6} {
				if o := d.objects[n]; o != nil {
					t.Errorf("entry %d is free, yet object %d was read for it", n, o.Num)
				}
			}
		})
	}
}

// Entry 0 heads the list of free entries; an object written under number 0,
// here a stray copy of the trailer as two corpus files have, is not an object
// of the document, whether the table lists it as in use or a scan of the file
// finds it.
func TestObjectZeroIsNeverAnObject(t *testing.T) {
	build := func() *tableFile {
		f := twoPages("4 0 R")
		f.obj(0, "<< /Size 10 /Root 1 0 R >>")
		return f
	}
	listed := build()
	scanned := build().table(10, nil)
	scanned = bytes.Replace(scanned, []byte("startxref\n"), []byte("startxref\n9"), 1)
	files := map[string][]byte{
		"table":   listed.table(10, map[int]string{0: entryAt(listed.off[0])}),
		"rebuilt": scanned,
	}
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			d, texts := openTexts(t, data)
			pagesRead(t, texts, "First", "Second")
			if d.RepairReport().XRefReconstructed != (name == "rebuilt") {
				t.Fatalf("the file was not read the way this case is about: %+v", d.RepairReport())
			}
			if o := d.objects[0]; o != nil {
				t.Errorf("object 0 was read: %v", o.Value)
			}
		})
	}
}

// A file whose first object is a page, whose entry 0 is in use at offset 0 and
// whose page tree leads nowhere, so that its pages are collected from its
// objects: the page was collected a second time as object 0, and the
// linearized writer, which tells pages apart by number, failed on the pair.
func TestFirstObjectIsNotAPageTwice(t *testing.T) {
	f := newTableFile()
	f.obj(3, fmt.Sprintf(tablePage, "4 0 R"))
	f.text(4, "First")
	f.obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	f.obj(2, "<< /Type /Pages /Count 1 >>")
	f.obj(9, tableFont)
	data := f.table(10, map[int]string{0: entryAt(0)})

	d, texts := openTexts(t, data)
	pagesRead(t, texts, "First")
	var out bytes.Buffer
	if _, err := d.WriteToLinearized(&out); err != nil {
		t.Fatalf("linearized: %v", err)
	}
	_, texts = openTexts(t, out.Bytes())
	pagesRead(t, texts, "First")
}

// twoPages is a file of two pages, "First" and "Second"; contents gives the
// /Contents of the first.
func twoPages(contents string) *tableFile {
	f := newTableFile()
	f.obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	f.obj(2, "<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>")
	f.obj(3, fmt.Sprintf(tablePage, contents))
	f.text(4, "First")
	f.obj(5, fmt.Sprintf(tablePage, "6 0 R"))
	f.text(6, "Second")
	f.obj(9, tableFont)
	return f
}

// The entry of the second page's content is at the first page's: the second
// page read "First". The object the entry should have named is in the file,
// and a table that names another object for one in use is rebuilt from the
// objects, as it is when it cannot be read at all.
func TestEntryAtAnotherObjectRebuildsTheTable(t *testing.T) {
	f := twoPages("4 0 R")
	d, texts := openTexts(t, f.table(10, map[int]string{6: entryAt(f.off[4])}))
	pagesRead(t, texts, "First", "Second")
	if !d.RepairReport().XRefReconstructed {
		t.Errorf("the table names object 4 for object 6, and was not reported as rebuilt: %+v", d.RepairReport())
	}
}

// The same for a page found by its type, the page tree leading nowhere: such a
// page is not reached from the trailer, and what it uses counts all the same.
func TestEntryAtAnotherObjectUsedByACollectedPage(t *testing.T) {
	f := newTableFile()
	f.obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	f.obj(2, "<< /Type /Pages /Count 1 >>")
	f.obj(3, fmt.Sprintf(tablePage, "6 0 R"))
	f.text(4, "Other")
	f.text(6, "First")
	f.obj(9, tableFont)
	d, texts := openTexts(t, f.table(10, map[int]string{6: entryAt(f.off[4])}))
	pagesRead(t, texts, "First")
	if !d.RepairReport().XRefReconstructed {
		t.Errorf("the table names object 4 for object 6, and was not reported as rebuilt: %+v", d.RepairReport())
	}
}

// The same when the entry is at no object at all, here inside the first page's
// content. Nothing was read for it before either, and reading the document's
// text failed, the second page's content being there in the file.
func TestEntryAtNoObjectRebuildsTheTable(t *testing.T) {
	f := twoPages("4 0 R")
	d, texts := openTexts(t, f.table(10, map[int]string{6: entryAt(f.off[4] + len("4 0 obj\n"))}))
	pagesRead(t, texts, "First", "Second")
	if !d.RepairReport().XRefReconstructed {
		t.Errorf("entry 6 is at no object, and the table was not reported as rebuilt: %+v", d.RepairReport())
	}
}

// The file has no object 7; its entry is at object 4 and the first page lists
// it after its own content. Nothing is read for it, where the page drew its
// text twice.
func TestEntryAtAnotherObjectIsNotThatObject(t *testing.T) {
	f := twoPages("[4 0 R 7 0 R]")
	d, texts := openTexts(t, f.table(10, map[int]string{7: entryAt(f.off[4])}))
	pagesRead(t, texts, "First", "Second")
	if o := d.objects[7]; o != nil {
		t.Errorf("the file has no object 7, yet object %d was read for it", o.Num)
	}
}

// A page whose /Contents names an object the file does not have is an empty
// page (ISO 32000-1 §7.3.10: a reference to an undefined object is a reference
// to null), where reading its text failed for the whole document. Two corpus
// files name for it an entry at offset 0.
func TestContentsNamingNoObjectIsAnEmptyPage(t *testing.T) {
	f := twoPages("7 0 R")
	_, texts := openTexts(t, f.table(10, nil))
	pagesRead(t, texts, "", "Second")
}

// An entry at another object, or at none, that nothing in the document refers
// to is left out, and the file is not taken as damaged for it.
func TestUnusedEntryAtAnotherObjectIsLeftOut(t *testing.T) {
	for name, into := range map[string]int{"another object": 0, "no object": len("4 0 obj\n")} {
		t.Run(name, func(t *testing.T) {
			f := twoPages("4 0 R")
			d, texts := openTexts(t, f.table(10, map[int]string{7: entryAt(f.off[4] + into)}))
			pagesRead(t, texts, "First", "Second")
			if d.NeedsRepair() {
				t.Errorf("nothing uses entry 7, yet the file was repaired: %+v", d.RepairReport())
			}
			if o := d.objects[7]; o != nil {
				t.Errorf("the file has no object 7, yet object %d was read for it", o.Num)
			}
		})
	}
}

// Validate, which reads the file as written, says which entry is wrong; an
// entry at offset 0 is a free one and nothing to report.
func TestValidateReportsEntryAtAnotherObject(t *testing.T) {
	issues := func(data []byte) []string {
		path := filepath.Join(t.TempDir(), "in.pdf")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		report, err := Validate(path)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, issue := range report.Issues {
			got = append(got, issue.Code+": "+issue.Message)
		}
		return got
	}
	f := twoPages("4 0 R")
	got := issues(f.table(10, map[int]string{7: entryAt(f.off[4])}))
	if want := "OBJECT_ERROR: object 7: entry 7 is at object 4"; len(got) != 1 || got[0] != want {
		t.Errorf("entry 7 at object 4: issues %q, want %q alone", got, want)
	}
	if got := issues(twoPages("4 0 R").table(10, map[int]string{7: entryAt(0)})); len(got) != 0 {
		t.Errorf("entry 7 at offset 0: issues %q, want none", got)
	}
}

// The table is kept when the document does not build from a rebuilt one. After
// the table's catalog the file holds another object of its number, without a
// page tree, and a scan takes the last.
func TestTableKeptWhenRebuildingFails(t *testing.T) {
	f := twoPages("[4 0 R 7 0 R]")
	catalog := f.off[1]
	f.obj(1, "<< /Type /Catalog >>")
	f.off[1] = catalog
	d, texts := openTexts(t, f.table(10, map[int]string{7: entryAt(f.off[4])}))
	pagesRead(t, texts, "First", "Second")
	if d.NeedsRepair() {
		t.Errorf("the document is read from the file's table, yet reported as repaired: %+v", d.RepairReport())
	}
}

// The table is kept when rebuilding it loses pages. After the table's page
// tree root the file holds another object of its number, with one page: a scan
// takes the last, and with it the second page would go.
func TestTableKeptWhenRebuildingLosesPages(t *testing.T) {
	f := twoPages("[4 0 R 7 0 R]")
	root := f.off[2]
	f.obj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	f.off[2] = root
	d, texts := openTexts(t, f.table(10, map[int]string{7: entryAt(f.off[4])}))
	pagesRead(t, texts, "First", "Second")
	if d.NeedsRepair() {
		t.Errorf("the document is read from the file's table, yet reported as repaired: %+v", d.RepairReport())
	}
}
