// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"image"
	"math"
	"regexp"
	"strings"
	"testing"
)

// sealForm is a form of 100 by 50 with a red bar over its left half and a blue
// one over its lower half: they overlap in the lower left quarter.
func sealForm(t *testing.T, d *Document) *XForm {
	t.Helper()
	form := d.CreateForm(100, 50)
	for _, bar := range []struct {
		rect Rectangle
		col  Color
	}{{Rectangle{0, 0, 50, 50}, Color{R: 1, A: 1}}, {Rectangle{0, 0, 100, 25}, Color{B: 1, A: 1}}} {
		mustT(t, form.Canvas().DrawRectangle(bar.rect, ShapeStyle{FillColor: &bar.col}))
	}
	return form
}

func formStampOf(t *testing.T, form *XForm, set func(s *FormStamp)) *FormStamp {
	t.Helper()
	s, err := NewFormStamp(form)
	mustT(t, err)
	if set != nil {
		set(s)
	}
	return s
}

func renderedPage(t *testing.T, d *Document, n int) image.Image {
	t.Helper()
	img, err := pageOf(t, reopened(t, saved(t, d)), n).RenderImage(RenderOptions{DPI: 72})
	mustT(t, err)
	return img
}

// checkPixel compares the pixel at (x, y) of a page 200 high, in points from
// its lower left corner.
func checkPixel(t *testing.T, img image.Image, x, y int, want [3]float64) {
	t.Helper()
	r, g, b, _ := img.At(x, 199-y).RGBA()
	for i, v := range []uint32{r >> 8, g >> 8, b >> 8} {
		if math.Abs(float64(v)-want[i]) > 2 {
			t.Errorf("(%d, %d) is %d %d %d, want %v", x, y, r>>8, g>>8, b>>8, want)
			return
		}
	}
}

var (
	noInk   = [3]float64{255, 255, 255}
	barRed  = [3]float64{255, 0, 0}
	barBlue = [3]float64{0, 0, 255}
)

// A form is scaled to fit, aligned, and turned about the centre of Rect
// (GitHub issue #37 point 1).
func TestFormStampPlacement(t *testing.T) {
	box := Rectangle{LLX: 50, LLY: 50, URX: 150, URY: 150}
	for _, c := range []struct {
		name string
		set  func(s *FormStamp)
		want map[[2]int][3]float64
	}{
		{"zero Rect, the whole page", nil, map[[2]int][3]float64{{50, 190}: barRed, {50, 110}: barBlue, {150, 110}: barBlue, {150, 190}: noInk, {50, 90}: noInk}},
		{"top left", func(s *FormStamp) { s.Rect = box }, map[[2]int][3]float64{{60, 140}: barRed, {60, 110}: barBlue, {140, 110}: barBlue, {140, 140}: noInk, {60, 90}: noInk, {40, 110}: noInk}},
		{"middle", func(s *FormStamp) { s.Rect, s.VAlign = box, VAlignMiddle }, map[[2]int][3]float64{{60, 120}: barRed, {60, 80}: barBlue, {60, 140}: noInk, {60, 60}: noInk}},
		{"right of a wide Rect", func(s *FormStamp) { s.Rect, s.HAlign = Rectangle{LLX: 0, LLY: 50, URX: 200, URY: 100}, HAlignRight },
			map[[2]int][3]float64{{110, 90}: barRed, {190, 60}: barBlue, {90, 60}: noInk}},
		{"turned by 90", func(s *FormStamp) { s.Rect, s.VAlign, s.RotateAngle = box, VAlignMiddle, 90 },
			map[[2]int][3]float64{{80, 60}: barRed, {120, 60}: barBlue, {120, 140}: barBlue, {80, 140}: noInk, {60, 100}: noInk}},
		{"turned by 180", func(s *FormStamp) { s.Rect, s.VAlign, s.RotateAngle = box, VAlignMiddle, 180 },
			map[[2]int][3]float64{{140, 80}: barRed, {140, 120}: barBlue, {60, 120}: barBlue, {60, 80}: noInk}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := NewDocument(200, 200)
			mustT(t, pageOf(t, d, 1).AddStamp(formStampOf(t, sealForm(t, d), c.set)))
			img := renderedPage(t, d, 1)
			for at, want := range c.want {
				checkPixel(t, img, at[0], at[1], want)
			}
		})
	}
}

