// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// sixFontPages is a document of three pages drawing with six of the standard
// fonts, as the bytes of its file.
func sixFontPages(t *testing.T) []byte {
	t.Helper()
	d := NewDocument(595, 842)
	fonts := []Font{FontHelvetica, FontTimesRoman, FontCourier, FontHelveticaBold, FontTimesItalic, FontCourierBold}
	for n := 0; n < 3; n++ {
		if n > 0 {
			if err := d.AddBlankPage(595, 842); err != nil {
				t.Fatal(err)
			}
		}
		p, err := d.Page(n + 1)
		if err != nil {
			t.Fatal(err)
		}
		for i, f := range fonts {
			if err := p.AddTextAt("Reproducible output", TextStyle{Font: f, Size: 12}, 72, 760-float64(i)*20); err != nil {
				t.Fatal(err)
			}
		}
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sameEveryRun fails when build gives other bytes on one of ten more runs.
func sameEveryRun(t *testing.T, build func() []byte) {
	t.Helper()
	first := build()
	for i := 0; i < 10; i++ {
		if got := build(); !bytes.Equal(first, got) {
			at := 0
			for at < len(first) && at < len(got) && first[at] == got[at] {
				at++
			}
			t.Fatalf("run %d differs from the first at byte %d of %d", i+2, at, len(first))
		}
	}
}

// A conversion to PDF/A embeds a program for each standard font, and each
// takes the next object numbers: the fonts were gone through in the order a
// map gives them, so the same file converted twice gave different bytes.
func TestConvertToPDFAOutputIsReproducible(t *testing.T) {
	file := sixFontPages(t)
	for _, format := range []PDFAFormat{PDFA1B, PDFA2B, PDFA4} {
		sameEveryRun(t, func() []byte {
			d, err := OpenStream(bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			report, err := d.ConvertToPDFA(format)
			if err != nil {
				t.Fatal(err)
			}
			if !report.Conformant {
				t.Fatalf("%v: not conformant: %v", format, report.Issues)
			}
			var buf bytes.Buffer
			if _, err := d.WriteTo(&buf); err != nil {
				t.Fatal(err)
			}
			return buf.Bytes()
		})
	}
}

// Append gives the objects of the document appended new numbers, which it
// did in the order a map gives them.
func TestAppendOutputIsReproducible(t *testing.T) {
	file := sixFontPages(t)
	sameEveryRun(t, func() []byte {
		d := NewDocument(595, 842)
		other, err := OpenStream(bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Append(other); err != nil {
			t.Fatal(err)
		}
		if d.PageCount() != 4 {
			t.Fatalf("%d pages after appending three to one", d.PageCount())
		}
		var buf bytes.Buffer
		if _, err := d.WriteTo(&buf); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	})
}

// aliased gives dict six more names, all before and one after it in order,
// for the value it holds under name.
func aliased(t *testing.T, dict pdfDict, name string) {
	t.Helper()
	val, ok := dict[name]
	if !ok {
		t.Fatalf("no %s among %v", name, sortedDictKeys(dict))
	}
	for _, alias := range []string{"/A0", "/A1", "/A2", "/A3", "/A4", "/A5", "/Zz"} {
		dict[alias] = val
	}
}

// leastEveryTime fails unless find gives want on each of twenty calls: of
// eight names for one resource a map gives any first.
func leastEveryTime(t *testing.T, what, want string, find func() (string, error)) {
	t.Helper()
	for i := 0; i < 20; i++ {
		got, err := find()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got != want {
			t.Errorf("%s: call %d gave %s, want %s", what, i+1, got, want)
			return
		}
	}
}

// A resource a page already has is found by what it is, and may be there
// under several names: the one the content drawn names was the first a map
// gave, so the bytes of a page drawn on differed from run to run.
func TestResourceFoundUnderItsLeastName(t *testing.T) {
	d := NewDocument(595, 842)
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	fnt, err := d.LoadFont("testdata/DejaVuSans.ttf")
	if err != nil {
		t.Fatal(err)
	}
	ef := fnt.(*embeddedFont)

	std, err := p.ensureStandardFontResource("/Helvetica")
	if err != nil {
		t.Fatal(err)
	}
	fonts := p.pageResources()["/Font"].(pdfDict)
	aliased(t, fonts, std)
	leastEveryTime(t, "standard font of a page", "/A0", func() (string, error) {
		return p.ensureStandardFontResource("/Helvetica")
	})

	d2 := NewDocument(595, 842)
	p2, _ := d2.Page(1)
	fnt2, err := d2.LoadFont("testdata/DejaVuSans.ttf")
	if err != nil {
		t.Fatal(err)
	}
	ef2 := fnt2.(*embeddedFont)
	emb, err := p2.ensureEmbeddedFontResource(ef2)
	if err != nil {
		t.Fatal(err)
	}
	aliased(t, p2.pageResources()["/Font"].(pdfDict), emb)
	leastEveryTime(t, "embedded font of a page", "/A0", func() (string, error) {
		return p2.ensureEmbeddedFontResource(ef2)
	})

	gs, err := p.ensureExtGState(0.5)
	if err != nil {
		t.Fatal(err)
	}
	aliased(t, p.pageResources()["/ExtGState"].(pdfDict), gs)
	leastEveryTime(t, "graphics state of a page", "/A0", func() (string, error) {
		return p.ensureExtGState(0.5)
	})

	res := pdfDict{}
	name, _, _, _, _, err := resolveFontForXObject(FontHelvetica, 12, d, res)
	if err != nil {
		t.Fatal(err)
	}
	aliased(t, res["/Font"].(pdfDict), name)
	leastEveryTime(t, "standard font of a form", "/A0", func() (string, error) {
		name, _, _, _, _, err := resolveFontForXObject(FontHelvetica, 12, d, res)
		return name, err
	})

	res = pdfDict{}
	name, _, _, _, _, err = resolveFontForXObject(ef, 12, d, res)
	if err != nil {
		t.Fatal(err)
	}
	aliased(t, res["/Font"].(pdfDict), name)
	leastEveryTime(t, "embedded font of a form", "/A0", func() (string, error) {
		name, _, _, _, _, err := resolveFontForXObject(ef, 12, d, res)
		return name, err
	})

	form := d.Form()
	field, err := form.ensureFont(FontCourier)
	if err != nil {
		t.Fatal(err)
	}
	aliased(t, form.root["/DR"].(pdfDict)["/Font"].(pdfDict), "/"+field)
	leastEveryTime(t, "font of the form fields", "A0", func() (string, error) {
		return form.ensureFont(FontCourier)
	})

	// A name that does not match is not the least.
	if name, ok := leastName(pdfDict{"/A": 1, "/B": 2, "/C": 2}, func(v pdfValue) bool { return v == 2 }); !ok || name != "/B" {
		t.Errorf("least name of the values that are 2: %q, %v", name, ok)
	}
	if name, ok := leastName(pdfDict{"/A": 1}, func(v pdfValue) bool { return v == 2 }); ok {
		t.Errorf("a name found for a value that is not there: %q", name)
	}
}

// ascendingByName fails unless the objects the names of dict refer to, taken
// in the order of the names, have ascending numbers: made in that order.
func ascendingByName(t *testing.T, what string, dict pdfDict, numOf func(v pdfValue) int) {
	t.Helper()
	last := 0
	for _, name := range sortedDictKeys(dict) {
		num := numOf(dict[name])
		if num <= last {
			t.Errorf("%s: %s is object %d, after object %d of the name before it", what, name, num, last)
			return
		}
		last = num
	}
}

// The glyph procedures of the copy of a Type3 font the text layer draws in
// are made in the order of the glyph names.
func TestTextLayerType3CopyIsReproducible(t *testing.T) {
	d := NewDocument(300, 200)
	procs := pdfDict{}
	for i := 0; i < 12; i++ {
		procs[fmt.Sprintf("/g%02d", i)] = pdfRef{Num: d.addObject(buildFlateStream([]byte(fmt.Sprintf("%d 0 d0 0 0 400 700 re f", 300+10*i))))}
	}
	type3 := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type3"), "/CharProcs": procs}
	ref, ok := newTextLayerBuilder(d).silentType3(type3).(pdfRef)
	if !ok {
		t.Fatal("no copy of the font")
	}
	clone, _ := resolveRefToDict(d.objects, ref)
	silent, _ := clone["/CharProcs"].(pdfDict)
	if len(silent) != len(procs) {
		t.Fatalf("%d glyph procedures in the copy, want %d", len(silent), len(procs))
	}
	ascendingByName(t, "glyph procedure", silent, func(v pdfValue) int {
		r, _ := v.(pdfRef)
		return r.Num
	})
}

// The functions a conversion from DeviceCMYK makes for the spot colours of a
// resource dictionary are made in the order of their names.
func TestConvertDeviceCMYKIsReproducible(t *testing.T) {
	d := NewDocument(300, 200)
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	spaces := pdfDict{}
	var content strings.Builder
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("/Spot%02d", i)
		// A stitching function: not one the conversion rewrites in place.
		tint := pdfRef{Num: d.addObject(pdfDict{
			"/FunctionType": 3, "/Domain": pdfArray{0, 1}, "/Bounds": pdfArray{}, "/Encode": pdfArray{0, 1},
			"/Functions": pdfArray{pdfDict{"/FunctionType": 2, "/Domain": pdfArray{0, 1}, "/N": 1,
				"/C0": pdfArray{0, 0, 0, 0}, "/C1": pdfArray{float64(i) / 12, 1, 0, 0}}},
		})}
		spaces[name] = pdfArray{pdfName("/Separation"), pdfName(fmt.Sprintf("/Ink%02d", i)), pdfName("/DeviceCMYK"), tint}
		fmt.Fprintf(&content, "%s cs 1 sc %d 10 10 50 re f\n", name, 10+20*i)
	}
	p.pageResources()["/ColorSpace"] = spaces
	// And spaces held in the dictionaries of one object, a level down.
	nested := pdfDict{}
	for i := 0; i < 12; i++ {
		tint := pdfRef{Num: d.addObject(pdfDict{
			"/FunctionType": 3, "/Domain": pdfArray{0, 1}, "/Bounds": pdfArray{}, "/Encode": pdfArray{0, 1},
			"/Functions": pdfArray{pdfDict{"/FunctionType": 2, "/Domain": pdfArray{0, 1}, "/N": 1,
				"/C0": pdfArray{0, 0, 0, 0}, "/C1": pdfArray{0, float64(i) / 12, 1, 0}}},
		})}
		nested[fmt.Sprintf("/Sub%02d", i)] = pdfDict{
			"/ColorSpace": pdfArray{pdfName("/Separation"), pdfName(fmt.Sprintf("/Dye%02d", i)), pdfName("/DeviceCMYK"), tint},
		}
	}
	d.addObject(nested)
	if err := p.appendToContentStream([]byte(content.String())); err != nil {
		t.Fatal(err)
	}
	if err := d.ConvertDeviceCMYKToRGB(); err != nil {
		t.Fatal(err)
	}
	transform := func(v pdfValue) int {
		space, _ := v.(pdfArray)
		if len(space) != 4 || space[2] != pdfName("/DeviceRGB") {
			t.Fatalf("space after the conversion: %v", v)
		}
		r, _ := space[3].(pdfRef)
		return r.Num
	}
	ascendingByName(t, "tint transform of a named space", spaces, transform)
	ascendingByName(t, "tint transform of a space in a dictionary", nested, func(v pdfValue) int {
		return transform(v.(pdfDict)["/ColorSpace"])
	})
}
