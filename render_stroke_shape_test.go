// SPDX-License-Identifier: MIT

package asposepdf

import (
	"math"
	"testing"
)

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

// A curve cut coarsely, as at a low resolution, turns sharply at every point
// inside it. Each turn is filled on its outer side only, with as many points
// as the line's width needs: a thin line gets a triangle. A whole disc of 16
// points at each made a page of curves render a third slower.
func TestStrokeInsideACurveAddsLittleAtEachTurn(t *testing.T) {
	const n = 360 / 30
	sp := subpath{closed: true}
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / n
		sp.pts = append(sp.pts, point{50 + 10*math.Cos(a), 50 + 10*math.Sin(a)})
		sp.smooth = append(sp.smooth, true)
	}
	for _, c := range []struct {
		hw   float64
		most int // points of the outline at each point of the curve
	}{{0.2, 4 + 3}, {3, 4 + 6}} {
		out := strokeToFill(&devPath{subs: []subpath{sp}}, strokeStyle{hw: c.hw, miterLimit: 10})
		pts := 0
		for _, s := range out.subs {
			pts += len(s.pts)
		}
		if pts > n*c.most {
			t.Errorf("half width %v: the stroke of %d points has %d points, want at most %d", c.hw, n, pts, n*c.most)
		}
	}
}

// The outer side of a turn inside a curve is round: every point at the
// line's half width from the turn, between the two segments' edges, is
// covered, and nothing reaches further.
func TestRoundWedgeIsTheOuterSideOfTheTurn(t *testing.T) {
	c := point{0, 0}
	for _, turn := range []float64{30, -30, 90, -150} {
		r := turn * math.Pi / 180
		d0x, d0y := 1.0, 0.0
		d1x, d1y := math.Cos(r), math.Sin(r)
		w := roundWedge(c, d0x, d0y, d1x, d1y, 5)
		// The outer side is opposite the turn: the normal of d0 on that side,
		// turned with the line.
		out := -math.Copysign(math.Pi/2, turn)
		for k := 0.1; k < 1; k += 0.2 {
			a := out + r*k
			p := point{4.9 * math.Cos(a), 4.9 * math.Sin(a)}
			if !insidePoly(w.pts, p) {
				t.Errorf("turn %v: (%.2f, %.2f) on the outer side is not covered", turn, p.x, p.y)
			}
			if q := (point{-p.x, -p.y}); insidePoly(w.pts, q) {
				t.Errorf("turn %v: (%.2f, %.2f) on the inner side is covered", turn, q.x, q.y)
			}
		}
		for _, p := range w.pts {
			if math.Hypot(p.x, p.y) > 5+1e-9 {
				t.Errorf("turn %v: (%.2f, %.2f) lies past the half width", turn, p.x, p.y)
			}
		}
	}
}

// insidePoly tells by the crossing number whether p lies in the polygon.
func insidePoly(pts []point, p point) bool {
	in := false
	for i := range pts {
		a, b := pts[i], pts[(i+1)%len(pts)]
		if (a.y > p.y) != (b.y > p.y) && p.x < a.x+(p.y-a.y)*(b.x-a.x)/(b.y-a.y) {
			in = !in
		}
	}
	return in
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
