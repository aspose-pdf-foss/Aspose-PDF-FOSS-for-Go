// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

// rotatedDoc draws "Rotated words here" at (300, 200) on a baseline turned
// deg degrees; at 90 the page is turned too (/Rotate 90), the usual shape
// of a landscape page.
func rotatedDoc(t *testing.T, deg float64) *Document {
	t.Helper()
	d := NewDocumentFromFormat(PageFormatA4)
	if deg == 90 {
		if err := d.SetRotation(Rotate90, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := mustPage(t, d).AddTextAt("Rotated words here", TextStyle{Font: FontHelvetica, Size: 12, Rotation: deg}, 300, 200); err != nil {
		t.Fatal(err)
	}
	return reopenDoc(t, d)
}

func pageTextNoSpace(t *testing.T, d *Document) string {
	t.Helper()
	txt, err := mustPage(t, d).ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(txt), "")
}

func searchRect(t *testing.T, d *Document, w string) Rectangle {
	t.Helper()
	ms, err := mustPage(t, d).SearchText(w)
	if err != nil || len(ms) != 1 {
		t.Fatalf("%q: %d matches, %v", w, len(ms), err)
	}
	return ms[0].Rect
}

func nearRect(a, b Rectangle, tol float64) bool {
	return math.Abs(a.LLX-b.LLX) <= tol && math.Abs(a.LLY-b.LLY) <= tol &&
		math.Abs(a.URX-b.URX) <= tol && math.Abs(a.URY-b.URY) <= tol
}

// A colour edit of rotated text redraws its glyphs where they were.
func TestEditRotatedColour(t *testing.T) {
	for _, deg := range []float64{90, -90, -0.6} {
		t.Run(fmt.Sprint(deg), func(t *testing.T) {
			d := rotatedDoc(t, deg)
			before := searchRect(t, d, "words")
			f := absorbOne(t, d, "words")
			f.TextState.ForegroundColor = &Color{R: 1, A: 1}
			if err := d.ApplyTextChanges(); err != nil {
				t.Fatal(err)
			}
			out := reopenDoc(t, d)
			if got := pageTextNoSpace(t, out); !strings.Contains(got, "Rotatedwordshere") {
				t.Errorf("page reads %q", got)
			}
			if r := searchRect(t, out, "words"); !nearRect(r, before, 0.5) {
				t.Errorf("words at %+v, was %+v", r, before)
			}
			g := absorbOne(t, out, "words")
			if c := g.Segments[0].TextState.ForegroundColor; c == nil || c.R < 0.99 || c.G > 0.01 {
				t.Errorf("colour %+v, want red", c)
			}
		})
	}
}

// A text change of rotated text draws the new text on the same baseline.
func TestEditRotatedText(t *testing.T) {
	for _, deg := range []float64{90, -90} {
		t.Run(fmt.Sprint(deg), func(t *testing.T) {
			d := rotatedDoc(t, deg)
			f := absorbOne(t, d, "words")
			pos := f.Position
			f.Text = "WORDS"
			if err := d.ApplyTextChanges(); err != nil {
				t.Fatal(err)
			}
			out := reopenDoc(t, d)
			if got := pageTextNoSpace(t, out); !strings.Contains(got, "RotatedWORDShere") {
				t.Errorf("page reads %q", got)
			}
			g := absorbOne(t, out, "WORDS")
			if math.Abs(g.Rotation-deg) > 0.5 {
				t.Errorf("rotation %.2f, want %.0f", g.Rotation, deg)
			}
			if math.Abs(g.Position.XIndent-pos.XIndent) > 0.5 || math.Abs(g.Position.YIndent-pos.YIndent) > 0.5 {
				t.Errorf("position %+v, was %+v", g.Position, pos)
			}
		})
	}
}

// A background behind rotated text is turned with it.
func TestEditRotatedBackground(t *testing.T) {
	d := rotatedDoc(t, 90)
	f := absorbOne(t, d, "words")
	f.TextState.BackgroundColor = &Color{G: 1, A: 1}
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	out := reopenDoc(t, d)
	g := absorbOne(t, out, "words")
	r := g.Rectangle()
	img, err := mustPage(t, out).RenderImage(RenderOptions{DPI: 72})
	if err != nil {
		t.Fatal(err)
	}
	// Page space to the rendered (rotated) image: /Rotate 90 turns the
	// page clockwise, so page (x, y) lands at (y, x) in the image.
	at := func(x, y float64) (uint32, uint32, uint32) {
		c := img.At(int(y), int(x))
		r, g, b, _ := c.RGBA()
		return r >> 8, g >> 8, b >> 8
	}
	// At 90 degrees the descender side of the baseline is +x: just past
	// the baseline, between the glyphs' feet, the box shows.
	cy := (r.LLY + r.URY) / 2
	if rr, gg, _ := at(g.Position.XIndent+1.5, cy); gg < 200 || rr > 80 {
		t.Errorf("no green behind the text below its baseline: %d %d", rr, gg)
	}
	if rr, gg, _ := at(r.URX+3, cy); gg > 200 && rr < 80 {
		t.Errorf("green beyond the text box: %d %d", rr, gg)
	}
	if rr, gg, _ := at(g.Position.XIndent+1.5, r.URY+3); gg > 200 && rr < 80 {
		t.Errorf("green beyond the text box along the baseline: %d %d", rr, gg)
	}
}

// ShiftRestOfLine on rotated text is refused, naming the rotation.
func TestEditRotatedAdjustmentRefused(t *testing.T) {
	d := rotatedDoc(t, 90)
	f := absorbOne(t, d, "words")
	f.ReplaceOptions.Adjustment = ReplaceAdjustmentShiftRestOfLine
	f.Text = "WORDS"
	if err := d.ApplyTextChanges(); err == nil || !strings.Contains(err.Error(), "rotated baseline") {
		t.Errorf("got %v, want a rotated-baseline refusal", err)
	}
}

// A colour edit of rotated text set with TJ kerning puts every glyph back
// where it was, along the turned baseline.
func TestEditRotatedKernedColour(t *testing.T) {
	d0 := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d0)
	f, err := p.ensureStandardFontResource("/Helvetica")
	if err != nil {
		t.Fatal(err)
	}
	content := "BT " + f + " 12 Tf 0 1 -1 0 300 200 Tm [(Kerned ) (wo) -900 (rds) ( here)] TJ ET"
	if err := replacePageContents(p, []byte(content)); err != nil {
		t.Fatal(err)
	}
	d := reopenDoc(t, d0)
	before := searchRect(t, d, "rds")
	g := absorbOne(t, d, "wo rds")
	g.TextState.ForegroundColor = &Color{B: 1, A: 1}
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	out := reopenDoc(t, d)
	if r := searchRect(t, out, "rds"); !nearRect(r, before, 0.5) {
		t.Errorf("rds at %+v, was %+v", r, before)
	}
}

