// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"math"
	"regexp"
	"testing"
)

// alphasOf returns the /CA and /ca each gs operator of page 1 selects, in
// order, as "CA/ca".
func alphasOf(t *testing.T, d *Document) []string {
	t.Helper()
	p := pageOf(t, d, 1)
	content, err := p.contentStreams()
	mustT(t, err)
	states, _ := resolveRefToDict(d.objects, p.pageResources()["/ExtGState"])
	var out []string
	for _, m := range regexp.MustCompile(`(/\S+) gs`).FindAllSubmatch(content, -1) {
		gs, ok := resolveRefToDict(d.objects, states[string(m[1])])
		if !ok {
			t.Fatalf("no graphics state %s", m[1])
		}
		out = append(out, fmt.Sprintf("%v/%v", gs["/CA"], gs["/ca"]))
	}
	return out
}

// A line is as opaque as its colour says and a fill as its own, whichever is
// the smaller, and what is not painted counts for nothing (GitHub issue #37
// point 4).
func TestShapeLineAndFillAlpha(t *testing.T) {
	col := func(a float64) *Color { return &Color{R: 1, A: a} }
	shapes := map[string]func(p *Page, s ShapeStyle) error{
		"rectangle": func(p *Page, s ShapeStyle) error { return p.DrawRectangle(Rectangle{50, 50, 150, 150}, s) },
		"rounded":   func(p *Page, s ShapeStyle) error { return p.DrawRoundedRectangle(Rectangle{50, 50, 150, 150}, 10, s) },
		"circle":    func(p *Page, s ShapeStyle) error { return p.DrawCircle(Point{100, 100}, 50, s) },
		"ellipse":   func(p *Page, s ShapeStyle) error { return p.DrawEllipse(Point{100, 100}, 50, 40, s) },
		"polygon":   func(p *Page, s ShapeStyle) error { return p.DrawPolygon([]Point{{50, 50}, {150, 50}, {100, 150}}, s) },
		"path": func(p *Page, s ShapeStyle) error {
			return p.DrawPath(NewPath().MoveTo(50, 50).LineTo(150, 50).LineTo(100, 150).Close(), s)
		},
	}
	gradient := LinearGradient{X1: 50, X2: 150, Stops: []GradientStop{{Offset: 0, Color: Color{R: 1, A: 1}}, {Offset: 1, Color: Color{B: 1, A: 1}}}}
	cases := []struct {
		name  string
		style ShapeStyle
		want  string
	}{
		{"line .75, fill .5", ShapeStyle{LineStyle: LineStyle{Color: col(.75), Width: 6}, FillColor: col(.5)}, "[0.75/0.5]"},
		{"line .25, fill .5", ShapeStyle{LineStyle: LineStyle{Color: col(.25), Width: 6}, FillColor: col(.5)}, "[0.25/0.5]"},
		{"opaque line, fill .3", ShapeStyle{LineStyle: LineStyle{Color: col(1), Width: 6}, FillColor: col(.3)}, "[1/0.3]"},
		{"line of no colour, fill .3", ShapeStyle{LineStyle: LineStyle{Width: 6}, FillColor: col(.3)}, "[1/0.3]"},
		{"line .3, opaque fill", ShapeStyle{LineStyle: LineStyle{Color: col(.3), Width: 6}, FillColor: col(1)}, "[0.3/1]"},
		{"line .3, gradient", ShapeStyle{LineStyle: LineStyle{Color: col(.3), Width: 6}, FillGradient: gradient}, "[0.3/1]"},
		{"line .75, gradient .5", ShapeStyle{LineStyle: LineStyle{Color: col(.75), Width: 6}, FillColor: col(.5), FillGradient: gradient}, "[0.75/0.5]"},
		{"no line, fill .5", ShapeStyle{LineStyle: LineStyle{Color: col(.2)}, FillColor: col(.5)}, "[0.5/0.5]"},
		{"no line, opaque fill", ShapeStyle{LineStyle: LineStyle{Color: col(.2)}, FillColor: col(1)}, "[]"},
		{"line .4, no fill", ShapeStyle{LineStyle: LineStyle{Color: col(.4), Width: 6}}, "[0.4/0.4]"},
		{"line .3, fill .5", ShapeStyle{LineStyle: LineStyle{Color: col(.3), Width: 6}, FillColor: col(.5)}, "[0.3/0.5]"},
		{"line 1.5, fill .3", ShapeStyle{LineStyle: LineStyle{Color: col(1.5), Width: 6}, FillColor: col(.3)}, "[1/0.3]"},
		{"line 1.5, fill 2", ShapeStyle{LineStyle: LineStyle{Color: col(1.5), Width: 6}, FillColor: col(2)}, "[]"},
		{"both opaque", ShapeStyle{LineStyle: LineStyle{Color: col(1), Width: 6}, FillColor: col(1)}, "[]"},
	}
	for shape, draw := range shapes {
		for _, c := range cases {
			d := NewDocument(200, 200)
			mustT(t, draw(pageOf(t, d, 1), c.style))
			if got := fmt.Sprint(alphasOf(t, d)); got != c.want {
				t.Errorf("%s, %s: %s, want %s", shape, c.name, got, c.want)
			}
		}
	}
	// Each pair is one graphics state, however often it is drawn with.
	d := NewDocument(200, 200)
	for range 3 {
		for _, c := range cases {
			mustT(t, shapes["rectangle"](pageOf(t, d, 1), c.style))
		}
	}
	states, _ := resolveRefToDict(d.objects, pageOf(t, d, 1).pageResources()["/ExtGState"])
	if len(states) != 7 {
		t.Errorf("%d graphics states, want the 7 there are to tell apart", len(states))
	}
}

