// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"strings"
	"testing"
)

// paintedPage is a page of 300 x 300 with content, and resources for it: a
// black image /Im0, a near-black shading /Sh0 over everything, one more,
// /Sh1, with a /BBox, and graphics states with a line width.
func paintedPage(t *testing.T, content string) (*Document, *Page) {
	t.Helper()
	d := NewDocument(300, 300)
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	add := func(v pdfValue) pdfRef {
		num := d.nextID
		d.nextID++
		d.objects[num] = &pdfObject{Num: num, Value: v}
		return pdfRef{Num: num}
	}
	shading := func(marker string) pdfDict {
		return pdfDict{
			"/ShadingType": 2, "/ColorSpace": pdfName("/DeviceGray"), "/Marker": marker,
			"/Coords": pdfArray{0, 0, 300, 0}, "/Extend": pdfArray{true, true},
			"/Function": pdfDict{"/FunctionType": 2, "/N": 1, "/Domain": pdfArray{0, 1}, "/C0": pdfArray{0.0}, "/C1": pdfArray{0.1}},
		}
	}
	boxed := shading("SHADING-ONE")
	boxed["/BBox"] = pdfArray{100, 100, 200, 200}
	p.pageDict()["/Resources"] = pdfDict{
		"/XObject": pdfDict{"/Im0": add(&pdfStream{Dict: pdfDict{
			"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 1, "/Height": 1,
			"/BitsPerComponent": 8, "/ColorSpace": pdfName("/DeviceGray"),
		}, Data: []byte{0}, Decoded: true})},
		"/Shading":   pdfDict{"/Sh0": add(shading("SHADING-NULL")), "/Sh1": add(boxed)},
		"/ExtGState": pdfDict{"/Wide": pdfDict{"/LW": 40}, "/Dashed": pdfDict{"/D": pdfArray{pdfArray{6, 3}, 1}}},
	}
	if err := replacePageContents(p, []byte(content)); err != nil {
		t.Fatal(err)
	}
	return d, p
}

// darkness counts the dark pixels of the page at 72 DPI inside the regions
// and outside them. A pixel on an edge counts for neither.
func darkness(t *testing.T, p *Page, regions []Rectangle) (in, out int) {
	t.Helper()
	img, err := p.RenderImage(RenderOptions{DPI: 72})
	if err != nil {
		t.Fatal(err)
	}
	for y := range 300 {
		for x := range 300 {
			if r, _, _, _ := img.At(x, y).RGBA(); r>>8 > 200 {
				continue
			}
			cx, cy := float64(x)+0.5, 299.5-float64(y)
			inside, edge := false, false
			for _, r := range regions {
				if cx > r.LLX+1 && cx < r.URX-1 && cy > r.LLY+1 && cy < r.URY-1 {
					inside = true
				} else if cx > r.LLX-1 && cx < r.URX+1 && cy > r.LLY-1 && cy < r.URY+1 {
					edge = true
				}
			}
			switch {
			case inside:
				in++
			case !edge:
				out++
			}
		}
	}
	return in, out
}

func quadsOf(rects []Rectangle) []QuadPoint {
	var quads []QuadPoint
	for _, r := range rects {
		quads = append(quads, rectAsQuadPoint(r))
	}
	return quads
}

