// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"image"
	"os"
	"regexp"
	"testing"
)

// twoFontDoc loads DejaVu Sans twice and draws different text in each.
func twoFontDoc(t *testing.T) (*Document, []*embeddedFont) {
	t.Helper()
	data, err := os.ReadFile("testdata/DejaVuSans.ttf")
	if err != nil {
		t.Skip(err)
	}
	d := NewDocument(595, 842)
	p := mustPage(t, d)
	for i, s := range []string{"Hello", "World"} {
		f, err := d.LoadFontFromStream(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.AddTextAt(s, TextStyle{Font: f, Size: 12}, 50, 700-float64(i)*20); err != nil {
			t.Fatal(err)
		}
	}
	return d, append([]*embeddedFont(nil), d.embeddedFonts...)
}

func embeddedProgram(t *testing.T, d *Document, ef *embeddedFont) []byte {
	t.Helper()
	_, id, ok := d.embeddedFontObjs(ef)
	if !ok {
		t.Fatal("no /FontFile2")
	}
	return decodedStreamData(d.objects[id].Value.(*pdfStream))
}

// GitHub issue #30 point 3: a whole TrueType program in a CIDFont kept its
// cmap, which ISO 32000-1 §9.9 says shall not be present there.
func TestIssue30WholeProgramWithoutCmap(t *testing.T) {
	d, efs := twoFontDoc(t)
	dir, err := readTableDirectory(embeddedProgram(t, d, efs[0]))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := dir["cmap"]; ok {
		t.Error("the embedded program has a cmap")
	}
	if _, ok := dir["glyf"]; !ok {
		t.Error("the embedded program lost its glyf table")
	}
}

// GitHub issue #30 points 1 and 2: a subset dropped cvt, fpgm and prep, and
// carried no subset tag.
func TestIssue30SubsetHintingAndTag(t *testing.T) {
	d, efs := twoFontDoc(t)
	if n, err := d.SubsetFonts(); err != nil || n != 2 {
		t.Fatalf("SubsetFonts: %d, %v", n, err)
	}
	tag := regexp.MustCompile(`^/[A-Z]{6}\+DejaVuSans$`)
	names := map[string]bool{}
	for _, ef := range efs {
		dir, err := readTableDirectory(embeddedProgram(t, d, ef))
		if err != nil {
			t.Fatal(err)
		}
		for _, tbl := range []string{"cvt ", "fpgm", "prep"} {
			if _, ok := dir[tbl]; !ok {
				t.Errorf("the subset lacks %q", tbl)
			}
		}
		cid, _, _ := d.embeddedFontObjs(ef)
		fd, _ := resolveRefToDict(d.objects, cid["/FontDescriptor"])
		type0 := d.objects[ef.fontObjectID].Value.(pdfDict)
		for what, v := range map[string]pdfValue{"Type0": type0["/BaseFont"], "CIDFont": cid["/BaseFont"], "FontName": fd["/FontName"]} {
			if n, _ := v.(pdfName); !tag.MatchString(string(n)) {
				t.Errorf("%s %v, want a tagged subset name", what, v)
			}
		}
		names[string(cid["/BaseFont"].(pdfName))] = true
	}
	if len(names) != 2 {
		t.Errorf("two different subsets share a name: %v", names)
	}
	// A second SubsetFonts names them alike, with one tag.
	before := names
	if _, err := d.SubsetFonts(); err != nil {
		t.Fatal(err)
	}
	for _, ef := range efs {
		cid, _, _ := d.embeddedFontObjs(ef)
		if n := string(cid["/BaseFont"].(pdfName)); !before[n] {
			t.Errorf("subsetting again renamed it %q", n)
		}
	}
	// The text still reads back.
	if txt, err := mustPage(t, reopenDoc(t, d)).ExtractText(); err != nil || !regexp.MustCompile(`Hello[\s\S]*World`).MatchString(txt) {
		t.Errorf("page reads %q, %v", txt, err)
	}
}

// GitHub issue #30 point 4: an OpenType-CFF font was never subset, so its
// whole program stayed in the file.
func TestIssue30CFFSubset(t *testing.T) {
	data, err := os.ReadFile("testdata/SourceSerif4-Regular.otf")
	if err != nil {
		t.Skip(err)
	}
	build := func() *Document {
		d := NewDocument(300, 200)
		f, err := d.LoadFontFromStream(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if err := mustPage(t, d).AddTextAt("Hello", TextStyle{Font: f, Size: 40}, 20, 100); err != nil {
			t.Fatal(err)
		}
		return d
	}
	whole, sub := build(), build()
	if n, err := sub.SubsetFonts(); err != nil || n != 1 {
		t.Fatalf("SubsetFonts: %d, %v", n, err)
	}
	var wb, sb bytes.Buffer
	if _, err := whole.WriteTo(&wb); err != nil {
		t.Fatal(err)
	}
	if _, err := sub.WriteTo(&sb); err != nil {
		t.Fatal(err)
	}
	if sb.Len() > wb.Len()/2 {
		t.Errorf("subset file %d bytes, whole %d", sb.Len(), wb.Len())
	}
	back := reopenDoc(t, sub)
	if txt, err := mustPage(t, back).ExtractText(); err != nil || txt != "Hello" {
		t.Errorf("page reads %q, %v", txt, err)
	}
	a, err := mustPage(t, reopenDoc(t, whole)).RenderImage(RenderOptions{DPI: 72})
	if err != nil {
		t.Fatal(err)
	}
	b, err := mustPage(t, back).RenderImage(RenderOptions{DPI: 72})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.(*image.RGBA).Pix, b.(*image.RGBA).Pix) {
		t.Error("the subset renders differently from the whole font")
	}
	cid, _, _ := back.embeddedFontFile(&embeddedFont{fontObjectID: fontObjOf(t, back)}, "/FontFile3")
	if n, _ := cid["/BaseFont"].(pdfName); !regexp.MustCompile(`^/[A-Z]{6}\+`).MatchString(string(n)) {
		t.Errorf("BaseFont %v carries no subset tag", cid["/BaseFont"])
	}
}

// fontObjOf is the object number of the page's one Type0 font.
func fontObjOf(t *testing.T, d *Document) int {
	t.Helper()
	fonts, _ := resolveRefToDict(d.objects, mustPage(t, d).pageResources()["/Font"])
	for _, v := range fonts {
		if r, ok := v.(pdfRef); ok {
			return r.Num
		}
	}
	t.Fatal("no font")
	return 0
}
