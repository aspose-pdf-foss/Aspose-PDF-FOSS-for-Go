// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand"
	"strings"
	"testing"
)

// drawnDepth returns how deep inside the regions the deepest point drawn by
// the paths of content lies, in page space, and that point: the curves are
// followed, not their control points, since a control point inside a region
// says nothing of what is drawn there. allowed tells a point that may lie
// deeper (a property of the regions); the clip the redaction writes around a
// path is region geometry too and is skipped.
func drawnDepth(t *testing.T, content []byte, regions []Rectangle, allowed func(trimPoint) bool) (float64, trimPoint) {
	t.Helper()
	ops, err := parseContentStream(content)
	mustT(t, err)
	ctm := identityMatrix()
	var stack [][6]float64
	var held []contentOp
	// The clips the redaction writes come right after a q, an outer
	// rectangle and a region each.
	afterQ := false
	deepest, at := 0.0, trimPoint{}
	look := func(p trimPoint) {
		if allowed != nil && allowed(p) {
			return
		}
		if d := depthIn(p, regions); d > deepest {
			deepest, at = d, p
		}
	}
	for _, op := range ops {
		switch op.Operator {
		case "q":
			stack = append(stack, ctm)
			afterQ = true
			continue
		case "Q":
			ctm, stack = stack[len(stack)-1], stack[:len(stack)-1]
		case "cm":
			m, _ := readCMMatrix(op.Operands)
			ctm = matMul(m, ctm)
		case "m", "l", "c", "v", "y", "re", "h":
			held = append(held, op)
			continue
		case "W*":
			if afterQ && len(trimSubpaths(held)) == 2 {
				held = nil
				continue
			}
		case "n":
			if afterQ && held == nil {
				continue
			}
		}
		afterQ = false
		switch op.Operator {
		case "m", "l", "c", "v", "y", "re", "h", "W", "W*":
		default:
			for _, sub := range trimSubpaths(held) {
				look(sub.start.mapped(ctm))
				for _, seg := range sub.segs {
					// A line is where its ends are; a curve is followed.
					dev := seg.mapped(ctm)
					steps := 1
					if seg.n == 4 {
						steps = 64
					}
					for k := 0; k <= steps; k++ {
						look(dev.at(float64(k) / float64(steps)))
					}
				}
			}
			held = nil
		}
	}
	return deepest, at
}

// renderedDiff renders the page at 144 DPI and returns the pixels that
// differ from before by more than tol, away from the edges of the regions
// (2 points, where the clip's edge is smoothed) and outside them.
func renderedDiff(t *testing.T, before image.Image, p *Page, regions []Rectangle, tol uint32) (n int, where string) {
	t.Helper()
	after, err := renderFine(p)
	mustT(t, err)
	b := after.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			cx, cy := (float64(x)+0.5)/2, 300-(float64(y)+0.5)/2
			near := false
			for _, r := range regions {
				if cx > r.LLX-2 && cx < r.URX+2 && cy > r.LLY-2 && cy < r.URY+2 {
					near = true
				}
			}
			if near {
				continue
			}
			d := colorDiff(before.At(x, y), after.At(x, y))
			// A curve cut in two is flattened at other points than it
			// was whole, which moves an edge by up to a third of a
			// pixel: a pixel on an edge in both pictures may differ that
			// much. A part left out or added is a pixel that is on no
			// edge in one of them, or differs by more.
			edge := onEdge(before, x, y) && onEdge(after, x, y)
			if d > tol && (!edge || d > 3*tol) {
				if n == 0 {
					r0, _, _, _ := before.At(x, y).RGBA()
					r1, _, _, _ := after.At(x, y).RGBA()
					where = fmt.Sprintf("(%.1f, %.1f) %d -> %d", cx, cy, r0>>8, r1>>8)
				}
				n++
			}
		}
	}
	return n, where
}

// colorDiff is the largest difference of two colours in a channel, out of
// 255.
func colorDiff(a, b color.Color) uint32 {
	r0, g0, b0, _ := a.RGBA()
	r1, g1, b1, _ := b.RGBA()
	return max(pixelDiff(r0, r1), pixelDiff(g0, g1), pixelDiff(b0, b1)) >> 8
}