// A line leaning by less than the half degree extraction rounds away: a word
// far along it is removed where its glyphs are, points below the line's
// starting height, so it is not left behind its redrawn copy.
func TestEditSlightlyLeaningLine(t *testing.T) {
	d0 := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d0)
	f, err := p.ensureStandardFontResource("/Helvetica")
	if err != nil {
		t.Fatal(err)
	}
	content := "BT " + f + " 11 Tf 1 -0.007 0.007 1 50 600 Tm (The quick brown fox jumps over the lazy dog and keeps on running far along the line) Tj ET"
	if err := replacePageContents(p, []byte(content)); err != nil {
		t.Fatal(err)
	}
	d := reopenDoc(t, d0)
	g := absorbOne(t, d, "line")
	g.TextState.ForegroundColor = &Color{R: 1, A: 1}
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	out := reopenDoc(t, d)
	if n := absorbCount(t, out, "line"); n != 1 {
		t.Errorf("\"line\" found %d times after the edit, want 1", n)
	}
	if got := pageTextNoSpace(t, out); !strings.Contains(got, "alongtheline") {
		t.Errorf("page reads %q", got)
	}
}

// On a page an edit drew on, rotated runs elsewhere that were drawn out of
// order and that no edit drew stay apart, as chaining in drawing order made
// them.
func TestEditRotatedLeavesOtherRunsApart(t *testing.T) {
	d0 := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d0)
	f, err := p.ensureStandardFontResource("/Helvetica")
	if err != nil {
		t.Fatal(err)
	}
	content := "BT " + f + " 24 Tf 0 1 -1 0 100 130 Tm (Cd) Tj ET " +
		"BT " + f + " 24 Tf 0 1 -1 0 100 100 Tm (Ab) Tj ET " +
		"BT " + f + " 24 Tf 0 1 -1 0 300 100 Tm (Zz) Tj ET"
	if err := replacePageContents(p, []byte(content)); err != nil {
		t.Fatal(err)
	}
	d := reopenDoc(t, d0)
	absorbOne(t, d, "Zz").TextState.ForegroundColor = &Color{R: 1, A: 1}
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	lines, err := mustPage(t, reopenDoc(t, d)).ExtractTextWithLayout()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if strings.Contains(l.Text, "Ab") && strings.Contains(l.Text, "Cd") {
			t.Errorf("line %q joins runs no edit drew", l.Text)
		}
	}
}