// What each operator paints is gone inside the regions and is still there
// outside them, seen on the page without the fill a redaction puts over it.
func TestRedactionLeavesNothingPaintedInTheRegionsAndTheRestOutside(t *testing.T) {
	left := []Rectangle{{LLX: 100, LLY: 100, URX: 150, URY: 200}}
	for _, c := range []struct {
		name, content string
		regions       []Rectangle
	}{
		{"image", "q 100 0 0 100 100 100 cm /Im0 Do Q", left},
		{"image mirrored", "q -100 0 0 -100 200 200 cm /Im0 Do Q", left},
		{"image turned a quarter", "q 0 100 -100 0 200 100 cm /Im0 Do Q", left},
		{"image turned", "q 100 60 -60 100 130 90 cm /Im0 Do Q", left},
		{"inline image", "q 100 0 0 100 100 100 cm BI /W 1 /H 1 /BPC 8 /CS /G /F /AHx ID 00> EI Q", left},
		{"path", "0 g 100 100 100 100 re f", left},
		{"path under a matrix", "q 100 0 0 100 100 100 cm 0 g 0 0 1 1 re f Q", left},
		{"path under two matrices", "q 50 0 0 100 100 100 cm 1 0 0 1 0.5 0 cm 0 g -0.5 0 1.5 1 re f Q", left},
		{"joins that reach far", "20 w 60 M 0 G 60 140 m 190 150 l 60 160 l S", left},
		{"joins cut short", "20 w 1 M 0 G 60 140 m 190 150 l 60 160 l S", left},
		{"path under a turned matrix", "q 100 60 -60 100 130 90 cm 0 g 0 0 1 1 re f Q", left},
		{"path that clips as well", "0 g 100 100 100 100 re W f", left},
		{"path that clips as well, even-odd", "0 g 100 100 100 100 re W* f*", left},
		{"path with its colour set too late", "100 100 100 100 re 0 g f", left},
		{"broad line across", "40 w 0 G 100 150 m 200 150 l S", left},
		{"broad line beside", "40 w 0 G 90 100 m 90 200 l S", left},
		{"broad line beside, width from a graphics state", "/Wide gs 0 G 90 100 m 90 200 l S", left},
		{"broad line beside, width from the matrix", "q 20 0 0 20 0 0 cm 2 w 0 G 4.5 5 m 4.5 10 l S Q", left},
		{"regions that overlap", "0 g 100 100 100 100 re f", []Rectangle{{LLX: 100, LLY: 100, URX: 150, URY: 200}, {LLX: 120, LLY: 100, URX: 170, URY: 200}}},
		{"image, regions that overlap", "q 100 0 0 100 100 100 cm /Im0 Do Q", []Rectangle{{LLX: 100, LLY: 100, URX: 150, URY: 200}, {LLX: 120, LLY: 100, URX: 170, URY: 200}}},
		{"region past the edge", "0 g 100 100 100 100 re f", []Rectangle{{LLX: 20, LLY: 20, URX: 150, URY: 280}}},
		{"region in the middle", "0 g 100 100 100 100 re f", []Rectangle{{LLX: 120, LLY: 120, URX: 180, URY: 180}}},
		{"shading in a clip", "q 100 100 100 100 re W n /Sh0 sh Q", left},
		{"shading in a clip under a matrix", "q 100 0 0 100 100 100 cm 0 0 1 1 re W n /Sh0 sh Q", left},
		{"shading in a clip that is no rectangle", "q 100 100 m 200 100 l 150 200 l h W n /Sh0 sh Q", left},
		{"shading in no clip", "/Sh0 sh", left},
		{"shading after a clip is taken back", "q 10 10 20 20 re W n Q /Sh0 sh", left},
		{"shading after one with a box", "/Sh1 sh /Sh0 sh", left},
		{"shading in a clip that paints", "q 1 g 100 100 100 100 re W f /Sh0 sh Q", left},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, p := paintedPage(t, c.content)
			in, out := darkness(t, p, c.regions)
			if in == 0 || out == 0 {
				t.Fatalf("the page has nothing to take (%d) or nothing to keep (%d)", in, out)
			}
			if err := redactPageContent(p, quadsOf(c.regions), false, nil); err != nil {
				t.Fatal(err)
			}
			gotIn, gotOut := darkness(t, p, c.regions)
			if gotIn != 0 {
				t.Errorf("%d of %d dark pixels are left inside the regions", gotIn, in)
			}
			if gotOut != out {
				t.Errorf("%d dark pixels outside the regions, want the %d there were", gotOut, out)
			}
		})
	}
}

