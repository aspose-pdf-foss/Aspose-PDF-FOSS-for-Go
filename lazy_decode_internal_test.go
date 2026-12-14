// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// A stream opening left encoded was decoded at every read: for each font
// dictionary sharing a font program, each colour space sharing a profile, each
// painting of a shading or a pattern, each placement of an image, each pass
// over a page's content. GHSA-j4cj-9rcv-35mc point 5 fixed it for the PDF/A
// and PDF/UA calls; these are the others.

const lazySize = 1 << 20

// lazyStream is a stream object with dict whose data decodes to lazySize
// bytes of fill.
func lazyStream(dict string, fill byte) string {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, _ = w.Write(bytes.Repeat([]byte{fill}, lazySize))
	_ = w.Close()
	return streamObject(dict+" /Filter /FlateDecode", buf.Bytes())
}

// openLeavingEncoded opens data with nothing decoded at open, as a file
// whose streams are past the open budget is.
func openLeavingEncoded(t *testing.T, data []byte) *Document {
	t.Helper()
	saved := maxEagerTotal
	maxEagerTotal = 0
	defer func() { maxEagerTotal = saved }()
	return openHardening(t, data)
}

// lazySpent runs fn as one call and reports what it decoded of the streams
// left encoded.
func lazySpent(d *Document, fn func()) int {
	l := d.holdDecoded()
	defer l.release()
	before := l.left
	fn()
	return before - l.left
}

func TestStreamLeftEncodedDecodedOncePerCall(t *testing.T) {
	const n = 6
	each := func(format string) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(strings.ReplaceAll(format, "#", fmt.Sprint(i)))
		}
		return b.String()
	}
	// The shared stream is object 5 in every file, and what shares it
	// objects 10 to 15 where there are several.
	onePage := func(res, content string, extra ...string) []string {
		return append(pageWith("", "", "<< "+res+" >>", content), extra...)
	}
	const pad = "<< >>"
	const descriptor = "<< /Type /FontDescriptor /FontName /Shared /Flags 4 /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile2 5 0 R >>"
	fonts := []string{lazyStream("", 0), descriptor, pad, pad, pad}
	images := []string{lazyStream("/Type /XObject /Subtype /Image /Width 1024 /Height 1024 /ColorSpace /DeviceGray /BitsPerComponent 8", 0), pad, pad, pad, pad}
	globals := []string{lazyStream("", 0), pad, pad, pad, pad}
	for i := 0; i < n; i++ {
		fonts = append(fonts, "<< /Type /Font /Subtype /TrueType /BaseFont /Shared /FirstChar 120 /LastChar 120 /Widths [500] /FontDescriptor 6 0 R >>")
		images = append(images, streamObject("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /SMask 5 0 R", []byte{0}))
		globals = append(globals, streamObject("/Type /XObject /Subtype /Image /Width 8 /Height 8 /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /JBIG2Decode /DecodeParms << /JBIG2Globals 5 0 R >>", []byte{0}))
	}
	pages := []string{"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [6 0 R 7 0 R 8 0 R 9 0 R 10 0 R 11 0 R] /Count 6 >>",
		pad, pad, lazyStream("", ' ')}
	for i := 0; i < n; i++ {
		pages = append(pages, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R >>")
	}
	render := func(d *Document) { _, _ = d.RenderImage(1, RenderOptions{DPI: 36}) }
	text := func(d *Document) { _, _ = d.ExtractText() }
	// What a call takes of its allowance beside decoding the stream: the page
	// of each JBIG2 image, 8 rows of 8 (jbig2_work.go).
	more := map[string]int{"JBIG2 globals of several images": n * 8 * (jbig2RowCost + 8) / jbig2WorkShare}
	for _, c := range []struct {
		name string
		objs []string
		ops  map[string]func(*Document)
	}{
		{"font program of several fonts",
			onePage("/Font << "+each("/G# 1# 0 R ")+" >>", "BT "+each("/G# 12 Tf 1 0 0 1 20 1#0 Tm (x) Tj ")+"ET", fonts...),
			map[string]func(*Document){"RenderImage": render, "ExtractText": text,
				"WriteHTML": func(d *Document) { _ = d.WriteHTML(&bytes.Buffer{}) }}},
		{"profile of several colour spaces",
			onePage("/ColorSpace << "+each("/C# [/ICCBased 5 0 R] ")+" >>", each("/C# cs 0.5 sc # 0 5 5 re f "),
				lazyStream("/N 1", 0)),
			map[string]func(*Document){"RenderImage": render}},
		{"function of a shading painted several times",
			onePage("/Shading << /S << /ShadingType 2 /ColorSpace /DeviceGray /Coords [0 0 200 0] /Function 5 0 R >> >>", each("/S sh "),
				lazyStream(fmt.Sprintf("/FunctionType 0 /Domain [0 1] /Range [0 1] /Size [%d] /BitsPerSample 8", lazySize), 0)),
			map[string]func(*Document){"RenderImage": render}},
		{"tiling pattern used several times",
			onePage("/Pattern << /P 5 0 R >>", each("/Pattern cs /P scn # 0 5 5 re f "),
				lazyStream("/PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 5 5] /XStep 5 /YStep 5 /Resources << >>", ' ')),
			map[string]func(*Document){"RenderImage": render,
				"ConvertToGrayscale": func(d *Document) { _ = d.ConvertToGrayscale() }}},
		{"image placed several times",
			onePage("/XObject << /Im 5 0 R >>", each("q 10 0 0 10 # 0 cm /Im Do Q "), images[0]),
			map[string]func(*Document){"ExtractImages": func(d *Document) { _, _ = d.ExtractImages() }}},
		{"soft mask of several images",
			onePage("/XObject << "+each("/I# 1# 0 R ")+" >>", each("q 10 0 0 10 # 0 cm /I# Do Q "), images...),
			map[string]func(*Document){"RenderImage": render}},
		{"JBIG2 globals of several images",
			onePage("/XObject << "+each("/I# 1# 0 R ")+" >>", each("q 10 0 0 10 # 0 cm /I# Do Q "), globals...),
			map[string]func(*Document){"RenderImage": render}},
		{"content of several pages", pages,
			map[string]func(*Document){"ExtractText": text,
				"ValidatePDFA": func(d *Document) { d.ValidatePDFA(PDFA2B) }}},
	} {
		for name, op := range c.ops {
			t.Run(c.name+"/"+name, func(t *testing.T) {
				d := openLeavingEncoded(t, hardeningPDF(c.objs...))
				s, ok := d.objects[5].Value.(*pdfStream)
				if !ok || s.Decoded || s.lazy == nil {
					t.Fatalf("object 5 is not a stream left encoded: %T", d.objects[5].Value)
				}
				switch spent := lazySpent(d, func() { op(d) }); {
				case spent == 0:
					t.Error("the stream was not read")
				case spent > lazySize+more[c.name]:
					t.Errorf("decoded %d bytes of a stream of %d and %d more", spent, lazySize, more[c.name])
				}
				if l := d.decodes(); l.data != nil || l.calls != 0 {
					t.Errorf("kept after the call: %d streams, %d calls", len(l.data), l.calls)
				}
			})
		}
	}
}