// The opacity is that of the stamp, not of each of its parts: where they
// overlap the lower one does not show through. A page as a stamp is the same.
func TestStampOpacityIsOfTheWhole(t *testing.T) {
	half := func(b *stampBase) { b.Opacity = 0.5 }
	stamps := map[string]func(d *Document) Stamp{
		"form": func(d *Document) Stamp {
			return formStampOf(t, sealForm(t, d), func(s *FormStamp) { half(&s.stampBase) })
		},
		"page": func(*Document) Stamp {
			src := NewDocument(100, 50)
			p := pageOf(t, src, 1)
			mustT(t, p.DrawRectangle(Rectangle{0, 0, 50, 50}, ShapeStyle{FillColor: &Color{R: 1, A: 1}}))
			mustT(t, p.DrawRectangle(Rectangle{0, 0, 100, 25}, ShapeStyle{FillColor: &Color{B: 1, A: 1}}))
			s, err := NewPdfPageStamp(src, 1)
			mustT(t, err)
			half(&s.stampBase)
			return s
		},
		"turned page": func(*Document) Stamp {
			src := NewDocument(50, 100)
			p := pageOf(t, src, 1)
			mustT(t, src.SetRotation(Rotate90))
			// On the page as it is shown: left half red, lower half blue.
			mustT(t, p.DrawRectangle(Rectangle{0, 0, 50, 50}, ShapeStyle{FillColor: &Color{R: 1, A: 1}}))
			mustT(t, p.DrawRectangle(Rectangle{25, 0, 50, 100}, ShapeStyle{FillColor: &Color{B: 1, A: 1}}))
			s, err := NewPdfPageStamp(src, 1)
			mustT(t, err)
			half(&s.stampBase)
			return s
		},
	}
	for name, make := range stamps {
		t.Run(name, func(t *testing.T) {
			d := NewDocument(200, 200)
			mustT(t, pageOf(t, d, 1).AddStamp(make(d)))
			img := renderedPage(t, d, 1)
			checkPixel(t, img, 50, 190, [3]float64{255, 127.5, 127.5})
			checkPixel(t, img, 50, 110, [3]float64{127.5, 127.5, 255})
			checkPixel(t, img, 150, 110, [3]float64{127.5, 127.5, 255})
			checkPixel(t, img, 150, 190, noInk)
		})
	}
}

// The form is one object however often it is stamped and placed, and so is the
// group a translucent stamp needs; a form that is a group needs none.
func TestFormStampIsOneObject(t *testing.T) {
	d := NewDocument(200, 200)
	mustT(t, d.AddBlankPage(200, 200))
	mustT(t, d.AddBlankPage(200, 200))
	form := sealForm(t, d)
	mustT(t, pageOf(t, d, 1).AddForm(form, Rectangle{0, 0, 100, 50}))
	count := func() (forms, groups int) {
		for _, obj := range d.objects {
			if st, ok := obj.Value.(*pdfStream); ok && dictGetName(st.Dict, "/Subtype") == "/Form" {
				forms++
				if _, ok := transparencyGroup(d.objects, st); ok {
					groups++
				}
			}
		}
		return
	}
	check := func(forms, groups int) {
		t.Helper()
		if f, g := count(); f != forms || g != groups {
			t.Errorf("%d forms, %d of them groups; want %d and %d", f, g, forms, groups)
		}
	}
	mustT(t, d.AddStamp(formStampOf(t, form, nil)))
	check(1, 0)
	for _, op := range []float64{0.5, 0.3} {
		mustT(t, d.AddStamp(formStampOf(t, form, func(s *FormStamp) { s.Opacity = op })))
	}
	check(2, 1)
	// With the pages that had the group gone, it is made again.
	mustT(t, d.DeletePages(2, 3))
	clear(d.pages[0].Value.(pdfDict)["/Resources"].(pdfDict)["/ExtGState"].(pdfDict))
	group := d.formGroups[form.formID]
	delete(d.objects, group)
	mustT(t, pageOf(t, d, 1).AddStamp(formStampOf(t, form, func(s *FormStamp) { s.Opacity = 0.5 })))
	if id := d.formGroups[form.formID]; id == group || d.objects[id] == nil {
		t.Errorf("the group is object %d, which the document has: %v", id, d.objects[id] != nil)
	}

	d = NewDocument(200, 200)
	form = sealForm(t, d)
	id, err := form.ensureBuilt()
	mustT(t, err)
	d.objects[id].Value.(*pdfStream).Dict["/Group"] = pdfDict{"/S": pdfName("/Transparency"), "/I": true}
	mustT(t, d.AddStamp(formStampOf(t, form, func(s *FormStamp) { s.Opacity = 0.5 })))
	check(1, 1)
}

