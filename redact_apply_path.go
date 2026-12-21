// SPDX-License-Identifier: MIT

package asposepdf

import (
	"math"
	"slices"
)

// rewritePathOperatorsInStream removes from a content stream what its path
// painting operators and sh paint inside the redact regions. What lies
// entirely inside is dropped; what crosses a region is drawn under a clip that
// leaves the region out; the rest passes through unchanged.
//
// The path-construction operators (m, l, c, v, y, re, h) are held back until
// the operator that paints the path, and judged by the bounding box of its
// points. Of a path that crosses a region the subpaths inside it are left out:
// in a line of text drawn as outlines those are letters. A path may clip as
// well (W, W*), and the outline is there to be read then too, whatever is
// painted through it: inside the regions it becomes a clip of no area, for
// nothing drawn under it is left.
//
// sh has no path: it fills the clip in effect (ISO 32000-1 §8.7.4.2), which is
// followed by bounding boxes from bound on, the box of the page or the form.
// bound is nil when that is not known. objects and resources are for the
// /BBox of a shading and the line width of a graphics state.
func rewritePathOperatorsInStream(data []byte, regions []QuadPoint, objects map[int]*pdfObject, resources pdfDict, bound *Rectangle) ([]byte, error) {
	if len(regions) == 0 {
		return data, nil
	}
	ops, err := parseContentStream(data)
	if err != nil {
		return nil, err
	}

	now := paintState{ctm: identityMatrix(), clip: bound, lineWidth: 1, miterLimit: 10}
	var saved []paintState
	var path heldPath
	out := make([]contentOp, 0, len(ops))

	// release emits a path nothing has painted: a q, Q or cm stands where none
	// may, or the stream ends.
	release := func() {
		out = path.emit(out)
		path = heldPath{}
	}

	for _, op := range ops {
		switch op.Operator {
		case "q":
			release()
			saved = append(saved, now)
			out = append(out, op)

		case "Q":
			release()
			if n := len(saved); n > 0 {
				now, saved = saved[n-1], saved[:n-1]
			}
			out = append(out, op)

		case "cm":
			release()
			if m, ok := readCMMatrix(op.Operands); ok {
				now.ctm = matMul(m, now.ctm)
			}
			out = append(out, op)

		case "m", "l", "c", "v", "y", "re", "h":
			path.add(op, now.ctm)

		case "W", "W*":
			if len(path.subpaths) == 0 {
				out = append(out, op)
				continue
			}
			path.clip = op.Operator

		case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*", "n":
			out = now.paint(out, op, path, regions)
			if path.clip != "" && path.hasPoints {
				now.narrow(path.box)
			}
			path = heldPath{}

		case "sh":
			out = now.shade(out, op, shadingBBox(objects, resources, op), regions)

		case "w":
			if len(op.Operands) > 0 {
				now.lineWidth = operandFloat(op.Operands[0])
			}
			out = append(out, op)

		case "M":
			if len(op.Operands) > 0 {
				now.miterLimit = operandFloat(op.Operands[0])
			}
			out = append(out, op)

		case "J":
			if len(op.Operands) > 0 {
				now.lineCap = LineCap(toInt(op.Operands[0]))
			}
			out = append(out, op)

		case "j":
			if len(op.Operands) > 0 {
				now.lineJoin = LineJoin(toInt(op.Operands[0]))
			}
			out = append(out, op)

		case "d":
			if len(op.Operands) >= 2 {
				now.setDash(op.Operands[0], op.Operands[1])
			}
			out = append(out, op)

		case "gs":
			if len(op.Operands) > 0 {
				now.setState(objects, resources, operandName(op.Operands[0]))
			}
			out = append(out, op)

		default:
			// An operator that has no place between a path and its paint is
			// emitted before the path, which does not depend on it.
			out = append(out, op)
		}
	}
	release()
	return serializeContentOps(out), nil
}