// What is drawn shows it: a blue line of 3/4 over a white page beside a red
// fill of 1/2.
func TestShapeLineAndFillAlphaAreDrawn(t *testing.T) {
	d := NewDocument(200, 200)
	mustT(t, pageOf(t, d, 1).DrawRectangle(Rectangle{50, 50, 150, 150},
		ShapeStyle{LineStyle: LineStyle{Color: &Color{B: 1, A: .75}, Width: 20}, FillColor: &Color{R: 1, A: .5}}))
	img, err := pageOf(t, reopened(t, saved(t, d)), 1).RenderImage(RenderOptions{DPI: 72})
	mustT(t, err)
	near := func(x, y int, want [3]float64) {
		t.Helper()
		r, g, b, _ := img.At(x, y).RGBA()
		for i, v := range []uint32{r >> 8, g >> 8, b >> 8} {
			if math.Abs(float64(v)-want[i]) > 2 {
				t.Errorf("(%d, %d) is %d %d %d, want %v", x, y, r>>8, g>>8, b>>8, want)
				return
			}
		}
	}
	near(100, 100, [3]float64{255, 127.5, 127.5})
	near(45, 100, [3]float64{64, 64, 255})
}

// The outline of text has the opacity of its own colour, or of the text's
// when it has none.
func TestTextOutlineAlpha(t *testing.T) {
	col := func(a float64) *Color { return &Color{R: 1, A: a} }
	for _, c := range []struct {
		name  string
		style TextStyle
		want  string
	}{
		{"opaque, outline .3", TextStyle{Color: col(1), StrokeColor: col(.3), RenderMode: RenderingFillStroke}, "[0.3/1]"},
		{"no colour, outline .3", TextStyle{StrokeColor: col(.3), RenderMode: RenderingFillStroke}, "[0.3/1]"},
		{".5, opaque outline", TextStyle{Color: col(.5), StrokeColor: col(1), RenderMode: RenderingFillStroke}, "[1/0.5]"},
		{".5, outline of no colour", TextStyle{Color: col(.5), RenderMode: RenderingFillStroke}, "[0.5/0.5]"},
		{"outline alone, .3", TextStyle{Color: col(1), StrokeColor: col(.3), RenderMode: RenderingStroke}, "[0.3/1]"},
		{"outline alone, of no colour", TextStyle{Color: col(.5), RenderMode: RenderingStroke}, "[0.5/0.5]"},
		{"fill alone", TextStyle{Color: col(.5), StrokeColor: col(.3)}, "[0.5/0.5]"},
		{"fill alone, opaque", TextStyle{Color: col(1), StrokeColor: col(.3)}, "[]"},
		{"invisible", TextStyle{Color: col(1), StrokeColor: col(.3), RenderMode: RenderingFillStroke, Invisible: true}, "[]"},
		{"opaque", TextStyle{Color: col(1), StrokeColor: col(1), RenderMode: RenderingFillStroke}, "[]"},
	} {
		d := NewDocument(200, 200)
		c.style.Size = 40
		mustT(t, pageOf(t, d, 1).AddTextAt("x", c.style, 50, 50))
		if got := fmt.Sprint(alphasOf(t, d)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
