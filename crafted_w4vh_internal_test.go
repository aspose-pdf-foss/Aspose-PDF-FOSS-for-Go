// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"strings"
	"testing"
)

// TestCIDToGIDMapTableSize: a CID is two bytes, so the entries of a
// /CIDToGIDMap past the 65,536th are never read, and the table made of the
// stream holds no more than those. It held an entry for every two bytes of
// the stream, whatever its length.
func TestCIDToGIDMapTableSize(t *testing.T) {
	entry := func(cid int) uint16 { return uint16(cid*7 + 1) }
	stream := func(entries int) *pdfStream {
		data := make([]byte, 2*entries)
		for i := 0; i < entries; i++ {
			data[2*i], data[2*i+1] = byte(entry(i)>>8), byte(entry(i))
		}
		return &pdfStream{Dict: pdfDict{}, Data: data, Decoded: true}
	}
	for _, c := range []struct{ entries, want int }{{0, 0}, {3, 3}, {1 << 16, 1 << 16}, {1<<16 + 1, 1 << 16}, {1 << 20, 1 << 16}} {
		objects := map[int]*pdfObject{1: {Num: 1, Value: stream(c.entries)}}
		table := parseCIDToGIDMap(objects, pdfRef{Num: 1})
		if len(table) != c.want {
			t.Errorf("%d entries in the stream: a table of %d, want %d", c.entries, len(table), c.want)
			continue
		}
		for _, cid := range []int{0, 1, 2, c.want / 2, c.want - 1} {
			if cid >= 0 && cid < len(table) && table[cid] != entry(cid) {
				t.Errorf("%d entries: CID %d maps to %d, want %d", c.entries, cid, table[cid], entry(cid))
			}
		}
	}
	// A byte left over is no entry.
	odd := &pdfStream{Dict: pdfDict{}, Data: []byte{0, 5, 0}, Decoded: true}
	if table := parseCIDToGIDMap(map[int]*pdfObject{1: {Num: 1, Value: odd}}, pdfRef{Num: 1}); len(table) != 1 || table[0] != 5 {
		t.Errorf("three bytes: table %v, want [5]", table)
	}
	if table := parseCIDToGIDMap(nil, pdfName("/Identity")); table != nil {
		t.Errorf("/Identity: table of %d, want none", len(table))
	}
}

// sharedCIDMapFile is a page showing a code in each of n composite fonts
// whose descendants name one /CIDToGIDMap stream, too large to decode on
// open.
func sharedCIDMapFile(t *testing.T, n int) []byte {
	t.Helper()
	var fonts, content strings.Builder
	first := 7 // after the page's four objects, the map and the descriptor
	for i := 0; i < n; i++ {
		fmt.Fprintf(&fonts, "/F%d %d 0 R ", i, first+2*i)
		fmt.Fprintf(&content, "BT /F%d 10 Tf 10 %d Td <0001> Tj ET\n", i, 10+10*i)
	}
	objs := pageWith("", "", "<< /Font << "+fonts.String()+">> >>", content.String())
	objs = append(objs,
		streamObject("/Filter [/FlateDecode /FlateDecode]", flateTwice(t, make([]byte, maxEagerDecode+1<<20))),
		"<< /Type /FontDescriptor /FontName /Shared /Flags 4 /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 >>")
	for i := 0; i < n; i++ {
		objs = append(objs,
			fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /Shared /Encoding /Identity-H /DescendantFonts [%d 0 R] >>", first+2*i+1),
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Shared /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> "+
				"/FontDescriptor 6 0 R /CIDToGIDMap 5 0 R /DW 500 >>")
	}
	return hardeningPDF(objs...)
}

// TestCIDToGIDMapSharedByFonts: the table of a /CIDToGIDMap stream left
// encoded at open was made anew for every font naming the stream, a 16-bit
// entry for every two bytes of it, and the PDF/A passes held the tables of
// all the fonts at once: 40 fonts over one stream of a gigabyte, a file of
// 19 KB, took ConvertToPDFA a minute and 80 GiB (GHSA-w4vh-2rqr-f347). The
// fonts share one table of the stream.
func TestCIDToGIDMapSharedByFonts(t *testing.T) {
	const fonts = 16
	file := sharedCIDMapFile(t, fonts)
	d, err := openCrafted(t, file)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if st := d.objects[5].Value.(*pdfStream); st.Decoded {
		t.Fatal("the map was decoded at open; the test needs it left encoded")
	}
	// Converting looks for fonts to embed among those of the system, which
	// are read once for the process: a first conversion takes that.
	if warm, err := openCrafted(t, file); err == nil {
		_, _ = warm.ConvertToPDFA(PDFA2B)
	}
	for _, c := range []struct {
		name string
		call func()
	}{
		{"ValidatePDFA", func() { _ = d.ValidatePDFA(PDFA2B) }},
		{"RenderImage", func() { _, _ = d.Pages()[0].RenderImage(RenderOptions{DPI: 10}) }},
		{"ConvertToPDFA", func() { _, _ = d.ConvertToPDFA(PDFA2B) }},
	} {
		// A call decodes the stream once, about 4*maxEagerDecode with the
		// buffers it grows through; a table for each font was
		// fonts*maxEagerDecode more, and twice that for a conversion.
		if n := allocatedBy(func() { withinDeadline(t, hardeningDeadline, c.call) }); n > 6*maxEagerDecode {
			t.Errorf("%s over %d fonts sharing a /CIDToGIDMap of %d MiB allocated %d MiB", c.name, fonts, (maxEagerDecode+1<<20)>>20, n>>20)
		} else {
			t.Logf("%s allocated %d MiB", c.name, n>>20)
		}
	}
	a := parseCIDToGIDMap(d.objects, pdfRef{Num: 5})
	b := parseCIDToGIDMap(d.objects, pdfRef{Num: 5})
	if len(a) != 1<<16 || len(b) != len(a) || &a[0] != &b[0] {
		t.Errorf("two readers of the stream got tables of %d and %d entries, shared %v; want one of 65536", len(a), len(b), len(a) > 0 && len(b) > 0 && &a[0] == &b[0])
	}
}