// heldPath is a path under construction.
type heldPath struct {
	subpaths []heldSubpath
	clip     string // W or W* when the path clips too
	pointBox        // of all the subpaths
}

// heldSubpath is an m or an re with what follows it up to the next one.
type heldSubpath struct {
	ops []contentOp
	pointBox
}

// pointBox is the bounding box of points, control points included, in the
// space of the regions.
type pointBox struct {
	hasPoints bool
	box       Rectangle
}

func (b *pointBox) include(x, y float64) {
	r := Rectangle{LLX: x, LLY: y, URX: x, URY: y}
	if b.hasPoints {
		r = unionRect(b.box, r)
	}
	b.box, b.hasPoints = r, true
}

func (p *heldPath) add(op contentOp, ctm [6]float64) {
	if len(p.subpaths) == 0 || op.Operator == "m" || op.Operator == "re" {
		p.subpaths = append(p.subpaths, heldSubpath{})
	}
	sub := &p.subpaths[len(p.subpaths)-1]
	sub.ops = append(sub.ops, op)
	eachPoint(op, ctm, func(x, y float64) {
		sub.include(x, y)
		p.include(x, y)
	})
}

// eachPoint calls f with the points of a path operator, control points
// included, mapped through m.
func eachPoint(op contentOp, m [6]float64, f func(x, y float64)) {
	point := func(x, y float64) { f(matApplyPoint(m, x, y)) }
	v := make([]float64, len(op.Operands))
	for i, operand := range op.Operands {
		v[i] = operandFloat(operand)
	}
	if op.Operator == "re" {
		if len(v) >= 4 {
			point(v[0], v[1])
			point(v[0]+v[2], v[1])
			point(v[0]+v[2], v[1]+v[3])
			point(v[0], v[1]+v[3])
		}
		return
	}
	for i := 0; i+1 < len(v); i += 2 {
		point(v[i], v[i+1])
	}
}

// leaveOut drops the subpaths that lie inside the regions.
func (p *heldPath) leaveOut(regions []QuadPoint) {
	p.subpaths = slices.DeleteFunc(p.subpaths, func(s heldSubpath) bool {
		return classifyBbox(s.box.LLX, s.box.LLY, s.box.URX, s.box.URY, regions) == dropDo
	})
}

// emit writes the path out, as a clipping path if it is one.
func (p *heldPath) emit(out []contentOp) []contentOp {
	for _, s := range p.subpaths {
		out = append(out, s.ops...)
	}
	if p.clip != "" {
		if len(p.subpaths) == 0 {
			out = append(out, reOp(0, 0, 0, 0)) // lets nothing through
		}
		out = append(out, contentOp{Operator: p.clip})
	}
	return out
}

// paintState is the part of the graphics state that says where painting goes.
type paintState struct {
	ctm                   [6]float64
	clip                  *Rectangle // a box around the clip, nil when none is known
	lineWidth, miterLimit float64
	lineCap               LineCap
	lineJoin              LineJoin
	dash                  []float64 // the dash array, nil for a solid line
	dashPhase             float64
}

// narrow intersects the clip with the box of a clipping path.
func (s *paintState) narrow(r Rectangle) {
	if s.clip != nil {
		r = intersectRects(r, *s.clip)
	}
	s.clip = &r
}

// setState takes the line width, cap, join, miter limit and dashes of a named
// graphics state.
func (s *paintState) setState(objects map[int]*pdfObject, resources pdfDict, name string) {
	states, _ := resolveRefToDict(objects, resources["/ExtGState"])
	state, _ := resolveRefToDict(objects, states[name])
	if v := resolveRef(objects, state["/LW"]); v != nil {
		s.lineWidth = operandFloat(v)
	}
	if v := resolveRef(objects, state["/ML"]); v != nil {
		s.miterLimit = operandFloat(v)
	}
	if v := resolveRef(objects, state["/LC"]); v != nil {
		s.lineCap = LineCap(toInt(v))
	}
	if v := resolveRef(objects, state["/LJ"]); v != nil {
		s.lineJoin = LineJoin(toInt(v))
	}
	if d, ok := resolveRef(objects, state["/D"]).(pdfArray); ok && len(d) == 2 {
		s.setDash(resolveRef(objects, d[0]), resolveRef(objects, d[1]))
	}
}