// twoLazyStreams is a document with two streams left encoded, objects 5 and 6.
func twoLazyStreams(t *testing.T) (*Document, *pdfStream, *pdfStream) {
	t.Helper()
	objs := append(pageWith("", "", "<< >>", ""), lazyStream("", 'a'), lazyStream("", 'b'))
	d := openLeavingEncoded(t, hardeningPDF(objs...))
	return d, d.objects[5].Value.(*pdfStream), d.objects[6].Value.(*pdfStream)
}

func TestLazyDecodeOutsideACallKeepsNothing(t *testing.T) {
	d, a, _ := twoLazyStreams(t)
	if got := decodedStreamData(a); len(got) != lazySize || got[0] != 'a' {
		t.Fatalf("decoded %d bytes", len(got))
	}
	if l := d.decodes(); l.data != nil {
		t.Errorf("%d streams kept outside a call", len(l.data))
	}
}

func TestLazyDecodeAllowance(t *testing.T) {
	d, a, b := twoLazyStreams(t)
	l := d.holdDecoded()
	defer l.release()
	if want := lazyDecodeFloor + lazyDecodePerByte*len(d.source); l.left != want {
		t.Fatalf("allowance %d, want %d", l.left, want)
	}
	l.left = lazySize + lazySize/2
	if got, err := decodeStreamOnce(a); err != nil || len(got) != lazySize {
		t.Fatalf("first stream: %d bytes, %v", len(got), err)
	}
	// The second does not fit: it reads as one that does not decode, and
	// goes on doing so however often it is asked for.
	for i := 0; i < 3; i++ {
		if _, err := decodeStreamOnce(b); err == nil {
			t.Fatal("second stream decoded past the allowance")
		}
		if got := decodedStreamData(b); !bytes.Equal(got, b.Data) {
			t.Fatal("a stream past the allowance must read as stored")
		}
	}
	if l.left > 0 {
		t.Errorf("allowance left after a refused stream: %d", l.left)
	}
	// What was decoded stays readable.
	if got, err := decodeStreamOnce(a); err != nil || len(got) != lazySize {
		t.Errorf("first stream again: %d bytes, %v", len(got), err)
	}
}

