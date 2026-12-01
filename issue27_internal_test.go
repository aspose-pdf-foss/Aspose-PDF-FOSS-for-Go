// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"strings"
	"testing"
)

// withoutLayoutTables renames GSUB, GPOS and kern in a font's table
// directory, so its text takes the unshaped path.
func withoutLayoutTables(font []byte) []byte {
	out := append([]byte(nil), font...)
	for i := 0; i < int(binary.BigEndian.Uint16(out[4:6])); i++ {
		rec := out[12+16*i : 16+16*i]
		switch string(rec) {
		case "GSUB", "GPOS", "kern":
			rec[0] = 'x'
		}
	}
	return out
}

// GitHub issue #27 point 1: /W rounded each advance to whole thousandths of
// an em, so a line of a 2048-unit font was drawn wider than MeasureText and
// ran past a right-aligned anchor.
func TestIssue27DrawnWidthEqualsMeasured(t *testing.T) {
	font, err := os.ReadFile("testdata/DejaVuSans.ttf")
	if err != nil {
		t.Skip(err)
	}
	for _, c := range []struct {
		name string
		font []byte
	}{{"unshaped", withoutLayoutTables(font)}, {"shaped", font}} {
		t.Run(c.name, func(t *testing.T) {
			d := NewDocument(595, 842)
			f, err := d.LoadFontFromStream(bytes.NewReader(c.font))
			if err != nil {
				t.Fatal(err)
			}
			st := TextStyle{Font: f, Size: 10, HAlign: HAlignRight}
			text := strings.Repeat("i", 100)
			w, err := MeasureText(text, st)
			if err != nil {
				t.Fatal(err)
			}
			if err := mustPage(t, d).AddTextAt(text, st, 400, 700); err != nil {
				t.Fatal(err)
			}
			lines, err := mustPage(t, reopenDoc(t, d)).ExtractTextWithLayout()
			if err != nil || len(lines) == 0 {
				t.Fatalf("lines %v, %v", lines, err)
			}
			fr := lines[0].Fragments
			first, last := fr[0], fr[len(fr)-1]
			if end := last.X + last.Width; math.Abs(end-400) > 0.001 || math.Abs(end-first.X-w) > 0.001 {
				t.Errorf("drawn %.4f .. %.4f (%.4f wide), measured %.4f ending at 400", first.X, end, end-first.X, w)
			}
		})
	}
}

// GitHub issue #27 point 2: 5e-7 passed the font size check but is written
// as 0, as the float64 nearest to it lies under the half unit.
func TestIssue27TinyFontSizeRefused(t *testing.T) {
	for _, size := range []float64{4.9999e-7, 5e-7} {
		d := NewDocument(595, 842)
		if err := mustPage(t, d).AddTextAt("Hello", TextStyle{Size: size}, 50, 700); err == nil {
			t.Errorf("size %g accepted; it is written as 0", size)
		}
	}
	d := NewDocument(595, 842)
	if err := mustPage(t, d).AddTextAt("Hello", TextStyle{Size: 5.0000000001e-7}, 50, 700); err != nil {
		t.Errorf("size written as 0.000001 refused: %v", err)
	}
}

// GitHub issue #27 point 3: the shape and form calls wrote NaN and Inf into
// the content stream.
func TestIssue27NonFiniteGeometryRefused(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	red := &Color{R: 1, A: 1}
	fill := ShapeStyle{FillColor: red}
	line := LineStyle{Width: 1}
	d := NewDocument(595, 842)
	p := mustPage(t, d)
	before, err := p.contentStreams()
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"DrawRectangle":     func() error { return p.DrawRectangle(Rectangle{LLX: nan, URX: 10, URY: 10}, fill) },
		"DrawRectangle Inf": func() error { return p.DrawRectangle(Rectangle{URX: inf, URY: 10}, fill) },
		"DrawLine":          func() error { return p.DrawLine(Point{}, Point{X: nan, Y: 10}, line) },
		"DrawLine width":    func() error { return p.DrawLine(Point{}, Point{X: 1, Y: 10}, LineStyle{Width: inf}) },
		"DrawLine dash": func() error {
			return p.DrawLine(Point{}, Point{X: 1}, LineStyle{Width: 1, DashPattern: []float64{nan}})
		},
		"DrawPolyline":         func() error { return p.DrawPolyline([]Point{{}, {X: inf}}, line) },
		"DrawPolygon":          func() error { return p.DrawPolygon([]Point{{}, {X: 1}, {Y: nan}}, fill) },
		"DrawCircle":           func() error { return p.DrawCircle(Point{X: nan}, 5, fill) },
		"DrawEllipse":          func() error { return p.DrawEllipse(Point{}, inf, 5, fill) },
		"DrawRoundedRectangle": func() error { return p.DrawRoundedRectangle(Rectangle{URX: 10, URY: 10}, nan, fill) },
		"DrawPath":             func() error { return p.DrawPath(NewPath().MoveTo(0, 0).LineTo(nan, 1), fill) },
		"gradient": func() error {
			return p.DrawRectangle(Rectangle{URX: 10, URY: 10}, ShapeStyle{FillGradient: NewLinearGradient(0, 0, nan, 0)})
		},
		"AddForm":            func() error { return p.AddForm(d.CreateForm(10, 10), Rectangle{LLX: nan, URX: 10, URY: 10}) },
		"AddForm empty form": func() error { return p.AddForm(d.CreateForm(0, 10), Rectangle{URX: 10, URY: 10}) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	after, err := p.contentStreams()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("refused calls wrote content: %q", after[len(before):])
	}
}

// GitHub issue #27, follow-up: AppendText with a background and a
// non-finite position drew the background before refusing.
func TestIssue27AppendTextNonFiniteWritesNothing(t *testing.T) {
	d := NewDocument(595, 842)
	p := mustPage(t, d)
	before, err := p.contentStreams()
	if err != nil {
		t.Fatal(err)
	}
	f := NewTextFragment("Hi")
	f.TextState.FontSize = 12
	f.TextState.BackgroundColor = &Color{R: 1, A: 1}
	f.Position = Position{XIndent: math.NaN(), YIndent: 100}
	if err := NewTextBuilder(p).AppendText(f); err == nil {
		t.Fatal("accepted")
	}
	after, err := p.contentStreams()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("refused call wrote content: %q", after[len(before):])
	}
}
