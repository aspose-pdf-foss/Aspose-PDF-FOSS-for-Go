// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

// checkSFNT verifies an sfnt's table checksums (head's taken with
// checkSumAdjustment at 0) and that the whole file sums to 0xB1B0AFBA.
func checkSFNT(t *testing.T, name string, file []byte) {
	t.Helper()
	if len(file) < 12 {
		t.Fatalf("%s: %d bytes", name, len(file))
	}
	n := int(binary.BigEndian.Uint16(file[4:6]))
	for i := 0; i < n; i++ {
		rec := file[12+16*i:]
		tag := string(rec[:4])
		sum := binary.BigEndian.Uint32(rec[4:8])
		off, length := binary.BigEndian.Uint32(rec[8:12]), binary.BigEndian.Uint32(rec[12:16])
		tbl := append([]byte(nil), file[off:off+length]...)
		if tag == "head" {
			clear(tbl[8:12])
		}
		if got := tableChecksum(tbl); got != sum {
			t.Errorf("%s: table %s checksum %08X, directory says %08X", name, tag, got, sum)
		}
	}
	if got := tableChecksum(file); got != 0xB1B0AFBA {
		t.Errorf("%s: whole file sums to %08X, want B1B0AFBA", name, got)
	}
}

// GitHub issue #31 point 1: a font program assembled from a font's own head
// kept the original checkSumAdjustment in both sums.
func TestAssembledSFNTChecksums(t *testing.T) {
	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[8:12], 0xDEADBEEF)
	head[0], head[1] = 0, 1
	orig := append([]byte(nil), head...)
	file := assembleSFNT(map[string][]byte{"head": head, "maxp": {0, 0, 0x50, 0, 0, 3}})
	checkSFNT(t, "assembled", file)
	if !bytes.Equal(head, orig) {
		t.Error("the caller's head was changed")
	}

	programs := func(d *Document) map[string][]byte {
		out := map[string][]byte{}
		for _, obj := range d.objects {
			desc, ok := obj.Value.(pdfDict)
			if !ok || dictGetName(desc, "/Type") != "/FontDescriptor" {
				continue
			}
			for _, key := range []string{"/FontFile2", "/FontFile3"} {
				if st, ok := resolveRef(d.objects, desc[key]).(*pdfStream); ok {
					out[dictGetName(desc, "/FontName")+key] = decodedStreamData(st)
				}
			}
		}
		return out
	}
	for _, c := range []struct {
		file   string
		subset bool
	}{
		{"testdata/DejaVuSans.ttf", false},
		{"testdata/DejaVuSans.ttf", true},
		{"testdata/SourceSerif4-Regular.otf", false},
		{"testdata/SourceSerif4-Regular.otf", true},
	} {
		d := NewDocument(595, 842)
		f, err := d.LoadFont(c.file)
		if err != nil {
			t.Fatal(err)
		}
		p, _ := d.Page(1)
		if err := p.AddTextAt("Hello", TextStyle{Font: f, Size: 12}, 72, 720); err != nil {
			t.Fatal(err)
		}
		if c.subset {
			if _, err := d.SubsetFonts(); err != nil {
				t.Fatal(err)
			}
		}
		var buf bytes.Buffer
		if _, err := d.WriteTo(&buf); err != nil {
			t.Fatal(err)
		}
		re := openHardening(t, buf.Bytes())
		progs := programs(re)
		if len(progs) == 0 {
			t.Fatalf("%s: no embedded program", c.file)
		}
		for name, prog := range progs {
			if bytes.HasPrefix(prog, []byte{0, 1, 0, 0}) || bytes.HasPrefix(prog, []byte("OTTO")) {
				checkSFNT(t, fmt.Sprintf("%s subset=%v %s", c.file, c.subset, name), prog)
			}
		}
	}
}

// Point 2: the catalog was not among the objects checked for PDF/A's string
// length limit, so a long /Lang passed.
func TestLongLangFailsPDFA(t *testing.T) {
	d := NewDocument(595, 842)
	d.SetLanguage(strings.Repeat("a", 40000))
	r, err := d.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if r.Conformant || !pdfaHasRule(r, "STRING_TOO_LONG") {
		t.Errorf("conformant %v, issues %v", r.Conformant, r.Issues)
	}
}

