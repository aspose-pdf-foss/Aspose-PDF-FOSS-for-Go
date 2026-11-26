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
	if err := p.AddTextAt("small print", TextStyle{Font: FontHelvetica, Size: 8}, 100, 692); err != nil {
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
