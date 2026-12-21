// SPDX-License-Identifier: MIT

package asposepdf_test

import (
	"image"
	"strings"
	"testing"

	pdf "github.com/aspose-pdf-foss/aspose-pdf-foss-for-go"
)

// removableTableDoc draws a ruled 3x3 table at (100, 600) with a caption just
// above it and a note beside it.
func removableTableDoc(t *testing.T) (*pdf.Document, *pdf.Page) {
	t.Helper()
	doc := pdf.NewDocumentFromFormat(pdf.PageFormatA4)
	p, _ := doc.Page(1)
	tb := pdf.NewTable().SetColumnWidths([]float64{80, 80, 80}).
		SetDefaultCellBorder(pdf.BorderInfo{Sides: pdf.BorderSideAll, Width: 1})
	tb.AddRows([][]string{{"Name", "Qty", "Price"}, {"Apple", "3", "1.20"}, {"Pear", "5", "0.90"}})
	if _, err := p.AddTable(tb, pdf.Rectangle{LLX: 100, LLY: 400, URX: 340, URY: 600}); err != nil {
		t.Fatal(err)
	}
	style := pdf.TextStyle{Font: pdf.FontHelvetica, Size: 10}
	if err := p.AddTextAt("Table 1: fruit", style, 100, 606); err != nil {
		t.Fatal(err)
	}
	if err := p.AddTextAt("Note beside", style, 360, 580); err != nil {
		t.Fatal(err)
	}
	return doc, p
}

func absorb(t *testing.T, p *pdf.Page) *pdf.TableAbsorber {
	t.Helper()
	a := pdf.NewTableAbsorber()
	if err := a.Visit(p); err != nil {
		t.Fatal(err)
	}
	return a
}

// TestTableAbsorberRemove: the table's text and rules go, the text around it
// stays, and the absorber forgets it (pdf-go-6jxp).
func TestTableAbsorberRemove(t *testing.T) {
	_, p := removableTableDoc(t)
	a := absorb(t, p)
	if n := len(a.TableList()); n != 1 {
		t.Fatalf("%d tables, want 1", n)
	}
	if err := a.Remove(a.TableList()[0]); err != nil {
		t.Fatal(err)
	}
	if n := len(a.TableList()); n != 0 {
		t.Errorf("absorber still lists %d tables", n)
	}
	if n := len(absorb(t, p).TableList()); n != 0 {
		t.Errorf("%d tables found after removal", n)
	}
	s, err := p.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"Name", "Apple", "Pear", "1.20"} {
		if strings.Contains(s, gone) {
			t.Errorf("%q still on the page: %q", gone, s)
		}
	}
	for _, kept := range []string{"Table 1: fruit", "Note beside"} {
		if !strings.Contains(s, kept) {
			t.Errorf("%q lost: %q", kept, s)
		}
	}
}

// TestTableAbsorberReplace: the new table takes the old one's top-left
// corner and is found there with its own text.
func TestTableAbsorberReplace(t *testing.T) {
	_, p := removableTableDoc(t)
	a := absorb(t, p)
	old := a.TableList()[0].Rect
	nt := pdf.NewTable().SetColumnWidths([]float64{120, 120}).
		SetDefaultCellBorder(pdf.BorderInfo{Sides: pdf.BorderSideAll, Width: 1})
	nt.AddRows([][]string{{"Key", "Value"}, {"Colour", "Green"}})
	if err := a.Replace(p, a.TableList()[0], nt); err != nil {
		t.Fatal(err)
	}
	ts := absorb(t, p).TableList()
	if len(ts) != 1 {
		t.Fatalf("%d tables, want 1", len(ts))
	}
	r := ts[0].Rect
	if abs(r.LLX-old.LLX) > 0.5 || abs(r.URY-old.URY) > 0.5 {
		t.Errorf("new table at %+v, want its top-left at (%g, %g)", r, old.LLX, old.URY)
	}
	rows := ts[0].RowList()
	if len(rows) != 2 || rows[1].CellList()[1].Text() != "Green" {
		t.Errorf("new table content wrong: %d rows", len(rows))
	}
	s, _ := p.ExtractText()
	if strings.Contains(s, "Apple") || !strings.Contains(s, "Table 1: fruit") {
		t.Errorf("page text %q", s)
	}
}

// TestTableAbsorberRemoveRefusesForeign: a table Visit did not produce is
// refused, and a table cannot be replaced on another page.
func TestTableAbsorberRemoveRefusesForeign(t *testing.T) {
	doc, p := removableTableDoc(t)
	a := absorb(t, p)
	if err := a.Remove(&pdf.AbsorbedTable{}); err == nil {
		t.Error("a table not found by Visit was accepted")
	}
	if err := doc.AddBlankPage(595, 842); err != nil {
		t.Fatal(err)
	}
	p2, _ := doc.Page(2)
	nt := pdf.NewTable().SetColumnWidths([]float64{50})
	nt.AddRow().AddCell("x")
	if err := a.Replace(p2, a.TableList()[0], nt); err == nil {
		t.Error("a table was replaced on another page")
	}
}

