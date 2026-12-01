// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

// Removing glyphs must not move the text drawn after them. A show
// operator advances the text matrix for whatever the same text object
// draws next; the rewriter used to drop a fully redacted operator without
// its advance, and to strip leading/trailing kerning numbers from a
// rewritten TJ, so the following text slid left onto the redacted area
// (found while building ReplaceText's ShiftRestOfLine, which shares this
// rewriter).
func TestRedactionKeepsFollowingTextInPlace(t *testing.T) {
	cases := []struct{ name, content, secret, watch string }{
		{"start of a Tj", "BT %F 12 Tf 72 700 Td (SECRET visible) Tj ET", "SECRET", "visible"},
		{"a whole Tj, then another", "BT %F 12 Tf 72 700 Td (Price: ) Tj (SECRET) Tj ( EUR) Tj ET", "SECRET", "EUR"},
		{"end of a TJ, then a Tj", "BT %F 12 Tf 72 700 Td [(keep ) -100 (SECRET)] TJ ( after) Tj ET", "SECRET", "after"},
		{"start of a TJ", "BT %F 12 Tf 72 700 Td [(SECRET) -100 ( shown)] TJ ET", "SECRET", "shown"},
		{"a whole TJ, then a Tj", "BT %F 12 Tf 72 700 Td [(SEC) -50 (RET)] TJ ( next) Tj ET", "SECRET", "next"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := NewDocumentFromFormat(PageFormatA4)
			p, _ := doc.Page(1)
			f, err := p.ensureStandardFontResource("/Helvetica")
			if err != nil {
				t.Fatal(err)
			}
			if err := replacePageContents(p, []byte(strings.ReplaceAll(c.content, "%F", f))); err != nil {
				t.Fatal(err)
			}
			before := findOne(t, p, c.watch)
			if err := p.Annotations().Add(NewRedactAnnotation(p, findOne(t, p, c.secret))); err != nil {
				t.Fatal(err)
			}
			if err := doc.ApplyRedactions(); err != nil {
				t.Fatal(err)
			}
			if after := findOne(t, p, c.watch); math.Abs(after.LLX-before.LLX) > 0.01 {
				t.Errorf("%q moved from x=%.2f to x=%.2f", c.watch, before.LLX, after.LLX)
			}
			var buf bytes.Buffer
			if _, err := doc.WriteTo(&buf); err != nil {
				t.Fatal(err)
			}
			re, err := OpenStream(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			if found, n := documentContainsBytes(re, "SEC"); found {
				t.Errorf("redacted text still in %d object(s)", n)
			}
		})
	}
}

// A removal region is the quad itself: a point in the corner of a rotated
// quad's bounding box but outside the quad is not in it (pdf-go-0g79).
func TestPointInAnyQuadRotated(t *testing.T) {
	sq := QuadPoint{X1: 45, Y1: 55, X2: 55, Y2: 55, X3: 45, Y3: 45, X4: 55, Y4: 45}
	rot := []QuadPoint{rotateQuad(sq, 50, 50, 45)}
	if !pointInAnyQuad(50, 50, rot) {
		t.Error("centre of a rotated quad not inside")
	}
	if pointInAnyQuad(50+4.9, 50+4.9, rot) {
		t.Error("a corner of the rotated quad's bounding box counted as inside")
	}
	up := []QuadPoint{sq}
	for _, p := range [][2]float64{{45, 55}, {55, 55}, {45, 45}, {55, 45}, {50, 50}} {
		if !pointInAnyQuad(p[0], p[1], up) {
			t.Errorf("(%v, %v) of an upright quad not inside", p[0], p[1])
		}
	}
	if pointInAnyQuad(55.01, 50, up) {
		t.Error("a point beyond an upright quad counted as inside")
	}
}

// Quad points as ISO 32000-1 Table 179's text gives them — counter-
// clockwise, LL LR UR UL — and as Acrobat writes them — UL UR LL LR — are
// the same region.
func TestPointInAnyQuadVertexOrder(t *testing.T) {
	ccw := []QuadPoint{{X1: 0, Y1: 0, X2: 10, Y2: 0, X3: 10, Y3: 10, X4: 0, Y4: 10}}
	z := []QuadPoint{{X1: 0, Y1: 10, X2: 10, Y2: 10, X3: 0, Y3: 0, X4: 10, Y4: 0}}
	for _, p := range [][2]float64{{5, 2.5}, {5, 7.5}, {1, 1}, {9, 9}} {
		if !pointInAnyQuad(p[0], p[1], ccw) {
			t.Errorf("(%v, %v) not in a counter-clockwise quad", p[0], p[1])
		}
		if !pointInAnyQuad(p[0], p[1], z) {
			t.Errorf("(%v, %v) not in a Z-ordered quad", p[0], p[1])
		}
	}
	if pointInAnyQuad(11, 5, ccw) {
		t.Error("a point outside counted as inside")
	}
}
