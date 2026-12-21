// SPDX-License-Identifier: MIT

package asposepdf

import (
	"math"
	"slices"
)

// A path that crosses a redaction region is drawn under a clip that leaves
// the region out, and that alone keeps its points in the file: a word set as
// outlines keeps the letters under the redaction (GHSA-wgqr-r96r-69vj point
// 1). So the subpaths that cross a region are cut at its edge first.
//
// What a fill or a clip covers outside the regions is what the winding
// numbers of the points there say. Of a closed subpath the part inside a
// region is replaced by a line between the same two points; one inside a
// convex region stays there, so the winding number of any point outside is
// the same, and the fill and the clip outside are too. A part that passes
// from one region into another goes through the middle of the two regions'
// common area: that point is a property of the regions, not of the path.
//
// A stroke paints within half the line width of the path, more at a corner
// under a miter join (the miter) and at an end under a square cap (half the
// width times √2); a round or bevel join and a round or butt cap stay within
// half the width (GHSA-v53f-qf8p-f9r4: every corner was taken for a miter and
// every end for a square cap).
// Of the part inside a region the stroke of which can reach out of it no
// point is taken; the rest is left out, and what stays is drawn as subpaths of
// their own, each one's dashes started where they were. A corner whose miter
// reaches out of the region is kept as two short lines that meet there.
//
// The clip that leaves the regions out is still drawn: it hides what the
// cut leaves inside them.

// trimPoint is a point.
type trimPoint struct{ x, y float64 }

func (p trimPoint) sub(q trimPoint) trimPoint { return trimPoint{p.x - q.x, p.y - q.y} }
func (p trimPoint) add(q trimPoint) trimPoint { return trimPoint{p.x + q.x, p.y + q.y} }
func (p trimPoint) scale(f float64) trimPoint { return trimPoint{p.x * f, p.y * f} }
func (p trimPoint) length() float64           { return math.Hypot(p.x, p.y) }
func (p trimPoint) mapped(m [6]float64) trimPoint {
	x, y := matApplyPoint(m, p.x, p.y)
	return trimPoint{x, y}
}
func lerpPoint(p, q trimPoint, t float64) trimPoint { return p.add(q.sub(p).scale(t)) }

// trimSeg is a segment of a path: a line from p[0] to p[1] (n 2), or a cubic
// Bézier curve with p[1] and p[2] for control points (n 4).
type trimSeg struct {
	p [4]trimPoint
	n int
}

func lineSeg(a, b trimPoint) trimSeg { return trimSeg{p: [4]trimPoint{a, b}, n: 2} }

func (s trimSeg) start() trimPoint { return s.p[0] }
func (s trimSeg) end() trimPoint   { return s.p[s.n-1] }

func (s trimSeg) mapped(m [6]float64) trimSeg {
	for i := 0; i < s.n; i++ {
		s.p[i] = s.p[i].mapped(m)
	}
	return s
}

// at returns the point of the segment at t.
func (s trimSeg) at(t float64) trimPoint {
	if s.n == 2 {
		return lerpPoint(s.p[0], s.p[1], t)
	}
	l, _ := s.splitAt(t)
	return l.p[3]
}

// splitAt splits a curve at t (de Casteljau).
func (s trimSeg) splitAt(t float64) (trimSeg, trimSeg) {
	if s.n == 2 {
		m := lerpPoint(s.p[0], s.p[1], t)
		return lineSeg(s.p[0], m), lineSeg(m, s.p[1])
	}
	a, b, c := lerpPoint(s.p[0], s.p[1], t), lerpPoint(s.p[1], s.p[2], t), lerpPoint(s.p[2], s.p[3], t)
	d, e := lerpPoint(a, b, t), lerpPoint(b, c, t)
	f := lerpPoint(d, e, t)
	return trimSeg{p: [4]trimPoint{s.p[0], a, d, f}, n: 4}, trimSeg{p: [4]trimPoint{f, e, c, s.p[3]}, n: 4}
}

// part returns the segment from t0 to t1.
func (s trimSeg) part(t0, t1 float64) trimSeg {
	if t1 < 1 {
		s, _ = s.splitAt(t1)
	}
	if t0 > 0 && t1 > 0 {
		_, s = s.splitAt(t0 / t1)
	}
	return s
}

// length returns the length of the segment, which places dashes: a curve is
// halved until its control polygon is close to its chord, at most
// maxLengthDepth times. Up to 24 times, a small loop took a millisecond
// (GHSA-v53f-qf8p-f9r4).
func (s trimSeg) length() float64 { return s.lengthDepth(0) }

const maxLengthDepth = 8

