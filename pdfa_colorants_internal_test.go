// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
)

// colorantCase is a file with a DeviceN or Separation space, and what the
// rules of ISO 19005-2 §6.2.4.4 make of it.
type colorantCase struct {
	name         string
	objs         []string
	missing      bool // a spot colourant of a DeviceN space with no /Colorants entry
	inconsistent bool // Separation spaces of one name that differ
}

// colorantCases are the files the two rules were compared with veraPDF 1.30
// on. Objects 5 to 9 are functions: 5 the tint transform of a DeviceN space
// of two colourants, 6 and 7 two different ones of a Separation space, 8 a
// copy of 6, 9 the transform of a DeviceN space of four colourants.
func colorantCases() []colorantCase {
	fn := func(inputs int, body string) string {
		return "<< /FunctionType 4 /Domain [" + strings.Repeat("0 1 ", inputs) + "] /Range [0 1 0 1 0 1] /Length 0 >> stream\n{ " + body + " }\nendstream"
	}
	fns := []string{fn(2, "pop dup dup"), fn(1, "dup dup"), fn(1, "pop 0 0 0"), fn(1, "dup dup"), fn(4, "pop pop pop dup dup")}
	sep := func(name string, tint int) string {
		return "[/Separation /" + name + " /DeviceRGB " + refs(tint, 1) + "]"
	}
	devn := func(names, attrs string) string {
		tint := 5
		if strings.Count(names, "/") == 4 {
			tint = 9
		}
		return "[/DeviceN [" + names + "] /DeviceRGB " + refs(tint, 1) + " " + attrs + "]"
	}
	page := func(spaces, content string, extra ...string) []string {
		return append(append(pageWith("", "", "<< /ColorSpace << "+spaces+" >> >>", content), fns...), extra...)
	}
	fill := "/CS0 cs 0.5 0.5 scn 0 0 10 10 re f"
	both := "<< /Colorants << /S0 " + sep("S0", 6) + " /S1 " + sep("S1", 6) + " >> >>"
	var cases []colorantCase
	add := func(name string, missing, inconsistent bool, objs []string) {
		cases = append(cases, colorantCase{name, objs, missing, inconsistent})
	}

	// Where the space is used.
	plain := devn("/S0 /S1", "")
	add("no attributes, filling", true, false, page("/CS0 "+plain, fill))
	add("no attributes, stroking", true, false, page("/CS0 "+plain, "/CS0 CS 0.5 0.5 SCN 0 0 10 10 re S"))
	add("no attributes, under an Indexed space", true, false, page("/CS0 [/Indexed "+plain+" 0 <0000>]", "/CS0 cs 0 sc 0 0 10 10 re f"))
	add("no attributes, under a Pattern space", false, false, page("/CS0 [/Pattern "+plain+"]", "0 0 m"))
	add("no attributes, under a Pattern space painted with", false, false,
		append(pageWith("", "", "<< /ColorSpace << /CS0 [/Pattern "+plain+"] >> /Pattern << /P0 10 0 R >> >>", "/CS0 cs 0.5 0.5 /P0 scn 0 0 10 10 re f"), append(fns,
			"<< /Type /Pattern /PatternType 1 /PaintType 2 /TilingType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >> /Length 0 >> stream\n0 0 5 5 re f\nendstream")...))
	add("no attributes, of an image", true, false,
		append(pageWith("", "", "<< /XObject << /Im0 10 0 R >> >>", "q 10 0 0 10 0 0 cm /Im0 Do Q"), append(fns,
			streamObject("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace "+plain, make([]byte, 2)))...))
	// An inline image names its space among the resources (GitHub issue #36:
	// the space went unseen, so the entry was neither missed nor added).
	inline := func(space, data string) string {
		return "q 10 0 0 10 0 0 cm\nBI /W 1 /H 1 /BPC 8 " + space + " /F /AHx ID\n" + data + ">\nEI\nQ"
	}
	add("no attributes, of an inline image", true, false, page("/CS0 "+plain, inline("/CS /CS0", "8080")))
	// No cs, CS or "CS" anywhere in this content: it is read for its BI.
	add("no attributes, of an inline image with its key in full", true, false, page("/Inks "+plain, inline("/ColorSpace /Inks", "8080")))
	add("no attributes, under an Indexed space of an inline image", true, false, page("/CS0 [/Indexed "+plain+" 0 <0000>]", inline("/CS /CS0", "00")))
	// An Indexed space written in the image is to rest on a device space;
	// veraPDF does not look the name up, and neither rule applies.
	add("no attributes, named under an Indexed space written in an inline image", false, false, page("/CS0 "+plain, inline("/CS [/I /CS0 0 <0000>]", "00")))
	add("no attributes, of a shading", true, false,
		append(pageWith("", "", "<< /Shading << /Sh0 << /ShadingType 2 /ColorSpace "+plain+" /Coords [0 0 10 0] /Function << /FunctionType 2 /Domain [0 1] /C0 [0 0] /C1 [1 1] /N 1 >> >> >> >>", "/Sh0 sh"), fns...))
	add("no attributes, in a form", true, false,
		append(pageWith("", "", "<< /XObject << /Fm0 10 0 R >> >>", "/Fm0 Do"), append(fns,
			"<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /ColorSpace << /CS0 "+plain+" >> >> /Length 0 >> stream\n"+fill+"\nendstream")...))
	add("no attributes, the space an object of its own", true, false, page("/CS0 10 0 R", fill, plain))
	add("no attributes, not used", false, false, page("/CS0 "+plain, "0 0 m"))

	// Which colourants need an entry.
	add("both colourants None", false, false, page("/CS0 "+devn("/None /None", ""), fill))
	add("process colourants by name", false, false, page("/CS0 "+devn("/Cyan /Magenta", ""), fill))
	add("all four process colourants", false, false, page("/CS0 "+devn("/Cyan /Magenta /Yellow /Black", ""), "/CS0 cs 0.5 0.5 0.5 0.5 scn 0 0 10 10 re f"))
	add("a process colourant and a spot", true, false, page("/CS0 "+devn("/Cyan /S0", ""), fill))
	add("a spot and None", true, false, page("/CS0 "+devn("/S0 /None", ""), fill))

	// What counts as an entry.
	add("both in /Colorants", false, false, page("/CS0 "+devn("/S0 /S1", both), fill))
	add("one in /Colorants", true, false, page("/CS0 "+devn("/S0 /S1", "<< /Colorants << /S0 "+sep("S0", 6)+" >> >>"), fill))
	add("an empty /Colorants", true, false, page("/CS0 "+devn("/S0 /S1", "<< /Colorants << >> >>"), fill))
	add("attributes with no /Colorants", true, false, page("/CS0 "+devn("/S0 /S1", "<< /Subtype /DeviceN >>"), fill))
	add("/Colorants an object of its own", false, false,
		page("/CS0 "+devn("/S0 /S1", "<< /Colorants 10 0 R >>"), fill, "<< /S0 "+sep("S0", 6)+" /S1 "+sep("S1", 6)+" >>"))
	add("attributes an object of their own", false, false, page("/CS0 "+devn("/S0 /S1", "10 0 R"), fill, both))
	add("an entry that is no Separation space", false, false, page("/CS0 "+devn("/S0 /S1", "<< /Colorants << /S0 "+sep("S0", 6)+" /S1 /DeviceGray >> >>"), fill))
	add("an entry that is null", true, false, page("/CS0 "+devn("/S0 /S1", "<< /Colorants << /S0 "+sep("S0", 6)+" /S1 null >> >>"), fill))
	add("an entry of another name's Separation", false, false, page("/CS0 "+devn("/S0 /S1", "<< /Colorants << /S0 "+sep("S0", 6)+" /S1 "+sep("S0", 6)+" >> >>"), fill))
	nchannel := func(attrs string) string {
		return "<< /Subtype /NChannel " + attrs + " >>"
	}
	process := "/Process << /ColorSpace /DeviceRGB /Components [/R /G /B] >>"
	add("NChannel, process components and a spot with an entry", false, false,
		page("/CS0 "+devn("/R /G /B /S0", nchannel(process+" /Colorants << /S0 "+sep("S0", 6)+" >>")), "/CS0 cs 0.5 0.5 0.5 0.5 scn 0 0 10 10 re f"))
	add("NChannel, process components and a spot without", true, false,
		page("/CS0 "+devn("/R /G /B /S0", nchannel(process)), "/CS0 cs 0.5 0.5 0.5 0.5 scn 0 0 10 10 re f"))
	add("NChannel, colourants that are no process components", true, false,
		page("/CS0 "+devn("/R /G /B /S0", nchannel("/Colorants << /S0 "+sep("S0", 6)+" >>")), "/CS0 cs 0.5 0.5 0.5 0.5 scn 0 0 10 10 re f"))
	add("process components, no /Colorants", false, false,
		page("/CS0 "+devn("/S0 /S1", "<< /Process << /ColorSpace /DeviceRGB /Components [/S0 /S1 /B] >> >>"), fill))

	// Separation spaces of one name.
	two := "/CS1 cs 0.5 scn 0 0 10 10 re f /CS2 cs 0.5 scn 0 0 10 10 re f"
	add("one Separation space named twice", false, false, page("/CS1 "+sep("S0", 6)+" /CS2 "+sep("S0", 6), two))
	add("two Separation spaces, transforms equal objects", false, false, page("/CS1 "+sep("S0", 6)+" /CS2 "+sep("S0", 8), two))
	// Compression is left out of the comparison, as §6.2.4.4 says. veraPDF
	// 1.30 fails the first of these two, comparing the filters too; its
	// 1.31 compares the decoded data, as is done here.
	add("two Separation spaces, one transform compressed", false, false, page("/CS1 "+sep("S0", 6)+" /CS2 "+sep("S0", 10), two,
		streamObject("/FunctionType 4 /Domain [0 1] /Range [0 1 0 1 0 1] /Filter /FlateDecode", flateEncode([]byte("{ dup dup }")))))
	add("two Separation spaces, transforms differ, both compressed", false, true, page("/CS1 "+sep("S0", 10)+" /CS2 "+sep("S0", 11), two,
		streamObject("/FunctionType 4 /Domain [0 1] /Range [0 1 0 1 0 1] /Filter /FlateDecode", flateEncode([]byte("{ dup dup }"))),
		streamObject("/FunctionType 4 /Domain [0 1] /Range [0 1 0 1 0 1] /Filter /FlateDecode", flateEncode([]byte("{ pop 0 0 0 }")))))
	add("two Separation spaces, transforms differ", false, true, page("/CS1 "+sep("S0", 6)+" /CS2 "+sep("S0", 7), two))
	add("two Separation spaces, alternates differ", false, true,
		page("/CS1 "+sep("S0", 6)+" /CS2 [/Separation /S0 /DeviceGray << /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [1] /N 1 >>]", two))
	add("two Separation spaces, one transform, alternates differ", false, true,
		page("/CS1 "+sep("S0", 6)+" /CS2 [/Separation /S0 [/CalRGB << /WhitePoint [0.9505 1 1.089] >>] 6 0 R]", two))
	add("two Separation spaces, transforms of one program and other ranges", false, true, page("/CS1 "+sep("S0", 6)+" /CS2 "+sep("S0", 10), two,
		"<< /FunctionType 4 /Domain [0 1] /Range [0 1 0 1 0 0.5] /Length 0 >> stream\n{ dup dup }\nendstream"))
	add("two Separation spaces of other names, transforms differ", false, false, page("/CS1 "+sep("S0", 6)+" /CS2 "+sep("S1", 7), two))
	add("two Separation spaces, transforms differ, one not used", false, false, page("/CS1 "+sep("S0", 6)+" /CS2 "+sep("S0", 7), "/CS1 cs 0.5 scn 0 0 10 10 re f"))
	add("a Separation space and a /Colorants entry that differs", false, true,
		page("/CS0 "+devn("/S0 /S1", "<< /Colorants << /S0 "+sep("S0", 7)+" /S1 "+sep("S1", 6)+" >> >>")+" /CS1 "+sep("S0", 6), fill+" /CS1 cs 0.5 scn 0 0 10 10 re f"))
	add("a Separation space and a /Colorants entry alike", false, false,
		page("/CS0 "+devn("/S0 /S1", both)+" /CS1 "+sep("S0", 8), fill+" /CS1 cs 0.5 scn 0 0 10 10 re f"))
	add("two /Colorants entries of one name that differ", false, true,
		page("/CS0 "+devn("/S0 /S1", both)+" /CS1 "+devn("/S0 /S1", "<< /Colorants << /S0 "+sep("S0", 7)+" /S1 "+sep("S1", 6)+" >> >>"), fill+" /CS1 cs 0.5 0.5 scn 0 0 10 10 re f"))
	add("a /Colorants entry that differs, its DeviceN space not used", false, false,
		page("/CS0 "+devn("/S0 /S1", "<< /Colorants << /S0 "+sep("S0", 7)+" /S1 "+sep("S1", 6)+" >> >>")+" /CS1 "+sep("S0", 6), "/CS1 cs 0.5 scn 0 0 10 10 re f"))
	return cases
}