// A form is cut where it lies on the page, and its box is the clip its content
// starts with. What the form paints is compared inside the box: the renderer
// does not clip a form to it.
func TestRedactionClipsInsideAForm(t *testing.T) {
	left := []Rectangle{{LLX: 100, LLY: 100, URX: 150, URY: 200}}
	right := []Rectangle{{LLX: 150, LLY: 100, URX: 200, URY: 200}}
	for _, c := range []struct{ name, content string }{
		{"image", "q 1 0 0 1 0 0 cm /Im0 Do Q"},
		{"path", "q 0.5 0 0 0.5 0 0 cm 0 g 0 0 2 2 re f Q"},
		{"shading", "/Sh0 sh"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, p := paintedPage(t, "q 100 0 0 100 100 100 cm /Fm9 Do Q")
			res := p.pageResources()
			num := d.nextID
			d.nextID++
			d.objects[num] = &pdfObject{Num: num, Value: &pdfStream{Dict: pdfDict{
				"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{1, 1, 0, 0},
				"/Resources": pdfDict{"/XObject": pdfDict{"/Im0": res["/XObject"].(pdfDict)["/Im0"]}, "/Shading": res["/Shading"]},
			}, Data: []byte(c.content), Decoded: true}}
			res["/XObject"].(pdfDict)["/Fm9"] = pdfRef{Num: num}
			in, _ := darkness(t, p, left)
			out, _ := darkness(t, p, right)
			if in == 0 || out == 0 {
				t.Fatal("the form draws nothing")
			}
			if err := redactPageContent(p, quadsOf(left), false, nil); err != nil {
				t.Fatal(err)
			}
			gotIn, _ := darkness(t, p, left)
			gotOut, _ := darkness(t, p, right)
			if gotIn != 0 || gotOut != out {
				t.Errorf("dark pixels under the region and beside it: %d, %d; want 0, %d", gotIn, gotOut, out)
			}
		})
	}
}

// Painting that lies under the regions whole is not in the content any more,
// and what it clipped still is.
func TestRedactionDropsPaintWholeUnderTheRegions(t *testing.T) {
	half := []Rectangle{{LLX: 90, LLY: 90, URX: 150, URY: 210}, {LLX: 150, LLY: 90, URX: 210, URY: 210}}
	for _, c := range []struct{ name, content, gone string }{
		{"shading in a clip", "q 100 100 100 100 re W n /Sh0 sh Q", "sh"},
		{"shading with a box", "/Sh1 sh", "sh"},
		{"shading in two clips", "q 100 0 200 300 re W n 0 100 200 100 re W n /Sh0 sh Q", "sh"},
		{"path", "100 100 100 100 re f", "f"},
		{"straight line", "100 150 m 200 150 l S", "S"},
		{"upright line", "140 100 m 140 200 l S", "S"},
		{"path that clips as well", "q 100 100 100 100 re W f /Im0 Do Q", "f"},
		{"image", "q 100 0 0 100 100 100 cm /Im0 Do Q", "Do"},
		{"image with no area", "q 100 0 0 0 100 150 cm /Im0 Do Q", "Do"},
		// What has no area cannot be cut where it crosses the edge.
		{"image with no area that crosses the edge", "q 300 0 0 0 0 150 cm /Im0 Do Q", "Do"},
		{"path with no area that crosses the edge", "q 300 0 0 0 0 150 cm 0 0 1 1 re f Q", "f"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, p := paintedPage(t, c.content)
			if err := redactPageContent(p, quadsOf(half), false, nil); err != nil {
				t.Fatal(err)
			}
			data, err := p.contentStreams()
			if err != nil {
				t.Fatal(err)
			}
			ops, err := parseContentStream(data)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, op := range ops {
				got = append(got, op.Operator)
				if op.Operator == c.gone {
					t.Errorf("%s is still in the content: %s", c.gone, data)
				}
			}
			if strings.Contains(c.content, "re W f") && !strings.Contains(strings.Join(got, " "), "re W n") {
				t.Errorf("the clipping path went with the paint: %s", data)
			}
		})
	}
}