func TestLazyDecodeKeepsNoMoreThanTheOpenBudget(t *testing.T) {
	d, a, b := twoLazyStreams(t)
	lowerOpenBudget(t, lazySize+lazySize/2)
	l := d.holdDecoded()
	defer l.release()
	start := l.left
	decodedStreamData(a)
	decodedStreamData(a)
	if spent := start - l.left; spent != lazySize {
		t.Fatalf("one stream read twice decoded %d bytes", spent)
	}
	decodedStreamData(b) // a no longer fits beside it
	if len(l.data) != 1 || l.held != lazySize || l.data[b] == nil {
		t.Fatalf("kept %d streams, %d bytes", len(l.data), l.held)
	}
	decodedStreamData(a)
	if spent := start - l.left; spent != 3*lazySize {
		t.Errorf("decoded %d bytes in all, want %d", spent, 3*lazySize)
	}
	// A stream larger than what may be kept is still kept while it is the
	// one being read.
	maxEagerTotal = lazySize / 2
	decodedStreamData(b)
	decodedStreamData(b)
	if spent := start - l.left; spent != 4*lazySize {
		t.Errorf("a stream over the limit read twice: %d bytes decoded in all, want %d", spent, 4*lazySize)
	}
}

func TestLazyDecodeFollowsReplacedData(t *testing.T) {
	d, a, b := twoLazyStreams(t)
	l := d.holdDecoded()
	defer l.release()
	if got := decodedStreamData(a); got[0] != 'a' {
		t.Fatal("first read")
	}
	a.Data = b.Data
	if got := decodedStreamData(a); got[0] != 'b' {
		t.Error("data replaced during the call: the old decoding was returned")
	}
	if len(l.data) != 1 || l.held != lazySize {
		t.Errorf("kept %d streams, %d bytes", len(l.data), l.held)
	}
}

// Copies of a document's streams belong to the document they are in, so its
// calls keep what they decode to.
func TestLazyStreamsFollowTheirDocument(t *testing.T) {
	objs := pageWith("", "", "<< /XObject << /Im 5 0 R >> >>", "q 10 0 0 10 0 0 cm /Im Do Q")
	objs = append(objs, lazyStream("/Type /XObject /Subtype /Image /Width 1024 /Height 1024 /ColorSpace /DeviceGray /BitsPerComponent 8", 0))
	data := hardeningPDF(objs...)
	owned := func(t *testing.T, d *Document) {
		t.Helper()
		n := 0
		for _, obj := range d.objects {
			if s, ok := obj.Value.(*pdfStream); ok && !s.Decoded && s.Dict["/Filter"] != nil {
				n++
				if s.lazy != d.decodes() {
					t.Errorf("object %d belongs to another document", obj.Num)
				}
			}
		}
		if n == 0 {
			t.Error("no stream left encoded")
		}
		if d.decodes().size != len(data) {
			t.Errorf("file size %d, want %d", d.decodes().size, len(data))
		}
	}
	src := openLeavingEncoded(t, data)
	t.Run("Split", func(t *testing.T) {
		parts, err := src.Split()
		if err != nil {
			t.Fatal(err)
		}
		owned(t, parts[0])
	})
	t.Run("Extract", func(t *testing.T) {
		part, err := src.Extract(PageRange{1, 1})
		if err != nil {
			t.Fatal(err)
		}
		owned(t, part)
	})
	t.Run("Append", func(t *testing.T) {
		dst := NewDocument(200, 200)
		if err := dst.Append(src); err != nil {
			t.Fatal(err)
		}
		owned(t, dst)
	})
	t.Run("ImportPage", func(t *testing.T) {
		dst := NewDocument(200, 200)
		if _, err := dst.ImportPage(src, 1); err != nil {
			t.Fatal(err)
		}
		owned(t, dst)
	})
	owned(t, src)
}

// Calls side by side share what is decoded and end cleanly (run under the
// race detector in CI).
func TestLazyDecodeConcurrentCalls(t *testing.T) {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R >>",
		lazyStream("", ' ')}
	d := openLeavingEncoded(t, hardeningPDF(objs...))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := d.Page(1 + i%2)
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := p.ExtractText(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if l := d.decodes(); l.data != nil || l.calls != 0 {
		t.Errorf("kept after the calls: %d streams, %d calls", len(l.data), l.calls)
	}
}
