// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// GHSA-rjcr-8c3j-4jpm point 1: a stream whose /BBox, /Matrix or
// /DecodeParms names the stream itself was taken into its own dictionary
// on open, and importing, saving or converting it overflowed the stack.
func TestSelfReferencingStreamKeys(t *testing.T) {
	for _, c := range []struct{ name, dict string }{
		{"BBox element", "/Type /XObject /Subtype /Form /BBox [5 0 R 0 10 10]"},
		{"Matrix element", "/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [5 0 R 0 0 1 0 0]"},
		{"BBox array object", "/Type /XObject /Subtype /Form /BBox 6 0 R"},
		{"DecodeParms", "/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Filter /FlateDecode /DecodeParms [5 0 R]"},
		{"BBox a dictionary", "/Type /XObject /Subtype /Form /BBox 7 0 R"},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := pageWith("", "", "<< /XObject << /X 5 0 R >> >>", "/X Do")
			objs = append(objs, "<< "+c.dict+" /Length 0 >> stream\n0 0 5 5 re f\nendstream",
				"[5 0 R 0 10 10]", "<< /A 5 0 R >>")
			src, err := openCrafted(t, hardeningPDF(objs...))
			if err != nil {
				t.Fatal(err)
			}
			noPanic(t, "ImportPage", func() {
				dst := NewDocument(595, 842)
				if f, err := dst.ImportPage(src, 1); err == nil {
					_ = mustPage(t, dst).AddForm(f, Rectangle{URX: 100, URY: 100})
				}
				_, _ = dst.WriteTo(&bytes.Buffer{})
			})
			noPanic(t, "WriteTo", func() { _, _ = src.WriteTo(&bytes.Buffer{}) })
			noPanic(t, "ConvertToPDFA", func() { _, _ = src.ConvertToPDFA(PDFA2B) })
		})
	}
}

// A chain of forms each naming the next twice in /BBox doubled the output
// per level: the referenced form was copied in as a value.
func TestStreamKeysNotCopiedAsValues(t *testing.T) {
	const n = 16
	objs := pageWith("", "", "<< /XObject << /X 5 0 R >> >>", "/X Do")
	for k := 0; k < n; k++ {
		num := 5 + k
		bbox := "[0 0 10 10]"
		if k+1 < n {
			bbox = fmt.Sprintf("[%d 0 R %d 0 R 10 10]", num+1, num+1)
		}
		objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox "+bbox+" /Length 0 >> stream\n0 0 5 5 re f\nendstream")
	}
	src, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	withinDeadline(t, hardeningDeadline, func() { _, _ = src.WriteTo(&buf) })
	if buf.Len() > 64<<10 {
		t.Errorf("output %d bytes from a %d-form chain", buf.Len(), n)
	}
	if strings.Count(buf.String(), "/Subtype /Form") > n {
		t.Errorf("forms written more than once")
	}
}

// flateTwice compresses data twice with zlib, as a filter chain
// [/FlateDecode /FlateDecode] reads it.
func flateTwice(t *testing.T, data []byte) []byte {
	t.Helper()
	once := func(b []byte) []byte {
		var buf bytes.Buffer
		w := zlib.NewWriter(&buf)
		_, _ = w.Write(b)
		_ = w.Close()
		return buf.Bytes()
	}
	return once(once(data))
}

