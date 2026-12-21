// SPDX-License-Identifier: MIT

package asposepdf

import "testing"

// A dash is as long as the dash array says in user space, along the line,
// also under a matrix that stretches one way four times as much as the
// other: [5 5] on a line stretched by 4 is on for 20 points, off for 20.
// Measured by the one factor such a matrix scales areas by, its square
// root, it was on and off for 10.
func TestStrokeDashUnderAMatrixThatStretchesOneWay(t *testing.T) {
	img := renderContent(t, "4 0 0 1 0 0 cm 0 0 0 RG 2 w [5 5] 0 d 5 50 m 22 50 l S")
	for _, c := range []struct {
		x  int
		on bool
	}{{25, true}, {35, true}, {45, false}, {55, false}, {65, true}, {75, true}, {85, false}} {
		if isBlack(img, c.x, 50) != c.on {
			t.Errorf("at x=%d the line is painted %v, want %v", c.x, !c.on, c.on)
		}
	}
}

// A curve has no corners: where it turns back on itself, its stroke ends
// round, half the line width past the curve. Drawn as short lines joined
// with a miter, it stood out as a spike up to the miter limit away.
func TestStrokeTurnsRoundInsideACurve(t *testing.T) {
	img := renderContent(t, "6 w 0 j 10 M 0 0 0 RG 20 40 m 80 80 40 80 60 40 c S")
	top := -1
	for y := 0; y < 100 && top < 0; y++ {
		for x := 0; x < 100; x++ {
			if isBlack(img, x, y) {
				top = 100 - y
				break
			}
		}
	}
	// The curve turns back at about y=70, and the line is 6 wide.
	if top < 70 || top > 75 {
		t.Errorf("the stroke reaches y=%d, want 70 to 75", top)
	}
}

// After h the current point is the start of the subpath closed, and a
// segment drawn next goes from there, as PostScript and other viewers have
// it. It was drawn from nowhere: the segment became a move.
func TestStrokeSegmentAfterCloseStartsWhereTheSubpathStarted(t *testing.T) {
	for _, seg := range []string{"20 80 l", "20 60 20 70 20 80 c"} {
		img := renderContent(t, "4 w 0 0 0 RG 20 20 m 80 20 l 80 50 l h "+seg+" S")
		for _, y := range []int{30, 60, 75} {
			if !isBlack(img, 20, 100-y) {
				t.Errorf("%s: the segment from the start (20 20) is not drawn at y=%d", seg, y)
			}
		}
	}
}

// Where a curve ends and a line goes on at an angle, the path has a
// corner: it is joined as the line join says. The miter of this one reaches
// 16 past the corner at (60, 40); a round join would end 3 past it.
func TestStrokeKeepsTheCornerAfterACurve(t *testing.T) {
	img := renderContent(t, "6 w 0 j 10 M 0 0 0 RG 20 80 m 30 60 40 50 60 40 c 10 45 l S")
	if !isBlack(img, 68, 100-38) {
		t.Error("the miter of the corner where the curve ends is not drawn")
	}
}

// W before a painting operator changes the clip once the path is painted:
// the stroke is drawn whole, outside its path too, and what is painted
// after it is clipped. The stroke was clipped to its own path, half as wide.
func TestStrokeIsNotClippedByItsOwnPath(t *testing.T) {
	img := renderContent(t, "q 0 0 0 RG 6 w 20 20 60 60 re W S 0.5 g 0 0 100 100 re f Q")
	if !isBlack(img, 18, 50) {
		t.Error("the half of the stroke outside its path is not drawn")
	}
	if r, _, _, _ := img.At(10, 50).RGBA(); r>>8 < 250 {
		t.Error("the fill after the clip is not clipped")
	}
	if r, _, _, _ := img.At(50, 50).RGBA(); r>>8 > 140 || r>>8 < 110 {
		t.Error("the fill inside the clip is not drawn")
	}
}
