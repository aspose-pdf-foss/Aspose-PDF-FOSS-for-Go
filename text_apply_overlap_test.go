// SPDX-License-Identifier: MIT

package asposepdf

import (
	"strings"
	"testing"
)

// tightLines draws two lines 6pt apart in Helvetica 11, so their text boxes
// overlap (an OCR layer's leading).
func tightLines(t *testing.T) *Document {
	t.Helper()
	d := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d)
	st := TextStyle{Font: FontHelvetica, Size: 11}
	if err := p.AddTextAt("upper words", st, 100, 700); err != nil {
		t.Fatal(err)
	}
	if err := p.AddTextAt("lower words", st, 100, 694); err != nil {
		t.Fatal(err)
	}
	return reopenDoc(t, d)
}

// Words on neighbouring lines whose boxes overlap share no glyph: every
// one of them can be edited at once, and no line loses glyphs.
func TestEditTightLeadingLines(t *testing.T) {
	d := tightLines(t)
	a := NewTextFragmentAbsorber(`\S+`, SearchOptions{Regex: true})
	if err := a.VisitDocument(d); err != nil {
		t.Fatal(err)
	}
	if n := len(a.TextFragments()); n != 4 {
		t.Fatalf("%d words found, want 4", n)
	}
	for _, f := range a.TextFragments() {
		f.TextState.ForegroundColor = &Color{R: 1, A: 1}
	}
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	out := reopenDoc(t, d)
	txt, err := mustPage(t, out).ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"upper words", "lower words"} {
		if !strings.Contains(txt, w) {
			t.Errorf("%q not on the page: %q", w, txt)
		}
	}
	for _, w := range []string{"upper", "lower"} {
		if ms, err := mustPage(t, out).SearchText(w); err != nil || len(ms) != 1 {
			t.Errorf("%q found %d times, %v", w, len(ms), err)
		}
	}
}

// Editing one line leaves the fragment of the line below it editable.
func TestEditTightLeadingOneLineThenOther(t *testing.T) {
	d := tightLines(t)
	a := NewTextFragmentAbsorber(`upper|lower`, SearchOptions{Regex: true})
	if err := a.VisitDocument(d); err != nil || len(a.TextFragments()) != 2 {
		t.Fatalf("visit: %d, %v", len(a.TextFragments()), err)
	}
	frs := a.TextFragments()
	frs[0].Text = "UPPER"
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	frs[1].Text = "LOWER"
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	txt, err := mustPage(t, reopenDoc(t, d)).ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"UPPER words", "LOWER words"} {
		if !strings.Contains(txt, w) {
			t.Errorf("%q not on the page: %q", w, txt)
		}
	}
}

// The same words found twice still cannot both be changed.
func TestEditSameWordsTwiceStillRefused(t *testing.T) {
	d := oneLineDoc(t, "aa bb cc")
	f1 := absorbOne(t, d, "aa bb")
	f2 := absorbOne(t, d, "bb")
	f1.Text = "x"
	f2.Text = "y"
	if err := d.ApplyTextChanges(); err == nil || !strings.Contains(err.Error(), "cannot both be edited") {
		t.Errorf("got %v, want the overlap refusal", err)
	}
}

// A large line's band reaches over a small line's baseline just below it:
// removing the large text would take the small glyphs, so the two cannot
// both be changed, whichever is planned first.
func TestEditLargeOverSmallRefused(t *testing.T) {
	d := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d)
	if err := p.AddTextAt("BIG", TextStyle{Font: FontHelvetica, Size: 30}, 100, 700); err != nil {
		t.Fatal(err)
	}
	if err := p.AddTextAt("small print", TextStyle{Font: FontHelvetica, Size: 8}, 100, 694); err != nil {
		t.Fatal(err)
	}
	d = reopenDoc(t, d)
	for _, order := range [][2]string{{"BIG", "small"}, {"small", "BIG"}} {
		d := reopenDoc(t, d)
		f1, f2 := absorbOne(t, d, order[0]), absorbOne(t, d, order[1])
		f1.Text, f2.Text = "x", "y"
		if err := d.ApplyTextChanges(); err == nil || !strings.Contains(err.Error(), "cannot both be edited") {
			t.Errorf("%v: got %v, want the overlap refusal", order, err)
		}
	}
}

// Matches that only touch (regex matches inside one word) are not in
// conflict.
func TestEditTouchingMatches(t *testing.T) {
	d := oneLineDoc(t, "aabb")
	a := NewTextFragmentAbsorber(`aa|bb`, SearchOptions{Regex: true})
	if err := a.VisitDocument(d); err != nil || len(a.TextFragments()) != 2 {
		t.Fatalf("visit: %d, %v", len(a.TextFragments()), err)
	}
	for _, f := range a.TextFragments() {
		f.TextState.ForegroundColor = &Color{G: 1, A: 1}
	}
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	if n := absorbCount(t, reopenDoc(t, d), "aabb"); n != 1 {
		t.Errorf("aabb found %d times", n)
	}
}