// setDash takes the dash array and phase of a d operator or a /D entry.
func (s *paintState) setDash(array, phase pdfValue) {
	arr, _ := array.(pdfArray)
	s.dash = nil
	for _, v := range arr {
		s.dash = append(s.dash, operandFloat(v))
	}
	s.dashPhase = operandFloat(phase)
}

// paint emits the held path with its painting operator, as far as the regions
// leave it.
func (s *paintState) paint(out []contentOp, op contentOp, path heldPath, regions []QuadPoint) []contentOp {
	kind := keepDo
	// Half the width of the line, and how far its joins and caps may reach.
	half, reach := 0.0, 0.0
	if path.hasPoints {
		kind = classifyBbox(path.box.LLX, path.box.LLY, path.box.URX, path.box.URY, regions)
		if strokes(op.Operator) {
			half = s.halfLine()
			reach = half * math.Max(s.miterLimit, 2)
		}
		// A broad line beside a region covers part of it. A thin one that
		// runs along the edge is left whole.
		if b := path.box; kind == keepDo && half > 1 &&
			classifyBbox(b.LLX-half, b.LLY-half, b.URX+half, b.URY+half, regions) != keepDo {
			kind = clipDo
		}
	}
	if kind == clipDo {
		if path.leaveOut(regions); len(path.subpaths) == 0 {
			kind = dropDo
		} else if op.Operator == "n" {
			// It paints nothing: what is left is the clip, cut at the
			// regions.
			return append(path.emitArea(out, s.ctm, regions), op)
		}
	}
	var clip []contentOp
	if kind == clipDo {
		var ok bool
		if clip, ok = clipOutside(path.box, reach, s.ctm, regions); !ok {
			kind = dropDo
		}
	}
	switch kind {
	case keepDo:
		return append(path.emit(out), op)
	case clipDo:
		out = append(out, contentOp{Operator: "q"})
		out = append(out, clip...)
		out = append(s.trimmedPaint(out, op, path, regions), contentOp{Operator: "Q"})
	case dropDo:
		path.subpaths = nil
	}
	if path.clip != "" {
		out = append(path.emitArea(out, s.ctm, regions), contentOp{Operator: "n"})
	}
	return out
}

// trimmedPaint emits the path with its painting operator, the subpaths that
// cross a region cut at its edge (redact_path_trim.go): a fill with what lies
// inside the regions closed off along them, a stroke with what it paints
// only inside them left out.
func (s *paintState) trimmedPaint(out []contentOp, op contentOp, path heldPath, regions []QuadPoint) []contentOp {
	fill := map[string]string{"f": "f", "F": "f", "f*": "f*", "B": "f", "b": "f", "B*": "f*", "b*": "f*"}[op.Operator]
	var area []contentOp
	areaCut := false
	if fill != "" {
		area, areaCut = path.areaOps(s.ctm, regions)
	}
	var plain []contentOp
	var groups []strokeGroup
	strokeCut := false
	if strokes(op.Operator) {
		closed := path
		if op.Operator == "s" || op.Operator == "b" || op.Operator == "b*" {
			// The operator closes the last subpath.
			closed.subpaths = slices.Clone(path.subpaths)
			last := &closed.subpaths[len(closed.subpaths)-1]
			last.ops = append(slices.Clone(last.ops), contentOp{Operator: "h"})
		}
		plain, groups, strokeCut = closed.strokeParts(s.ctm, regions, s.pen())
	}
	if !areaCut && !strokeCut {
		return append(path.emit(out), op)
	}
	if fill != "" && len(area) > 0 {
		out = append(append(out, area...), contentOp{Operator: fill})
	}
	if !strokes(op.Operator) {
		return out
	}
	dashed := s.pen().dashed
	if !dashed {
		for _, g := range groups {
			plain = append(plain, g.sub.ops()...)
		}
	}
	if len(plain) > 0 {
		out = append(append(out, plain...), contentOp{Operator: "S"})
	}
	if dashed {
		// Each part with its dashes where they were: a subpath starts them
		// anew.
		for _, g := range groups {
			out = append(out, contentOp{Operator: "q"}, s.dashOp(g.from))
			out = append(append(out, g.sub.ops()...), contentOp{Operator: "S"}, contentOp{Operator: "Q"})
		}
	}
	return out
}

