// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"
)

// streamObject is a stream object's text: its dictionary entries, /Length and
// the data.
func streamObject(dict string, data []byte) string {
	return fmt.Sprintf("<< %s /Length %d >> stream\n%s\nendstream", dict, len(data), data)
}

// xrefStreamFile writes top as objects 1..n and a cross-reference stream
// listing them; members[num] = {object stream, index} are listed as stored
// in an object stream.
func xrefStreamFile(top []string, members map[int][2]int) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(top)+1)
	for i, o := range top {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj %s endobj\n", i+1, o)
	}
	xnum := len(top) + 1
	for num := range members {
		xnum = max(xnum, num+1)
	}
	at := buf.Len()
	var rows bytes.Buffer
	for num := 0; num <= xnum; num++ {
		var row [7]byte // type 0: free
		switch m, stored := members[num]; {
		case num == xnum:
			row[0] = 1
			binary.BigEndian.PutUint32(row[1:5], uint32(at))
		case stored:
			row[0] = 2
			binary.BigEndian.PutUint32(row[1:5], uint32(m[0]))
			binary.BigEndian.PutUint16(row[5:7], uint16(m[1]))
		case num >= 1 && num <= len(top):
			row[0] = 1
			binary.BigEndian.PutUint32(row[1:5], uint32(offsets[num]))
		}
		rows.Write(row[:])
	}
	fmt.Fprintf(&buf, "%d 0 obj << /Type /XRef /Size %d /W [1 4 2] /Root 1 0 R /Length %d >> stream\n", xnum, xnum+1, rows.Len())
	buf.Write(rows.Bytes())
	fmt.Fprintf(&buf, "\nendstream endobj\nstartxref\n%d\n%%%%EOF\n", at)
	return buf.Bytes()
}

// lowerOpenBudget sets the open budget to n bytes for the test.
func lowerOpenBudget(t *testing.T, n int) {
	t.Helper()
	saved := maxEagerTotal
	maxEagerTotal = n
	t.Cleanup(func() { maxEagerTotal = saved })
}

const onePage = "<< /Type /Catalog /Pages 2 0 R >>\x00<< /Type /Pages /Kids [3 0 R] /Count 1 >>\x00<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"

// chainedXRefStreams is a catalog, a page tree and a page, then bombs
// cross-reference streams chained by /Prev, each with index and decoding to
// size bytes, and a last one listing objects 0-3. With startxref false the
// file names no cross-reference section, so its table is rebuilt.
func chainedXRefStreams(t *testing.T, bombs, size int, index string, startxref bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	var offsets []int
	for i, o := range strings.Split(onePage, "\x00") {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj %s endobj\n", i+1, o)
	}
	payload := flateTwice(t, make([]byte, size))
	total := 4 + bombs + 1
	prev := ""
	for i := 0; i < bombs; i++ {
		at := buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj << /Type /XRef /Size %d /W [1 4 2] /Index %s /Root 1 0 R %s /Filter [/FlateDecode /FlateDecode] /Length %d >> stream\n",
			4+i, total, index, prev, len(payload))
		buf.Write(payload)
		buf.WriteString("\nendstream endobj\n")
		if startxref {
			prev = fmt.Sprintf("/Prev %d", at)
		}
	}
	var rows bytes.Buffer
	rows.Write(make([]byte, 7))
	for _, off := range offsets {
		row := [7]byte{0: 1}
		binary.BigEndian.PutUint32(row[1:5], uint32(off))
		rows.Write(row[:])
	}
	at := buf.Len()
	fmt.Fprintf(&buf, "%d 0 obj << /Type /XRef /Size %d /W [1 4 2] /Index [0 4] /Root 1 0 R %s /Length %d >> stream\n", total-1, total, prev, rows.Len())
	buf.Write(rows.Bytes())
	buf.WriteString("\nendstream endobj\n")
	if startxref {
		fmt.Fprintf(&buf, "startxref\n%d\n%%%%EOF\n", at)
	} else {
		buf.WriteString("startxref\n999999999\n%%EOF\n")
	}
	return buf.Bytes()
}