// onEdge tells whether a pixel or one beside it is not the colour of the
// others around it.
func onEdge(img image.Image, x, y int) bool {
	c := img.At(x, y)
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if colorDiff(c, img.At(x+dx, y+dy)) > 16 {
				return true
			}
		}
	}
	return false
}

// renderFine renders a page with its curves drawn closer than usual. A
// curve cut in two is drawn with other segments than it was whole: where it
// turns sharply, or meets the next one at an angle near the miter limit, the
// segments decide the shape of the turn more than the curve does.
func renderFine(p *Page) (image.Image, error) {
	defer func(f float64) { pathFlatness = f }(pathFlatness)
	pathFlatness = 0.005
	return p.RenderImage(RenderOptions{DPI: 144})
}

func pixelDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

// The reported case: a stroke that crosses a redaction kept every point
// under it, behind a clip (GHSA-wgqr-r96r-69vj point 1).
func TestRedactionCutsAPathThatCrossesTheRegion(t *testing.T) {
	regions := []Rectangle{{LLX: 100, LLY: 0, URX: 200, URY: 50}}
	content := "5 w 120 10 m 150 40 l 180 10 l 300 10 l S"
	_, p := paintedPage(t, content)
	before, err := renderFine(p)
	mustT(t, err)
	mustT(t, redactPageContent(p, quadsOf(regions), false, nil))
	data, err := p.contentStreams()
	mustT(t, err)
	got := strings.Join(strings.Fields(string(data)), " ")
	for _, gone := range []string{"120 10", "150 40", "180 10"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q is still in the content: %s", gone, got)
		}
	}
	// Half the width times √2: no square cap of a cut end reaches out.
	if d, at := drawnDepth(t, data, regions, nil); d > 2.5*math.Sqrt2+1e-9 {
		t.Errorf("a point %v lies %.2f inside the region: %s", at, d, got)
	}
	if n, where := renderedDiff(t, before, p, regions, 0); n > 0 {
		t.Errorf("%d pixels outside the region changed, first at %s", n, where)
	}
}