// Behind the content, and from each place a form comes.
func TestFormStampOfAnyForm(t *testing.T) {
	d := NewDocument(200, 200)
	p := pageOf(t, d, 1)
	mustT(t, p.DrawRectangle(Rectangle{0, 0, 60, 200}, ShapeStyle{FillColor: &Color{G: 1, A: 1}}))
	form := sealForm(t, d)
	mustT(t, p.AddStamp(formStampOf(t, form, func(s *FormStamp) { s.Background = true })))
	img := renderedPage(t, d, 1)
	checkPixel(t, img, 50, 110, [3]float64{0, 255, 0})
	checkPixel(t, img, 150, 110, barBlue)

	// Read from a file, with a /Matrix that turns it and moves it away.
	st := d.objects[form.formID].Value.(*pdfStream)
	st.Dict["/Matrix"] = pdfArray{0, 1, -1, 0, 500, 500}
	back := reopened(t, saved(t, d))
	mustT(t, back.AddBlankPage(200, 200))
	forms := pageOf(t, back, 1).Forms()
	if len(forms) != 1 {
		t.Fatalf("%d forms on the page, want 1", len(forms))
	}
	for _, op := range []float64{1, 0.5} {
		mustT(t, pageOf(t, back, 2).AddStamp(formStampOf(t, forms[0], func(s *FormStamp) {
			s.Rect = Rectangle{LLX: 50, LLY: 0, URX: 150, URY: 200} // 50 by 100, turned left
			s.Opacity = op
		})))
	}
	img = renderedPage(t, back, 2)
	checkPixel(t, img, 60, 50, barRed) // the upper left corner is now the lower left
	checkPixel(t, img, 140, 50, barBlue)
	checkPixel(t, img, 140, 150, barBlue)
	checkPixel(t, img, 60, 150, noInk)

	src := NewDocument(100, 50)
	mustT(t, pageOf(t, src, 1).DrawRectangle(Rectangle{0, 0, 100, 50}, ShapeStyle{FillColor: &Color{R: 1, A: 1}}))
	to := NewDocument(200, 200)
	page, err := to.ImportPage(src, 1)
	mustT(t, err)
	mustT(t, to.AddStamp(formStampOf(t, page, nil)))
	checkPixel(t, renderedPage(t, to, 1), 100, 150, barRed)
}

func TestFormStampErrors(t *testing.T) {
	d, other := NewDocument(200, 200), NewDocument(200, 200)
	if s := formStampOf(t, sealForm(t, NewDocument(200, 200)), nil); s.Opacity != 1 {
		t.Errorf("a new stamp has opacity %v", s.Opacity)
	}
	if _, err := NewFormStamp(nil); err == nil {
		t.Error("a nil form is taken")
	}
	for _, size := range [][2]float64{{0, 10}, {10, 0}, {-1, 10}, {math.NaN(), 10}, {10, math.Inf(1)}} {
		if _, err := NewFormStamp(d.CreateForm(size[0], size[1])); err == nil {
			t.Errorf("a form of %v is taken", size)
		}
	}
	form := sealForm(t, d)
	for name, c := range map[string]struct {
		on   *Page
		s    *FormStamp
		want string
	}{
		"of another document": {pageOf(t, other, 1), formStampOf(t, form, nil), "different document"},
		"with no form":        {pageOf(t, d, 1), &FormStamp{}, "NewFormStamp"},
		"with an empty Rect":  {pageOf(t, d, 1), formStampOf(t, form, func(s *FormStamp) { s.Rect = Rectangle{10, 10, 10, 20} }), "invalid rectangle"},
		"on its own canvas":   {form.Canvas(), formStampOf(t, form, nil), "froz"},
	} {
		n := len(c.on.pageDict())
		err := c.on.AddStamp(c.s)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one about %q", name, err, c.want)
		}
		if xobjs := c.on.pageResources()["/XObject"]; xobjs != nil || len(c.on.pageDict()) != n {
			t.Errorf("%s: the page was changed", name)
		}
	}
}

