// SPDX-License-Identifier: MIT

package asposepdf_test

import (
	"strings"
	"testing"

	asposepdf "github.com/aspose-pdf-foss/aspose-pdf-foss-for-go"
)

// A form, a pattern cell or a glyph drawn but not yet placed is named by no
// page, so RemoveUnusedObjects (and Optimize, which calls it) removes what was
// drawn. Placing it afterwards failed with "unexpected /Contents type
// asposepdf.pdfRef" after one drawing call, and after several succeeded with
// an empty form. It now says what happened.
func TestCanvasPlacedAfterItsContentWasRemoved(t *testing.T) {
	box := asposepdf.Rectangle{LLX: 10, LLY: 10, URX: 110, URY: 60}
	fill := asposepdf.ShapeStyle{FillColor: &asposepdf.Color{R: 1, A: 1}}
	removals := map[string]func(*asposepdf.Document) error{
		"RemoveUnusedObjects": func(d *asposepdf.Document) error { d.RemoveUnusedObjects(); return nil },
		"Optimize": func(d *asposepdf.Document) error {
			_, err := d.Optimize(asposepdf.DefaultOptimizationOptions())
			return err
		},
	}
	for name, remove := range removals {
		for draws := 1; draws <= 3; draws++ {
			check := func(kind string, err error) {
				t.Helper()
				if err == nil {
					t.Errorf("%s, %d drawing calls, %s: placed without an error", name, draws, kind)
				} else if !strings.Contains(err.Error(), "RemoveUnusedObjects") {
					t.Errorf("%s, %d drawing calls, %s: error does not say what happened: %v", name, draws, kind, err)
				}
			}
			doc := asposepdf.NewDocument(300, 300)
			page, _ := doc.Page(1)

			form := doc.CreateForm(100, 50)
			pattern := doc.CreateTilingPattern(10, 10)
			font := doc.CreateType3Font()
			glyph, err := font.AddGlyph('A', 600)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < draws; i++ {
				cell := asposepdf.Rectangle{LLX: float64(i), LLY: 0, URX: float64(i) + 5, URY: 5}
				for _, canvas := range []*asposepdf.Page{form.Canvas(), pattern.Canvas(), glyph} {
					if err := canvas.DrawRectangle(cell, fill); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := remove(doc); err != nil {
				t.Fatal(err)
			}
			check("form", page.AddForm(form, box))
			check("tiling pattern", page.DrawRectangle(box, asposepdf.ShapeStyle{FillTiling: pattern}))
			check("Type3 font", page.AddText("A", asposepdf.TextStyle{Font: font, Size: 20}, box))
		}
	}

	// Placed first, a form keeps its content through the removal.
	doc := asposepdf.NewDocument(300, 300)
	page, _ := doc.Page(1)
	form := doc.CreateForm(100, 50)
	if err := form.Canvas().AddText("KEPT", asposepdf.TextStyle{}, asposepdf.Rectangle{URX: 100, URY: 50}); err != nil {
		t.Fatal(err)
	}
	if err := page.AddForm(form, box); err != nil {
		t.Fatal(err)
	}
	doc.RemoveUnusedObjects()
	if err := page.AddForm(form, asposepdf.Rectangle{LLX: 10, LLY: 100, URX: 110, URY: 150}); err != nil {
		t.Errorf("a form placed before the removal cannot be placed again: %v", err)
	}
	if text, err := page.ExtractText(); err != nil || strings.Count(text, "KEPT") != 2 {
		t.Errorf("text of the page: %q, %v", text, err)
	}
}
