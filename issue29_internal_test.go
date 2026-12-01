// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// withGeneration rewrites object num of a hardeningPDF file, and every
// reference to it, as generation 1.
func withGeneration(data []byte, num int) []byte {
	s := string(data)
	n := strconv.Itoa(num)
	s = strings.Replace(s, "\n"+n+" 0 obj", "\n"+n+" 1 obj", 1)
	s = regexp.MustCompile(`\b`+n+` 0 R\b`).ReplaceAllString(s, n+" 1 R")
	x := strings.Index(s, "xref\n")
	rows := strings.SplitAfter(s[x:], "\n")
	// rows[0] "xref", rows[1] "0 N", rows[2] object 0, rows[2+num] object num.
	rows[2+num] = strings.Replace(rows[2+num], "00000 n", "00001 n", 1)
	return []byte(s[:x] + strings.Join(rows, ""))
}

// GitHub issue #29 point 3: a reference to an object of generation 1 kept
// its generation while the object was written as generation 0, by a save
// and by ImportPage.
func TestIssue29GenerationNotKept(t *testing.T) {
	objs := pageWith("", "", "<< /XObject << /Logo 5 0 R >> >>", "/Logo Do")
	objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length 0 >> stream\n0 0 5 5 re f\nendstream")
	src, err := openCrafted(t, withGeneration(hardeningPDF(objs...), 5))
	if err != nil {
		t.Fatal(err)
	}
	if len(mustPage(t, src).Forms()) != 1 {
		t.Fatal("the source's form is not read")
	}
	check := func(what string, d *Document) {
		t.Helper()
		var buf bytes.Buffer
		if _, err := d.WriteTo(&buf); err != nil {
			t.Fatal(err)
		}
		if m := regexp.MustCompile(`\b\d+ [1-9]\d* R\b`).Find(buf.Bytes()); m != nil {
			t.Errorf("%s: wrote the reference %q to an object written as generation 0", what, m)
		}
	}
	dst := NewDocument(240, 140)
	f, err := dst.ImportPage(src, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := mustPage(t, dst).AddForm(f, Rectangle{URX: 240, URY: 140}); err != nil {
		t.Fatal(err)
	}
	check("ImportPage", dst)
	check("WriteTo", src)

	// An appended revision keeps the file's generations.
	inc, err := openCrafted(t, withGeneration(hardeningPDF(objs...), 5))
	if err != nil {
		t.Fatal(err)
	}
	if err := inc.Rotate(Rotate90, 1); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := inc.WriteIncremental(&buf); err != nil {
		t.Fatal(err)
	}
	back, err := openCrafted(t, buf.Bytes())
	if err != nil || len(mustPage(t, back).Forms()) != 1 {
		t.Errorf("after an incremental save the form is not found (%v)", err)
	}
}

// GitHub issue #29 point 2: Size of an imported page whose CropBox does not
// start at the origin was the box's upper-right corner.
func TestIssue29ImportedSizeIsExtent(t *testing.T) {
	src := NewDocument(240, 140)
	if err := mustPage(t, src).SetCropBox(Rectangle{LLX: 10, LLY: 20, URX: 210, URY: 120}); err != nil {
		t.Fatal(err)
	}
	src = reopenDoc(t, src)
	for _, rot := range []RotationAngle{Rotate0, Rotate90} {
		if err := src.SetRotation(rot, 1); err != nil {
			t.Fatal(err)
		}
		f, err := NewDocument(300, 200).ImportPage(src, 1)
		if err != nil {
			t.Fatal(err)
		}
		w, h := f.Size()
		want := [2]float64{200, 100}
		if rot == Rotate90 {
			want = [2]float64{100, 200}
		}
		if w != want[0] || h != want[1] {
			t.Errorf("rotation %d: Size %v x %v, want %v x %v", rot, w, h, want[0], want[1])
		}
	}
}

// GitHub issue #29 point 4: Page.Forms and listing annotations wrote to
// the document while reading; several goroutines raced (go test -race).
func TestIssue29ConcurrentReads(t *testing.T) {
	d0 := NewDocument(200, 200)
	p0 := mustPage(t, d0)
	if err := p0.AddForm(d0.CreateForm(10, 10), Rectangle{URX: 10, URY: 10}); err != nil {
		t.Fatal(err)
	}
	if err := p0.Annotations().Add(NewTextAnnotation(p0, Point{X: 50, Y: 50})); err != nil {
		t.Fatal(err)
	}
	d := reopenDoc(t, d0)
	p := mustPage(t, d)
	done := make(chan bool)
	for range 4 {
		go func() {
			defer func() { done <- true }()
			for range 50 {
				_ = p.Forms()
				_ = p.Annotations().All()
				_ = p.Annotations().Count()
			}
		}()
	}
	for range 4 {
		<-done
	}
	if len(p.Forms()) != 1 || p.Annotations().Count() != 1 {
		t.Errorf("%d forms, %d annotations; want 1 and 1", len(p.Forms()), p.Annotations().Count())
	}
}

// GitHub issue #29 point 1: a form without resources drawn by two forms
// that agree on its font, one of which also has a /DefaultRGB the form
// never paints in, was reported as a conflict and kept from the font.
func TestIssue29UnusedDefaultRGBNoConflict(t *testing.T) {
	mk := func(label string) []byte {
		objs := pageWith("", "", "<< /XObject << /L 6 0 R /R 7 0 R >> >>", "q /L Do Q q 1 0 0 1 80 0 cm /R Do Q")
		return hardeningPDF(append(objs,
			"<< /Type /XObject /Subtype /Form /BBox [0 0 160 90] /Length 0 >> stream\n"+label+"\nendstream",
			"<< /Type /XObject /Subtype /Form /BBox [0 0 160 90] /Resources << /XObject << /Label 5 0 R >> /Font << /Body 8 0 R >> /ColorSpace << /DefaultRGB [/CalRGB << /WhitePoint [0.9505 1 1.089] >>] >> >> /Length 0 >> stream\n/Label Do\nendstream",
			"<< /Type /XObject /Subtype /Form /BBox [0 0 160 90] /Resources << /XObject << /Label 5 0 R >> /Font << /Body 8 0 R >> >> /Length 0 >> stream\n/Label Do\nendstream",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")...)
	}
	for _, c := range []struct {
		name, label string
		conflict    bool
	}{
		{"gray only", "0 g BT /Body 12 Tf 12 25 Td (Sample) Tj ET", false},
		{"paints in RGB", "1 0 0 rg BT /Body 12 Tf 12 25 Td (Sample) Tj ET", true},
	} {
		d, err := openCrafted(t, mk(c.label))
		if err != nil {
			t.Fatal(err)
		}
		rep, err := d.ConvertToPDFA(PDFA2B)
		if err != nil {
			t.Fatal(err)
		}
		if got := hasPDFARule(rep, "INHERITED_RESOURCES"); got != c.conflict {
			t.Errorf("%s: INHERITED_RESOURCES %v, want %v (%v)", c.name, got, c.conflict, rep.Issues)
		}
	}
}