// Paths of every kind crossing one or two regions: outside the regions the
// page looks as it did, and nothing drawn lies deeper inside them than what
// a stroke of it paints outside lets it (for a fill or a clip, not at all).
func TestRedactionCutsPathsAtTheRegions(t *testing.T) {
	rng := rand.New(rand.NewSource(38))
	num := func(v float64) string { return fmt.Sprintf("%.3f", v) }
	for i := range 400 {
		var regions []Rectangle
		for range 1 + rng.Intn(2) {
			x, y := 40+rng.Float64()*150, 40+rng.Float64()*150
			regions = append(regions, Rectangle{LLX: x, LLY: y, URX: x + 30 + rng.Float64()*90, URY: y + 30 + rng.Float64()*90})
		}
		// A ctm: turned, stretched, or none.
		ctm := identityMatrix()
		switch rng.Intn(3) {
		case 1:
			a, s := rng.Float64()*math.Pi, 0.5+rng.Float64()*1.5
			ctm = [6]float64{s * math.Cos(a), s * math.Sin(a), -s * math.Sin(a), s * math.Cos(a), 150 - 150*s*math.Cos(a) + 150*s*math.Sin(a), 150 - 150*s*math.Sin(a) - 150*s*math.Cos(a)}
		case 2:
			ctm = [6]float64{1.6, 0, 0.3, 0.7, -20, 40}
		}
		inv, _ := invertMatrix(ctm)
		pt := func() string {
			x, y := matApplyPoint(inv, 20+rng.Float64()*260, 20+rng.Float64()*260)
			return num(x) + " " + num(y)
		}
		var b strings.Builder
		width := 0.5 + rng.Float64()*7
		miter := 1 + rng.Float64()*9
		lineCap, lineJoin := rng.Intn(3), rng.Intn(3)
		fmt.Fprintf(&b, "%s w %s M %d J %d j ", num(width), num(miter), lineCap, lineJoin)
		switch rng.Intn(8) {
		case 0, 1:
			fmt.Fprintf(&b, "[%s %s] %s d ", num(2+rng.Float64()*8), num(1+rng.Float64()*6), num(rng.Float64()*5))
		case 2:
			b.WriteString("/Dashed gs ")
		}
		fmt.Fprintf(&b, "q %s %s %s %s %s %s cm ", num(ctm[0]), num(ctm[1]), num(ctm[2]), num(ctm[3]), num(ctm[4]), num(ctm[5]))
		for range 1 + rng.Intn(3) {
			if rng.Intn(6) == 0 {
				x, y := matApplyPoint(inv, 20+rng.Float64()*150, 20+rng.Float64()*150)
				fmt.Fprintf(&b, "%s %s %s %s re ", num(x), num(y), num(30+rng.Float64()*100), num(30+rng.Float64()*100))
				continue
			}
			fmt.Fprintf(&b, "%s m ", pt())
			for range 1 + rng.Intn(5) {
				if rng.Intn(2) == 0 {
					fmt.Fprintf(&b, "%s l ", pt())
				} else {
					fmt.Fprintf(&b, "%s %s %s c ", pt(), pt(), pt())
				}
			}
			if rng.Intn(2) == 0 {
				b.WriteString("h ")
			}
		}
		paints := []string{"S", "s", "f", "f*", "B", "B*", "b", "b*", "W f", "W* S", "W n 0.5 g 0 0 300 300 re f", "W* n /Sh0 sh"}
		paint := paints[rng.Intn(len(paints))]
		b.WriteString(paint + " Q")
		content := b.String()
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			_, p := paintedPage(t, content)
			before, err := renderFine(p)
			mustT(t, err)
			mustT(t, redactPageContent(p, quadsOf(regions), false, nil))
			data, err := p.contentStreams()
			mustT(t, err)
			// The middle of what two regions share is a point of theirs.
			shared := func(q trimPoint) bool {
				for a := range regions {
					for c := a + 1; c < len(regions); c++ {
						r := intersectRects(regions[a], regions[c])
						if math.Abs(q.x-(r.LLX+r.URX)/2) < 1e-6 && math.Abs(q.y-(r.LLY+r.URY)/2) < 1e-6 {
							return true
						}
					}
				}
				return false
			}
			// A stroke reaches in by half its width, or by its miter under a
			// miter join, or by its square cap; a corner it keeps is a
			// piece a thousandth of its width long.
			limit := 1e-6
			reach := 1.0
			if lineJoin == 0 {
				reach = miter
			}
			if lineCap == 2 {
				reach = math.Max(reach, math.Sqrt2)
			}
			op := strings.Fields(paint)[0]
			if op == "W" || op == "W*" {
				op = strings.Fields(paint)[1]
			}
			if strokes(op) {
				limit += width / 2 * maxScale(ctm) * reach * 1.002
			}
			if d, at := drawnDepth(t, data, regions, shared); d > limit {
				t.Errorf("a point %v lies %.3f inside the regions (at most %.3f)\n%s\n%s", at, d, limit, content, data)
			}
			if n, where := renderedDiff(t, before, p, regions, 40); n > 3 {
				t.Errorf("%d pixels outside the regions %v changed, first at %s\n%s\n%s", n, regions, where, content, data)
			}
		})
	}
}

