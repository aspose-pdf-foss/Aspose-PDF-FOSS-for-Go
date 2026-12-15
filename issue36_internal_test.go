// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// objectsInFile counts the indirect objects of a file from its bytes: every
// "n 0 obj", and the members each object stream says it holds.
func objectsInFile(data []byte) int {
	n := len(regexp.MustCompile(`(?m)^\d+ 0 obj`).FindAll(data, -1))
	for _, m := range regexp.MustCompile(`(?s)<<[^<>]*?/N (\d+)[^<>]*?/Type /ObjStm`).FindAllSubmatch(data, -1) {
		members, _ := strconv.Atoi(string(m[1]))
		n += members
	}
	return n
}

func reopened(t *testing.T, data []byte) *Document {
	t.Helper()
	d, err := OpenStream(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// objectCountDocs are documents whose object count went wrong (GitHub issue
// #36 point 2), each converted to PDF/A-2b: the three of the report, and
// bookmarks, which a save builds as it does the named destinations.
func objectCountDocs(t *testing.T) map[string]*Document {
	t.Helper()
	dests := func(d *Document) {
		for _, name := range []string{"a", "b"} {
			if err := d.NamedDestinations().Add(name, NewDestinationFit(d.Pages()[0])); err != nil {
				t.Fatal(err)
			}
		}
	}
	bookmarks := func(d *Document) {
		top := NewOutlineItemCollection(d)
		top.SetTitle("One")
		child := NewOutlineItemCollection(d)
		child.SetTitle("Under one")
		second := NewOutlineItemCollection(d)
		second.SetTitle("Two")
		for _, add := range []struct{ to, item *OutlineItemCollection }{{d.Outlines(), top}, {top, child}, {d.Outlines(), second}} {
			if err := add.to.Add(add.item); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Enough bookmarks to fill an object stream and start another.
	manyBookmarks := func(d *Document) {
		for i := 0; i < objStmCapacity+20; i++ {
			item := NewOutlineItemCollection(d)
			item.SetTitle(fmt.Sprint("Item ", i))
			if err := d.Outlines().Add(item); err != nil {
				t.Fatal(err)
			}
		}
	}
	docs := map[string]*Document{}
	for name, build := range map[string][]func(*Document){
		"plain":                                nil,
		"two named destinations":               {dests},
		"three bookmarks":                      {bookmarks},
		"bookmarks and named destinations":     {bookmarks, dests},
		"in object streams":                    nil,
		"named destinations in object streams": {dests},
		"many bookmarks in object streams":     {manyBookmarks},
		"bookmarks in object streams":          {bookmarks},
	} {
		d := NewDocument(200, 200)
		for _, f := range build {
			f(d)
		}
		if _, err := d.ConvertToPDFA(PDFA2B); err != nil {
			t.Fatal(err)
		}
		d.compressObjects = strings.Contains(name, "object streams")
		docs[name] = d
	}
	return docs
}

// The objects counted before a save are the objects of the file it writes,
// the trees a save builds among them; the save leaves the document as it
// was, so a second one writes the same file; and the file read back is
// counted as written again, and as the file it is.
func TestObjectsCountedAreTheObjectsOfTheFile(t *testing.T) {
	for name, d := range objectCountDocs(t) {
		before, inMemory, nextID := d.objectsWritten(), len(d.objects), d.nextID
		file := saved(t, d)
		inFile := objectsInFile(file)
		if before != inFile {
			t.Errorf("%s: %d objects counted before the save, %d in the file", name, before, inFile)
		}
		if len(d.objects) != inMemory || d.nextID != nextID {
			t.Errorf("%s: the save left %d objects in the document where there were %d, the next number %d where it was %d",
				name, len(d.objects), inMemory, d.nextID, nextID)
		}
		if after := d.objectsWritten(); after != before {
			t.Errorf("%s: %d objects counted after the save, %d before", name, after, before)
		}
		if again := saved(t, d); !bytes.Equal(again, file) {
			t.Errorf("%s: a second save wrote %d objects in %d bytes, the first %d in %d", name, objectsInFile(again), len(again), inFile, len(file))
		}

		back := reopened(t, file)
		if back.sourceObjects != inFile {
			t.Errorf("%s: the file read back is taken to have %d objects, it has %d", name, back.sourceObjects, inFile)
		}
		rewritten := saved(t, back)
		if n, got := back.objectsWritten(), objectsInFile(rewritten); n != got {
			t.Errorf("%s, read back: %d objects counted, %d in the file a save writes", name, n, got)
		}
		// A file is not written with more objects than it was read with:
		// the information dictionary was written twice.
		if got := objectsInFile(rewritten); got > inFile {
			t.Errorf("%s: read and saved, the file has %d objects where it had %d", name, got, inFile)
		}
	}
}

// The verdicts of the report's table: a limit of the number of objects in
// the file passes, one below it does not, before the save and for the file
// read back alike.
func TestObjectLimitIsAppliedToTheFile(t *testing.T) {
	limit := pdfaMaxObjects
	defer func() { pdfaMaxObjects = limit }()
	for name, d := range objectCountDocs(t) {
		file := saved(t, d)
		inFile := objectsInFile(file)
		for who, doc := range map[string]*Document{"before the save": d, "read back": reopened(t, file)} {
			pdfaMaxObjects = inFile
			if v := doc.ValidatePDFA(PDFA2B); pdfaHasRule(v, "TOO_MANY_OBJECTS") {
				t.Errorf("%s, %s: %d objects with %d allowed: %v", name, who, inFile, inFile, v.Issues)
			}
			pdfaMaxObjects = inFile - 1
			v := doc.ValidatePDFA(PDFA2B)
			if want := fmt.Sprintf("%d indirect objects", inFile); !pdfaHasRule(v, "TOO_MANY_OBJECTS") || !strings.Contains(fmt.Sprint(v.Issues), want) {
				t.Errorf("%s, %s: %d objects with %d allowed: %v", name, who, inFile, inFile-1, v.Issues)
			}
			if v := doc.ValidatePDFA(PDFA4); pdfaHasRule(v, "TOO_MANY_OBJECTS") {
				t.Errorf("%s, %s: PDF/A-4 has no such limit: %v", name, who, v.Issues)
			}
		}
	}
}

// A file with object streams read back is saved without them, with fewer
// objects: the report on the document as opened is of the file, and says so;
// the report of a conversion is of the file a save now writes.
func TestObjectLimitOfAFileWithObjectStreams(t *testing.T) {
	limit := pdfaMaxObjects
	defer func() { pdfaMaxObjects = limit }()
	d := objectCountDocs(t)["in object streams"]
	file := saved(t, d)
	back := reopened(t, file)
	inFile, rewritten := objectsInFile(file), back.objectsWritten()
	if rewritten >= inFile {
		t.Fatalf("the file has %d objects and is saved again with %d: nothing to tell apart", inFile, rewritten)
	}
	pdfaMaxObjects = inFile - 1
	v := back.ValidatePDFA(PDFA2B)
	if want := fmt.Sprintf("the file the document was opened from has %d indirect objects", inFile); !strings.Contains(fmt.Sprint(v.Issues), want) {
		t.Errorf("as opened, %d objects with %d allowed: %v", inFile, inFile-1, v.Issues)
	}
	r, err := back.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if pdfaHasRule(r, "TOO_MANY_OBJECTS") {
		t.Errorf("converted, it is saved with %d objects and %d are allowed: %v", back.objectsWritten(), inFile-1, r.Issues)
	}
	if v := back.ValidatePDFA(PDFA2B); pdfaHasRule(v, "TOO_MANY_OBJECTS") {
		t.Errorf("after the conversion: %v", v.Issues)
	}
	pdfaMaxObjects = back.objectsWritten() - 1
	if v := back.ValidatePDFA(PDFA2B); !strings.Contains(fmt.Sprint(v.Issues), "is written with") {
		t.Errorf("after the conversion, one object too many: %v", v.Issues)
	}
}

// The count of the trees a save builds is the number of objects it builds,
// and releasing them puts the document back.
func TestWriterObjectCount(t *testing.T) {
	for name, d := range objectCountDocs(t) {
		want, inMemory, nextID := d.writerObjectCount(), len(d.objects), d.nextID
		refs := d.injectWriterObjects()
		if len(refs.added) != want || len(d.objects) != inMemory+want {
			t.Errorf("%s: %d objects counted, %d built, %d more in the document", name, want, len(refs.added), len(d.objects)-inMemory)
		}
		if strings.Contains(name, "bookmarks") != (refs.outlines.Num != 0) || strings.Contains(name, "destinations") != (refs.ndTree.Num != 0) {
			t.Errorf("%s: outline tree %v, destination tree %v", name, refs.outlines, refs.ndTree)
		}
		d.releaseWriterObjects(refs)
		if len(d.objects) != inMemory || d.nextID != nextID {
			t.Errorf("%s: released, %d objects where there were %d, the next number %d where it was %d", name, len(d.objects), inMemory, d.nextID, nextID)
		}
	}
	// Loaded and empty, neither tree is built.
	d := NewDocument(200, 200)
	d.Outlines()
	d.NamedDestinations()
	if n, refs := d.writerObjectCount(), d.injectWriterObjects(); n != 0 || len(refs.added) != 0 {
		t.Errorf("empty trees: %d objects counted, %d built", n, len(refs.added))
	}
}

// An object made while a save's trees are in the document keeps its number:
// the numbers are given back only when nothing was made since.
func TestWriterObjectNumbersAreNotGivenBackUnderAnObject(t *testing.T) {
	d := objectCountDocs(t)["two named destinations"]
	refs := d.injectWriterObjects()
	id := d.addObject(pdfDict{"/Probe": 1})
	d.releaseWriterObjects(refs)
	if d.nextID <= id {
		t.Fatalf("the next number is %d with object %d in the document", d.nextID, id)
	}
	if _, ok := d.objects[id]; !ok {
		t.Error("the object made meanwhile is gone")
	}
	for _, obj := range refs.added {
		if _, ok := d.objects[obj.Num]; ok {
			t.Errorf("object %d of the save's trees stayed", obj.Num)
		}
	}
	// An object that took a tree's number meanwhile is not the tree's.
	refs = d.injectWriterObjects()
	other := &pdfObject{Num: refs.added[0].Num, Value: pdfDict{"/Probe": 2}}
	d.objects[other.Num] = other
	d.releaseWriterObjects(refs)
	if d.objects[other.Num] != other {
		t.Error("an object that replaced one of the save's was removed with them")
	}
}

// Every way of saving leaves the document as it was: the whole file, the
// linearized one, and a revision appended to the file opened.
func TestNoSaveLeavesItsTreesInTheDocument(t *testing.T) {
	src := objectCountDocs(t)["bookmarks and named destinations"]
	d := reopened(t, saved(t, src))
	d.Outlines().children[0].SetTitle("Renamed")
	if err := d.NamedDestinations().Add("c", NewDestinationFit(d.Pages()[0])); err != nil {
		t.Fatal(err)
	}
	// The trees read from the file are dropped before the first save, whichever
	// it is: the writer builds them anew.
	if n := d.dropUnlinked(); n == 0 {
		t.Fatal("the trees read from the file were not dropped")
	}
	for name, write := range map[string]func(*bytes.Buffer) error{
		"WriteTo":           func(b *bytes.Buffer) error { _, err := d.WriteTo(b); return err },
		"WriteToLinearized": func(b *bytes.Buffer) error { _, err := d.WriteToLinearized(b); return err },
		"WriteIncremental":  func(b *bytes.Buffer) error { _, err := d.WriteIncremental(b); return err },
	} {
		inMemory, nextID := len(d.objects), d.nextID
		var first, second bytes.Buffer
		if err := write(&first); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(d.objects) != inMemory || d.nextID != nextID {
			t.Errorf("%s left %d objects where there were %d, the next number %d where it was %d", name, len(d.objects), inMemory, d.nextID, nextID)
		}
		if err := write(&second); err != nil {
			t.Fatalf("%s again: %v", name, err)
		}
		if !bytes.Equal(first.Bytes(), second.Bytes()) {
			t.Errorf("%s twice: %d bytes, then %d", name, first.Len(), second.Len())
		}
		back := reopened(t, first.Bytes())
		if got := back.Outlines().children[0].Title(); got != "Renamed" {
			t.Errorf("%s: the first bookmark reads %q", name, got)
		}
		if !back.NamedDestinations().Has("c") || back.NamedDestinations().Count() != 3 {
			t.Errorf("%s: named destinations %v", name, back.NamedDestinations().Names())
		}
	}
}

// Reading a file and saving it does not add an object each time: the
// information dictionary stayed among the objects and was written as one of
// them and as the document's.
func TestOpenAndSaveDoesNotGrowTheFile(t *testing.T) {
	d := NewDocument(200, 200)
	d.SetInfo(DocumentInfo{Title: "Kept", Author: "Zebedee Quince"})
	file := saved(t, d)
	want := objectsInFile(file)
	for round := 1; round <= 3; round++ {
		back := reopened(t, file)
		file = saved(t, back)
		if got := objectsInFile(file); got != want {
			t.Fatalf("after %d rounds of reading and saving the file has %d objects, it had %d", round, got, want)
		}
		if n := bytes.Count(file, []byte("Zebedee Quince")); n != 1 {
			t.Fatalf("after %d rounds the author is written %d times", round, n)
		}
		if info, _ := reopened(t, file).Info(); info.Title != "Kept" || info.Author != "Zebedee Quince" {
			t.Fatalf("after %d rounds the information reads %+v", round, info)
		}
	}
}

// ClearInfo and SetInfo on a document read from a file take the old
// dictionary out of the file saved: it was still written, named by nothing,
// with the author and title the caller had removed.
func TestReplacedInformationIsNotWritten(t *testing.T) {
	d := NewDocument(200, 200)
	d.SetInfo(DocumentInfo{Title: "Quarterly figures", Author: "Zebedee Quince"})
	file := saved(t, d)
	for name, change := range map[string]func(*Document){
		"ClearInfo": func(d *Document) { d.ClearInfo() },
		"SetInfo":   func(d *Document) { d.SetInfo(DocumentInfo{Title: "Public"}) },
	} {
		for how, write := range map[string]func(*Document) []byte{
			"saved whole": func(d *Document) []byte { return saved(t, d) },
			"saved linearized": func(d *Document) []byte {
				var buf bytes.Buffer
				if _, err := d.WriteToLinearized(&buf); err != nil {
					t.Fatal(err)
				}
				return buf.Bytes()
			},
			"saved in object streams": func(d *Document) []byte {
				d.compressObjects = true
				return saved(t, d)
			},
		} {
			back := reopened(t, file)
			change(back)
			out := write(back)
			// Read every object of the file, packed or not.
			again := reopened(t, out)
			for num, obj := range again.objects {
				if dict, ok := obj.Value.(pdfDict); ok && (dict["/Author"] != nil || dict["/Title"] != nil) {
					t.Errorf("%s, %s: object %d of the file is %v", name, how, num, dict)
				}
			}
			if bytes.Contains(out, []byte("Zebedee Quince")) || bytes.Contains(out, []byte("Quarterly figures")) {
				t.Errorf("%s, %s: the file still has the old author or title", name, how)
			}
			info, _ := again.Info()
			if want := map[string]string{"ClearInfo": "", "SetInfo": "Public"}[name]; info.Title != want || info.Author != "" {
				t.Errorf("%s, %s: the information reads %+v", name, how, info)
			}
		}
	}
}

// The number of the file's information dictionary is not given to a new
// object, though the dictionary is no longer among the objects: a revision
// appended to the file writes the dictionary under that number.
func TestInformationNumberIsNotGivenToANewObject(t *testing.T) {
	d := NewDocument(200, 200)
	d.SetInfo(DocumentInfo{Title: "Kept", Author: "Zebedee Quince"})
	file := saved(t, d)
	back := reopened(t, file)
	if back.infoNum == 0 || back.objects[back.infoNum] != nil {
		t.Fatalf("the information dictionary is object %d, among the objects: %v", back.infoNum, back.objects[back.infoNum] != nil)
	}
	if back.infoNum < objectsInFile(file) {
		t.Fatalf("the information dictionary is object %d of %d: not the last, nothing to test", back.infoNum, objectsInFile(file))
	}
	id := back.addObject(pdfDict{"/Probe": pdfName("/Here")})
	if id <= back.infoNum {
		t.Fatalf("a new object was given number %d, the information dictionary's is %d", id, back.infoNum)
	}
	back.Pages()[0].pageObj().Value.(pdfDict)["/Probe"] = pdfRef{Num: id}
	back.SetInfo(DocumentInfo{Title: "Changed", Author: "Zebedee Quince"})
	var buf bytes.Buffer
	if _, err := back.WriteIncremental(&buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), file) {
		t.Fatal("the revision does not follow the file")
	}
	again := reopened(t, buf.Bytes())
	if info, _ := again.Info(); info.Title != "Changed" || info.Author != "Zebedee Quince" {
		t.Errorf("the information reads %+v", info)
	}
	probe, _ := resolveRefToDict(again.objects, again.Pages()[0].pageObj().Value.(pdfDict)["/Probe"])
	if dictGetName(probe, "/Probe") != "/Here" {
		t.Errorf("the new object reads %v", probe)
	}
}

// A key of an inline image written both ways has the value written in full,
// the same on every reading: it had whichever a map gave last.
func TestInlineImageKeyWrittenBothWays(t *testing.T) {
	for _, content := range []string{
		"BI /W 1 /H 1 /BPC 8 /CS /G /ColorSpace /RGB ID x EI",
		"BI /W 1 /H 1 /BPC 8 /ColorSpace /RGB /CS /G ID x EI",
	} {
		for i := 0; i < 64; i++ {
			ops, err := parseContentStream([]byte(content))
			if err != nil || len(ops) != 1 {
				t.Fatalf("%s: %v, %d operators", content, err, len(ops))
			}
			if got := at(ops[0], 0).(pdfDict)["/ColorSpace"]; got != pdfName("/DeviceRGB") {
				t.Fatalf("%s, reading %d: /ColorSpace is %v", content, i, got)
			}
		}
	}
	// Written one way, either way, it is read as before.
	for content, want := range map[string]pdfName{
		"BI /W 1 /H 1 /BPC 8 /CS /G ID x EI":            "/DeviceGray",
		"BI /W 1 /H 1 /BPC 8 /ColorSpace /CMYK ID x EI": "/DeviceCMYK",
	} {
		ops, _ := parseContentStream([]byte(content))
		if got := at(ops[0], 0).(pdfDict)["/ColorSpace"]; got != want {
			t.Errorf("%s: /ColorSpace is %v, want %v", content, got, want)
		}
	}
}

// The objects of the file opened are the entries of its cross-reference
// that are in use: a free one is none, and entry 0 never is one.
func TestSourceObjectCount(t *testing.T) {
	objs := append(pageWith("", "", "<< >>", "0 0 m"), "<< /Probe 1 >>", "[1 2 3]")
	file := hardeningPDF(objs...)
	entry := func(data []byte, num int, with string) []byte {
		at := bytes.Index(data, []byte("xref\n")) + len("xref\n0 7\n") + 20*num
		return append(append(append([]byte{}, data[:at]...), with...), data[at+20:]...)
	}
	for name, c := range map[string]struct {
		data []byte
		want int
	}{
		"as written":       {file, 6},
		"object 5 free":    {entry(file, 5, "0000000000 00001 f \n"), 5},
		"entry 0 in use":   {entry(file, 0, "0000000009 00000 n \n"), 6},
		"two objects free": {entry(entry(file, 5, "0000000006 00001 f \n"), 6, "0000000000 00001 f \n"), 4},
	} {
		d, err := openCrafted(t, c.data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if d.sourceObjects != c.want {
			t.Errorf("%s: %d objects, want %d", name, d.sourceObjects, c.want)
		}
	}
	// Through a cross-reference stream: the object stream and the
	// cross-reference stream are objects of the file, as their members are.
	// Entry 0 listed as a member of the object stream is still no object.
	packedFile := func() []byte {
		return xrefStreamPDF(map[int]string{
			1: "<< /Type /Catalog /Pages 2 0 R >>",
			2: "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			3: "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Probe 5 0 R >>",
		}, 4, []int{5}, map[int]string{5: "<< /Probe 1 >>"}, nil)
	}
	zero := bytes.Replace(packedFile(), []byte("stream\n\x00\x00\x00\x00\x00\xff\xff"), []byte("stream\n\x02\x00\x00\x00\x04\x00\x00"), 1)
	if bytes.Equal(zero, packedFile()) {
		t.Fatal("entry 0 of the cross-reference stream was not found")
	}
	for name, data := range map[string][]byte{"a cross-reference stream": packedFile(), "a cross-reference stream, entry 0 a member": zero} {
		d, err := openCrafted(t, data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if d.sourceObjects != 6 || d.NeedsRepair() {
			t.Errorf("%s: %d objects, want 6; rebuilt %v", name, d.sourceObjects, d.NeedsRepair())
		}
	}
	if d := NewDocument(200, 200); d.sourceObjects != 0 {
		t.Errorf("a document made in memory has %d source objects", d.sourceObjects)
	}
}

// An /Info that is not a dictionary is no information dictionary, and the
// object it names stays an object of the document.
func TestInfoThatIsNoDictionaryStaysAnObject(t *testing.T) {
	objs := append(pageWith("", "/Probe 5 0 R", "<< >>", "0 0 m"), "[/Kept 2 3]")
	file := bytes.Replace(hardeningPDF(objs...), []byte("/Root 1 0 R >>"), []byte("/Root 1 0 R /Info 5 0 R >>"), 1)
	d, err := openCrafted(t, file)
	if err != nil {
		t.Fatal(err)
	}
	if d.info != nil || d.objects[5] == nil {
		t.Fatalf("information %v, object 5 among the objects: %v", d.info, d.objects[5] != nil)
	}
	back := reopened(t, saved(t, d))
	probe, _ := resolveRefToArray(back.objects, back.Pages()[0].pageObj().Value.(pdfDict)["/Probe"])
	if len(probe) != 3 || probe[0] != pdfName("/Kept") {
		t.Errorf("saved and read back, the page's /Probe is %v", probe)
	}
}

// Read from a file, the information dictionary is the document's alone and
// no longer one of its objects, whether the file has a trailer or a
// cross-reference stream, whose dictionary names it too.
func TestInformationDictionaryIsNotAmongTheObjects(t *testing.T) {
	for _, packed := range []bool{false, true} {
		d := NewDocument(200, 200)
		d.SetInfo(DocumentInfo{Title: "Kept"})
		d.compressObjects = packed
		back := reopened(t, saved(t, d))
		if info, _ := back.Info(); info.Title != "Kept" || back.infoNum == 0 {
			t.Fatalf("object streams %v: the information reads %+v, its number %d", packed, info, back.infoNum)
		}
		if back.objects[back.infoNum] != nil {
			t.Errorf("object streams %v: the information dictionary is still object %d", packed, back.infoNum)
		}
	}
}

// An information dictionary something else in the file refers to stays an
// object, for what refers to it: the catalog, an object, an object nothing
// reaches. A file may name it in private data of a page.
func TestInformationDictionaryReferredToStaysAnObject(t *testing.T) {
	info := "<< /Title (Shared) >>"
	for name, objs := range map[string][]string{
		"by a page":                append(pageWith("", "/Probe << /I [5 0 R] >>", "<< >>", "0 0 m"), info),
		"by the catalog":           append(pageWith("/Probe 5 0 R", "", "<< >>", "0 0 m"), info),
		"by a stream's dictionary": append(pageWith("", "", "<< >>", "0 0 m"), info, "<< /Probe 5 0 R /Length 0 >> stream\nx\nendstream"),
	} {
		file := bytes.Replace(hardeningPDF(objs...), []byte("/Root 1 0 R >>"), []byte("/Root 1 0 R /Info 5 0 R >>"), 1)
		d, err := openCrafted(t, file)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, _ := d.Info(); got.Title != "Shared" {
			t.Fatalf("%s: the information reads %+v", name, got)
		}
		if d.objects[5] == nil {
			t.Errorf("%s: object 5 was taken out of the document", name)
			continue
		}
		// Saved, what referred to it still finds it, and reading the file
		// saved and saving it again adds nothing.
		first := saved(t, d)
		back := reopened(t, first)
		var probe pdfValue
		switch name {
		case "by a page":
			private, _ := back.Pages()[0].pageObj().Value.(pdfDict)["/Probe"].(pdfDict)
			if arr, ok := private["/I"].(pdfArray); ok && len(arr) == 1 {
				probe = arr[0]
			}
		case "by the catalog":
			probe = back.catalog["/Probe"]
		default:
			for _, o := range back.objects {
				if st, ok := o.Value.(*pdfStream); ok && st.Dict["/Probe"] != nil {
					probe = st.Dict["/Probe"]
				}
			}
		}
		if dict, _ := resolveRefToDict(back.objects, probe); dict["/Title"] != "Shared" {
			t.Errorf("%s: saved and read back, the reference leads to %v", name, dict)
		}
		if a, b := objectsInFile(first), objectsInFile(saved(t, back)); a != b {
			t.Errorf("%s: saved with %d objects, read and saved again with %d", name, a, b)
		}
	}
}