// Without a clip of its own a shading paints the page, or the form, and goes
// when the regions cover that.
func TestRedactionDropsAShadingOverThePageOrForm(t *testing.T) {
	_, p := paintedPage(t, "/Sh0 sh")
	if err := redactPageContent(p, quadsOf([]Rectangle{{LLX: 0, LLY: 0, URX: 300, URY: 300}}), false, nil); err != nil {
		t.Fatal(err)
	}
	if data, _ := p.contentStreams(); strings.Contains(string(data), "sh") {
		t.Errorf("the page still has its shading: %s", data)
	}

	d, p := paintedPage(t, "/Fm9 Do")
	res := p.pageResources()
	num := d.nextID
	d.nextID++
	d.objects[num] = &pdfObject{Num: num, Value: &pdfStream{Dict: pdfDict{
		"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{100, 100, 200, 200},
		"/Resources": pdfDict{"/Shading": res["/Shading"]},
	}, Data: []byte("/Sh0 sh"), Decoded: true}}
	res["/XObject"].(pdfDict)["/Fm9"] = pdfRef{Num: num}
	if err := redactPageContent(p, quadsOf([]Rectangle{{LLX: 90, LLY: 90, URX: 210, URY: 210}}), false, nil); err != nil {
		t.Fatal(err)
	}
	for _, v := range p.pageResources()["/XObject"].(pdfDict) {
		if st, ok := resolveRef(d.objects, v).(*pdfStream); ok && strings.Contains(string(st.Data), "sh") {
			t.Errorf("the form still has its shading: %s", st.Data)
		}
	}
}

// A straight line has a box with no height or no width. It is dropped only
// where the regions cover it all.
func TestRedactionKeepsALineBetweenTwoRegions(t *testing.T) {
	for _, c := range []struct {
		content string
		regions []Rectangle
	}{
		{"4 w 0 G 100 150 m 200 150 l S", []Rectangle{{LLX: 90, LLY: 90, URX: 130, URY: 210}, {LLX: 170, LLY: 90, URX: 210, URY: 210}}},
		{"4 w 0 G 150 100 m 150 200 l S", []Rectangle{{LLX: 90, LLY: 90, URX: 210, URY: 130}, {LLX: 90, LLY: 170, URX: 210, URY: 210}}},
	} {
		_, p := paintedPage(t, c.content)
		_, out := darkness(t, p, c.regions)
		if err := redactPageContent(p, quadsOf(c.regions), false, nil); err != nil {
			t.Fatal(err)
		}
		if gotIn, gotOut := darkness(t, p, c.regions); gotIn != 0 || gotOut != out || out == 0 {
			t.Errorf("%s: dark pixels inside and outside: %d, %d; want 0, %d", c.content, gotIn, gotOut, out)
		}
	}
}

// Only the regions that something reaches are cut out of it, and nothing is
// cut out of a path that paints nothing.
func TestRedactionCutsOutOnlyWhatIsReached(t *testing.T) {
	regions := []Rectangle{{LLX: 100, LLY: 100, URX: 150, URY: 200}, {LLX: 250, LLY: 250, URX: 290, URY: 290}}
	for content, want := range map[string]int{
		"q 100 0 0 100 100 100 cm /Im0 Do Q": 1,
		"100 100 100 100 re f":               1,
		"q 100 100 100 100 re W n /Sh0 sh Q": 1,
		"/Sh0 sh":                            2,
		"100 100 100 100 re n":               0,
		"q 100 100 100 100 re W n Q":         0,
	} {
		_, p := paintedPage(t, content)
		if err := redactPageContent(p, quadsOf(regions), false, nil); err != nil {
			t.Fatal(err)
		}
		data, err := p.contentStreams()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(string(data), "W*"); got != want {
			t.Errorf("%s: %d regions cut out, want %d: %s", content, got, want, data)
		}
	}
}