const (
	colorantMissing      = "DEVICEN_COLORANT_MISSING"
	colorantInconsistent = "SEPARATION_INCONSISTENT"
)

// A spot colourant of a DeviceN space in use with no /Colorants entry, and
// Separation spaces of one name that differ, went unreported: a page filled
// in [/DeviceN [/S0 /S1] ...] was called conformant, and veraPDF fails it for
// 6.2.4.4-1. Each case was given to veraPDF 1.30 for parts 1, 2, 3 and 4; it
// applies both rules in parts 2, 3 and 4 and neither in part 1, and the
// report has each rule where veraPDF fails the file for it and nowhere else,
// but for the one case marked in colorantCases.
func TestPDFAColorantRules(t *testing.T) {
	for _, c := range colorantCases() {
		file := hardeningPDF(c.objs...)
		for _, f := range []PDFAFormat{PDFA1B, PDFA2B, PDFA3B, PDFA4} {
			d, err := openCrafted(t, file)
			if err != nil {
				t.Fatalf("%s: open: %v", c.name, err)
			}
			r := d.ValidatePDFA(f)
			if got, want := pdfaHasRule(r, colorantMissing), c.missing && f.part() > 1; got != want {
				t.Errorf("%s, %s: %s reported %v, want %v", c.name, f, colorantMissing, got, want)
			}
			if got, want := pdfaHasRule(r, colorantInconsistent), c.inconsistent && f.part() > 1; got != want {
				t.Errorf("%s, %s: %s reported %v, want %v", c.name, f, colorantInconsistent, got, want)
			}
		}
	}
}