func (s trimSeg) lengthDepth(depth int) float64 {
	chord := s.end().sub(s.start()).length()
	if s.n == 2 {
		return chord
	}
	poly := s.p[1].sub(s.p[0]).length() + s.p[2].sub(s.p[1]).length() + s.p[3].sub(s.p[2]).length()
	if poly-chord <= 1e-9*(poly+1) || depth >= maxLengthDepth {
		return (2*chord + poly) / 3
	}
	l, r := s.splitAt(0.5)
	return l.lengthDepth(depth+1) + r.lengthDepth(depth+1)
}

// tangents returns the direction the segment leaves its start in, and the
// one it reaches its end in; zero for a segment of no length.
func (s trimSeg) tangents() (in, out trimPoint) {
	for i := 1; i < s.n; i++ {
		if d := s.p[i].sub(s.p[0]); d.length() > 0 {
			in = d
			break
		}
	}
	for i := s.n - 2; i >= 0; i-- {
		if d := s.p[s.n-1].sub(s.p[i]); d.length() > 0 {
			out = d
			break
		}
	}
	return in, out
}

// ops returns the operator that draws the segment from its start.
func (s trimSeg) op() contentOp {
	if s.n == 2 {
		return contentOp{Operator: "l", Operands: []pdfValue{s.p[1].x, s.p[1].y}}
	}
	return contentOp{Operator: "c", Operands: []pdfValue{s.p[1].x, s.p[1].y, s.p[2].x, s.p[2].y, s.p[3].x, s.p[3].y}}
}

// crossings returns the values of t in (0, 1) at which the segment crosses a
// vertical (vertical true) or horizontal line at v.
func (s trimSeg) crossings(v float64, vertical bool, ts []float64) []float64 {
	c := func(p trimPoint) float64 {
		if vertical {
			return p.x - v
		}
		return p.y - v
	}
	if s.n == 2 {
		a, b := c(s.p[0]), c(s.p[1])
		if (a < 0) != (b < 0) && a != b {
			ts = append(ts, a/(a-b))
		}
		return ts
	}
	// The polynomial in t, and the points where it turns: between them it
	// rises or falls, and a crossing is found by halving.
	p0, p1, p2, p3 := c(s.p[0]), c(s.p[1]), c(s.p[2]), c(s.p[3])
	a, b, cc, d := -p0+3*p1-3*p2+p3, 3*p0-6*p1+3*p2, -3*p0+3*p1, p0
	f := func(t float64) float64 { return ((a*t+b)*t+cc)*t + d }
	bounds := []float64{0}
	for _, r := range quadraticRoots(3*a, 2*b, cc) {
		if r > 0 && r < 1 {
			bounds = append(bounds, r)
		}
	}
	bounds = append(bounds, 1)
	slices.Sort(bounds)
	for i := 0; i+1 < len(bounds); i++ {
		lo, hi := bounds[i], bounds[i+1]
		flo, fhi := f(lo), f(hi)
		if flo == 0 || fhi == 0 || (flo < 0) == (fhi < 0) {
			if flo == 0 && lo > 0 {
				ts = append(ts, lo)
			}
			continue
		}
		for range 64 {
			mid := (lo + hi) / 2
			if fm := f(mid); (fm < 0) == (flo < 0) {
				lo, flo = mid, fm
			} else {
				hi = mid
			}
		}
		ts = append(ts, (lo+hi)/2)
	}
	return ts
}

// quadraticRoots returns the real roots of a t² + b t + c.
func quadraticRoots(a, b, c float64) []float64 {
	if math.Abs(a) < 1e-12*(math.Abs(b)+math.Abs(c)) || a == 0 {
		if b == 0 {
			return nil
		}
		return []float64{-c / b}
	}
	disc := b*b - 4*a*c
	if disc < 0 {
		return nil
	}
	q := -(b + math.Copysign(math.Sqrt(disc), b)) / 2
	roots := []float64{q / a}
	if q != 0 {
		roots = append(roots, c/q)
	}
	return roots
}

// trimSub is a subpath: where it starts, its segments, and whether it is
// closed.
type trimSub struct {
	start  trimPoint
	segs   []trimSeg
	closed bool
}