// The outline of what was painted under the regions is not left in the
// content: not as the clip a shading was painted through, nor as a part of a
// path that goes on outside.
func TestRedactionLeavesNoOutlineUnderTheRegions(t *testing.T) {
	region := []Rectangle{{LLX: 90, LLY: 90, URX: 160, URY: 210}}
	two := []Rectangle{{LLX: 90, LLY: 90, URX: 160, URY: 210}, {LLX: 190, LLY: 90, URX: 260, URY: 210}}
	const (
		inside  = "101 101 m 141 101 l 121 151 l h "
		outside = "171 101 m 181 101 l 181 151 l 171 151 l h "
		other   = "201 101 m 241 101 l 221 151 l h "
	)
	for _, c := range []struct {
		name, content string
		regions       []Rectangle
		gone, kept    string
	}{
		{"clip of a shading", "q " + inside + "W n /Sh0 sh Q", region, "121", "W n"},
		{"clip that paints", "q " + inside + "W* f /Im0 Do Q", region, "121", "W* n"},
		{"clip partly inside", "q " + inside + outside + "W n /Sh0 sh Q", region, "121", "171 151 l h W n"},
		{"painted clip partly inside", "q " + inside + outside + "W f /Sh0 sh Q", region, "121", "171 151 l h W n"},
		{"path partly inside", inside + outside + "f", region, "121", "171 151 l h f"},
		{"path partly inside, last", outside + inside + "f", region, "121", "171 151 l h f"},
		{"rectangles", "101 101 21 21 re 171 101 9 9 re f", region, "21 21 re", "171 101 9 9 re f"},
		{"line that goes on after the end of a subpath", inside + "181 101 l S", region, "121 151", "181 101 l S"},
		{"each part in a region of its own", "q " + inside + other + "W f Q", two, "21 151", "W n"},
		{"each part in a region of its own, no clip", "q " + inside + other + "f Q", two, "f", "q Q"},
		{"nothing painted", inside + outside + "n", region, "121", "171 151 l h n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, p := paintedPage(t, c.content)
			_, out := darkness(t, p, c.regions)
			if err := redactPageContent(p, quadsOf(c.regions), false, nil); err != nil {
				t.Fatal(err)
			}
			data, err := p.contentStreams()
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(strings.Fields(string(data)), " ")
			if c.gone != "" && strings.Contains(got, c.gone) {
				t.Errorf("%q is still there: %s", c.gone, got)
			}
			if !strings.Contains(got, c.kept) {
				t.Errorf("%q is gone: %s", c.kept, got)
			}
			if gotIn, gotOut := darkness(t, p, c.regions); gotIn != 0 || gotOut != out {
				t.Errorf("dark pixels inside and outside: %d, %d; want 0, %d", gotIn, gotOut, out)
			}
		})
	}
}

// What lies outside the regions is written as it was.
func TestRedactionLeavesOtherPaintAsItIs(t *testing.T) {
	far := []Rectangle{{LLX: 250, LLY: 250, URX: 290, URY: 290}}
	for _, content := range []string{
		"q 100 100 100 100 re W n /Sh0 sh Q",
		"/Sh1 sh",
		"q 100 100 100 100 re W f Q",
		"100 100 m 200 200 l S",
		// A thin line along the edge of a region is the edge of what is kept.
		"250 100 m 250 249.8 l S",
	} {
		_, p := paintedPage(t, content)
		if err := redactPageContent(p, quadsOf(far), false, nil); err != nil {
			t.Fatal(err)
		}
		data, err := p.contentStreams()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(strings.Fields(string(data)), " "); got != content {
			t.Errorf("content %q, want %q", got, content)
		}
	}
}

// A shading nothing paints with any more leaves the file, and one that is
// still drawn stays.
func TestApplyRedactionsDropsTheShadingUnderTheFill(t *testing.T) {
	d, p := paintedPage(t, "q 100 100 50 50 re W n /Sh0 sh Q /Sh1 sh")
	if err := p.Annotations().Add(NewRedactAnnotation(p, Rectangle{LLX: 90, LLY: 90, URX: 160, URY: 160})); err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyRedactions(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	if fileHolds(buf.Bytes(), "SHADING-NULL") {
		t.Error("the redacted shading is in the saved file")
	}
	if !fileHolds(buf.Bytes(), "SHADING-ONE") {
		t.Error("the shading still drawn is gone")
	}
}
