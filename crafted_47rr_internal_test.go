// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	imggif "image/gif"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"
)

// quick bounds a call that ran for seconds or did not return before its fix.
const quick = 5 * time.Second * raceSlowdown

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
		withinDeadline(t, quick, func() {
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
		withinDeadline(t, quick, func() {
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
		withinDeadline(t, quick, func() {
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
	withinDeadline(t, quick, func() {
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
	return hardeningPDF(append(pageWith("", "", "<< /ColorSpace << /CS0 5 0 R >> >>", "/CS0 cs 1 sc 0 0 10 10 re f"),
		"[/DeviceN [/Spot] "+alt+" 6 0 R << /Colorants << /Spot 7 0 R "+strings.Join(self, " ")+" >> >>]",
		tintTo(alt),
		"[/Separation /Spot "+alt+" 6 0 R]")...)
}

// inPlaceColorantsFile is selfColorantsFile with the space written in place
// in /ColorSpace, so that its /Colorants name it by its resource name: it has
// no object number to be known by. Objects 5 and 6.
func inPlaceColorantsFile(k int, alt string) []byte {
	self := make([]string, k)
	for i := range self {
		self[i] = fmt.Sprintf("/k%d /CS0", i)
	}
	space := "[/DeviceN [/Spot] " + alt + " 5 0 R << /Colorants << /Spot 6 0 R " + strings.Join(self, " ") + " >> >>]"
	return hardeningPDF(append(pageWith("", "", "<< /ColorSpace << /CS0 "+space+" >> >>", "/CS0 cs 1 sc 0 0 10 10 re f"),
		tintTo(alt),
		"[/Separation /Spot "+alt+" 5 0 R]")...)
}

// tintTo is a tint transform from one colourant to the alternate space alt.
func tintTo(alt string) string {
	if alt == "/DeviceCMYK" {
		return "<< /FunctionType 2 /Domain [0 1] /C0 [0 0 0 0] /C1 [0 0 0 1] /N 1 >>"
	}
	return "<< /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [1] /N 1 >>"
}

// GHSA-47rr-m6qm-r2rh point 2: the PDF/A check of the colourants of a DeviceN
// space went into the space again for every entry naming it, eight levels
// deep: ten such entries took ten seconds. GHSA-v53f-qf8p-f9r4 point 1: a
// space written in place and named by its resource name went round that fix,
// 120 entries took 40 seconds. The alternate of the colourant is still judged:
// DeviceCMYK under the sRGB intent ConvertToPDFA adds fails.
func TestPDFAOfDeviceNNamingItselfInColorants(t *testing.T) {
	files := map[string]func(int, string) []byte{"object": selfColorantsFile, "name": inPlaceColorantsFile}
	for _, by := range []string{"object", "name"} {
		for _, alt := range []string{"/DeviceGray", "/DeviceCMYK"} {
			t.Run(by+alt, func(t *testing.T) {
				d := openHardening(t, files[by](120, alt))
				var r *PDFAValidationReport
				withinDeadline(t, quick, func() {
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
}

// GHSA-47rr-m6qm-r2rh point 3: ConvertDeviceCMYKToRGB went into the space
// again for every entry of its /Colorants naming it. The colourant's own
// DeviceCMYK alternate is still converted.
func TestCMYKOfDeviceNNamingItselfInColorants(t *testing.T) {
	d := openHardening(t, selfColorantsFile(80, "/DeviceCMYK"))
	withinDeadline(t, quick, func() {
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
	withinDeadline(t, quick, func() {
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

// deviceNFile is a page selecting k DeviceN spaces, each of the names that
// names gives it and with no /Colorants, whose tint transform is the object
// fn. Objects 5 to 4+k are the spaces, 5+k is fn.
func deviceNFile(k int, names func(i int) []string, fn string) []byte {
	var content, cs strings.Builder
	objs := []string{}
	for i := range k {
		n := names(i)
		fmt.Fprintf(&cs, "/C%d %d 0 R ", i, 5+i)
		fmt.Fprintf(&content, "/C%d cs %s scn ", i, strings.Repeat("0 ", len(n)))
		objs = append(objs, fmt.Sprintf("[/DeviceN [%s] /DeviceGray %d 0 R]", strings.Join(n, " "), 5+k))
	}
	return hardeningPDF(append(append(pageWith("", "", "<< /ColorSpace << "+cs.String()+">> >>", content.String()+"0 0 10 10 re f"), objs...), fn)...)
}

// typeFour is a Type 4 function of n inputs and one output running program.
func typeFour(n int, program string) string {
	return flated(fmt.Sprintf("/FunctionType 4 /Domain [%s] /Range [0 1]", strings.TrimSpace(strings.Repeat("0 1 ", n))), program)
}

// GHSA-47rr-m6qm-r2rh point 4: ConvertToPDFA filling in /Colorants looked
// each missing name up among all, parsed the tint transform again for it and
// evaluated it 257 times: quadratic in the names, and as long as the program
// for each evaluation.
func TestColorantFixUpBounded(t *testing.T) {
	names := func(n int) func(int) []string {
		return func(i int) []string {
			out := make([]string, n)
			for j := range out {
				out[j] = fmt.Sprintf("/S%d_%d", i, j)
			}
			return out
		}
	}
	convert := func(t *testing.T, file []byte) *PDFAValidationReport {
		t.Helper()
		d := openHardening(t, file)
		var r *PDFAValidationReport
		withinDeadline(t, quick, func() {
			var err error
			if r, err = d.ConvertToPDFA(PDFA2B); err != nil {
				t.Fatal(err)
			}
		})
		return r
	}
	has := func(r *PDFAValidationReport, code string) bool {
		return slices.ContainsFunc(r.Issues, func(i PDFAIssue) bool { return i.Rule == code })
	}
	t.Run("more colourants than PDF/A allows", func(t *testing.T) {
		for _, n := range []int{33, 2000} {
			d := openHardening(t, deviceNFile(1, names(n), typeFour(n, "{"+strings.Repeat(" pop", n-1)+" }")))
			withinDeadline(t, quick, func() {
				r, err := d.ConvertToPDFA(PDFA2B)
				if err != nil {
					t.Fatal(err)
				}
				if !has(r, "DEVICEN_TOO_MANY_COLORANTS") {
					t.Errorf("%d colourants not reported: %+v", n, r.Issues)
				}
			})
			// Such a space cannot conform: it gains no entries.
			var b bytes.Buffer
			if _, err := d.WriteTo(&b); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(b.String(), "/Separation") {
				t.Errorf("%d colourants: Separation spaces added", n)
			}
		}
	})
	t.Run("a program past the bound", func(t *testing.T) {
		r := convert(t, deviceNFile(1, names(2), typeFour(2, "{ pop"+strings.Repeat(" dup pop", 1_000_000)+" }")))
		if !has(r, "DEVICEN_COLORANT_MISSING") {
			t.Errorf("a colourant whose transform was not read is not reported: %+v", r.Issues)
		}
	})
	t.Run("many spaces sharing a long transform", func(t *testing.T) {
		r := convert(t, deviceNFile(1000, names(2), typeFour(2, "{ pop"+strings.Repeat(" dup pop", 30_000)+" }")))
		if !has(r, "DEVICEN_COLORANT_MISSING") {
			t.Errorf("the spaces past the work are not reported: %+v", r.Issues)
		}
	})
	t.Run("an ordinary space is still filled in", func(t *testing.T) {
		r := convert(t, deviceNFile(3, names(4), typeFour(4, "{ add add add 4 div }")))
		if has(r, "DEVICEN_COLORANT_MISSING") {
			t.Errorf("colourants left missing: %+v", r.Issues)
		}
	})
}

// A PostScript program of more items than maxPSItems is not parsed: one
// evaluation runs every item, and a conversion evaluates a transform
// thousands of times.
func TestPSProgramLengthBounded(t *testing.T) {
	program := func(items int) []byte { return []byte("{" + strings.Repeat(" 1", items) + " }") }
	if parsePSProgram(program(maxPSItems-2)) == nil {
		t.Error("a program within the bound was not parsed")
	}
	if parsePSProgram(program(maxPSItems+1)) != nil {
		t.Error("a program past the bound was parsed")
	}
}

// GHSA-47rr-m6qm-r2rh point 5: a form without resources of its own takes
// those of what draws it, and the import read it again for every caller with
// other resources: n forms drawing one such form of 1 MB parsed it n times.
// GHSA-v53f-qf8p-f9r4 point 2: parsed once, it was still gone through
// operator by operator for every caller, drawn by the callers or by a form
// they draw, G, which has no resources either. F draws one image many times;
// the image nothing draws stays behind.
func TestImportReadsBorrowingFormOnce(t *testing.T) {
	const n = 4000
	for _, caller := range []string{"/F Do", "/G Do"} {
		t.Run(caller, func(t *testing.T) {
			var names, draw strings.Builder
			objs := []string{
				fmt.Sprintf("<< /F 6 0 R /G %d 0 R /Im %d 0 R /Spare %d 0 R >>", 8+n, 9+n, 10+n),
				flated("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", strings.Repeat("0 0 m /Im Do ", 1<<17)),
			}
			for i := range n {
				fmt.Fprintf(&names, "/X%d %d 0 R ", i, 8+i)
				fmt.Fprintf(&draw, "/X%d Do ", i)
				objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject 5 0 R >> /Length 0 >> stream\n"+caller+"\nendstream")
			}
			objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Length 0 >> stream\n/F Do /F Do /F Do /F Do\nendstream",
				oneByOne("DrawnImage"), oneByOne("SpareImage"))
			// Object 7 is the form ImportForm takes: it draws the n forms.
			objs = slices.Insert(objs, 2, "<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << "+names.String()+">> >> /Length 0 >> stream\n"+draw.String()+"\nendstream")
			src := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /XObject << /All 7 0 R >> >>", "/All Do"), objs...)...))
			withinDeadline(t, quick, func() {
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
				if out := b.String(); !strings.Contains(out, "/DrawnImage") || strings.Contains(out, "/SpareImage") {
					t.Errorf("drawn image copied %v, spare image copied %v", strings.Contains(out, "/DrawnImage"), strings.Contains(out, "/SpareImage"))
				}
				forms := mustPage(t, src).Forms()
				if len(forms) != 1 {
					t.Fatalf("%d forms, want 1", len(forms))
				}
				if _, err := NewDocument(595, 842).ImportForm(forms[0]); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// A form without resources of its own is read with the resources of each
// caller within maxFormWorkOps, a name at a time; past it a caller counts as
// drawing all its resources list. A and B draw F, which draws /Im; each also
// lists an image nothing draws.
func TestImportOfBorrowingFormPastItsAllowance(t *testing.T) {
	image := oneByOne
	src := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /XObject << /A 6 0 R /B 7 0 R >> >>", "/A Do /B Do"),
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Length 0 >> stream\n/Im Do\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /F 5 0 R /Im 8 0 R /Spare 9 0 R >> >> /Length 0 >> stream\n/F Do\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /F 5 0 R /Im 8 0 R /Spare 10 0 R >> >> /Length 0 >> stream\n/F Do\nendstream",
		image("DrawnImage"), image("SpareOfA"), image("SpareOfB"))...))
	for _, c := range []struct {
		work int
		want map[string]bool
	}{
		{maxFormWorkOps, map[string]bool{"DrawnImage": true}},
		{2, map[string]bool{"DrawnImage": true, "SpareOfB": true}},
	} {
		was := maxFormWorkOps
		maxFormWorkOps = c.work
		dst := NewDocument(595, 842)
		f, err := dst.ImportPage(src, 1)
		maxFormWorkOps = was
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
		for _, name := range []string{"DrawnImage", "SpareOfA", "SpareOfB"} {
			if got := strings.Contains(b.String(), "/"+name); got != c.want[name] {
				t.Errorf("allowance %d: %s copied %v, want %v", c.work, name, got, c.want[name])
			}
		}
	}
}

// oneByOne is an image of one pixel named name.
func oneByOne(name string) string {
	return "<< /Type /XObject /Subtype /Image /Name /" + name + " /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Length 0 >> stream\nx\nendstream"
}

// GHSA-v53f-qf8p-f9r4 point 2: a form without resources that cannot be read
// counts as drawing all its caller's resources list, and that was walked
// again each time: for n callers listing the same n forms, and for one page
// listing and drawing n such forms.
func TestImportOfUnreadableBorrowingFormsDrawnOften(t *testing.T) {
	const n = 20000
	unreadable := "<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Filter /FlateDecode /Length 0 >> stream\nnot flate\nendstream"
	var list, draw strings.Builder
	// Callers: object 5 lists F (6) and the n callers (7 on), each drawing F.
	objs := []string{"", unreadable}
	list.WriteString("<< /F 6 0 R ")
	for i := range n {
		fmt.Fprintf(&list, "/X%d %d 0 R ", i, 7+i)
		fmt.Fprintf(&draw, "/X%d Do ", i)
		objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject 5 0 R >> /Length 0 >> stream\n/F Do\nendstream")
	}
	objs[0] = list.String() + ">>"
	callers := hardeningPDF(append(pageWith("", "", "<< /XObject 5 0 R >>", draw.String()), objs...)...)
	// Forms: the page lists and draws n of them (5 on).
	list.Reset()
	objs = objs[:0]
	for i := range n {
		fmt.Fprintf(&list, "/U%d %d 0 R ", i, 5+i)
		objs = append(objs, unreadable)
	}
	forms := hardeningPDF(append(pageWith("", "", "<< /XObject << "+list.String()+">> >>", strings.ReplaceAll(draw.String(), "/X", "/U")), objs...)...)
	for name, data := range map[string][]byte{"callers": callers, "forms": forms} {
		t.Run(name, func(t *testing.T) {
			src := openHardening(t, data)
			withinDeadline(t, quick, func() {
				if _, err := NewDocument(595, 842).ImportPage(src, 1); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// glyphsFont is a Type3 font of m glyphs, each 1 0 d0, all one stream: the
// font, its /CharProcs and the glyph are objects font, font+1 and font+2.
func glyphsFont(font, m int) []string {
	var procs strings.Builder
	for i := range m {
		fmt.Fprintf(&procs, "/g%d %d 0 R ", i, font+2)
	}
	return []string{
		fmt.Sprintf("<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1 1] /FontMatrix [1 0 0 1 0 0] /CharProcs %d 0 R /Encoding << /Differences [0 /g0] >> /FirstChar 0 /LastChar 0 /Widths [1] >>", font+1),
		"<< " + procs.String() + ">>",
		"<< /Length 0 >> stream\n1 0 d0\nendstream",
	}
}

// GHSA-v53f-qf8p-f9r4 point 3: every Tf of a Type3 font went through all its
// glyphs, in one content stream, in forms sharing their resources, and in
// forms each with resources of its own. Where they are shared, what they
// list and nothing draws is still left behind.
func TestImportOfType3FontSelectedOften(t *testing.T) {
	const n, m = 20000, 20000
	var names, draw strings.Builder
	for i := range n {
		fmt.Fprintf(&names, "/X%d %d 0 R ", i, 8+i)
		fmt.Fprintf(&draw, "/X%d Do ", i)
	}
	forms := func(res string) []string {
		objs := glyphsFont(5, m)
		for range n {
			objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources "+res+" /Length 0 >> stream\nBT /F1 1 Tf ET\nendstream")
		}
		return append(objs, fmt.Sprintf("<< /Font << /F1 5 0 R >> /XObject << /Spare %d 0 R >> >>", 9+n), oneByOne("SpareImage"))
	}
	files := map[string][]byte{
		"one stream": hardeningPDF(append(pageWith("", "", "<< /Font << /F1 5 0 R >> >>", "BT "+strings.Repeat("/F1 1 Tf ", 5*n)+"ET"), glyphsFont(5, m)...)...),
		"shared":     hardeningPDF(append(pageWith("", "", "<< /XObject << "+names.String()+">> >>", draw.String()), forms(fmt.Sprintf("%d 0 R", 8+n))...)...),
		"own":        hardeningPDF(append(pageWith("", "", "<< /XObject << "+names.String()+">> >>", draw.String()), forms("<< /Font << /F1 5 0 R >> >>")...)...),
	}
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			src := openHardening(t, data)
			withinDeadline(t, quick, func() {
				if out := importSaved(t, src); name == "shared" && strings.Contains(out, "/SpareImage") {
					t.Error("an image the shared resources list and nothing draws was copied")
				}
			})
		})
	}
}

// GHSA-v53f-qf8p-f9r4 point 4: the PDF/A check of device colours sorted the
// glyph names of a Type3 font at every Tf selecting it: 8,000 Tf of a font of
// 4,000 glyphs took 17 seconds in ConvertToPDFA. A glyph painting in
// DeviceCMYK is still found, and so is an undefined operator in one.
func TestPDFAOfType3FontSelectedOften(t *testing.T) {
	const n, m = 8000, 4000
	for _, glyph := range []string{"1 0 d0", "1 0 d0 0 0 0 1 k 0 0 1 1 re f", "1 0 d0 nonsense"} {
		t.Run(glyph, func(t *testing.T) {
			font := glyphsFont(5, m)
			font[2] = "<< /Length 0 >> stream\n" + glyph + "\nendstream"
			d := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /Font << /F1 5 0 R >> >>", "BT "+strings.Repeat("/F1 1 Tf ", n)+"ET"), font...)...))
			var r *PDFAValidationReport
			withinDeadline(t, quick, func() {
				d.ValidatePDFA(PDFA2B)
				var err error
				if r, err = d.ConvertToPDFA(PDFA2B); err != nil {
					t.Fatal(err)
				}
			})
			var cmyk, undefined bool
			for _, issue := range r.Issues {
				cmyk = cmyk || strings.Contains(issue.Message, "DeviceCMYK")
				undefined = undefined || issue.Rule == "UNDEFINED_OPERATOR"
			}
			if cmyk != strings.Contains(glyph, " k ") || undefined != strings.Contains(glyph, "nonsense") {
				t.Errorf("DeviceCMYK reported %v, undefined operator reported %v", cmyk, undefined)
			}
		})
	}
}

// Past maxFormWorkOps the glyphs of a Type3 font are not read, and the page
// counts as drawing all its resources list: the image a glyph draws among it.
func TestImportOfType3FontPastItsAllowance(t *testing.T) {
	font := glyphsFont(5, 3)
	font[2] = "<< /Length 0 >> stream\n1 0 d0 /Im Do\nendstream"
	src := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /Font << /F1 5 0 R >> /XObject << /Im 8 0 R /Spare 9 0 R >> >>", "BT /F1 1 Tf <00> Tj ET"),
		append(font, oneByOne("GlyphImage"), oneByOne("SpareImage"))...)...))
	for _, c := range []struct {
		work  int
		spare bool
	}{{maxFormWorkOps, false}, {0, true}} {
		was := maxFormWorkOps
		maxFormWorkOps = c.work
		out := importSaved(t, src)
		maxFormWorkOps = was
		if !strings.Contains(out, "/GlyphImage") || strings.Contains(out, "/SpareImage") != c.spare {
			t.Errorf("allowance %d: glyph's image copied %v, spare copied %v; want true, %v", c.work, strings.Contains(out, "/GlyphImage"), strings.Contains(out, "/SpareImage"), c.spare)
		}
	}
}

// importSaved imports the first page of src into a new document, places it
// and returns the saved file.
func importSaved(t *testing.T, src *Document) string {
	t.Helper()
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
	return b.String()
}

// A form without resources of its own whose content cannot be decoded counts
// as drawing all that the resources of its caller list.
func TestImportOfUndecodableBorrowingForm(t *testing.T) {
	src := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /XObject << /F 5 0 R /Im 6 0 R >> >>", "/F Do"),
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Filter /FlateDecode /Length 0 >> stream\nnot flate\nendstream",
		"<< /Type /XObject /Subtype /Image /Name /ListedImage /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Length 0 >> stream\nx\nendstream")...))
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
	if !strings.Contains(b.String(), "/ListedImage") {
		t.Error("the image of a page whose form cannot be read was left out")
	}
}

// GHSA-47rr-m6qm-r2rh point 6 (a): a literal string ending in a backslash at
// the end of a form's decoded content sliced past the data. The import now
// parses the forms it copies, and ended the process.
func TestLiteralStringEndingInBackslash(t *testing.T) {
	src := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /XObject << /F 5 0 R >> >>", "/F Do"),
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Filter /ASCIIHexDecode /Length 0 >> stream\n285C>\nendstream")...))
	noPanic(t, "ImportPage", func() {
		if _, err := NewDocument(595, 842).ImportPage(src, 1); err != nil {
			t.Error(err)
		}
	})
	// Whatever the data's capacity, the string stops at its end.
	for _, data := range [][]byte{[]byte(`(\`), []byte(`(a\`), append(make([]byte, 0, 16), `(\`...)} {
		tok, err := newLexer(data).Next()
		if err != nil || string(tok.raw) != string(data) {
			t.Errorf("%q: token %q, %v", data, tok.raw, err)
		}
	}
}

// GHSA-47rr-m6qm-r2rh point 6 (b): the byte length of an inline image whose
// size overflows an int was taken for a short one, and the data indexed
// before its start.
func TestInlineImageSizeOverflow(t *testing.T) {
	for _, bi := range []string{
		"BI /W 1 /H 9223372036854775800 /BPC 8 /CS /G ID x EI",
		"BI /W 9223372036854775800 /H 1 /BPC 8 /CS /RGB ID x EI",
		"BI /W 4 /H 4 /BPC 4611686018427387904 /CS /G ID x EI",
	} {
		src := openHardening(t, hardeningPDF(pageWith("", "", "<< >>", bi)...))
		noPanic(t, bi, func() { _, _ = src.ConvertToPDFA(PDFA2B) })
	}
	for _, c := range []struct {
		dict pdfDict
		want int
	}{
		{pdfDict{"/Width": 3, "/Height": 2, "/BitsPerComponent": 8, "/ColorSpace": pdfName("/DeviceRGB")}, 18},
		{pdfDict{"/Width": 9, "/Height": 2, "/BitsPerComponent": 1, "/ColorSpace": pdfName("/DeviceGray")}, 4},
		{pdfDict{"/Width": 2, "/Height": 1, "/BitsPerComponent": 16, "/ColorSpace": pdfName("/DeviceCMYK")}, 16},
		{pdfDict{"/Width": 2, "/Height": 1, "/BitsPerComponent": 32, "/ColorSpace": pdfName("/DeviceGray")}, -1},
		{pdfDict{"/Width": math.MaxInt / 8, "/Height": 1, "/BitsPerComponent": 8, "/ColorSpace": pdfName("/DeviceRGB")}, -1},
		{pdfDict{"/Width": 1, "/Height": math.MaxInt/2 + 1, "/BitsPerComponent": 8, "/ColorSpace": pdfName("/DeviceRGB")}, -1},
	} {
		if got := inlineRawDataLen(c.dict); got != c.want {
			t.Errorf("%v: %d bytes, want %d", c.dict, got, c.want)
		}
	}
}

// GHSA-47rr-m6qm-r2rh point 7: an /ICCBased space whose profile states a
// negative /N gave the redaction of an image a negative row length. A profile
// has 1, 3 or 4 components; with another /N the image is refused.
func TestRedactionOfImageWithNegativeICCComponents(t *testing.T) {
	for _, n := range []int{1, 3, 4, -1, 0, 2, 5, math.MaxInt} {
		samples := 100 * min(max(n, 1), 4)
		d := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /XObject << /Im0 5 0 R >> >>", "q 100 0 0 100 0 0 cm /Im0 Do Q"),
			flated("/Type /XObject /Subtype /Image /Width 10 /Height 10 /BitsPerComponent 8 /ColorSpace [/ICCBased 6 0 R]", strings.Repeat("\x80", samples)),
			fmt.Sprintf("<< /N %d /Length 0 >> stream\nx\nendstream", n))...))
		var err error
		noPanic(t, fmt.Sprintf("ApplyRedactions /N %d", n), func() {
			p := mustPage(t, d)
			if err := p.Annotations().Add(NewRedactAnnotation(p, Rectangle{URX: 50, URY: 50})); err != nil {
				t.Fatal(err)
			}
			err = d.ApplyRedactions()
		})
		if valid := n == 1 || n == 3 || n == 4; (err == nil) != valid {
			t.Errorf("/N %d: %v", n, err)
		}
	}
}

// jpegOfZeros is a JPEG file of a comment and scan data of n zeros: what
// Sanitize keeps of it is the scan.
func jpegOfZeros(comment string, n int) []byte {
	b := []byte{0xff, 0xd8, 0xff, 0xfe, 0, byte(len(comment) + 2)}
	b = append(b, comment...)
	b = append(b, 0xff, 0xda, 0, 2)
	b = append(b, make([]byte, n)...)
	return append(b, 0xff, 0xd9)
}

// GHSA-47rr-m6qm-r2rh point 11: Sanitize kept an image file it took a
// comment out of unpacked, so 64 KB of Flate around 64 MB of scan data went
// into the output as 64 MB.
func TestSanitizedImageFileStaysPacked(t *testing.T) {
	file := string(jpegOfZeros("SECRET-COMMENT", 16<<20))
	d := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /XObject << /Im 5 0 R >> >>", "q 10 0 0 10 0 0 cm /Im Do Q"),
		strings.Replace(flated("/Type /XObject /Subtype /Image /Width 8 /Height 8 /ColorSpace /DeviceGray /BitsPerComponent 8", file),
			"/Filter /FlateDecode", "/Filter [/FlateDecode /DCTDecode] /DecodeParms [null << /ColorTransform 0 >>]", 1))...))
	if _, err := d.Sanitize(HiddenDataSanitizationOptions{RemoveMetadata: true}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	if b.Len() > 1<<20 {
		t.Errorf("the output has %d bytes", b.Len())
	}
	back := openHardening(t, b.Bytes())
	xo, _ := resolveRefToDict(back.objects, mustPage(t, back).pageResources()["/XObject"])
	st := resolveRef(back.objects, xo["/Im"]).(*pdfStream)
	data, err := decodeStreamOnce(&pdfStream{Dict: pdfDict{"/Filter": pdfName("/FlateDecode")}, Data: st.Data})
	if err != nil {
		t.Fatal(err)
	}
	if want := jpegOfZeros("", 16<<20); !bytes.Equal(data, append(want[:2:2], want[6:]...)) {
		t.Errorf("the image file is %d bytes, comment left: %v", len(data), bytes.Contains(data, []byte("SECRET")))
	}
	if parms := toParamsList(st.Dict["/DecodeParms"], 2)[1]; parms["/ColorTransform"] != 0 {
		t.Errorf("the parameters of the image's own filter: %v", st.Dict["/DecodeParms"])
	}
}

// What unpacking an image file makes is charged to the call: past what it
// may decode, the file is left as it is.
func TestImageFileUnpackedWithinTheCall(t *testing.T) {
	file := string(jpegOfZeros("SECRET-COMMENT", 1<<20))
	d := openHardening(t, hardeningPDF(append(pageWith("", "", "<< >>", ""),
		strings.Replace(flated("/Type /XObject /Subtype /Image /Width 8 /Height 8", file), "/Filter /FlateDecode", "/Filter [/FlateDecode /DCTDecode]", 1))...))
	st := d.objects[5].Value.(*pdfStream)
	stored := st.Data
	l := d.holdDecoded()
	l.left = 1 << 10
	stripImageFile(st)
	l.release()
	if !bytes.Equal(st.Data, stored) {
		t.Error("an image file was unpacked past what the call may decode")
	}
}

// GHSA-47rr-m6qm-r2rh point 10: each level of nested JPEG 2000 superboxes
// copied what was below it, so 80,000 of them in 1.7 KB took nine seconds.
func TestSanitizeOfNestedJPXBoxes(t *testing.T) {
	data := slices.Concat(jpxBox("jp2c", false, []byte{0xff, 0x4f, 0xff, 0xd9}), bytes.Repeat([]byte("\x00\x00\x00\x00jp2h"), 80_000))
	d := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /XObject << /Im 5 0 R >> >>", "/Im Do"),
		strings.Replace(flated("/Type /XObject /Subtype /Image /Width 1 /Height 1", string(data)), "/Filter /FlateDecode", "/Filter [/FlateDecode /JPXDecode]", 1))...))
	withinDeadline(t, quick, func() {
		if _, err := d.Sanitize(HiddenDataSanitizationOptions{RemoveMetadata: true}); err != nil {
			t.Fatal(err)
		}
	})
}

// GHSA-47rr-m6qm-r2rh point 12: forms naming the resources that list them
// had those gone through once per form, and their property lists added each
// time: n forms and n lists gave n² numbers.
func TestFormGraphOfSharedResources(t *testing.T) {
	const n = 12000
	var forms, lists strings.Builder
	objs := []string{""} // object 5, the resources, filled in below
	for i := range n {
		fmt.Fprintf(&forms, "/X%d %d 0 R ", i, 6+i)
		fmt.Fprintf(&lists, "/P%d %d 0 R ", i, 6+n+i)
		objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources 5 0 R /Length 0 >> stream\n\nendstream")
	}
	for range n {
		objs = append(objs, "<< /ActualText (x) >>")
	}
	objs[0] = "<< /XObject << " + forms.String() + ">> /Properties << " + lists.String() + ">> >>"
	d := openHardening(t, hardeningPDF(append(pageWith("", "", "5 0 R", "/X0 Do"), objs...)...))
	var ids []int
	withinDeadline(t, 2*time.Second*raceSlowdown, func() { ids = formGraphRefs(d.objects, mustPage(t, d).pageResources()) })
	want := []int{5} // the resources, an object
	for i := range 2 * n {
		want = append(want, 6+i)
	}
	if !slices.Equal(ids, want) {
		t.Errorf("%d numbers, want the resources and the %d forms and lists once each", len(ids), 2*n)
	}
}

// GHSA-47rr-m6qm-r2rh point 14: the data of a /DCTDecode stream that is a
// PNG or a GIF went to image.Decode as it was, past the size limit of
// images: 388 KB of PNG for 20,000 by 20,000 pixels took 3.3 GB.
func TestExtractedNonJPEGWithinTheLimit(t *testing.T) {
	defer func(v int) { maxImagePixels = v }(maxImagePixels)
	maxImagePixels = 1 << 20
	encode := func(w, h int, gif bool) []byte {
		var b bytes.Buffer
		m := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Gray{}})
		if gif {
			mustT(t, imggif.Encode(&b, m, nil))
		} else {
			mustT(t, png.Encode(&b, m))
		}
		return b.Bytes()
	}
	for _, c := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"a PNG within the limit", encode(1024, 1024, false), true},
		{"a PNG past it", encode(2048, 1024, false), false},
		{"a GIF past it", encode(2048, 1024, true), false},
		{"neither", []byte("no image"), false},
	} {
		var err error
		n := allocatedDuring(func() { _, err = decodeExtracted(&Image{Data: c.data}) })
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		if !c.ok && n > 1<<20 {
			t.Errorf("%s: %d bytes allocated", c.name, n)
		}
	}
}

// TestRedactionOfManyAnnotations: applying redactions to a page went over
// its annotations through Count and At, each of which lists them again, and
// deleted them one at a time, each rewriting /Annots; replies (/IRT) and
// popups that go with a covered annotation were found a pass over the page
// per link, so a chain listed last first took the square of its length.
func TestRedactionOfManyAnnotations(t *testing.T) {
	const redacts, chained, kept = 4000, 20000, 20000
	objs := pageWith("", "/Annots 5 0 R", "<< >>", "")
	objs = append(objs, "") // the /Annots array, filled in below
	var list []string
	add := func(dict string) int {
		objs = append(objs, dict)
		list = append(list, fmt.Sprintf("%d 0 R", len(objs)))
		return len(objs)
	}
	for range redacts {
		add("<< /Type /Annot /Subtype /Redact /Rect [0 0 50 50] >>")
	}
	root := add("<< /Type /Annot /Subtype /Text /Rect [10 10 20 20] >>")
	// The replies, each to the one before, listed last first. Every tenth
	// has a popup, which it names as /Popup, or which names it as /Parent,
	// or both.
	keptFirst := len(objs) + chained + (chained+9)/10 + 1
	var chain []int
	for i, prev := 0, root; i < chained; i++ {
		n := len(objs) + 1
		dict := fmt.Sprintf("<< /Type /Annot /Subtype /Text /Rect [100 100 110 110] /IRT %d 0 R", prev)
		if i%30 == 0 || i%30 == 20 {
			dict += fmt.Sprintf(" /Popup %d 0 R", n+1)
		} else if i%30 == 5 {
			dict += fmt.Sprintf(" /Popup %d 0 R", keptFirst) // not a popup: it stays
		}
		objs = append(objs, dict+" >>")
		chain = append(chain, n)
		if i%10 == 0 {
			parent := ""
			if i%30 != 0 {
				parent = fmt.Sprintf("/Parent %d 0 R", n)
			}
			objs = append(objs, "<< /Type /Annot /Subtype /Popup /Rect [120 120 190 190] "+parent+" >>")
			chain = append(chain, n+1)
		}
		prev = n
	}
	for _, n := range slices.Backward(chain) {
		list = append(list, fmt.Sprintf("%d 0 R", n))
	}
	// Not covered, and not a popup or a reply of what is: a /Parent or a
	// /Popup naming a covered annotation does not take them.
	if len(objs)+1 != keptFirst {
		t.Fatalf("the first kept annotation is %d, not %d", len(objs)+1, keptFirst)
	}
	for i := range kept {
		switch i % 3 {
		case 0:
			add(fmt.Sprintf("<< /Type /Annot /Subtype /Square /Rect [150 150 160 160] /Parent %d 0 R >>", root))
		case 1:
			add("<< /Type /Annot /Subtype /Square /Rect [150 150 160 160] >>")
		default:
			add(fmt.Sprintf("<< /Type /Annot /Subtype /Square /Rect [150 150 160 160] /Popup %d 0 R >>", root))
		}
	}
	objs[4] = "[" + strings.Join(list, " ") + "]"
	d := openHardening(t, hardeningPDF(objs...))
	withinDeadline(t, quick, func() {
		if err := d.ApplyRedactions(); err != nil {
			t.Error(err)
		}
	})
	left := mustPage(t, d).Annotations().All()
	if len(left) != kept {
		t.Errorf("%d annotations left, want the %d not covered", len(left), kept)
	}
	for _, a := range left {
		if _, ok := a.(*SquareAnnotation); !ok {
			t.Errorf("%T left", a)
			break
		}
	}
}

// TestCMYKOfFormsBorrowingResources: each form without /Resources of its own
// followed its caller's again, going through all of them, so a page listing
// n such forms took n squared and went n calls deep.
func TestCMYKOfFormsBorrowingResources(t *testing.T) {
	const n = 20000
	var names, draws strings.Builder
	for i := range n {
		fmt.Fprintf(&names, "/F%d %d 0 R ", i, 5+i)
		fmt.Fprintf(&draws, "/F%d Do ", i)
	}
	objs := pageWith("", "", "<< /XObject << "+names.String()+">> >>", draws.String())
	for range n {
		objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length 0 >> stream\n0 0 0 1 k 0 0 5 5 re f\nendstream")
	}
	d := openHardening(t, hardeningPDF(objs...))
	withinDeadline(t, quick, func() {
		if err := d.ConvertDeviceCMYKToRGB(); err != nil {
			t.Error(err)
		}
	})
	for i := range n {
		s, _ := d.objects[5+i].Value.(*pdfStream)
		if got := string(decodedStreamData(s)); !strings.Contains(got, "rg") || strings.Contains(got, " k") {
			t.Fatalf("form %d: %q", i, got)
		}
	}
}

// TestHuffmanSymbolsOfNegativeSize: a custom table may give a size of the
// collective bitmap below zero, which sliced the data backwards.
func TestHuffmanSymbolsOfNegativeSize(t *testing.T) {
	one := newHuffTable([]huffLine{{prefLen: 1, rangeLow: 1}})                              // "0" is 1
	width := newHuffTable([]huffLine{{prefLen: 1, rangeLow: 1}, {prefLen: 1, isOOB: true}}) // "0" is 1, "1" ends the class
	export := newHuffTable([]huffLine{{prefLen: 1}, {prefLen: 1, rangeLow: 1}})             // "0" is 0, "1" is 1
	for _, size := range []int{-100, -1, 0, 3, 1 << 30} {
		bm := newHuffTable([]huffLine{{prefLen: 1, rangeLow: size}})
		// A height of 1, one symbol of width 1, the end of the class, the size;
		// a row of the bitmap uncompressed; none left out and one exported.
		data := []byte{0b0010_0000, 0x80, 0b0100_0000}
		var syms []jbig2Bitmap
		noPanic(t, fmt.Sprintf("BMSIZE %d", size), func() {
			syms = decodeHuffSymbolDict(&codecWork{left: 1 << 20}, newJBIG2Reader(data, 0), one, width, bm, export, nil, 1, 1)
		})
		if size < 0 && len(syms) != 0 || size == 0 && (len(syms) != 1 || syms[0][0][0] != 1) {
			t.Errorf("BMSIZE %d: %v", size, syms)
		}
	}
}

// jpxBits packs bits as a packet header holds them: after a byte 0xff the
// next one carries seven.
func jpxBits(bits string) []byte {
	var out []byte
	cur, n, width := 0, 0, 8
	for _, c := range bits {
		cur = cur<<1 | int(c-'0')
		if n++; n == width {
			out = append(out, byte(cur))
			width = 8
			if cur == 0xff {
				width = 7
			}
			cur, n = 0, 0
		}
	}
	if n > 0 {
		out = append(out, byte(cur<<(width-n)))
	}
	return out
}

// TestJPXCodeBlockLongerThanItsData: the length of a code-block's data is
// read from up to 32 bits, and room for it was made before the data was
// looked at.
func TestJPXCodeBlockLongerThanItsData(t *testing.T) {
	// A packet with something in it; its one code-block included, no zero
	// bit planes, one pass; Lblock raised from 3 to 31; a length of 31 ones.
	header := "1" + "1" + "1" + "0" + strings.Repeat("1", 28) + "0" + strings.Repeat("1", 31)
	b := jpxHeader{w: 4, h: 4, comps: 1, data: append(jpxBits(header), make([]byte, 16)...)}.bytes()
	if n := allocatedDuring(func() { _, _, _, _, _ = jpxDecode(b) }); n > 16<<20 {
		t.Errorf("decoding allocated %d MiB", n>>20)
	}
	// What the code-block is given: the data there is, and an ordinary
	// length as it is.
	for _, c := range []struct {
		header string
		data   int
		want   int
	}{
		{header, 16, 16},
		{"1" + "1" + "1" + "0" + "0" + "011", 5, 3},
	} {
		ctx := &jpxContext{}
		if _, err := jpxParseCodestream(ctx, jpxHeader{w: 4, h: 4, comps: 1, data: append(jpxBits(c.header), make([]byte, c.data)...)}.bytes()); err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, ch := range ctx.tiles[0].components[0].resolutions[0].subbands[0].codeblocks[0].data {
			got += ch.end - ch.start
		}
		if got != c.want {
			t.Errorf("with %d bytes of data the code-block has %d, want %d", c.data, got, c.want)
		}
	}
}

// TestLongChainsOfReferences: the walks over what a value reaches went one
// call deeper at every reference, so a chain of objects each naming the next
// ended the process when the stack ran out, which no recover catches. The
// stack is made smaller here, for a chain the test can afford to stand for
// one a file can hold.
func TestLongChainsOfReferences(t *testing.T) {
	const n = 200000
	// Two pages, each drawing a form whose dictionary leads to a chain of its
	// own: the first's from object 9, the second's from 9+n.
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R /Resources << /XObject << /X 7 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 6 0 R /Resources << /XObject << /Y 8 0 R >> >> >>",
		"<< /Length 0 >> stream\n/X Do\nendstream",
		"<< /Length 0 >> stream\n/Y Do\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Chain 9 0 R /Length 0 >> stream\n0 0 5 5 re f\nendstream",
		fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Chain %d 0 R /Length 0 >> stream\n0 0 5 5 re f\nendstream", 9+n),
	}
	for c := range 2 {
		for i := range n {
			if i == n-1 {
				objs = append(objs, "<< /End true >>")
			} else {
				objs = append(objs, fmt.Sprintf("<< /Next %d 0 R >>", 9+c*n+i+1))
			}
		}
	}
	data := hardeningPDF(objs...)
	defer debug.SetMaxStack(debug.SetMaxStack(8 << 20))

	d := openHardening(t, data)
	if removed := d.RemoveUnusedObjects(); removed != 0 {
		t.Errorf("RemoveUnusedObjects removed %d objects of the chains", removed)
	}

	d = openHardening(t, data)
	part, err := d.Extract(PageRange{From: 1, To: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(part.objects) < n {
		t.Errorf("the extracted page has %d objects, without its chain", len(part.objects))
	}

	d = openHardening(t, data)
	target := NewDocument(200, 200)
	if _, err := target.ImportPage(d, 1); err != nil {
		t.Fatal(err)
	}

	d = openHardening(t, data)
	var lin bytes.Buffer
	if _, err := d.WriteToLinearized(&lin); err != nil {
		t.Fatal(err)
	}

	d = openHardening(t, data)
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if got := bytes.Count(out.Bytes(), []byte("/Next")); got != n-1 {
		t.Errorf("the saved file has %d links of the chains, want the %d of the page kept", got, n-1)
	}
}

// TestWalkOfValueHoldingItself: a value made in memory may hold itself; the
// walks over what values reach stop at maxDirectDepth.
func TestWalkOfValueHoldingItself(t *testing.T) {
	self := pdfDict{"/Next": pdfRef{Num: 2}}
	self["/Self"] = self
	objects := map[int]*pdfObject{2: {Num: 2, Value: pdfDict{}}}
	withinDeadline(t, quick, func() {
		visited := map[int]bool{}
		markReachable(objects, self, visited)
		if !visited[2] {
			t.Error("the object it names was not reached")
		}
	})
}

// TestDeepTreesAndFunctions: the page tree Validate walks, the number tree
// of page labels and stitching functions in ConvertToGrayscale were followed
// one call a level with no bound, so a chain of nodes each the only kid of
// the one before ended the process. The stack is made smaller here, as in
// TestLongChainsOfReferences.
func TestDeepTreesAndFunctions(t *testing.T) {
	const n = 100000
	defer debug.SetMaxStack(debug.SetMaxStack(8 << 20))

	// A page tree whose root has one kid, which has one kid, n deep.
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>"}
	for i := range n {
		objs = append(objs, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", 3+i))
	}
	objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 10 10] >>", 1+n))
	path := filepath.Join(t.TempDir(), "deep.pdf")
	if err := os.WriteFile(path, hardeningPDF(objs...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(path); err != nil {
		t.Log(err)
	}

	// Page labels whose number tree nests n deep, with a label at the
	// bottom; and a shallow one, which is still read.
	for _, depth := range []int{n, 3} {
		objs = pageWith("/PageLabels 5 0 R", "", "<< >>", "")
		for i := range depth {
			objs = append(objs, fmt.Sprintf("<< /Kids [%d 0 R] >>", 6+i))
		}
		objs = append(objs, "<< /Nums [0 << /S /r /P (x) >>] >>")
		d := openHardening(t, hardeningPDF(objs...))
		label := mustPage(t, d).Label()
		if depth == 3 && label != "xi" {
			t.Errorf("the label of a tree three deep is %q", label)
		}
	}

	// A shading whose function stitches one that stitches one, n deep; and
	// one three deep, which is still converted.
	for _, depth := range []int{n, 3} {
		objs = pageWith("", "", "<< /Shading << /Sh 5 0 R >> >>", "/Sh sh")
		objs = append(objs, "<< /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 10 0] /Function 6 0 R >>")
		for i := range depth {
			objs = append(objs, fmt.Sprintf("<< /FunctionType 3 /Domain [0 1] /Functions [%d 0 R] /Bounds [] /Encode [0 1] >>", 7+i))
		}
		objs = append(objs, "<< /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [0 0 1] /N 1 >>")
		d := openHardening(t, hardeningPDF(objs...))
		if err := d.ConvertToGrayscale(); err != nil {
			t.Fatal(err)
		}
		last, _ := d.objects[6+depth].Value.(pdfDict)
		if gray := len(last["/C0"].(pdfArray)) == 1; gray != (depth == 3) {
			t.Errorf("%d deep: the last function is %v", depth, last)
		}
	}
}

// TestGrayscaleOfFunctionsJudgedInSteps: a stitching function found
// convertible is remembered, so shadings that only judge it (another of
// their functions cannot be converted), each grayFunctionDepth levels above
// the one before, make a chain judged convertible from its top without going
// deeper than that at any time; converting it from the top then went down all of it.
func TestGrayscaleOfFunctionsJudgedInSteps(t *testing.T) {
	const n = 100000
	defer debug.SetMaxStack(debug.SetMaxStack(8 << 20))
	// The functions F0..Fn from object 3, Fn of type 2; then three objects
	// a page: its dictionary, content and shading.
	steps := n/grayFunctionDepth + 1
	pageAt := func(k int) int { return 3 + n + 1 + 3*k }
	var kids []string
	for k := range steps {
		kids = append(kids, fmt.Sprintf("%d 0 R", pageAt(k)))
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), steps),
	}
	for i := range n {
		objs = append(objs, fmt.Sprintf("<< /FunctionType 3 /Domain [0 1] /Functions [%d 0 R] /Bounds [] /Encode [0 1] >>", 4+i))
	}
	objs = append(objs, "<< /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [0 0 1] /N 1 >>")
	for k := range steps {
		fn := "3 0 R" // the last page's: F0
		if k < steps-1 {
			fn = fmt.Sprintf("[%d 0 R << /FunctionType 0 >>]", 3+n-grayFunctionDepth*(k+1))
		}
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] /Contents %d 0 R /Resources << /Shading << /Sh %d 0 R >> >> >>", pageAt(k)+1, pageAt(k)+2),
			"<< /Length 0 >> stream\n/Sh sh\nendstream",
			"<< /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 10 0] /Function "+fn+" >>")
	}
	d := openHardening(t, hardeningPDF(objs...))
	if err := d.ConvertToGrayscale(); err != nil {
		t.Fatal(err)
	}
	if top, _ := d.objects[3].Value.(pdfDict); fmt.Sprint(top["/Range"]) != "[0 1]" {
		t.Errorf("the top function was not converted: %v", top)
	}
}

// TestPDFAOfAttachmentNamedManyTimes: the PDF/A-2 check opens an attached
// file to read what part it claims, and opened it again for every file
// specification naming it when it claimed one.
func TestPDFAOfAttachmentNamedManyTimes(t *testing.T) {
	const specs, inner = 5000, 5000
	// The attachment: a PDF/A-2 document of inner objects.
	xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/" pdfaid:part="2" pdfaid:conformance="b"/></rdf:RDF></x:xmpmeta>`
	attached := pageWith("/Metadata 5 0 R", "", "<< >>", "")
	attached = append(attached, "<< /Type /Metadata /Subtype /XML /Length 0 >> stream\n"+xmp+"\nendstream")
	for i := range inner {
		attached = append(attached, fmt.Sprintf("<< /N %d >>", i))
	}
	file := hardeningPDF(attached...)
	var list strings.Builder
	for range specs {
		list.WriteString("<< /Type /Filespec /F (a.pdf) /EF << /F 5 0 R >> >> ")
	}
	objs := pageWith("/Specs ["+list.String()+"]", "", "<< >>", "")
	objs = append(objs, "<< /Type /EmbeddedFile /Length 0 >> stream\n"+string(file)+"\nendstream")
	d := openHardening(t, hardeningPDF(objs...))
	var r *PDFAValidationReport
	withinDeadline(t, quick, func() { r = d.ValidatePDFA(PDFA2B) })
	for _, issue := range r.Issues {
		if issue.Rule == "EMBEDDED_FILE_NOT_PDFA" {
			t.Errorf("the attachment claims PDF/A-2: %s", issue.Message)
		}
	}
	// One that claims nothing is still reported, once.
	d = openHardening(t, hardeningPDF(append(pageWith("/Specs ["+list.String()+"]", "", "<< >>", ""),
		"<< /Type /EmbeddedFile /Length 0 >> stream\n%PDF-1.7\nendstream")...))
	r = d.ValidatePDFA(PDFA2B)
	n := 0
	for _, issue := range r.Issues {
		if issue.Rule == "EMBEDDED_FILE_NOT_PDFA" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d reports of an attachment that is not PDF/A, want 1", n)
	}
}