// GHSA-j4cj-9rcv-35mc points 1 and 2: a cross-reference stream was decoded
// outside the open budget, whole, whatever its /W and /Index could use: once
// for each section of the /Prev chain and, in a file whose table is rebuilt,
// once for each one found.
func TestXRefStreamsDecodedWithinNeed(t *testing.T) {
	const bombs, size = 8, 16 << 20
	for _, c := range []struct {
		name      string
		index     string
		startxref bool
	}{
		{"prev chain, no entries", "[0 0]", true},
		{"prev chain, four entries", "[0 4]", true},
		{"rebuilt table, no entries", "[0 0]", false},
		{"rebuilt table, four entries", "[0 4]", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			lowerOpenBudget(t, 1<<20)
			data := chainedXRefStreams(t, bombs, size, c.index, c.startxref)
			var d *Document
			var err error
			n := allocatedBy(func() { d, err = openCrafted(t, data) })
			if err != nil {
				t.Fatal(err)
			}
			if d.PageCount() != 1 {
				t.Errorf("%d pages, want 1", d.PageCount())
			}
			if n > 24<<20 {
				t.Errorf("%d cross-reference streams decoding to %d bytes each: opening allocated %d bytes with a budget of %d", bombs, size, n, maxEagerTotal)
			}
		})
	}
}