// trimSubpaths reads the subpaths of path-construction operators.
func trimSubpaths(ops []contentOp) []trimSub {
	var subs []trimSub
	var at trimPoint
	open := false // a subpath is under way and not closed
	begin := func(p trimPoint) {
		subs = append(subs, trimSub{start: p})
		at, open = p, true
	}
	add := func(s trimSeg) {
		if len(subs) == 0 {
			return // no current point: the operator does nothing
		}
		if !open {
			begin(at)
		}
		last := &subs[len(subs)-1]
		last.segs = append(last.segs, s)
		at = s.end()
	}
	for _, op := range ops {
		v := make([]float64, len(op.Operands))
		for i, o := range op.Operands {
			v[i] = operandFloat(o)
		}
		p := func(i int) trimPoint { return trimPoint{v[i], v[i+1]} }
		switch op.Operator {
		case "m":
			if len(v) >= 2 {
				begin(p(0))
			}
		case "l":
			if len(v) >= 2 {
				add(lineSeg(at, p(0)))
			}
		case "c":
			if len(v) >= 6 {
				add(trimSeg{p: [4]trimPoint{at, p(0), p(2), p(4)}, n: 4})
			}
		case "v":
			if len(v) >= 4 {
				add(trimSeg{p: [4]trimPoint{at, at, p(0), p(2)}, n: 4})
			}
		case "y":
			if len(v) >= 4 {
				add(trimSeg{p: [4]trimPoint{at, p(0), p(2), p(2)}, n: 4})
			}
		case "re":
			if len(v) >= 4 {
				x, y, w, h := v[0], v[1], v[2], v[3]
				begin(trimPoint{x, y})
				add(lineSeg(at, trimPoint{x + w, y}))
				add(lineSeg(at, trimPoint{x + w, y + h}))
				add(lineSeg(at, trimPoint{x, y + h}))
				subs[len(subs)-1].closed = true
				at, open = trimPoint{x, y}, false
			}
		case "h":
			if open {
				subs[len(subs)-1].closed = true
				at, open = subs[len(subs)-1].start, false
			}
		}
	}
	return subs
}

// ops returns the operators that draw the subpath.
func (s trimSub) ops() []contentOp {
	ops := []contentOp{{Operator: "m", Operands: []pdfValue{s.start.x, s.start.y}}}
	for _, seg := range s.segs {
		ops = append(ops, seg.op())
	}
	if s.closed {
		ops = append(ops, contentOp{Operator: "h"})
	}
	return ops
}

// trimPiece is a part of a segment that does not cross the edge of a
// rectangle: in is the index of a rectangle it lies in, -1 for none.
type trimPiece struct {
	seg    trimSeg // in user space
	in     int
	at     int     // the index of the segment it is part of
	t0, t1 float64 // where it starts and ends on that segment
}

// pieces cuts the segments where they cross the edges of rects, which are in
// the space ctm leads to, and says of each piece which rectangle it is in.
func pieces(segs []trimSeg, ctm [6]float64, rects []Rectangle) []trimPiece {
	var out []trimPiece
	for i, seg := range segs {
		dev := seg.mapped(ctm)
		ts := []float64{0, 1}
		for _, r := range rects {
			ts = dev.crossings(r.LLX, true, ts)
			ts = dev.crossings(r.URX, true, ts)
			ts = dev.crossings(r.LLY, false, ts)
			ts = dev.crossings(r.URY, false, ts)
		}
		slices.Sort(ts)
		ts = slices.Compact(ts)
		prev := -1
		first := len(out)
		for k := 0; k+1 < len(ts); k++ {
			t0, t1 := ts[k], ts[k+1]
			if t1-t0 < 1e-12 {
				continue
			}
			in := rectHolding(dev.at((t0+t1)/2), rects, prev)
			// A line of a rectangle crossed outside it divides nothing:
			// the piece goes on, so that a curve is cut only where it
			// has to be.
			if last := len(out) - 1; last >= first && out[last].in == in {
				out[last].t1 = t1
			} else {
				out = append(out, trimPiece{in: in, at: i, t0: t0, t1: t1})
			}
			prev = in
		}
		for k := first; k < len(out); k++ {
			out[k].seg = seg.part(out[k].t0, out[k].t1)
		}
	}
	return out
}

// rectHolding returns the index of a rectangle p lies strictly inside, prefer
// when it does; -1 for none.
func rectHolding(p trimPoint, rects []Rectangle, prefer int) int {
	inside := func(r Rectangle) bool { return p.x > r.LLX && p.x < r.URX && p.y > r.LLY && p.y < r.URY }
	if prefer >= 0 && inside(rects[prefer]) {
		return prefer
	}
	for i, r := range rects {
		if inside(r) {
			return i
		}
	}
	return -1
}

// regionRects returns the boxes of the regions, each shrunk by inset; one
// that shrinks to nothing is left out.
func regionRects(regions []QuadPoint, inset float64) []Rectangle {
	var rects []Rectangle
	for _, q := range regions {
		x0, y0, x1, y1 := boundsOfQuad(q)
		r := Rectangle{LLX: x0 + inset, LLY: y0 + inset, URX: x1 - inset, URY: y1 - inset}
		if r.LLX < r.URX && r.LLY < r.URY {
			rects = append(rects, r)
		}
	}
	return rects
}