// A conversion adds the entries, so every case with one missing converts,
// and veraPDF passes each file written (the four parts of every case, 168
// files); spaces that differ it cannot choose between, and still reports.
// PDF/A-1 asks for no entries and gets none.
func TestPDFAConversionAddsColorants(t *testing.T) {
	for _, c := range colorantCases() {
		file := hardeningPDF(c.objs...)
		for _, f := range []PDFAFormat{PDFA1B, PDFA2B, PDFA3B, PDFA4} {
			d, err := openCrafted(t, file)
			if err != nil {
				t.Fatalf("%s: open: %v", c.name, err)
			}
			r, err := d.ConvertToPDFA(f)
			if err != nil {
				t.Fatalf("%s, %s: %v", c.name, f, err)
			}
			if pdfaHasRule(r, colorantMissing) {
				t.Errorf("%s, %s: still missing after the conversion: %v", c.name, f, r.Issues)
			}
			if want := c.inconsistent && f.part() > 1; pdfaHasRule(r, colorantInconsistent) != want || r.Conformant == want {
				t.Errorf("%s, %s: conformant %v, issues %v; want inconsistent %v", c.name, f, r.Conformant, r.Issues, want)
			}
			if f.part() == 1 && d.hasColorantsEntry() != bytes.Contains(file, []byte("/Colorants")) {
				t.Errorf("%s, %s: a /Colorants dictionary was added", c.name, f)
			}
			var out bytes.Buffer
			if _, err := d.WriteTo(&out); err != nil {
				t.Fatal(err)
			}
			back, err := openCrafted(t, out.Bytes())
			if err != nil {
				t.Fatalf("%s, %s: reopen: %v", c.name, f, err)
			}
			if v := back.ValidatePDFA(f); v.Conformant != r.Conformant {
				t.Errorf("%s, %s: saved and reopened: conformant %v, issues %v; the conversion said %v", c.name, f, v.Conformant, v.Issues, r.Conformant)
			}
			// A second conversion finds nothing to add.
			again := len(back.objects)
			if _, err := back.ConvertToPDFA(f); err != nil {
				t.Fatal(err)
			}
			if len(back.objects) != again {
				t.Errorf("%s, %s: a second conversion added %d objects", c.name, f, len(back.objects)-again)
			}
		}
	}
}