// A shape that covers the hole four regions leave between them: what it
// fills there stays, though the part of its outline that goes round the hole
// is all inside the regions.
func TestRedactionKeepsTheFillOfAHoleBetweenRegions(t *testing.T) {
	regions := []Rectangle{
		{LLX: 50, LLY: 50, URX: 250, URY: 100}, {LLX: 50, LLY: 200, URX: 250, URY: 250},
		{LLX: 50, LLY: 50, URX: 100, URY: 250}, {LLX: 200, LLY: 50, URX: 250, URY: 250},
	}
	for _, content := range []string{
		"70 80 m 230 72 l 222 228 l 78 221 l h f",                      // all of it in the regions
		"70 80 m 230 72 l 222 228 l 78 221 l 70 80 l 10 10 l 20 5 l f", // and some outside
	} {
		_, p := paintedPage(t, content)
		before, err := renderFine(p)
		mustT(t, err)
		mustT(t, redactPageContent(p, quadsOf(regions), false, nil))
		data, err := p.contentStreams()
		mustT(t, err)
		if n, where := renderedDiff(t, before, p, regions, 40); n > 3 {
			t.Errorf("%d pixels outside the regions changed, first at %s\n%s", n, where, data)
		}
		for _, corner := range []string{"70 80", "230 72", "222 228", "78 221"} {
			if strings.Contains(string(data), corner) {
				t.Errorf("corner %s of the outline is still there: %s", corner, data)
			}
		}
	}
}

// A line of a region's box crossed outside the box divides nothing: a
// segment is cut only where it goes into a region.
func TestRedactionCutsASegmentOnlyAtTheRegion(t *testing.T) {
	regions := []Rectangle{{LLX: 100, LLY: 100, URX: 200, URY: 200}}
	_, p := paintedPage(t, "2 w 50 50 m 50 250 120 250 150 150 c 50 50 l S")
	mustT(t, redactPageContent(p, quadsOf(regions), false, nil))
	data, err := p.contentStreams()
	mustT(t, err)
	if !strings.Contains(string(data), "\n50 50 l\n") || strings.Count(string(data), " c\n") != 1 {
		t.Errorf("the curve is cut in more pieces than one going into the region:\n%s", data)
	}
}

// A matrix that cannot be inverted gives a clip no area: one that crosses a
// region lets nothing through, and leaves nothing of it in the file.
func TestRedactionDropsAClipWithNoArea(t *testing.T) {
	regions := []Rectangle{{LLX: 100, LLY: 90, URX: 200, URY: 110}}
	_, p := paintedPage(t, "q 1 0 0 0 0 100 cm 0 0 m 300 0 l 150 7 l h W n Q")
	mustT(t, redactPageContent(p, quadsOf(regions), false, nil))
	data, err := p.contentStreams()
	mustT(t, err)
	if strings.Contains(string(data), "150 7") {
		t.Errorf("a point inside the region is still there:\n%s", data)
	}
}

// An end of a stroke with a square cap, deeper in the region than half the
// width but less than its reach on the diagonal, paints a corner of the cap
// outside: the piece that ends there stays.
func TestRedactionKeepsAnEndWhoseCapReachesOut(t *testing.T) {
	regions := []Rectangle{{LLX: 100, LLY: 100, URX: 200, URY: 200}}
	_, p := paintedPage(t, "10 w 2 J 50 50 m 194 194 l S")
	mustT(t, redactPageContent(p, quadsOf(regions), false, nil))
	data, err := p.contentStreams()
	mustT(t, err)
	if !strings.Contains(string(data), "194 194 l") {
		t.Errorf("the end whose cap reaches out of the region is gone:\n%s", data)
	}
}

// A sharp corner deep in the region whose miter reaches out of it: the
// tip outside stays.
func TestRedactionKeepsAMiterThatReachesOut(t *testing.T) {
	regions := []Rectangle{{LLX: 100, LLY: 100, URX: 200, URY: 200}}
	_, p := paintedPage(t, "6 w 0 j 10 M 50 165 m 180 150 l 50 135 l S")
	before, err := renderFine(p)
	mustT(t, err)
	mustT(t, redactPageContent(p, quadsOf(regions), false, nil))
	data, err := p.contentStreams()
	mustT(t, err)
	if n, where := renderedDiff(t, before, p, regions, 40); n > 3 {
		t.Errorf("%d pixels outside the region changed, first at %s\n%s", n, where, data)
	}
	after, err := renderFine(p)
	mustT(t, err)
	if r, _, _, _ := after.At(2*201, 2*(300-150)).RGBA(); r>>8 > 100 {
		t.Errorf("the tip of the miter outside the region is gone:\n%s", data)
	}
}