// areaOps returns the path for a fill or a clip with the subpaths that cross
// a region cut at its edge; cut is false when none does.
func (p *heldPath) areaOps(ctm [6]float64, regions []QuadPoint) (ops []contentOp, cut bool) {
	inv, ok := invertMatrix(ctm)
	if !ok {
		return nil, true // a path with no area: nothing to fill or clip to
	}
	rects := regionRects(regions, 0)
	for _, held := range p.subpaths {
		var mine []contentOp
		changed := false
		for _, sub := range trimSubpaths(held.ops) {
			o, c := sub.areaOps(ctm, inv, rects)
			if !c {
				o = sub.ops()
			}
			mine = append(mine, o...)
			changed = changed || c
		}
		if !changed {
			mine = held.ops
		}
		ops = append(ops, mine...)
		cut = cut || changed
	}
	return ops, cut
}

// emitArea writes the path out for a clip, cut as areaOps cuts it.
func (p *heldPath) emitArea(out []contentOp, ctm [6]float64, regions []QuadPoint) []contentOp {
	if len(p.subpaths) == 0 {
		return p.emit(out)
	}
	ops, cut := p.areaOps(ctm, regions)
	if !cut {
		return p.emit(out)
	}
	out = append(out, ops...)
	if p.clip != "" {
		if len(ops) == 0 {
			out = append(out, reOp(0, 0, 0, 0)) // lets nothing through
		}
		out = append(out, contentOp{Operator: p.clip})
	}
	return out
}

// strokeParts returns for a stroke the subpaths that stay as they are (plain)
// and the parts of the others; cut is false when all stay.
func (p *heldPath) strokeParts(ctm [6]float64, regions []QuadPoint, pn pen) (plain []contentOp, groups []strokeGroup, cut bool) {
	for _, held := range p.subpaths {
		var mine []contentOp
		changed := false
		for _, sub := range trimSubpaths(held.ops) {
			g, c := sub.strokeGroups(ctm, regions, pn)
			if c {
				groups = append(groups, g...)
				changed = true
			} else {
				mine = append(mine, sub.ops()...)
			}
		}
		if !changed {
			mine = held.ops
		}
		plain = append(plain, mine...)
		cut = cut || changed
	}
	return plain, groups, cut
}

// pen returns what a stroke needs of the graphics state.
func (s *paintState) pen() pen {
	dashed := false
	for _, v := range s.dash {
		dashed = dashed || v > 0
	}
	return pen{halfWidth: math.Abs(s.lineWidth) / 2, scale: maxScale(s.ctm), miterLimit: s.miterLimit,
		cap: s.lineCap, join: s.lineJoin, dashed: dashed}
}

// dashOp returns the operator that sets the dashes of the graphics state,
// begun from further along them.
func (s *paintState) dashOp(from float64) contentOp {
	arr := make(pdfArray, len(s.dash))
	for i, v := range s.dash {
		arr[i] = v
	}
	return contentOp{Operator: "d", Operands: []pdfValue{arr, s.dashPhase + from}}
}

// halfLine returns half the width of a line, in the space of the regions.
func (s *paintState) halfLine() float64 {
	return s.lineWidth / 2 * math.Max(math.Hypot(s.ctm[0], s.ctm[1]), math.Hypot(s.ctm[2], s.ctm[3]))
}