// hasColorantsEntry reports a /Colorants dictionary anywhere in the objects.
func (d *Document) hasColorantsEntry() bool {
	found := false
	d.pdfaWalkDicts(func(dict pdfDict) { found = found || dict["/Colorants"] != nil })
	return found
}

// colorantsOf converts the file to PDF/A-2b and returns the /Colorants
// dictionary of the page's colour space name.
func colorantsOf(t *testing.T, objs []string, name string) (*Document, *PDFAValidationReport, pdfDict) {
	t.Helper()
	d, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	r, err := d.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	spaces, _ := resolveRefToDict(d.objects, d.Pages()[0].pageResources()["/ColorSpace"])
	space, _ := resolveRefToArray(d.objects, spaces[name])
	colorants, _ := d.deviceNColorantDict(space)
	return d, r, colorants
}

// The entry a conversion makes is a Separation space of the colourant's name
// with the DeviceN space's alternate, and a tint transform giving what the
// DeviceN one gives for that colourant alone.
func TestColorantEntryIsTheDeviceNTransformForOneColorant(t *testing.T) {
	cases := colorantCases()
	// The transform of the first case is { pop dup dup }: S0 alone gives
	// grey of its tint, S1 alone gives black whatever its tint.
	d, r, colorants := colorantsOf(t, cases[0].objs, "/CS0")
	if !r.Conformant || len(colorants) != 2 {
		t.Fatalf("conformant %v, issues %v, entries %v", r.Conformant, r.Issues, colorants)
	}
	for name, want := range map[string]func(float64) float64{
		"/S0": func(tint float64) float64 { return tint },
		"/S1": func(float64) float64 { return 0 },
	} {
		sep, _ := resolveRefToArray(d.objects, colorants[name])
		if len(sep) != 4 || sep[0] != pdfName("/Separation") || sep[1] != pdfName(name) || sep[2] != pdfName("/DeviceRGB") {
			t.Fatalf("%s: entry %v", name, sep)
		}
		fn := parseFunction(d.objects, sep[3])
		for _, tint := range []float64{0, 0.1, 0.25, 0.5, 0.77, 1} {
			out := fn.eval([]float64{tint})
			if len(out) != 3 {
				t.Fatalf("%s: the transform gives %v", name, out)
			}
			for _, v := range out {
				if math.Abs(v-want(tint)) > 1e-4 {
					t.Errorf("%s at %v: the transform gives %v, want %v three times", name, tint, out, want(tint))
				}
			}
		}
	}
	// A space of one colourant has its own transform for the entry.
	one := append(pageWith("", "", "<< /ColorSpace << /CS0 [/DeviceN [/S0] /DeviceRGB 5 0 R] >> >>", "/CS0 cs 0.5 scn 0 0 10 10 re f"),
		"<< /FunctionType 2 /Domain [0 1] /C0 [1 1 1] /C1 [0 0.5 1] /N 1 >>")
	d, r, colorants = colorantsOf(t, one, "/CS0")
	if sep, _ := resolveRefToArray(d.objects, colorants["/S0"]); !r.Conformant || len(sep) != 4 || sep[3] != (pdfRef{Num: 5}) {
		t.Errorf("one colourant: conformant %v, entry %v", r.Conformant, sep)
	}
	// A transform stating another range than 0 to 1 keeps it.
	lab := append(pageWith("", "", "<< /ColorSpace << /CS0 [/DeviceN [/S0 /S1] [/Lab << /WhitePoint [0.9505 1 1.089] /Range [-100 100 -100 100] >>] 5 0 R] >> >>", "/CS0 cs 0.5 0.5 scn 0 0 10 10 re f"),
		"<< /FunctionType 4 /Domain [0 1 0 1] /Range [0 100 -100 100 -100 100] /Length 0 >> stream\n{ pop 100 mul 50 -25 }\nendstream")
	d, r, colorants = colorantsOf(t, lab, "/CS0")
	sep, _ := resolveRefToArray(d.objects, colorants["/S0"])
	if !r.Conformant || len(sep) != 4 {
		t.Fatalf("Lab: conformant %v, issues %v, entry %v", r.Conformant, r.Issues, sep)
	}
	if out := parseFunction(d.objects, sep[3]).eval([]float64{0.5}); len(out) != 3 || math.Abs(out[0]-50) > 0.01 || math.Abs(out[1]-50) > 0.01 || math.Abs(out[2]+25) > 0.01 {
		t.Errorf("Lab: the transform gives %v at 0.5, want 50 50 -25", out)
	}
}