// Point 3: a form painting through a named colour space that resolves to
// DeviceRGB depends on the caller's /DefaultRGB, which one caller has and
// the other not; it was given resources of its own and lost it.
func TestNamedRGBSpaceKeepsInheritedDefault(t *testing.T) {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Contents 6 0 R /Resources << /ColorSpace << /CS0 /DeviceRGB" +
			" /DefaultRGB [/CalRGB << /WhitePoint [0.9505 1 1.089] /Matrix [0.1805 0.0722 0.9505 0.3576 0.7152 0.1192 0.4124 0.2126 0.0193] >>] >>" +
			" /XObject << /F 4 0 R /G 5 0 R >> >> >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 100 100] /Length 0 >> stream\n/CS0 cs 1 0 0 sc 0 0 100 100 re f\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /ColorSpace << /CS0 /DeviceRGB >> /XObject << /F 4 0 R >> >> /Length 0 >> stream\n/F Do\nendstream",
		"<< /Length 0 >> stream\n/F Do 1 0 0 1 100 0 cm /G Do\nendstream",
	}
	d := openHardening(t, hardeningPDF(objs...))
	r, err := d.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if !pdfaHasRule(r, "INHERITED_RESOURCES") {
		t.Errorf("conformant %v, issues %v", r.Conformant, r.Issues)
	}
	if form, _ := d.objects[4].Value.(*pdfStream); form == nil || form.Dict["/Resources"] != nil {
		t.Error("the form was given resources of its own")
	}
}

// Point 4: which streams were decoded at open, within the shared budget,
// followed map order, so saving the same file gave different bytes.
func TestOpenDecodesInObjectOrder(t *testing.T) {
	saved := maxEagerTotal
	maxEagerTotal = 3 << 20 // eleven images of about 1 MiB: some are left encoded
	defer func() { maxEagerTotal = saved }()
	const side = 600
	raw := make([]byte, side*side*3)
	for i := range raw {
		raw[i] = byte(i*7 + i/side)
	}
	data := flateOnce(raw)
	var kids []string
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	for i := 0; i < 11; i++ {
		page, content, im := 3+3*i, 4+3*i, 5+3*i
		kids = append(kids, fmt.Sprintf("%d 0 R", page))
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents %d 0 R /Resources << /XObject << /I %d 0 R >> >> >>", content, im),
			"<< /Length 0 >> stream\nq 100 0 0 100 0 0 cm /I Do Q\nendstream",
			fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /FlateDecode /Length %d >> stream\n%s\nendstream", side, side, len(data), data))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count 11 >>", strings.Join(kids, " "))
	file := hardeningPDF(objs...)
	var first [32]byte
	for run := 0; run < 8; run++ {
		var buf bytes.Buffer
		if _, err := openHardening(t, file).WriteTo(&buf); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(buf.Bytes())
		if run == 0 {
			first = sum
		} else if sum != first {
			t.Fatalf("run %d wrote different bytes", run)
		}
	}
}

// flateOnce compresses b with zlib at a level the writer does not use, so a
// stream saved as stored differs from one decoded and compressed again.
func flateOnce(b []byte) []byte {
	var buf bytes.Buffer
	w, _ := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

// Point 5: a fragment or paragraph whose link names a page the document
// lacks was refused after its background and text were drawn.
func TestRefusedLinkDrawsNothing(t *testing.T) {
	d := NewDocument(595, 842)
	p, _ := d.Page(1)
	before, _ := p.contentStreams()
	f := NewTextFragment("Draft text")
	f.Position = Position{XIndent: 72, YIndent: 720}
	f.TextState.BackgroundColor = &Color{R: 1, G: 1, A: 1}
	f.Hyperlink = NewLocalHyperlink(2)
	if err := NewTextBuilder(p).AppendText(f); err == nil {
		t.Fatal("a link to a missing page was accepted")
	}

	// A paragraph: its second line links to the missing page.
	tp := NewTextParagraph()
	tp.Rectangle = Rectangle{LLX: 72, LLY: 400, URX: 400, URY: 600}
	tp.AppendLine(NewTextFragment("First line"))
	bad := NewTextFragment("Second line")
	bad.Hyperlink = NewLocalHyperlink(2)
	tp.AppendLine(bad)
	if err := NewTextBuilder(p).AppendParagraph(tp); err == nil {
		t.Fatal("a paragraph linking to a missing page was accepted")
	}
	after, _ := p.contentStreams()
	if !bytes.Equal(before, after) {
		t.Errorf("the page changed: %q", after)
	}
	if text, _ := p.ExtractText(); strings.TrimSpace(text) != "" {
		t.Errorf("text drawn: %q", text)
	}
}