// everywhere returns the box of the clip, or one around anything that may be
// painted when none is known.
func (s *paintState) everywhere(regions []QuadPoint) Rectangle {
	if s.clip != nil {
		return *s.clip
	}
	// Any page is smaller than this (ISO 32000-1 Annex C).
	x0, y0, x1, y1 := boundsOfQuads(regions)
	return Rectangle{LLX: x0 - 14400, LLY: y0 - 14400, URX: x1 + 14400, URY: y1 + 14400}
}

// strokes reports whether a path-painting operator strokes the path.
func strokes(operator string) bool {
	switch operator {
	case "S", "s", "B", "B*", "b", "b*":
		return true
	}
	return false
}

// shade emits an sh as far as the regions leave it. bbox is the /BBox of the
// shading, in the space sh is in, or nil.
func (s *paintState) shade(out []contentOp, op contentOp, bbox *Rectangle, regions []QuadPoint) []contentOp {
	area := *s
	if bbox != nil {
		var p heldPath
		p.add(reOp(bbox.LLX, bbox.LLY, bbox.URX-bbox.LLX, bbox.URY-bbox.LLY), s.ctm)
		area.narrow(p.box)
	}
	kind := clipDo
	if c := area.clip; c != nil {
		kind = classifyBbox(c.LLX, c.LLY, c.URX, c.URY, regions)
	} else {
		all := s.everywhere(regions)
		area.clip = &all
	}
	switch kind {
	case keepDo:
		return append(out, op)
	case clipDo:
		if clip, ok := clipOutside(*area.clip, 0, s.ctm, regions); ok {
			out = append(out, contentOp{Operator: "q"})
			out = append(out, clip...)
			out = append(out, op, contentOp{Operator: "Q"})
		}
	}
	return out
}

// shadingBBox returns the /BBox of the shading an sh names, nil without one.
func shadingBBox(objects map[int]*pdfObject, resources pdfDict, op contentOp) *Rectangle {
	if len(op.Operands) == 0 {
		return nil
	}
	shadings, _ := resolveRefToDict(objects, resources["/Shading"])
	var dict pdfDict
	switch v := resolveRef(objects, shadings[operandName(op.Operands[0])]).(type) {
	case pdfDict:
		dict = v
	case *pdfStream:
		dict = v.Dict
	}
	b := shFloats(objects, dict["/BBox"])
	if len(b) != 4 {
		return nil
	}
	return &Rectangle{LLX: b[0], LLY: b[1], URX: b[2], URY: b[3]}
}

// clipOutside returns the operators that clip to what is outside the regions,
// for something painted under ctm within reach of box. The box and the regions
// are in the space ctm leads to, and the operators are for where they stand,
// with ctm in effect. Each region is a clip of its own, a rectangle around
// everything with the region as a hole in it (even-odd, ISO 32000-1
// §8.5.3.3.3): in one path, what two regions share would be open again.
//
// ok is false when ctm does not invert: what is painted has no area then; and
// when the clip in the space of ctm is past what a number holds.
func clipOutside(box Rectangle, reach float64, ctm [6]float64, regions []QuadPoint) (ops []contentOp, ok bool) {
	inv, ok := invertMatrix(ctm)
	if !ok {
		return nil, false
	}
	// Past the edges, for a renderer that smooths the clip's edge.
	reach += 1 + (box.URX-box.LLX+box.URY-box.LLY)/100
	outer := Rectangle{LLX: box.LLX - reach, LLY: box.LLY - reach, URX: box.URX + reach, URY: box.URY + reach}
	// No further than any page goes (ISO 32000-1 Annex C): the joins of a
	// broad line with a large miter limit reach past what a number holds,
	// or so far that a renderer draws nothing under the clip.
	x0, y0, x1, y1 := boundsOfQuads(regions)
	outer = intersectRects(outer, Rectangle{LLX: x0 - 14400, LLY: y0 - 14400, URX: x1 + 14400, URY: y1 + 14400})
	for _, q := range regions {
		x0, y0, x1, y1 := boundsOfQuad(q)
		hole := intersectRects(outer, Rectangle{LLX: x0, LLY: y0, URX: x1, URY: y1})
		if hole.LLX >= hole.URX || hole.LLY >= hole.URY {
			continue
		}
		ops = append(ops, rectangleOps(outer, inv)...)
		ops = append(ops, rectangleOps(hole, inv)...)
		ops = append(ops, contentOp{Operator: "W*"}, contentOp{Operator: "n"})
	}
	// A number the content cannot hold, under a ctm close to having no
	// inverse, was written as 0: a clip of no area, which took what is
	// outside the regions with it (GitHub issue #38 point 7). Such a thing
	// has no clip to draw it under.
	for _, op := range ops {
		for _, v := range op.Operands {
			if f, isReal := v.(float64); isReal && nonFinite(f) {
				return nil, false
			}
		}
	}
	return ops, true
}