// Separation spaces of one name have to be the same, so an entry is the
// space of that name the document already uses where there is one, and two
// DeviceN spaces lacking the same colourant get one entry between them.
func TestColorantEntriesKeepSeparationsOfOneNameTheSame(t *testing.T) {
	fn := func(inputs int, body string) string {
		return "<< /FunctionType 4 /Domain [" + strings.Repeat("0 1 ", inputs) + "] /Range [0 1 0 1 0 1] /Length 0 >> stream\n{ " + body + " }\nendstream"
	}
	fns := []string{fn(2, "pop dup dup"), fn(2, "pop pop 1 0 0"), fn(1, "pop 0 1 0")}
	devn := func(tint int) string { return "[/DeviceN [/S0 /S1] /DeviceRGB " + refs(tint, 1) + "]" }
	fill := func(name string) string { return name + " cs 0.5 0.5 scn 0 0 10 10 re f " }

	// A Separation space named S0 is in use: it is the entry for S0.
	used := append(pageWith("", "", "<< /ColorSpace << /CS0 "+devn(5)+" /CS1 [/Separation /S0 /DeviceRGB 7 0 R] >> >>", fill("/CS0")+"/CS1 cs 0.5 scn 0 0 10 10 re f"), fns...)
	d, r, colorants := colorantsOf(t, used, "/CS0")
	sep, _ := resolveRefToArray(d.objects, colorants["/S0"])
	if !r.Conformant || len(sep) != 4 || sep[3] != (pdfRef{Num: 7}) {
		t.Errorf("a Separation space in use: conformant %v, issues %v, entry %v", r.Conformant, r.Issues, sep)
	}
	if other, _ := resolveRefToArray(d.objects, colorants["/S1"]); len(other) != 4 || other[1] != pdfName("/S1") {
		t.Errorf("a Separation space in use: the entry for S1 is %v", other)
	}

	// Two DeviceN spaces with different transforms: one entry for each name.
	twice := append(pageWith("", "", "<< /ColorSpace << /CS0 "+devn(5)+" /CS1 "+devn(6)+" >> >>", fill("/CS0")+fill("/CS1")), fns...)
	d, r, first := colorantsOf(t, twice, "/CS0")
	spaces, _ := resolveRefToDict(d.objects, d.Pages()[0].pageResources()["/ColorSpace"])
	space, _ := resolveRefToArray(d.objects, spaces["/CS1"])
	second, _ := d.deviceNColorantDict(space)
	if !r.Conformant || len(first) != 2 || len(second) != 2 {
		t.Fatalf("two DeviceN spaces: conformant %v, issues %v, entries %v and %v", r.Conformant, r.Issues, first, second)
	}
	for _, name := range []string{"/S0", "/S1"} {
		if _, isRef := first[name].(pdfRef); !isRef || first[name] != second[name] {
			t.Errorf("two DeviceN spaces: the entries for %s are %v and %v, want one object", name, first[name], second[name])
		}
	}

	// Two Separation spaces named S0 that differ are in use: the entry is the
	// same one every time, whichever content selects first.
	sigOf := func(d *Document, tint int) string {
		s := &spotSpaces{d: d, sigs: map[int]string{}}
		return s.separationSignature(pdfArray{pdfName("/Separation"), pdfName("/S0"), pdfName("/DeviceRGB"), pdfRef{Num: tint}})
	}
	for _, order := range [][2]int{{7, 8}, {8, 7}} {
		differ := append(pageWith("", "", fmt.Sprintf("<< /ColorSpace << /CS0 %s /CS1 [/Separation /S0 /DeviceRGB %d 0 R] /CS2 [/Separation /S0 /DeviceRGB %d 0 R] >> >>", devn(5), order[0], order[1]),
			fill("/CS0")+"/CS1 cs 0.5 scn 0 0 10 10 re f /CS2 cs 0.5 scn 0 0 10 10 re f"), append(fns, fn(1, "pop 0 0 1"))...)
		d, r, colorants := colorantsOf(t, differ, "/CS0")
		want := 7
		if sigOf(d, 8) < sigOf(d, 7) {
			want = 8
		}
		sep, _ := resolveRefToArray(d.objects, colorants["/S0"])
		if !pdfaHasRule(r, colorantInconsistent) || len(sep) != 4 || sep[3] != (pdfRef{Num: want}) {
			t.Errorf("two Separation spaces that differ, in the order %v: issues %v, entry %v, want the transform %d", order, r.Issues, sep, want)
		}
	}

	// Entries that are there stay, and what else the attributes hold.
	partly := append(pageWith("", "", "<< /ColorSpace << /CS0 [/DeviceN [/S0 /S1] /DeviceRGB 5 0 R << /Subtype /DeviceN /Colorants << /S0 [/Separation /S0 /DeviceRGB 7 0 R] >> >>] >> >>", fill("/CS0")), fns...)
	d, r, colorants = colorantsOf(t, partly, "/CS0")
	kept, _ := resolveRefToArray(d.objects, colorants["/S0"])
	if !r.Conformant || len(colorants) != 2 || len(kept) != 4 || kept[3] != (pdfRef{Num: 7}) {
		t.Errorf("one entry there: conformant %v, issues %v, entries %v", r.Conformant, r.Issues, colorants)
	}
	spaces, _ = resolveRefToDict(d.objects, d.Pages()[0].pageResources()["/ColorSpace"])
	space, _ = resolveRefToArray(d.objects, spaces["/CS0"])
	if _, attrs := d.deviceNColorantDict(space); attrs["/Subtype"] != pdfName("/DeviceN") {
		t.Errorf("one entry there: the attributes are %v", attrs)
	}
}