// A rotated fragment of two segments (two colours) redrawn whole — a change
// of the fragment's own state — puts each segment back where it was, the
// second one included, along the turned baseline.
func TestEditRotatedSegmentsRedrawnWhole(t *testing.T) {
	for _, deg := range []float64{90, 30} {
		t.Run(fmt.Sprint(deg), func(t *testing.T) {
			d0 := NewDocumentFromFormat(PageFormatA4)
			p := mustPage(t, d0)
			f, err := p.ensureStandardFontResource("/Helvetica")
			if err != nil {
				t.Fatal(err)
			}
			s, c := math.Sincos(deg * math.Pi / 180)
			content := fmt.Sprintf("BT %s 12 Tf %.6f %.6f %.6f %.6f 300 200 Tm [(Two ) -67] TJ 1 0 0 rg (col ours) Tj ET", f, c, s, -s, c)
			if err := replacePageContents(p, []byte(content)); err != nil {
				t.Fatal(err)
			}
			d := reopenDoc(t, d0)
			before := searchRect(t, d, "ours")
			beforeTwo := searchRect(t, d, "Two")
			g := absorbOne(t, d, "Two col ours")
			if len(g.Segments) < 2 {
				t.Fatalf("%d segments, want two colours", len(g.Segments))
			}
			g.TextState.FontStyle = FontStyleBold
			if err := d.ApplyTextChanges(); err != nil {
				t.Fatal(err)
			}
			out := reopenDoc(t, d)
			if r := searchRect(t, out, "Two"); !nearRect(r, beforeTwo, 0.5) {
				t.Errorf("Two at %+v, was %+v", r, beforeTwo)
			}
			if r := searchRect(t, out, "ours"); !nearRect(r, before, 0.3) {
				t.Errorf("ours at %+v, was %+v", r, before)
			}
		})
	}
}

// A new text for a run of a line leaning less than half a degree is drawn
// along the lean, so its far end stays on the line's baseline rather than
// running off it level (review of pdf-go-0g79, Important 3).
func TestEditSlightlyLeaningLineKeepsLean(t *testing.T) {
	d0 := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d0)
	f, err := p.ensureStandardFontResource("/Helvetica")
	if err != nil {
		t.Fatal(err)
	}
	content := "BT " + f + " 11 Tf 1 -0.007 0.007 1 50 600 Tm (The quick brown fox jumps over the lazy dog and keeps on running far along the line) Tj ET"
	if err := replacePageContents(p, []byte(content)); err != nil {
		t.Fatal(err)
	}
	d := reopenDoc(t, d0)
	g := absorbOne(t, d, "keeps on running far along the line")
	g.Text = "KEEPS ON RUNNING FAR ALONG THE LINE"
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	lines, err := mustPage(t, reopenDoc(t, d)).ExtractTextWithLayout()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range lines {
		for _, fr := range l.Fragments {
			i := strings.Index(fr.Text, "LINE")
			if i < 0 || len(fr.runeY) <= i+3 {
				continue
			}
			found = true
			k := i + 3 // the last E
			want := 600 - 0.007*(fr.runeX[k]-50)
			if math.Abs(fr.runeY[k]-want) > 0.15 {
				t.Errorf("last glyph of the new text at y %.3f, the line's baseline is %.3f there", fr.runeY[k], want)
			}
		}
	}
	if !found {
		t.Fatal("new text not found")
	}
}

// Right-to-left text on a rotated baseline: a word's box runs along the
// baseline from its visual start, and editing it keeps it where it was
// (review of pdf-go-0g79, Important 4: the start was the logical first
// glyph's, at the word's far end, so the box ran backwards).
func TestEditRotatedRTL(t *testing.T) {
	b, err := os.ReadFile("testdata/DejaVuSans.ttf")
	if err != nil {
		t.Skip(err)
	}
	for _, deg := range []float64{90, 30} {
		t.Run(fmt.Sprint(deg), func(t *testing.T) {
			d0 := NewDocumentFromFormat(PageFormatA4)
			fnt, err := d0.LoadFontFromStream(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if err := mustPage(t, d0).AddTextAt("שלום עולם יפה", TextStyle{Font: fnt, Size: 14, Rotation: deg}, 300, 200); err != nil {
				t.Fatal(err)
			}
			d := reopenDoc(t, d0)
			before := searchRect(t, d, "עולם")
			if w := math.Hypot(before.URX-before.LLX, before.URY-before.LLY); w < 20 {
				t.Fatalf("box of the word %+v is %.1fpt across", before, w)
			}
			g := absorbOne(t, d, "עולם")
			g.TextState.ForegroundColor = &Color{R: 1, A: 1}
			if err := d.ApplyTextChanges(); err != nil {
				t.Fatal(err)
			}
			out := reopenDoc(t, d)
			if r := searchRect(t, out, "עולם"); !nearRect(r, before, 0.5) {
				t.Errorf("word at %+v, was %+v", r, before)
			}
			if r := searchRect(t, out, "שלום"); r.URX == 0 {
				t.Error("the word before it is gone")
			}
		})
	}
}
