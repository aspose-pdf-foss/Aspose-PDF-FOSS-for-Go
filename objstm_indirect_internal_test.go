// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// An object stream's dictionary may have its entries as references, as any
// dictionary may. /First read as 0 left the stream without objects, and the
// document without every one of them, with no error.

// storedObject is an object of a file made by objStmFile: at the top level, or
// in the object stream in.
type storedObject struct {
	num  int
	body string
	in   int
}

// objStmFile writes the objects and the object streams they are in. entries
// gives each object stream's dictionary, with N and FIRST for the values it
// has; flate says which are compressed. The cross-reference stream is object
// 99.
func objStmFile(t *testing.T, objs []storedObject, entries map[int]string, flate map[int]bool, values func(stm, n, first int) []storedObject) []byte {
	t.Helper()
	type place struct{ kind, a, b int }
	places := map[int]place{}
	bodies, counts, firsts := map[int]string{}, map[int]int{}, map[int]int{}
	layOut := func() {
		for stm := range entries {
			var head, body strings.Builder
			n := 0
			for _, o := range objs {
				if o.in == stm {
					fmt.Fprintf(&head, "%d %d ", o.num, body.Len())
					body.WriteString(o.body + " ")
					places[o.num] = place{2, stm, n}
					n++
				}
			}
			bodies[stm], counts[stm], firsts[stm] = head.String()+body.String(), n, head.Len()
		}
	}
	layOut()
	if values != nil {
		// What the dictionaries refer to, which may be in another stream.
		for _, stm := range slices.Sorted(maps.Keys(entries)) {
			objs = append(objs, values(stm, counts[stm], firsts[stm])...)
		}
		layOut()
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	for _, o := range objs {
		if o.in == 0 {
			places[o.num] = place{1, b.Len(), 0}
			fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", o.num, o.body)
		}
	}
	for _, stm := range slices.Sorted(maps.Keys(entries)) {
		places[stm] = place{1, b.Len(), 0}
		data := []byte(bodies[stm])
		if flate[stm] {
			data = flateOnce(data)
		}
		dict := strings.NewReplacer("N!", fmt.Sprint(counts[stm]), "F!", fmt.Sprint(firsts[stm])).Replace(entries[stm])
		fmt.Fprintf(&b, "%d 0 obj\n<< /Type /ObjStm %s /Length %d >>\nstream\n%s\nendstream\nendobj\n", stm, dict, len(data), data)
	}
	at := b.Len()
	places[99] = place{1, at, 0}
	var table []byte
	for n := range 100 {
		p := places[n]
		table = append(table, byte(p.kind), byte(p.a>>16), byte(p.a>>8), byte(p.a), byte(p.b))
	}
	fmt.Fprintf(&b, "99 0 obj\n<< /Type /XRef /Size 100 /W [1 3 1] /Root 1 0 R /Length %d >>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", len(table), table, at)
	return b.Bytes()
}

// pageInObjStm is a page with everything but its content in object stream 10;
// the content's filter is an object there too.
func pageInObjStm() []storedObject {
	content := flateOnce([]byte("BT /F1 12 Tf 20 100 Td (found) Tj ET"))
	return []storedObject{
		{1, "<< /Type /Catalog /Pages 2 0 R >>", 10},
		{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", 10},
		{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 4 0 R >> >> /Contents 6 0 R >>", 10},
		{4, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", 10},
		{5, "[/FlateDecode]", 10},
		{6, fmt.Sprintf("<< /Filter 5 0 R /Length %d >>\nstream\n%s\nendstream", len(content), content), 0},
	}
}

func checkFound(t *testing.T, file []byte) {
	t.Helper()
	d, err := OpenStream(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range []*Document{d, reopened(t, saved(t, d))} {
		if d.PageCount() != 1 {
			t.Fatalf("%d pages, want 1 (saved=%v)", d.PageCount(), i == 1)
		}
		if text, err := pageOf(t, d, 1).ExtractText(); err != nil || strings.TrimSpace(text) != "found" {
			t.Errorf("text %q, %v (saved=%v)", text, err, i == 1)
		}
	}
}

func TestObjectStreamWithIndirectEntries(t *testing.T) {
	cases := []struct {
		name, entries string
		flate         bool
	}{
		{"direct", "/N N! /First F!", false},
		{"/First", "/N N! /First 21 0 R", false},
		{"/N", "/N 20 0 R /First F!", false},
		{"/Filter, an array", "/N N! /First F! /Filter 22 0 R", true},
		{"/Filter, a name", "/N N! /First F! /Filter 23 0 R", true},
		{"/DecodeParms", "/N N! /First F! /Filter /FlateDecode /DecodeParms 24 0 R", true},
		{"/DP", "/N N! /First F! /Filter /FlateDecode /DP 24 0 R", true},
		{"all", "/N 20 0 R /First 21 0 R /Filter 22 0 R /DecodeParms 24 0 R", true},
	}
	for _, c := range cases {
		// The values at the top level, and in an object stream of their own.
		for _, in := range []int{0, 11} {
			entries := map[int]string{10: c.entries}
			if in != 0 {
				entries[in] = "/N N! /First F!"
			}
			file := objStmFile(t, pageInObjStm(), entries, map[int]bool{10: c.flate}, func(stm, n, first int) []storedObject {
				if stm != 10 {
					return nil
				}
				return []storedObject{{20, fmt.Sprint(n), in}, {21, fmt.Sprint(first), in}, {22, "[/FlateDecode]", in},
					{23, "/FlateDecode", in}, {24, "<< /Predictor 1 >>", in}}
			})
			t.Run(fmt.Sprintf("%s/in=%d", c.name, in), func(t *testing.T) { checkFound(t, file) })
			// With a cross-reference offset that leads nowhere the table is
			// built anew, from the cross-reference stream if there is one.
			at := bytes.LastIndex(file, []byte("startxref"))
			broken := append(slices.Clone(file[:at]), "startxref\n7\n%%EOF\n"...)
			t.Run(fmt.Sprintf("%s/in=%d/rebuilt", c.name, in), func(t *testing.T) { checkFound(t, broken) })
			if in == 0 {
				at = bytes.Index(file, []byte("99 0 obj"))
				cut := append(slices.Clone(file[:at]), "trailer\n<< /Root 1 0 R >>\nstartxref\n7\n%%EOF\n"...)
				t.Run(c.name+"/rebuilt without a table", func(t *testing.T) { checkFound(t, cut) })
			}
		}
	}
}

// Any number of object streams may be written so.
func TestManyObjectStreamsWithIndirectEntries(t *testing.T) {
	const n = 3 * maxObjStmNesting
	objs, entries := pageInObjStm(), map[int]string{10: "/N N! /First F!"}
	for i := range n {
		objs = append(objs, storedObject{12 + i, fmt.Sprint(i), 40 + i})
		entries[40+i] = fmt.Sprintf("/N N! /First %d 0 R", 70+i)
	}
	d, err := OpenStream(bytes.NewReader(objStmFile(t, objs, entries, nil, func(stm, _, first int) []storedObject {
		return []storedObject{{stm + 30, fmt.Sprint(first), 0}}
	})))
	mustT(t, err)
	for i := range n {
		if o := d.objects[12+i]; o == nil || o.Value != i {
			t.Errorf("object %d in object stream %d was not read", 12+i, 40+i)
		}
	}
}

// Object streams whose entries are in each other: an error for what is in
// them, not a recursion without end.
func TestObjectStreamsNamingEachOther(t *testing.T) {
	rest := func() []storedObject {
		objs := pageInObjStm()
		for i := range objs {
			if objs[i].in != 0 {
				objs[i].in = 0
			}
		}
		return objs
	}
	for name, first := range map[string]string{"itself": "30 0 R", "the other": "31 0 R"} {
		t.Run(name, func(t *testing.T) {
			objs := append(rest(), storedObject{30, "9", 10}, storedObject{31, "9", 11})
			file := objStmFile(t, objs, map[int]string{10: "/N N! /First " + first, 11: "/N N! /First 30 0 R"}, nil, nil)
			withinDeadline(t, 10*time.Second, func() { checkFound(t, file) })
		})
	}
	// Each of a long row of them has its /First in the next.
	t.Run("a row", func(t *testing.T) {
		raw := &rawDocument{xref: newXrefTable(), cache: map[int]*pdfObject{}, objStreams: map[int]map[int]*pdfObject{}}
		const n = 100000
		for i := 1; i <= n; i++ {
			raw.cache[i] = &pdfObject{Num: i, Value: &pdfStream{Decoded: true, Data: []byte("1 0 9"),
				Dict: pdfDict{"/Type": pdfName("/ObjStm"), "/N": 1, "/First": pdfRef{Num: n + i + 1}}}}
			raw.xref.entries[i] = xrefEntry{Offset: 1}
			raw.xref.entries[n+i] = xrefEntry{Compressed: true, StreamObjNum: i}
		}
		_, _ = raw.getObject(n + 1)
		deepest := len(raw.objStreams)
		if deepest == 0 || deepest > 2*maxObjStmNesting {
			t.Errorf("%d object streams read for one object, want at most %d", deepest, 2*maxObjStmNesting)
		}
	})
}

// A long filter array that every object stream of a file refers to is not
// gone through for each.
func TestObjectStreamFilterArrayIsShort(t *testing.T) {
	long := make(pdfArray, 1000)
	for i := range long {
		long[i] = pdfName("/FlateDecode")
	}
	raw := &rawDocument{cache: map[int]*pdfObject{7: {Num: 7, Value: long}}}
	dict := pdfDict{"/Filter": pdfRef{Num: 7}}
	raw.resolveObjStmEntries(dict)
	if _, ok := dict["/Filter"].(pdfRef); !ok {
		t.Error("a filter array of 1,000 was put in the dictionary")
	}
}