// rectangleOps returns the path of r mapped through m: a rectangle, or four
// lines where m turns it.
func rectangleOps(r Rectangle, m [6]float64) []contentOp {
	if m[1] == 0 && m[2] == 0 {
		x0, y0 := matApplyPoint(m, r.LLX, r.LLY)
		x1, y1 := matApplyPoint(m, r.URX, r.URY)
		return []contentOp{reOp(math.Min(x0, x1), math.Min(y0, y1), math.Abs(x1-x0), math.Abs(y1-y0))}
	}
	var ops []contentOp
	for i, c := range [4][2]float64{{r.LLX, r.LLY}, {r.URX, r.LLY}, {r.URX, r.URY}, {r.LLX, r.URY}} {
		x, y := matApplyPoint(m, c[0], c[1])
		operator := "l"
		if i == 0 {
			operator = "m"
		}
		ops = append(ops, contentOp{Operator: operator, Operands: []pdfValue{x, y}})
	}
	return append(ops, contentOp{Operator: "h"})
}

// boundsOfQuads returns the bounding box of all the quads.
func boundsOfQuads(quads []QuadPoint) (minX, minY, maxX, maxY float64) {
	for i, q := range quads {
		x0, y0, x1, y1 := boundsOfQuad(q)
		if i == 0 {
			minX, minY, maxX, maxY = x0, y0, x1, y1
			continue
		}
		minX, minY = math.Min(minX, x0), math.Min(minY, y0)
		maxX, maxY = math.Max(maxX, x1), math.Max(maxY, y1)
	}
	return
}

// classifyBbox classifies an axis-aligned bounding box (minX, minY, maxX, maxY)
// against the given redact regions and returns the appropriate doActionKind.
//
// Returns keepDo if the bbox doesn't intersect any region, dropDo if it's
// covered by one of them or by several together, or clipDo for partial overlap.
func classifyBbox(minX, minY, maxX, maxY float64, regions []QuadPoint) doActionKind {
	anyIntersect := false
	for _, q := range regions {
		rMinX, rMinY, rMaxX, rMaxY := boundsOfQuad(q)

		// No intersection if disjoint.
		if maxX <= rMinX || minX >= rMaxX || maxY <= rMinY || minY >= rMaxY {
			continue
		}
		anyIntersect = true

		// Fully inside: bbox is entirely contained within this region.
		if minX >= rMinX && maxX <= rMaxX && minY >= rMinY && maxY <= rMaxY {
			return dropDo
		}
	}

	if !anyIntersect {
		return keepDo
	}
	if len(regions) > 1 {
		// The box of a straight line has no height or no width, and cut into
		// cells it would have none to look at.
		const thin = 1e-6
		if minX == maxX {
			minX, maxX = minX-thin, maxX+thin
		}
		if minY == maxY {
			minY, maxY = minY-thin, maxY+thin
		}
		if rectUnderRegions([4]float64{minX, minY, maxX, maxY}, regions) {
			return dropDo
		}
	}
	return clipDo
}