// The example of the issue.
func TestFormStampOfTheIssue(t *testing.T) {
	d := NewDocumentFromFormat(PageFormatA4)
	form := d.CreateForm(220, 90)
	mustT(t, d.AddStamp(formStampOf(t, form, func(s *FormStamp) {
		s.Rect = Rectangle{LLX: 187, LLY: 376, URX: 407, URY: 466}
		s.HAlign, s.VAlign = HAlignCenter, VAlignMiddle
		s.RotateAngle, s.Opacity = 45, 0.3
	})))
	content, err := pageOf(t, d, 1).contentStreams()
	mustT(t, err)
	got := regexp.MustCompile(`(\S+) (\S+) (\S+) (\S+) (\S+) (\S+) cm`).FindSubmatch(content)
	if got == nil {
		t.Fatalf("no cm in %q", content)
	}
	for i, want := range []float64{0.707107, 0.707107, -0.707107, 0.707107, 251.038059, 311.398449} {
		var v float64
		_, _ = fmt.Sscan(string(got[i+1]), &v)
		if math.Abs(v-want) > 1e-3 {
			t.Errorf("cm %s, want number %d to be %v", got[0], i+1, want)
		}
	}
}

// A form whose /Matrix leaves no box to scale from is refused, by
// NewFormStamp and, when the /Matrix changed after it, by AddStamp, and the
// page is left as it was (GitHub issue #38 point 1: the placement was written
// with +Inf and NaN).
func TestFormStampOfADegenerateMatrix(t *testing.T) {
	for name, m := range map[string]pdfArray{
		"of zeros":          {0, 0, 0, 0, 0, 0},
		"flat":              {1, 0, 0, 0, 0, 0},
		"vanishingly small": {1e-320, 0, 0, 1e-320, 0, 0},
		"overflowing":       {1e308, 0, 0, 1e308, 0, 0},
		"not a number":      {math.NaN(), 0, 0, 1, 0, 0},
	} {
		d := NewDocument(200, 200)
		form := sealForm(t, d)
		before := formStampOf(t, form, nil)
		id, err := form.ensureBuilt()
		mustT(t, err)
		d.objects[id].Value.(*pdfStream).Dict["/Matrix"] = m
		if _, err := NewFormStamp(form); err == nil {
			t.Errorf("%s: NewFormStamp takes the form", name)
		}
		p := pageOf(t, d, 1)
		n := len(p.pageDict())
		content, _ := p.contentStreams()
		if err := p.AddStamp(before); err == nil {
			t.Errorf("%s: AddStamp draws the form", name)
		}
		after, _ := p.contentStreams()
		if len(p.pageDict()) != n || string(after) != string(content) || p.pageResources()["/XObject"] != nil {
			t.Errorf("%s: the page was changed: %q", name, after)
		}
	}
	// A box small enough that fitting it to a large rectangle overflows.
	d := NewDocument(200, 200)
	form := sealForm(t, d)
	id, err := form.ensureBuilt()
	mustT(t, err)
	d.objects[id].Value.(*pdfStream).Dict["/Matrix"] = pdfArray{1e-305, 0, 0, 1e-305, 0, 0}
	s := formStampOf(t, form, func(s *FormStamp) { s.Rect = Rectangle{URX: 1e10, URY: 1e10} })
	if err := pageOf(t, d, 1).AddStamp(s); err == nil || !strings.Contains(err.Error(), "finite") {
		t.Errorf("a placement that overflows: error %v", err)
	}
	if xobjs := pageOf(t, d, 1).pageResources()["/XObject"]; xobjs != nil {
		t.Error("a placement that overflows: the page was changed")
	}

	// A /Matrix that turns the form, scales it or moves it is fine.
	d = NewDocument(200, 200)
	form = sealForm(t, d)
	id, err = form.ensureBuilt()
	mustT(t, err)
	d.objects[id].Value.(*pdfStream).Dict["/Matrix"] = pdfArray{0, 1e-3, -1e-3, 0, 1e6, -1e6}
	mustT(t, pageOf(t, d, 1).AddStamp(formStampOf(t, form, nil)))
	content, err := pageOf(t, d, 1).contentStreams()
	mustT(t, err)
	if strings.Contains(string(content), "Inf") || strings.Contains(string(content), "NaN") {
		t.Errorf("content %q", content)
	}
}