// A tint transform that cannot be evaluated gives no entry: the space is
// left as it was and reported.
func TestColorantEntryNeedsAReadableTransform(t *testing.T) {
	for name, tint := range map[string]string{
		"a function that is no object":      "<< >>",
		"a calculator function, no program": "<< /FunctionType 4 /Domain [0 1 0 1] /Range [0 1 0 1 0 1] >>",
		"a domain of one input":             "<< /FunctionType 2 /Domain [0 1] /C0 [0 0 0] /C1 [1 1 1] /N 1 >>",
	} {
		objs := append(pageWith("", "", "<< /ColorSpace << /CS0 [/DeviceN [/S0 /S1] /DeviceRGB 5 0 R] >> >>", "/CS0 cs 0.5 0.5 scn 0 0 10 10 re f"), tint)
		_, r, colorants := colorantsOf(t, objs, "/CS0")
		if r.Conformant || !pdfaHasRule(r, colorantMissing) || len(colorants) != 0 {
			t.Errorf("%s: conformant %v, issues %v, entries %v", name, r.Conformant, r.Issues, colorants)
		}
		if !strings.Contains(fmt.Sprint(r.Issues), "the spot colourant S0, S1; PDF/A-2B") {
			t.Errorf("%s: the issue does not name the colourants: %v", name, r.Issues)
		}
	}
}