// areaOps returns the subpath for a fill or a clip, cut at the edges of
// rects; changed is false when it does not cross them.
func (s trimSub) areaOps(ctm, inv [6]float64, rects []Rectangle) (ops []contentOp, changed bool) {
	segs := slices.Clone(s.segs)
	if len(segs) > 0 && segs[len(segs)-1].end() != s.start {
		segs = append(segs, lineSeg(segs[len(segs)-1].end(), s.start)) // a fill closes it
	}
	ps := pieces(segs, ctm, rects)
	first := slices.IndexFunc(ps, func(p trimPiece) bool { return p.in < 0 })
	if !slices.ContainsFunc(ps, func(p trimPiece) bool { return p.in >= 0 }) {
		return nil, false
	}
	// The middle of the area two rectangles share, in user space.
	through := func(a, b int) trimPoint {
		c := intersectRects(rects[a], rects[b])
		return trimPoint{(c.LLX + c.URX) / 2, (c.LLY + c.URY) / 2}.mapped(inv)
	}
	if first < 0 {
		// All of it lies inside: of a loop around a hole between regions,
		// the way it goes round, through what the regions share.
		var ways []trimPoint
		for i, p := range ps {
			if next := ps[(i+1)%len(ps)].in; next != p.in {
				ways = append(ways, through(p.in, next))
			}
		}
		if len(ways) < 3 {
			return nil, true
		}
		sub := trimSub{start: ways[0], closed: true}
		for i := 1; i < len(ways); i++ {
			sub.segs = append(sub.segs, lineSeg(ways[i-1], ways[i]))
		}
		return sub.ops(), true
	}
	ps = append(ps[first:], ps[:first]...)
	sub := trimSub{start: ps[0].seg.start(), closed: true}
	at := sub.start
	to := func(p trimPoint) {
		sub.segs = append(sub.segs, lineSeg(at, p))
		at = p
	}
	for i, p := range ps {
		if p.in < 0 {
			sub.segs = append(sub.segs, p.seg)
			at = p.seg.end()
			continue
		}
		if i > 0 && ps[i-1].in >= 0 && ps[i-1].in != p.in {
			to(through(ps[i-1].in, p.in))
		}
		if i+1 == len(ps) || ps[i+1].in < 0 {
			to(p.seg.end())
		}
	}
	return sub.ops(), true
}

// strokeGroup is a part of a subpath drawn with a stroke of its own, and how
// far along the subpath it starts, for its dashes.
type strokeGroup struct {
	sub  trimSub
	from float64
}

// pen is what a stroke needs of the graphics state: half the line width in
// user space and the most a unit of it becomes under the ctm, the miter limit,
// the cap and the join, and the dashes.
type pen struct {
	halfWidth, scale, miterLimit float64
	cap                          LineCap
	join                         LineJoin
	dashed                       bool
}

// endReach returns how far the stroke of an end reaches from it, in the space
// of the regions: half the width, times √2 for a square cap. Dashes have ends
// anywhere along the path.
func (pn pen) endReach() float64 {
	half := pn.halfWidth * pn.scale
	if pn.cap == LineCapSquare {
		return half * math.Sqrt2
	}
	return half
}