// A cross-reference stream with more data than its entries need is read as
// before: the entries it lists, the rest ignored.
func TestXRefStreamTrailingDataIgnored(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	var rows bytes.Buffer
	rows.Write(make([]byte, 7))
	for i, o := range strings.Split(onePage, "\x00") {
		row := [7]byte{0: 1}
		binary.BigEndian.PutUint32(row[1:5], uint32(buf.Len()))
		rows.Write(row[:])
		fmt.Fprintf(&buf, "%d 0 obj %s endobj\n", i+1, o)
	}
	rows.Write(make([]byte, 700)) // a hundred entries nothing asks for
	at := buf.Len()
	fmt.Fprintf(&buf, "4 0 obj << /Type /XRef /Size 4 /W [1 4 2] /Root 1 0 R /Filter /FlateDecode /Length 0 >> stream\n")
	z := flateOnce(rows.Bytes())
	out := strings.Replace(buf.String(), "/Length 0", fmt.Sprintf("/Length %d", len(z)), 1)
	out += string(z) + fmt.Sprintf("\nendstream endobj\nstartxref\n%d\n%%%%EOF\n", at)
	d, err := openCrafted(t, []byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if d.PageCount() != 1 || d.repair.XRefReconstructed {
		t.Errorf("%d pages, table rebuilt %v; want 1 page from the file's own table", d.PageCount(), d.repair.XRefReconstructed)
	}
}

// Point 3: a stream stored in an object stream, which ISO 32000-1 §7.5.7
// does not allow, was decoded outside the open budget and kept.
func TestStreamInObjectStreamRefused(t *testing.T) {
	const members, size = 16, 4 << 20
	lowerOpenBudget(t, 1<<20)
	payload := flateTwice(t, make([]byte, size))
	var head, body bytes.Buffer
	stored := map[int][2]int{}
	for i := 0; i < members; i++ {
		fmt.Fprintf(&head, "%d %d ", 10+i, body.Len())
		body.WriteString(streamObject("/Filter [/FlateDecode /FlateDecode]", payload) + "\n")
		stored[10+i] = [2]int{4, i}
	}
	// A plain member after them is still read.
	fmt.Fprintf(&head, "%d %d ", 10+members, body.Len())
	body.WriteString("<< /Plain true >>")
	stored[10+members] = [2]int{4, members}
	objs := strings.Split(onePage, "\x00")
	objs = append(objs, streamObject(fmt.Sprintf("/Type /ObjStm /N %d /First %d", members+1, head.Len()), append(head.Bytes(), body.Bytes()...)))
	var d *Document
	var err error
	n := allocatedBy(func() { d, err = openCrafted(t, xrefStreamFile(objs, stored)) })
	if err != nil {
		t.Fatal(err)
	}
	if n > 24<<20 {
		t.Errorf("%d streams of %d bytes in an object stream: opening allocated %d bytes with a budget of %d", members, size, n, maxEagerTotal)
	}
	for i := 0; i < members; i++ {
		if obj := d.objects[10+i]; obj != nil {
			t.Errorf("object %d, a stream stored in an object stream, was read as %T", 10+i, obj.Value)
		}
	}
	if obj := d.objects[10+members]; obj == nil {
		t.Error("the plain member after the streams was lost")
	}
}

// Point 4: an object stream the open budget left encoded was decoded outside
// it, so the budget did not bound distinct object streams.
func TestObjectStreamsWithinBudget(t *testing.T) {
	const streams, size = 40, 1 << 20
	lowerOpenBudget(t, 2<<20)
	objs := strings.Split(onePage, "\x00")
	stored := map[int][2]int{}
	for i := 0; i < streams; i++ {
		body := append([]byte(fmt.Sprintf("%d 0 << /Member true >>", 100+i)), bytes.Repeat([]byte{' '}, size)...)
		objs = append(objs, streamObject("/Type /ObjStm /N 1 /First 6 /Filter [/FlateDecode /FlateDecode]", flateTwice(t, body)))
		stored[100+i] = [2]int{4 + i, 0}
	}
	var err error
	n := allocatedBy(func() { _, err = openCrafted(t, xrefStreamFile(objs, stored)) })
	if err != nil {
		t.Fatal(err)
	}
	if n > 32<<20 {
		t.Errorf("%d object streams of %d bytes: opening allocated %d bytes with a budget of %d", streams, size, n, maxEagerTotal)
	}
}

// The budget for ordinary streams does not take object streams with it: a
// file whose streams use it up still has its objects.
func TestObjectStreamReadAfterStreamBudgetSpent(t *testing.T) {
	lowerOpenBudget(t, 1<<20)
	big := flateTwice(t, bytes.Repeat([]byte{'a'}, 700<<10))
	var head, body bytes.Buffer
	stored := map[int][2]int{}
	renumber := strings.NewReplacer("1 0 R", "10 0 R", "2 0 R", "11 0 R", "3 0 R", "12 0 R")
	for i, o := range strings.Split(onePage, "\x00") {
		fmt.Fprintf(&head, "%d %d ", 10+i, body.Len())
		body.WriteString(renumber.Replace(o) + "\n")
		stored[10+i] = [2]int{4, i}
	}
	objs := []string{
		streamObject("/Filter [/FlateDecode /FlateDecode]", big),
		streamObject("/Filter [/FlateDecode /FlateDecode]", big),
		streamObject("/Filter [/FlateDecode /FlateDecode]", big),
		streamObject(fmt.Sprintf("/Type /ObjStm /N 3 /First %d /Filter /FlateDecode", head.Len()), flateOnce(append(head.Bytes(), body.Bytes()...))),
	}
	data := xrefStreamFile(objs, stored)
	data = bytes.Replace(data, []byte("/Root 1 0 R"), []byte("/Root 10 0 R"), 1)
	d, err := openCrafted(t, data)
	if err != nil {
		t.Fatal(err)
	}
	if d.PageCount() != 1 || d.repair.XRefReconstructed {
		t.Errorf("%d pages, table rebuilt %v; want 1 page from the file's own table", d.PageCount(), d.repair.XRefReconstructed)
	}
}

// A stream whose filters fail after one of them has decoded was not charged
// to the open budget, so any number of them were decoded on open.
func TestFailedFilterChainCharged(t *testing.T) {
	const streams, size = 64, 512 << 10
	lowerOpenBudget(t, 1<<20)
	objs := pageWith("", "", "<< >>", "")
	bad := streamObject("/Filter [/FlateDecode /ASCII85Decode]", flateOnce(bytes.Repeat([]byte{0xFF}, size)))
	for i := 0; i < streams; i++ {
		objs = append(objs, bad)
	}
	var err error
	n := allocatedBy(func() { _, err = openCrafted(t, hardeningPDF(objs...)) })
	if err != nil {
		t.Fatal(err)
	}
	if n > 12<<20 {
		t.Errorf("%d streams inflating to %d bytes before their second filter fails: opening allocated %d bytes with a budget of %d", streams, size, n, maxEagerTotal)
	}
}

// Point 5: ConvertToPDFA decoded a font program left encoded at open again
// for every font dictionary sharing it.
func TestSharedFontProgramDecodedOnce(t *testing.T) {
	big := bigSpaces(t)
	cost := func(fonts int) uint64 {
		var res, content strings.Builder
		content.WriteString("BT ")
		for i := 0; i < fonts; i++ {
			fmt.Fprintf(&res, "/G%d %d 0 R ", i, 7+i)
			fmt.Fprintf(&content, "/G%d 12 Tf 1 0 0 1 20 %d Tm (x) Tj ", i, 180-i*10)
		}
		content.WriteString("ET")
		objs := pageWith("", "", "<< /Font << "+res.String()+" >> >>", content.String())
		objs = append(objs, big, // object 5
			"<< /Type /FontDescriptor /FontName /Shared /Flags 32 /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile2 5 0 R >>")
		for i := 0; i < fonts; i++ {
			objs = append(objs, "<< /Type /Font /Subtype /TrueType /BaseFont /Shared /FirstChar 120 /LastChar 120 /Widths [500] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>")
		}
		d := openHardening(t, hardeningPDF(objs...))
		return allocatedBy(func() { _, _ = d.ConvertToPDFA(PDFA2B) })
	}
	if one, many := cost(1), cost(8); many > 2*one {
		t.Errorf("8 fonts sharing a program left encoded: ConvertToPDFA allocated %d, one font %d", many, one)
	}
}

// Point 6: a dictionary that is never closed read on into the following
// objects, each "<<" there opening another level (regression in v0.19.2,
// where a key that is not a name began to be skipped with its value). An
// array did the same in every version.
func TestUnclosedValueEndsAtEndobj(t *testing.T) {
	for _, c := range []struct{ name, open, entries string }{
		{"dictionary", "<<", "/Kind /Note /Value 1"},
		{"array", "[", "/Kind /Note 1"},
		{"dictionary in array", "[ <<", "/Kind /Note /Value 1"},
		{"array in dictionary", "<< /A [", "/Kind /Note 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			buf.WriteString("%PDF-1.7\n")
			for k := 1; k <= 4000; k++ {
				fmt.Fprintf(&buf, "%d 0 obj %s %s endobj\n", k, c.open, c.entries)
			}
			buf.WriteString("startxref\n999999999\n%%EOF\n")
			start := time.Now()
			n := allocatedBy(func() { _, _ = openCrafted(t, buf.Bytes()) })
			if n > 64<<20 {
				t.Errorf("4000 unclosed objects, %d bytes: opening allocated %d bytes in %v", buf.Len(), n, time.Since(start))
			}
		})
	}

	// The entries before the end are kept, and the object after it is its own.
	data := []byte("1 0 obj << /A 1 /B [2 3 endobj\n2 0 obj << /C 4 >> endobj\n")
	obj, err := parseIndirectObject(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := obj.Value.(pdfDict)
	if b, _ := d["/B"].(pdfArray); d["/A"] != 1 || len(b) != 2 || len(d) != 2 {
		t.Errorf("an unclosed dictionary was read as %v", obj.Value)
	}
	// A key that is not a name is still skipped with its value inside a
	// dictionary that is closed.
	obj, err = parseIndirectObject([]byte("1 0 obj << /A 1 (stray) [2 3] /B 4 >> endobj\n"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := obj.Value.(pdfDict); d["/A"] != 1 || d["/B"] != 4 || len(d) != 2 {
		t.Errorf("a dictionary with a stray key was read as %v", obj.Value)
	}
}

// A member of an object stream is read from its offset on, so one never
// closed took in the members after it, each "<<" a level deeper, and one
// offset listed under many numbers was read, and kept, once for each.
func TestObjectStreamMembersReadWithinStream(t *testing.T) {
	open := func(t *testing.T, head, body string, members int) uint64 {
		t.Helper()
		stored := map[int][2]int{}
		for i := 0; i < members; i++ {
			stored[10+i] = [2]int{4, i}
		}
		objs := strings.Split(onePage, "\x00")
		objs = append(objs, streamObject(fmt.Sprintf("/Type /ObjStm /N %d /First %d", members, len(head)), []byte(head+body)))
		data := xrefStreamFile(objs, stored)
		var err error
		n := allocatedBy(func() { _, err = openCrafted(t, data) })
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	t.Run("unclosed members", func(t *testing.T) {
		const members = 4000
		var head, body strings.Builder
		for i := 0; i < members; i++ {
			fmt.Fprintf(&head, "%d %d ", 10+i, body.Len())
			body.WriteString("<< /A 1 ")
		}
		if n := open(t, head.String(), body.String(), members); n > 64<<20 {
			t.Errorf("%d unclosed members, %d bytes: opening allocated %d bytes", members, body.Len(), n)
		}
	})
	t.Run("one offset, many numbers", func(t *testing.T) {
		const members = 2000
		var head strings.Builder
		for i := 0; i < members; i++ {
			fmt.Fprintf(&head, "%d 0 ", 10+i)
		}
		body := "[" + strings.Repeat("1 ", 100000) + "]"
		if n := open(t, head.String(), body, members); n > 64<<20 {
			t.Errorf("%d numbers for one member of %d bytes: opening allocated %d bytes", members, len(body), n)
		}
	})
}

// A value nested past the bound is refused at a cost that does not grow with
// the square of the nesting: every level used to add its line to the error.
func TestDeepNestingRefusedCheaply(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	deep := strings.Repeat("<< /A ", maxValueNesting+50)
	for k := 1; k <= 1000; k++ {
		fmt.Fprintf(&buf, "%d 0 obj %s endobj\n", k, deep)
	}
	buf.WriteString("startxref\n999999999\n%%EOF\n")
	if n := allocatedBy(func() { _, _ = openCrafted(t, buf.Bytes()) }); n > 96<<20 {
		t.Errorf("1000 values nested past the bound, %d bytes: opening allocated %d bytes", buf.Len(), n)
	}
}

// A cross-reference stream lists no more entries than a file of its size can
// hold objects for: one of 1.5 KB listing a million took 0.5 GB to open, and
// one listing twenty million 9 s and 9 GB. Such a table is refused and the
// file opened by the objects it holds.
func TestXRefStreamEntriesWithinFileSize(t *testing.T) {
	const entries = 1 << 20
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	rows := make([]byte, 7, 7*entries)
	for i, o := range strings.Split(onePage, "\x00") {
		row := [7]byte{0: 1}
		binary.BigEndian.PutUint32(row[1:5], uint32(buf.Len()))
		rows = append(rows, row[:]...)
		fmt.Fprintf(&buf, "%d 0 obj %s endobj\n", i+1, o)
	}
	for len(rows) < 7*entries {
		rows = append(rows, 1, 0, 0, 0, 9, 0, 0)
	}
	at := buf.Len()
	packed := flateTwice(t, rows)
	fmt.Fprintf(&buf, "%d 0 obj << /Type /XRef /Size %d /W [1 4 2] /Root 1 0 R /Filter [/FlateDecode /FlateDecode] /Length %d >> stream\n", entries, entries+1, len(packed))
	buf.Write(packed)
	fmt.Fprintf(&buf, "\nendstream endobj\nstartxref\n%d\n%%%%EOF\n", at)

	var d *Document
	var err error
	n := allocatedBy(func() { d, err = openCrafted(t, buf.Bytes()) })
	if err != nil {
		t.Fatal(err)
	}
	if d.PageCount() != 1 {
		t.Errorf("%d pages, want 1", d.PageCount())
	}
	if n > 48<<20 {
		t.Errorf("a cross-reference stream of %d entries in a file of %d bytes: opening allocated %d bytes", entries, buf.Len(), n)
	}
}

// The object streams of a file are read up to packedFloor bytes and
// packedPerByte for each of its own, whether decoded as they were parsed or
// when a member was looked for: what they hold is parsed whole on open, and
// 10 KB of streams decoding to 480 MiB of digits took 20 s and held 4 GB.
func TestObjectStreamsWithinFileSize(t *testing.T) {
	const size = packedFloor / 2
	objs := strings.Split(onePage, "\x00")
	stored := map[int][2]int{}
	for i := 0; i < 3; i++ {
		body := append([]byte(fmt.Sprintf("%d 0 << /Member true >>", 100+i)), bytes.Repeat([]byte{' '}, size-1024)...)
		objs = append(objs, streamObject("/Type /ObjStm /N 1 /First 6 /Filter [/FlateDecode /FlateDecode]", flateTwice(t, body)))
		stored[100+i] = [2]int{4 + i, 0}
	}
	data := xrefStreamFile(objs, stored)
	if len(data)*packedPerByte > size/2 {
		t.Fatalf("the file is %d bytes: too large for the third stream to be past the bound", len(data))
	}
	d, err := openCrafted(t, data)
	if err != nil {
		t.Fatal(err)
	}
	for num, want := range map[int]bool{100: true, 101: true, 102: false} {
		if _, got := d.objects[num]; got != want {
			t.Errorf("object %d read: %v, want %v (a file of %d bytes, object streams of %d bytes each)", num, got, want, len(data), size)
		}
	}
}