// TestTableAbsorberRemoveTakesItsBorderOnly: the table goes with the whole
// width of its border, and what lies past the border stays, however thin or
// broad the border is (GitHub issue #38 point 8: a fixed margin of 1.5 pt
// took what touched a thin border, and left the edge of a broad one).
func TestTableAbsorberRemoveTakesItsBorderOnly(t *testing.T) {
	black := pdf.Color{A: 1}
	for _, c := range []struct {
		width float64
		// How far past the table's edges the border is to be gone, and how
		// far under it a mark is to stay (0: no mark).
		gone, kept float64
		filled     bool // rules drawn as thin filled rectangles
	}{
		{width: 1, gone: 0.4, kept: 1.35},
		{width: 4, gone: 1.85},
		{width: 2, gone: 0.85, kept: 1.85, filled: true},
	} {
		doc := pdf.NewDocumentFromFormat(pdf.PageFormatA4)
		p, _ := doc.Page(1)
		if c.filled {
			filledRuleTable(t, p, c.width)
		} else {
			tb := pdf.NewTable().SetColumnWidths([]float64{80, 80, 80}).
				SetDefaultCellBorder(pdf.BorderInfo{Sides: pdf.BorderSideAll, Width: c.width})
			tb.AddRows([][]string{{"Name", "Qty", "Price"}, {"Apple", "3", "1.20"}})
			if _, err := p.AddTable(tb, pdf.Rectangle{LLX: 100, LLY: 400, URX: 340, URY: 600}); err != nil {
				t.Fatal(err)
			}
		}
		a := absorb(t, p)
		if len(a.TableList()) != 1 {
			t.Fatalf("width %v: %d tables, want 1", c.width, len(a.TableList()))
		}
		r := a.TableList()[0].Rect
		midX, midY := (r.LLX+r.URX)/2+10, (r.LLY+r.URY)/2
		spots := []pdf.Point{ // the outer half of the border, on each side
			{X: midX, Y: r.LLY - c.gone}, {X: midX, Y: r.URY + c.gone},
			{X: r.LLX - c.gone, Y: midY}, {X: r.URX + c.gone, Y: midY},
		}
		mark := pdf.Point{X: midX, Y: r.LLY - c.kept}
		if c.kept != 0 {
			// A mark under the border, a little apart from it.
			if err := p.DrawRectangle(pdf.Rectangle{LLX: midX - 10, LLY: r.LLY - 20, URX: midX + 10, URY: r.LLY - c.width/2 - 0.7},
				pdf.ShapeStyle{FillColor: &black}); err != nil {
				t.Fatal(err)
			}
		}
		// 4 pixels to the point: the red of the pixel over pt.
		at := func(img image.Image, pt pdf.Point) uint32 {
			h := float64(img.Bounds().Dy()) / 4
			r, _, _, _ := img.At(int(4*pt.X), int(4*(h-pt.Y))).RGBA()
			return r >> 8
		}
		before, err := p.RenderImage(pdf.RenderOptions{DPI: 288})
		if err != nil {
			t.Fatal(err)
		}
		for _, pt := range append(spots, mark) {
			if v := at(before, pt); (pt != mark || c.kept != 0) && v > 100 {
				t.Fatalf("width %v: nothing is drawn at %v (%d)", c.width, pt, v)
			}
		}
		if a = absorb(t, p); len(a.TableList()) != 1 {
			t.Fatalf("width %v: %d tables with the mark, want 1", c.width, len(a.TableList()))
		}
		if err := a.Remove(a.TableList()[0]); err != nil {
			t.Fatal(err)
		}
		after, err := p.RenderImage(pdf.RenderOptions{DPI: 288})
		if err != nil {
			t.Fatal(err)
		}
		for _, pt := range spots {
			if v := at(after, pt); v < 200 {
				t.Errorf("width %v: the border is left at %v (%d)", c.width, pt, v)
			}
		}
		if v := at(after, mark); c.kept != 0 && v > 100 {
			t.Errorf("width %v: the mark under the border is cut at %v (%d)", c.width, mark, v)
		}
	}
}

// filledRuleTable draws a 3x2 table at (100, 540)-(340, 600) whose rules are
// filled rectangles width thick, centred on the grid lines.
func filledRuleTable(t *testing.T, p *pdf.Page, width float64) {
	t.Helper()
	black := pdf.Color{A: 1}
	fill := func(r pdf.Rectangle) {
		if err := p.DrawRectangle(r, pdf.ShapeStyle{FillColor: &black}); err != nil {
			t.Fatal(err)
		}
	}
	h := width / 2
	for _, y := range []float64{540, 570, 600} {
		fill(pdf.Rectangle{LLX: 100 - h, LLY: y - h, URX: 340 + h, URY: y + h})
	}
	for _, x := range []float64{100, 180, 260, 340} {
		fill(pdf.Rectangle{LLX: x - h, LLY: 540 - h, URX: x + h, URY: 600 + h})
	}
	style := pdf.TextStyle{Font: pdf.FontHelvetica, Size: 10}
	for i, s := range []string{"Name", "Qty", "Price", "Apple", "3", "1.20"} {
		if err := p.AddTextAt(s, style, 105+float64(i%3)*80, 580-float64(i/3)*30); err != nil {
			t.Fatal(err)
		}
	}
}
