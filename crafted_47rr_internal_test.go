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

// selfColorantsFile is a page painting with a DeviceN space whose /Colorants
// names the space itself k times; the Separation space of its one colourant
// and the space take alt as their alternate. Objects 5 to 8.
func selfColorantsFile(k int, alt string) []byte {
	self := make([]string, k)
	for i := range self {
		self[i] = fmt.Sprintf("/k%d 5 0 R", i)
	}
	fn := "<< /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [1] /N 1 >>"
	if alt == "/DeviceCMYK" {
		fn = "<< /FunctionType 2 /Domain [0 1] /C0 [0 0 0 0] /C1 [0 0 0 1] /N 1 >>"
	}
	return hardeningPDF(append(pageWith("", "", "<< /ColorSpace << /CS0 5 0 R >> >>", "/CS0 cs 1 sc 0 0 10 10 re f"),
		"[/DeviceN [/Spot] "+alt+" 6 0 R << /Colorants << /Spot 7 0 R "+strings.Join(self, " ")+" >> >>]",
		fn,
		"[/Separation /Spot "+alt+" 6 0 R]")...)
}

// GHSA-47rr-m6qm-r2rh point 2: the PDF/A check of the colourants of a DeviceN
// space went into the space again for every entry naming it, eight levels
// deep: ten such entries took ten seconds. The alternate of the colourant is
// still judged: DeviceCMYK under the sRGB intent ConvertToPDFA adds fails.
func TestPDFAOfDeviceNNamingItselfInColorants(t *testing.T) {
	for _, alt := range []string{"/DeviceGray", "/DeviceCMYK"} {
		t.Run(alt, func(t *testing.T) {
			d := openHardening(t, selfColorantsFile(16, alt))
			var r *PDFAValidationReport
			withinDeadline(t, 5*time.Second, func() {
				d.ValidatePDFA(PDFA2B)
				var err error
				if r, err = d.ConvertToPDFA(PDFA2B); err != nil {
					t.Fatal(err)
				}
			})
			var cmyk bool
			for _, issue := range r.Issues {
				cmyk = cmyk || strings.Contains(issue.Message, "DeviceCMYK")
			}
			if want := alt == "/DeviceCMYK"; cmyk != want || r.Conformant == want {
				t.Errorf("conformant %v, DeviceCMYK reported %v; want %v, %v", r.Conformant, cmyk, !want, want)
			}
		})
	}
}

// GHSA-47rr-m6qm-r2rh point 3: ConvertDeviceCMYKToRGB went into the space
// again for every entry of its /Colorants naming it. The colourant's own
// DeviceCMYK alternate is still converted.
func TestCMYKOfDeviceNNamingItselfInColorants(t *testing.T) {
	d := openHardening(t, selfColorantsFile(80, "/DeviceCMYK"))
	withinDeadline(t, 5*time.Second, func() {
		if err := d.ConvertDeviceCMYKToRGB(); err != nil {
			t.Fatal(err)
		}
	})
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(b.String(), "/DeviceCMYK"); n != 0 {
		t.Errorf("%d DeviceCMYK spaces left", n)
	}
}

// DeviceN spaces that name the next one ten times in their /Colorants, eight
// deep, are each gone through once: met again at the same depth, a space
// adds nothing.
func TestDeviceNColorantsNamingTheNextSpace(t *testing.T) {
	const levels, fan = 8, 10
	objs := pageWith("", "", "<< /ColorSpace << /CS0 5 0 R >> >>", "/CS0 cs 1 sc 0 0 10 10 re f")
	fn := 5 + levels + 1
	for i := range levels {
		next := make([]string, fan)
		for j := range next {
			next[j] = fmt.Sprintf("/c%d %d 0 R", j, 6+i)
		}
		objs = append(objs, fmt.Sprintf("[/DeviceN [/Spot] /DeviceGray %d 0 R << /Colorants << %s >> >>]", fn, strings.Join(next, " ")))
	}
	objs = append(objs, fmt.Sprintf("[/Separation /Spot /DeviceGray %d 0 R]", fn),
		"<< /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [1] /N 1 >>")
	d := openHardening(t, hardeningPDF(objs...))
	withinDeadline(t, 5*time.Second, func() {
		d.ValidatePDFA(PDFA2B)
		if _, err := d.ConvertToPDFA(PDFA2B); err != nil {
			t.Fatal(err)
		}
		if err := d.ConvertDeviceCMYKToRGB(); err != nil {
			t.Fatal(err)
		}
	})
}

// What the PDF/A check found of a colour space under one page's resources
// does not hold for the next: there /DefaultCMYK no longer stands in for
// DeviceCMYK.
func TestDeviceColorOfSpaceOnTwoPages(t *testing.T) {
	d := openHardening(t, hardeningPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /ColorSpace << /CS0 6 0 R /DefaultCMYK /DeviceGray >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /ColorSpace << /CS0 6 0 R >> >> >>",
		"<< /Length 0 >> stream\n/CS0 cs 1 sc 0 0 10 10 re f\nendstream",
		"[/Separation /Spot /DeviceCMYK 7 0 R]",
		"<< /FunctionType 2 /Domain [0 1] /C0 [0 0 0 0] /C1 [0 0 0 1] /N 1 >>"))
	r, err := d.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, issue := range r.Issues {
		found = found || strings.HasPrefix(issue.Message, "page 2 uses DeviceCMYK")
	}
	if !found {
		t.Errorf("DeviceCMYK on page 2 not reported: %+v", r.Issues)
	}
}
