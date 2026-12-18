// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

// GHSA-47rr-m6qm-r2rh point 1: a list of resources whose entries name the
// list again was gone through again at every such entry, so an import of a
// page of a few hundred bytes did not return. What the page draws is still
// copied, and the image it does not draw is still left out.
func TestImportOfResourcesNamingTheirList(t *testing.T) {
	var self []string
	for i := range 4 {
		self = append(self, fmt.Sprintf("/E%d << /Font 5 0 R /XObject 5 0 R >>", i))
	}
	list := "<< /F1 6 0 R " + strings.Join(self, " ") + " >>"
	objs := []string{list, "<< /Type /Font /Subtype /Type1 /BaseFont /DrawnFont >>",
		"<< /Type /XObject /Subtype /Form /Name /DrawnForm /BBox [0 0 10 10] /Length 0 >> stream\n0 0 5 5 re f\nendstream",
		"<< /Type /XObject /Subtype /Image /Name /UndrawnImage /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Length 0 >> stream\nx\nendstream"}
	const res = "<< /Font 5 0 R /XObject << /X1 7 0 R /Im 8 0 R >> >>"
	const content = "BT /F1 12 Tf (x) Tj ET /X1 Do"
	page := hardeningPDF(append(pageWith("", "", res, content), objs...)...)
	form := hardeningPDF(append(append(pageWith("", "", "<< /XObject << /X0 9 0 R >> >>", "/X0 Do"), objs...),
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources "+res+" /Length 0 >> stream\n"+content+"\nendstream")...)
	saved := func(t *testing.T, d *Document) string {
		t.Helper()
		var b bytes.Buffer
		if _, err := d.WriteTo(&b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	kept := func(t *testing.T, out string) {
		t.Helper()
		if !strings.Contains(out, "/DrawnForm") || !strings.Contains(out, "/DrawnFont") {
			t.Error("what the page draws was not copied")
		}
		if strings.Contains(out, "/UndrawnImage") {
			t.Error("the image the page does not draw was copied")
		}
	}
	t.Run("ImportPage", func(t *testing.T) {
		src := openHardening(t, page)
		withinDeadline(t, 5*time.Second, func() {
			dst := NewDocument(595, 842)
			f, err := dst.ImportPage(src, 1)
			if err != nil {
				t.Fatal(err)
			}
			if err := mustPage(t, dst).AddForm(f, Rectangle{URX: 100, URY: 100}); err != nil {
				t.Fatal(err)
			}
			kept(t, saved(t, dst))
		})
	})
	t.Run("ImportForm", func(t *testing.T) {
		src := openHardening(t, form)
		forms := mustPage(t, src).Forms()
		if len(forms) != 1 {
			t.Fatalf("%d forms, want 1", len(forms))
		}
		withinDeadline(t, 5*time.Second, func() {
			dst := NewDocument(595, 842)
			f, err := dst.ImportForm(forms[0])
			if err != nil {
				t.Fatal(err)
			}
			if err := mustPage(t, dst).AddForm(f, Rectangle{URX: 100, URY: 100}); err != nil {
				t.Fatal(err)
			}
			kept(t, saved(t, dst))
		})
	})
	t.Run("NUp and Booklet", func(t *testing.T) {
		src := openHardening(t, page)
		withinDeadline(t, 5*time.Second, func() {
			n, err := src.NUp(NUpOptions{Rows: 1, Cols: 2})
			if err != nil {
				t.Fatal(err)
			}
			kept(t, saved(t, n))
			b, err := src.Booklet(BookletOptions{})
			if err != nil {
				t.Fatal(err)
			}
			kept(t, saved(t, b))
		})
	})
}

// Lists that name the next list from two entries each, 24 deep, are cut once
// each: gone through at every naming, the work doubled at each level.
func TestImportOfListsNamedTwice(t *testing.T) {
	const levels = 24
	objs := pageWith("", "", fmt.Sprintf("<< /Font 5 0 R /XObject << /Im %d 0 R >> >>", 5+levels), "0 0 5 5 re f")
	for i := range levels {
		next := fmt.Sprintf("%d 0 R", 6+i)
		if i == levels-1 {
			next = "<< >>"
		}
		objs = append(objs, fmt.Sprintf("<< /A << /Font %s >> /B << /Font %s >> >>", next, next))
	}
	objs = append(objs,
		"<< /Type /XObject /Subtype /Image /Name /UndrawnImage /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Length 0 >> stream\nx\nendstream")
	src := openHardening(t, hardeningPDF(objs...))
	withinDeadline(t, 5*time.Second, func() {
		dst := NewDocument(595, 842)
		f, err := dst.ImportPage(src, 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := mustPage(t, dst).AddForm(f, Rectangle{URX: 100, URY: 100}); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if _, err := dst.WriteTo(&b); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.String(), "/UndrawnImage") {
			t.Error("the image the page does not draw was copied")
		}
	})
}

// One dictionary listed both as /Font and as /XObject is gone through for
// each: what may be dropped depends on the kind, a font other than Type3
// staying where it is listed.
func TestImportOfListUnderTwoKinds(t *testing.T) {
	objs := append(pageWith("", "", "<< /Font 5 0 R /XObject 5 0 R >>", "/X1 Do"),
		"<< /X1 6 0 R /Im 7 0 R >>",
		"<< /Type /XObject /Subtype /Form /Name /DrawnForm /BBox [0 0 10 10] /Length 0 >> stream\n0 0 5 5 re f\nendstream",
		"<< /Type /XObject /Subtype /Image /Name /UndrawnImage /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Length 0 >> stream\nx\nendstream")
	src := openHardening(t, hardeningPDF(objs...))
	dst := NewDocument(595, 842)
	f, err := dst.ImportPage(src, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := mustPage(t, dst).AddForm(f, Rectangle{URX: 100, URY: 100}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := dst.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	if out := b.String(); !strings.Contains(out, "/DrawnForm") || strings.Contains(out, "/UndrawnImage") {
		t.Errorf("drawn form copied: %v, undrawn image copied: %v", strings.Contains(out, "/DrawnForm"), strings.Contains(out, "/UndrawnImage"))
	}
}