// cmykColorantFiles are a DeviceN space resting on DeviceCMYK with no
// entries, and one resting on DeviceRGB whose one entry rests on DeviceCMYK.
func cmykColorantFiles() map[string][]string {
	fill := "/CS0 cs 0.5 0.5 scn 0 0 10 10 re f"
	cmyk := func(inputs int, body string) string {
		return "<< /FunctionType 4 /Domain [" + strings.Repeat("0 1 ", inputs) + "] /Range [0 1 0 1 0 1 0 1] /Length 0 >> stream\n{ " + body + " }\nendstream"
	}
	return map[string][]string{
		"no entries": append(pageWith("", "", "<< /ColorSpace << /CS0 [/DeviceN [/S0 /S1] /DeviceCMYK 5 0 R] >> >>", fill), cmyk(2, "0 0")),
		"an entry in DeviceCMYK": append(pageWith("", "", "<< /ColorSpace << /CS0 [/DeviceN [/S0 /Cyan] /DeviceRGB 5 0 R << /Colorants << /S0 [/Separation /S0 /DeviceCMYK 6 0 R] >> >>] >> >>", fill),
			"<< /FunctionType 4 /Domain [0 1 0 1] /Range [0 1 0 1 0 1] /Length 0 >> stream\n{ pop dup dup }\nendstream", cmyk(1, "0 0 0")),
	}
}