// strokeGroups returns the parts of the subpath a stroke draws outside the
// regions; changed is false when the subpath stays as it is.
func (s trimSub) strokeGroups(ctm [6]float64, regions []QuadPoint, pn pen) (groups []strokeGroup, changed bool) {
	// What a stroke of a point deeper than this paints is in the region.
	inner := regionRects(regions, pn.endReach())
	outer := regionRects(regions, 0)
	dev := s.start.mapped(ctm)
	if len(s.segs) == 0 {
		// A dot, drawn by a round or a square cap.
		if rectHolding(dev, inner, -1) >= 0 {
			return nil, true
		}
		return nil, false
	}
	segs := slices.Clone(s.segs)
	if s.closed && segs[len(segs)-1].end() != s.start {
		segs = append(segs, lineSeg(segs[len(segs)-1].end(), s.start))
	}
	ps := pieces(segs, ctm, inner)
	if !slices.ContainsFunc(ps, func(p trimPiece) bool { return p.in >= 0 }) {
		return nil, false
	}
	// How far along each segment starts, for dashes only: measuring is the
	// most of the work (GHSA-v53f-qf8p-f9r4).
	starts := make([]float64, len(segs)+1)
	if pn.dashed {
		for i, seg := range segs {
			starts[i+1] = starts[i] + seg.length()
		}
	}
	// The groups of pieces left: one runs on over the corners in it.
	var cur *strokeGroup
	for _, p := range ps {
		if p.in >= 0 {
			cur = nil
			continue
		}
		if cur == nil {
			from := starts[p.at]
			if p.t0 > 0 && pn.dashed {
				from += segs[p.at].part(0, p.t0).length()
			}
			groups = append(groups, strokeGroup{sub: trimSub{start: p.seg.start()}, from: from})
			cur = &groups[len(groups)-1]
		}
		cur.sub.segs = append(cur.sub.segs, p.seg)
	}
	// A closed subpath whose start is outside: the last group goes on into
	// the first, over the corner at the start. Dashes begin again there.
	if s.closed && !pn.dashed && len(groups) > 1 && ps[0].in < 0 && ps[len(ps)-1].in < 0 {
		last := groups[len(groups)-1]
		last.sub.segs = append(last.sub.segs, groups[0].sub.segs...)
		groups = append([]strokeGroup{last}, groups[1:len(groups)-1]...)
	}
	// The corners left out whose miter reaches out of the region. The
	// pieces come in the order of the segments: the first and the last of
	// each are the ones beside its corners. Looking for them among all of
	// them for each corner made the walk quadratic (GHSA-v53f-qf8p-f9r4).
	n := len(segs)
	first, last := make([]int, n), make([]int, n)
	for i := range n {
		first[i], last[i] = -1, -1
	}
	for k, p := range ps {
		if first[p.at] < 0 {
			first[p.at] = k
		}
		last[p.at] = k
	}
	for i := range n {
		j := i + 1
		if j == n {
			if !s.closed {
				break
			}
			j = 0
		}
		v := segs[i].end()
		if !cornerLeftOut(ps, last[i], first[j]) {
			continue
		}
		_, tin := segs[i].tangents()
		tout, _ := segs[j].tangents()
		if miterReach(tin, tout, pn) <= depthIn(v.mapped(ctm), outer) {
			continue
		}
		e := math.Max(pn.halfWidth, 0.5) * 1e-3
		a, b := v.sub(unitVector(tin).scale(e)), v.add(unitVector(tout).scale(e))
		groups = append(groups, strokeGroup{
			sub:  trimSub{start: a, segs: []trimSeg{lineSeg(a, v), lineSeg(v, b)}},
			from: starts[i+1] - e,
		})
	}
	return groups, true
}

// cornerLeftOut reports whether the corner between pieces before and after,
// the last of one segment and the first of the next, is left out: either is.
func cornerLeftOut(ps []trimPiece, before, after int) bool {
	return before >= 0 && after >= 0 && (ps[before].in >= 0 || ps[after].in >= 0)
}

// miterReach returns how far the join of a corner between directions in and
// out may reach from it, in the space of the regions: half the width for a
// round or a bevel join, the miter for a miter join unless it is beveled.
func miterReach(in, out trimPoint, pn pen) float64 {
	half := pn.halfWidth * pn.scale
	if pn.join != LineJoinMiter {
		return half
	}
	li, lo := in.length(), out.length()
	if li == 0 || lo == 0 {
		return half * math.Max(pn.miterLimit, 1)
	}
	// The miter is half the width over the cosine of half the turn.
	cos := (in.x*out.x + in.y*out.y) / (li * lo)
	ratio := 1 / math.Sqrt(math.Max((1+cos)/2, 0))
	if ratio > pn.miterLimit || math.IsInf(ratio, 0) {
		return half // beveled
	}
	return half * ratio
}

// depthIn returns how far p lies inside the rectangles: the most of its
// distances to the edges of one it is in.
func depthIn(p trimPoint, rects []Rectangle) float64 {
	depth := 0.0
	for _, r := range rects {
		if p.x >= r.LLX && p.x <= r.URX && p.y >= r.LLY && p.y <= r.URY {
			depth = math.Max(depth, math.Min(math.Min(p.x-r.LLX, r.URX-p.x), math.Min(p.y-r.LLY, r.URY-p.y)))
		}
	}
	return depth
}

func unitVector(p trimPoint) trimPoint {
	if l := p.length(); l > 0 {
		return p.scale(1 / l)
	}
	return p
}

// maxScale returns the most a unit length becomes under m: its larger
// singular value.
func maxScale(m [6]float64) float64 {
	a, b, c, d := m[0], m[1], m[2], m[3]
	sum := a*a + b*b + c*c + d*d
	det := a*d - b*c
	return math.Sqrt((sum + math.Sqrt(math.Max(sum*sum-4*det*det, 0))) / 2)
}