// Words of an OCR layer overlap at their ends: the space closing "of " is
// set over the first glyph of "these". Editing "these" leaves that space,
// which is its neighbour's, so the line still reads "of these".
func TestEditKeepsNeighbourSpace(t *testing.T) {
	d0 := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d0)
	f, err := p.ensureStandardFontResource("/Helvetica")
	if err != nil {
		t.Fatal(err)
	}
	// "of" is 8.56pt wide at 11pt and the space 3.06pt: "these" starts
	// 1pt into the space, so the space's centre lies over its "t".
	content := "BT " + f + " 11 Tf 100 600 Td (of ) Tj 9.56 0 Td (these ) Tj 30 0 Td (words) Tj ET"
	if err := replacePageContents(p, []byte(content)); err != nil {
		t.Fatal(err)
	}
	d := reopenDoc(t, d0)
	absorbOne(t, d, "these").TextState.ForegroundColor = &Color{R: 1, A: 1}
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
	txt, err := mustPage(t, reopenDoc(t, d)).ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(txt, "of these") {
		t.Errorf("page reads %q, want \"of these\"", txt)
	}
}

// Small print set just under a large letter's baseline lies in the band
// that letter's glyphs are removed by: editing the letter is refused rather
// than removing the small print with it, and the page is left as it was.
func TestEditRefusedWhenBandReachesOtherText(t *testing.T) {
	d0 := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d0)
	if err := p.AddTextAt("S", TextStyle{Font: FontHelvetica, Size: 73}, 100, 600); err != nil {
		t.Fatal(err)
	}
	if err := p.AddTextAt("50", TextStyle{Font: FontHelvetica, Size: 9}, 110, 594); err != nil {
		t.Fatal(err)
	}
	d := reopenDoc(t, d0)
	f := absorbOne(t, d, "S")
	f.TextState.ForegroundColor = &Color{R: 1, A: 1}
	if err := d.ApplyTextChanges(); err == nil || !strings.Contains(err.Error(), "other text") {
		t.Fatalf("got %v, want a refusal naming other text", err)
	}
	f.TextState.ForegroundColor = copyColor(f.bind.snap.state.ForegroundColor)
	if n := absorbCount(t, reopenDoc(t, d), "50"); n != 1 {
		t.Errorf("\"50\" found %d times, want 1", n)
	}
}

// A word drawn twice over itself (bold faked by overprinting) is the same
// glyphs, not other text: editing it is not refused.
func TestEditOverprintedWord(t *testing.T) {
	d0 := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d0)
	for _, dx := range []float64{0, 0.3} {
		if err := p.AddTextAt("Heavy", TextStyle{Font: FontHelvetica, Size: 12}, 100+dx, 600); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.AddTextAt("tail", TextStyle{Font: FontHelvetica, Size: 12}, 200, 600); err != nil {
		t.Fatal(err)
	}
	d := reopenDoc(t, d0)
	a := NewTextFragmentAbsorber("Heavy")
	if err := a.VisitDocument(d); err != nil || len(a.TextFragments()) == 0 {
		t.Fatalf("visit: %d, %v", len(a.TextFragments()), err)
	}
	a.TextFragments()[0].TextState.ForegroundColor = &Color{G: 1, A: 1}
	if err := d.ApplyTextChanges(); err != nil {
		t.Fatal(err)
	}
}

// The glyph check's reading of a page is kept while the page is unchanged,
// and read again once text is appended to it or its content is replaced.
func TestPageEditGlyphsCacheFollowsContent(t *testing.T) {
	d := NewDocumentFromFormat(PageFormatA4)
	p := mustPage(t, d)
	if err := p.AddTextAt("S", TextStyle{Font: FontHelvetica, Size: 20}, 100, 600); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		t.Helper()
		g, err := d.pageEditGlyphs(p)
		if err != nil {
			t.Fatal(err)
		}
		return len(g)
	}
	if n := count(); n != 1 {
		t.Fatalf("%d glyphs, want 1", n)
	}
	if n := count(); n != 1 {
		t.Fatalf("%d glyphs read again, want 1", n)
	}
	for i := 0; i < 2; i++ { // the first append also wraps the old content
		if err := p.AddTextAt("50", TextStyle{Font: FontHelvetica, Size: 9}, 110, 594+float64(i)*20); err != nil {
			t.Fatal(err)
		}
		if n, want := count(), 3+2*i; n != want {
			t.Fatalf("after append %d: %d glyphs, want %d", i+1, n, want)
		}
	}
	if err := replacePageContents(p, []byte("BT /F0 12 Tf 50 50 Td (x) Tj ET")); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("after replacing the content: %d glyphs, want 1", n)
	}
}