// The Separation spaces of /Colorants have alternate spaces of their own. One
// in DeviceCMYK under an sRGB output intent was not reported, and
// ConvertDeviceCMYKToRGB left it, so a document converted to PDF/A and then
// to RGB was called conformant with its entries still in DeviceCMYK (veraPDF
// 6.2.4.3-3). Both orders of the two conversions now conform, as veraPDF
// 1.30 says of the four files written.
func TestColorantEntriesFollowTheCMYKConversion(t *testing.T) {
	for name, objs := range cmykColorantFiles() {
		for _, rgbFirst := range []bool{true, false} {
			d, err := openCrafted(t, hardeningPDF(objs...))
			if err != nil {
				t.Fatal(err)
			}
			if rgbFirst {
				if err := d.ConvertDeviceCMYKToRGB(); err != nil {
					t.Fatal(err)
				}
			}
			r, err := d.ConvertToPDFA(PDFA2B)
			if err != nil {
				t.Fatal(err)
			}
			if pdfaHasRule(r, "COLOR_INTENT_MISMATCH") == rgbFirst || pdfaHasRule(r, colorantMissing) {
				t.Errorf("%s, to RGB first %v: converted with issues %v", name, rgbFirst, r.Issues)
			}
			if !rgbFirst {
				if err := d.ConvertDeviceCMYKToRGB(); err != nil {
					t.Fatal(err)
				}
				r = d.ValidatePDFA(PDFA2B)
			}
			if !r.Conformant {
				t.Errorf("%s, to RGB first %v: issues %v", name, rgbFirst, r.Issues)
			}
			spaces, _ := resolveRefToDict(d.objects, d.Pages()[0].pageResources()["/ColorSpace"])
			space, _ := resolveRefToArray(d.objects, spaces["/CS0"])
			colorants, _ := d.deviceNColorantDict(space)
			if len(colorants) == 0 {
				t.Errorf("%s, to RGB first %v: no entries", name, rgbFirst)
			}
			for key, v := range colorants {
				if sep, _ := resolveRefToArray(d.objects, v); len(sep) != 4 || sep[2] != pdfName("/DeviceRGB") {
					t.Errorf("%s, to RGB first %v: the entry for %s is %v", name, rgbFirst, key, sep)
				}
			}
		}
	}
}