// allocatedBy reports the bytes fn allocates.
func allocatedBy(fn func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// GHSA-rjcr-8c3j-4jpm point 2: a stream whose /Filter is an indirect
// reference was decoded on open past maxEagerDecode and kept; the limit
// was per stream, with none for the document; and an object stream was
// decoded on open up to 1 GiB.
func TestEagerDecodeBounded(t *testing.T) {
	big := string(flateTwice(t, make([]byte, maxEagerDecode+1)))
	t.Run("indirect filter", func(t *testing.T) {
		objs := pageWith("", "", "<< >>", "")
		objs = append(objs, "<< /Filter 6 0 R /Length 0 >> stream\n"+big+"\nendstream", "[/FlateDecode /FlateDecode]")
		d, err := openCrafted(t, hardeningPDF(objs...))
		if err != nil {
			t.Fatal(err)
		}
		if st := d.objects[5].Value.(*pdfStream); st.Decoded {
			t.Errorf("a stream decoding to %d bytes was decoded on open", len(st.Data))
		}
	})
	t.Run("per document", func(t *testing.T) {
		defer func(v int) { maxEagerTotal = v }(maxEagerTotal)
		maxEagerTotal = 1 << 20
		part := string(flateTwice(t, bytes.Repeat([]byte{'a'}, 400<<10)))
		objs := pageWith("", "", "<< >>", "")
		for range 6 {
			objs = append(objs, "<< /Filter [/FlateDecode /FlateDecode] /Length 0 >> stream\n"+part+"\nendstream")
		}
		d, err := openCrafted(t, hardeningPDF(objs...))
		if err != nil {
			t.Fatal(err)
		}
		decoded, kept := 0, 0
		for n := 5; n < 11; n++ {
			st := d.objects[n].Value.(*pdfStream)
			if st.Decoded {
				decoded++
				kept += len(st.Data)
			} else if got := decodedStreamData(st); len(got) != 400<<10 {
				t.Errorf("object %d decodes to %d bytes when used, want %d", n, len(got), 400<<10)
			}
		}
		if kept > maxEagerTotal || decoded == 0 || decoded == 6 {
			t.Errorf("%d of 6 streams decoded on open, %d bytes kept; budget %d", decoded, kept, maxEagerTotal)
		}
	})
	t.Run("object stream", func(t *testing.T) {
		big := string(flateTwice(t, make([]byte, 400<<20)))
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n")
		off := buf.Len()
		fmt.Fprintf(&buf, "1 0 obj << /Type /ObjStm /N 1 /First 4 /Filter [/FlateDecode /FlateDecode] /Length %d >> stream\n%s\nendstream endobj\n", len(big), big)
		x := buf.Len()
		fmt.Fprintf(&buf, "xref\n0 3\n0000000000 65535 f \n%010d 00000 n \n0000000001 00000 o \ntrailer << /Size 3 /Root 2 0 R >>\nstartxref\n%d\n%%%%EOF\n", off, x)
		// The second entry is malformed on purpose for the classic table; use
		// the reader directly on the object stream instead.
		raw := newRawDocument(buf.Bytes(), &xrefTable{entries: map[int]xrefEntry{
			1: {Offset: int64(off)},
			2: {Compressed: true, StreamObjNum: 1},
		}}, pdfDict{})
		if n := allocatedBy(func() { _, _ = raw.getObject(2) }); n > 8*maxEagerDecode {
			t.Errorf("reading an object stream decoding past %d bytes allocated %d", maxEagerDecode, n)
		}
	})
}

// GHSA-rjcr-8c3j-4jpm point 4: the PNG predictor allocated a row of up to
// a gigabyte before finding the data had no row at all.
func TestPNGPredictorEmptyData(t *testing.T) {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	_ = w.Close()
	empty := z.String()
	objs := pageWith("", "", "<< >>", "")
	for range 4 {
		objs = append(objs, "<< /Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 16777216 /Colors 32 /BitsPerComponent 16 >> /Length 0 >> stream\n"+empty+"\nendstream")
	}
	if n := allocatedBy(func() { _, _ = openCrafted(t, hardeningPDF(objs...)) }); n > 64<<20 {
		t.Errorf("opening four empty predictor streams allocated %d bytes", n)
	}
}

// GHSA-rjcr-8c3j-4jpm point 7: RemoveAllText gave the page a copy of its
// indirect resources without /ActualText, but the replaced dictionary,
// which held it inline, was still written.
func TestRemoveAllTextDropsReplacedResources(t *testing.T) {
	for _, c := range []struct{ name, res, five, seven string }{
		{"resources", "5 0 R", "<< /Font << /F1 6 0 R >> /Properties << /Caption << /ActualText (Removed text) >> >> >>", "null"},
		{"properties", "<< /Font << /F1 6 0 R >> /Properties 7 0 R >>", "null", "<< /Caption << /ActualText (Removed text) >> >>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := pageWith("", "", c.res, "/Span /Caption BDC BT /F1 12 Tf 30 100 Td (Sample) Tj ET EMC")
			objs = append(objs, c.five, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", c.seven)
			d, err := openCrafted(t, hardeningPDF(objs...))
			if err != nil {
				t.Fatal(err)
			}
			if err := d.RemoveAllText(); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if _, err := d.WriteTo(&out); err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(out.Bytes(), []byte("Removed text")) {
				t.Error("the removed /ActualText is still in the saved file")
			}
		})
	}
}

// GHSA-rjcr-8c3j-4jpm point 5a: a colour space whose ICC profile was left
// encoded at open (past maxEagerDecode) was decoded again at every cs, in
// text extraction and in rendering.
func TestLargeICCDecodedOncePerWalk(t *testing.T) {
	icc := string(flateTwice(t, make([]byte, maxEagerDecode+1)))
	content := "BT /F0 10 Tf 10 10 Td " + strings.Repeat("/CS0 cs 0.5 0.5 0.5 sc ", 16) + "(Hi) Tj ET"
	objs := pageWith("", "", "<< /Font << /F0 5 0 R >> /ColorSpace << /CS0 [/ICCBased 6 0 R] >> >>", content)
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /N 3 /Filter [/FlateDecode /FlateDecode] /Length 0 >> stream\n"+icc+"\nendstream")
	d, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	p := mustPage(t, d)
	if n := allocatedBy(func() { _, _ = p.ExtractText() }); n > 8*maxEagerDecode {
		t.Errorf("ExtractText allocated %d bytes", n)
	}
	_, _ = p.RenderImage(RenderOptions{DPI: 10}) // indexes the system fonts once
	if n := allocatedBy(func() { _, _ = p.RenderImage(RenderOptions{DPI: 10}) }); n > 8*maxEagerDecode {
		t.Errorf("RenderImage allocated %d bytes", n)
	}
}

// GHSA-rjcr-8c3j-4jpm point 5b: text in a form left encoded at open was
// read from the encoded bytes, so it was not found.
func TestTextInLargeFormFound(t *testing.T) {
	form := string(flateTwice(t, []byte("BT /F0 10 Tf 10 10 Td (Secret) Tj ET"+strings.Repeat("\n", maxEagerDecode))))
	objs := pageWith("", "", "<< /XObject << /X 5 0 R >> >>", "/X Do")
	objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F0 6 0 R >> >> /Filter [/FlateDecode /FlateDecode] /Length 0 >> stream\n"+form+"\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	d, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	txt, err := mustPage(t, d).ExtractText()
	if err != nil || !strings.Contains(txt, "Secret") {
		t.Errorf("page reads %q, %v; want the form's text", txt, err)
	}
}

// contextsPDF has k forms with resources of their own, each drawing one
// shared form without resources that holds ops operators.
func contextsPDF(k, ops int) []byte {
	var xo strings.Builder
	for i := 0; i < k; i++ {
		fmt.Fprintf(&xo, "/A%d %d 0 R ", i, 6+i)
	}
	var draw strings.Builder
	for i := 0; i < k; i++ {
		fmt.Fprintf(&draw, "/A%d Do ", i)
	}
	objs := pageWith("", "", "<< /XObject << "+xo.String()+">> >>", draw.String())
	objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length 0 >> stream\n"+strings.Repeat("n\n", ops)+"\nendstream")
	for i := 0; i < k; i++ {
		objs = append(objs, fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources << /XObject << /B 5 0 R >> /ExtGState << /G%d << /CA 1 >> >> >> /Length 0 >> stream\n/B Do\nendstream", i))
	}
	return hardeningPDF(objs...)
}

// GHSA-rjcr-8c3j-4jpm point 3: ConvertToPDFA's pass over forms kept every
// form's operators and walked a form without resources operator by
// operator for every context drawing it.
func TestPDFAFormPassPerContext(t *testing.T) {
	// The work is the shared form's size once plus one step per context:
	// from 1 context to 2,000 it barely grows, where it grew 2,000-fold.
	const ops = 1 << 18
	files := map[int][]byte{1: contextsPDF(1, ops), 2000: contextsPDF(2000, ops)}
	assertLinearGrowth(t, "PDF/A form pass, contexts", 1, 2000, func(k int) {
		d, err := OpenStream(bytes.NewReader(files[k]))
		if err != nil {
			t.Fatal(err)
		}
		d.formsInheritingResources()
	})
}

// A CCITT stream of white rows, a bit or so each, decoded past the limit the
// other filters keep: 2 KB of data could decode to gigabytes at open.
func TestCCITTDecodeBounded(t *testing.T) {
	data := bytes.Repeat([]byte{0xFF}, 2048) // V0 codes: one white row per bit
	out, err := ccittDecode(data, ccittParams{k: -1, columns: 1 << 20, limit: 8 << 20})
	if err == nil || len(out) > 8<<20 {
		t.Errorf("decoded %d bytes, err %v; want refused past 8 MB", len(out), err)
	}
}
