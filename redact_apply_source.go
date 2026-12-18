// SPDX-License-Identifier: MIT

package asposepdf

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
)

// Two things a content stream paints with are content streams themselves: the
// cell of a tiling pattern, and the group a soft mask is made from. What they
// draw under a redaction is taken out of them too, in a copy for the content
// being redacted: the painting operators are cut at the edge of the region,
// and the cell or the group would still hold the rest. An application that
// prints a scanned page may well draw it as a rectangle filled with a pattern.
//
// The group of a soft mask is drawn once, under the matrix in effect at the gs
// that sets it, and is redacted as a form drawn there would be. A cell is
// repeated. What it shows in one place under a region it may show in another
// outside, and is left then: it is not hidden. See tilingUse.hidden.

// paintSource is a cell or a group that shows something under the regions.
type paintSource struct {
	kind    string // what lists it: /Pattern or /ExtGState
	name    string // the name the content has for it, for a message
	st      *pdfStream
	num     int         // the object it is, 0 for none
	op      int         // the gs that sets the mask
	state   pdfDict     // the graphics state that names the mask
	base    [6]float64  // maps its content to the space of the regions
	regions []QuadPoint // a cell has its own: see tilingUse.hidden
}

func (s *paintSource) what() string {
	if s.kind == "/Pattern" {
		return fmt.Sprintf("tiling pattern %q", s.name)
	}
	return fmt.Sprintf("the soft mask of graphics state %q", s.name)
}

var (
	errCellBox   = errors.New("it has no valid /BBox")
	errCellCount = errors.New("it is repeated too often to tell what of it lies under a redaction")
	errMaskPlace = errors.New("its group has no valid /BBox, or a matrix that does not invert")
)

// redactPaintSources gives content copies of the cells and groups it paints
// with, without what they show under the regions alone. resources is the
// private copy of the resources the content names them in; it lists the copies
// under names of their own. base maps the content to the space of the regions;
// bound is as for rewritePathOperatorsInStream.
func redactPaintSources(doc *Document, data []byte, base [6]float64, regions []QuadPoint, resources pdfDict, bound *Rectangle, depth int, budget *formRedactBudget) ([]byte, error) {
	if doc == nil || len(regions) == 0 || !hasPaintSources(doc.objects, resources) {
		return data, nil
	}
	ops, err := parseContentStream(data)
	if err != nil {
		return nil, err
	}
	sources, err := findPaintSources(ops, base, regions, doc.objects, resources, bound, budget)
	if err != nil {
		return nil, err
	}
	cells := map[*pdfStream]string{} // the name of a cell's copy
	states := map[entryKey]string{}  // and of a graphics state's, by its group
	private := map[string]pdfDict{}
	add := func(kind, prefix string, v pdfValue) string {
		if private[kind] == nil {
			listed, _ := resolveRefToDict(doc.objects, resources[kind])
			private[kind] = maps.Clone(listed)
			resources[kind] = private[kind]
		}
		name := nextResourceName(private[kind], prefix, budget.paintCursorOf())
		private[kind][name] = v
		return name
	}
	for _, s := range sources {
		id, err := redactPaintSource(doc, s, resources, depth, budget)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.what(), err)
		}
		if id == 0 {
			continue
		}
		if s.kind == "/Pattern" {
			cells[s.st] = add(s.kind, "/P", pdfRef{Num: id})
			continue
		}
		key := entryKey{num: id, dict: dictID(s.state)}
		if states[key] == "" {
			mask, _ := resolveRefToDict(doc.objects, s.state["/SMask"])
			mask, state := maps.Clone(mask), maps.Clone(s.state)
			mask["/G"], state["/SMask"] = pdfRef{Num: id}, mask
			states[key] = add(s.kind, "/GS", state)
		}
		ops[s.op].Operands = []pdfValue{pdfName(states[key])}
	}
	if len(cells) == 0 && len(states) == 0 {
		return data, nil
	}
	patterns, _ := resolveRefToDict(doc.objects, resources["/Pattern"])
	for i, op := range ops {
		if cell := selectedCell(doc.objects, patterns, op); cell != nil && cells[cell] != "" {
			operands := slices.Clone(op.Operands)
			operands[len(operands)-1] = pdfName(cells[cell])
			ops[i].Operands = operands
		}
	}
	return serializeContentOps(ops), nil
}

// redactPaintSource redacts into a copy of a cell or a group and returns the
// object it is, 0 when there is nothing to take out of it.
func redactPaintSource(doc *Document, s paintSource, resources pdfDict, depth int, budget *formRedactBudget) (int, error) {
	if depth+1 >= maxFormRedactDepth {
		return 0, fmt.Errorf("nesting exceeds the redaction depth limit (%d)", maxFormRedactDepth)
	}
	key := newFormCloneKey(s.st, s.base, nil)
	if s.kind == "/Pattern" {
		// The copies made so far are for the regions of the page.
		defer budget.setClones(budget.setClones(nil))
	} else if id, ok := budget.lookupClone(key); ok {
		return id, nil
	}
	if err := budget.consume(); err != nil {
		return 0, err
	}
	data, own, changed, err := redactStreamContent(doc, s.st, resources, s.base, s.regions, depth+1, budget, nil)
	if err != nil || !changed {
		return 0, err
	}
	id := addRedactedCopy(doc, s.st, s.num, resources, data, own, budget)
	budget.storeClone(key, id)
	return id, nil
}

// hasPaintSources reports whether resources list a tiling pattern or a
// graphics state with a soft mask.
func hasPaintSources(objects map[int]*pdfObject, resources pdfDict) bool {
	patterns, _ := resolveRefToDict(objects, resources["/Pattern"])
	for _, v := range patterns {
		if _, ok := resolveRef(objects, v).(*pdfStream); ok {
			return true
		}
	}
	states, _ := resolveRefToDict(objects, resources["/ExtGState"])
	for _, v := range states {
		if group, _ := maskGroup(objects, v); group != nil {
			return true
		}
	}
	return false
}

// maskGroup returns the group of the soft mask a graphics state sets, and the
// object it is; nil for a state that sets none.
func maskGroup(objects map[int]*pdfObject, state pdfValue) (*pdfStream, int) {
	dict, _ := resolveRefToDict(objects, state)
	mask, _ := resolveRefToDict(objects, dict["/SMask"])
	group, _ := resolveRef(objects, mask["/G"]).(*pdfStream)
	ref, _ := mask["/G"].(pdfRef)
	return group, ref.Num
}

// selectedCell returns the cell of the tiling pattern an operator selects as a
// colour, nil for any other operator. sc takes no pattern (ISO 32000-1 Table
// 74), and viewers paint with none then.
func selectedCell(objects map[int]*pdfObject, patterns pdfDict, op contentOp) *pdfStream {
	switch op.Operator {
	case "scn", "SCN":
		if n := len(op.Operands); n > 0 {
			if name, ok := op.Operands[n-1].(pdfName); ok {
				cell, _ := resolveRef(objects, patterns[string(name)]).(*pdfStream)
				return cell
			}
		}
	}
	return nil
}

// findPaintSources reads content for the cells and groups it paints with, and
// returns those that show something under the regions and nowhere else.
func findPaintSources(ops []contentOp, base [6]float64, regions []QuadPoint, objects map[int]*pdfObject, resources pdfDict, bound *Rectangle, budget *formRedactBudget) ([]paintSource, error) {
	type state struct {
		paintState
		fill, stroke *tilingUse
		textMode     int
	}
	now := state{paintState: paintState{ctm: base, clip: bound, lineWidth: 1, miterLimit: 10}}
	var saved []state
	var path heldPath
	var outline [][2]float64 // the points of the path, in the space of the regions
	var sources []paintSource
	var tilings []*tilingUse
	byCell := map[*pdfStream]*tilingUse{}
	patterns, _ := resolveRefToDict(objects, resources["/Pattern"])
	states, _ := resolveRefToDict(objects, resources["/ExtGState"])

	selected := func(op contentOp) *tilingUse {
		cell := selectedCell(objects, patterns, op)
		if cell == nil {
			return nil
		}
		use := byCell[cell]
		if use == nil {
			name := operandName(op.Operands[len(op.Operands)-1])
			ref, _ := patterns[name].(pdfRef)
			use = newTilingUse(objects, cell, base)
			use.name, use.num = name, ref.Num
			byCell[cell] = use
			tilings = append(tilings, use)
		}
		return use
	}
	// paint records something painted inside box with one of the colours, and
	// within the points when there are any. half is half the width of a line
	// around both. dropped is for what the regions take whole.
	paint := func(with *tilingUse, box Rectangle, points [][2]float64, half float64, dropped bool) {
		if with == nil {
			return
		}
		box = widened(box, half, half)
		if now.clip != nil {
			box = intersectRects(box, *now.clip)
		}
		if box.LLX <= box.URX && box.LLY <= box.URY {
			if p := (tilingPaint{box, with.within(box, points, half), dropped}); !with.seen[p] {
				with.seen[p] = true
				with.paints = append(with.paints, p)
			}
		}
	}

	stencil := func(ctm [6]float64) {
		var corners [][2]float64
		eachPoint(reOp(0, 0, 1, 1), ctm, func(x, y float64) { corners = append(corners, [2]float64{x, y}) })
		a := classifyDoBbox(ctm, regions)
		paint(now.fill, a.bbox, corners, 0, a.kind == dropDo)
	}

	for i, op := range ops {
		switch op.Operator {
		case "q":
			path, outline = heldPath{}, nil
			saved = append(saved, now)
		case "Q":
			path, outline = heldPath{}, nil
			if n := len(saved); n > 0 {
				now, saved = saved[n-1], saved[:n-1]
			}
		case "cm":
			path, outline = heldPath{}, nil
			if m, ok := readCMMatrix(op.Operands); ok {
				now.ctm = matMul(m, now.ctm)
			}
		case "w":
			if len(op.Operands) > 0 {
				now.lineWidth = operandFloat(op.Operands[0])
			}
		case "Tr":
			if len(op.Operands) > 0 {
				now.textMode = toInt(op.Operands[0])
			}
		case "scn", "sc":
			now.fill = selected(op)
		case "SCN", "SC":
			now.stroke = selected(op)
		case "cs", "g", "rg", "k":
			now.fill = nil
		case "CS", "G", "RG", "K":
			now.stroke = nil

		case "gs":
			if len(op.Operands) == 0 {
				continue
			}
			name := operandName(op.Operands[0])
			now.setState(objects, resources, name)
			group, num := maskGroup(objects, states[name])
			if group == nil {
				continue
			}
			x0, y0, x1, y1, ok := formPlacementBbox(objects, group, now.ctm)
			if !ok {
				return nil, fmt.Errorf("the soft mask of graphics state %q: %w", name, errMaskPlace)
			}
			box := Rectangle{LLX: x0, LLY: y0, URX: x1, URY: y1}
			if now.clip != nil {
				box = intersectRects(box, *now.clip)
			}
			if box.LLX >= box.URX || box.LLY >= box.URY ||
				classifyBbox(box.LLX, box.LLY, box.URX, box.URY, regions) == keepDo {
				continue
			}
			s := paintSource{kind: "/ExtGState", name: name, st: group, num: num, op: i,
				base: matMul(streamMatrix(objects, group), now.ctm), regions: regions}
			if _, ok := invertMatrix(s.base); !ok {
				return nil, fmt.Errorf("the soft mask of graphics state %q: %w", name, errMaskPlace)
			}
			s.state, _ = resolveRefToDict(objects, states[name])
			sources = append(sources, s)

		case "m", "l", "c", "v", "y", "re", "h":
			path.add(op, now.ctm)
			eachPoint(op, now.ctm, func(x, y float64) { outline = append(outline, [2]float64{x, y}) })
		case "W", "W*":
			path.clip = op.Operator
		case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*", "n":
			box, dropped := now.everywhere(regions), false
			if b := path.box; path.hasPoints {
				box, dropped = b, classifyBbox(b.LLX, b.LLY, b.URX, b.URY, regions) == dropDo
			}
			if op.Operator != "n" && op.Operator != "S" && op.Operator != "s" {
				paint(now.fill, box, outline, 0, dropped)
			}
			if strokes(op.Operator) {
				paint(now.stroke, box, outline, now.halfLine(), dropped)
			}
			if path.clip != "" && path.hasPoints {
				now.narrow(path.box)
			}
			path, outline = heldPath{}, nil

		case "Tj", "TJ", "'", "\"":
			box := now.everywhere(regions)
			if mode := now.textMode & 3; mode == 0 || mode == 2 {
				paint(now.fill, box, nil, 0, false)
			}
			if mode := now.textMode & 3; mode == 1 || mode == 2 {
				paint(now.stroke, box, nil, 0, false)
			}

		case "Do":
			st := resolveXObjectStream(objects, resources, doName(op))
			if st == nil {
				continue
			}
			if dictGetName(st.Dict, "/Subtype") == "/Form" {
				// It starts with the colours in effect, and may paint with them.
				box := now.everywhere(regions)
				if x0, y0, x1, y1, ok := formPlacementBbox(objects, st, now.ctm); ok {
					box = Rectangle{LLX: x0, LLY: y0, URX: x1, URY: y1}
				}
				paint(now.fill, box, nil, 0, false)
				paint(now.stroke, box, nil, 0, false)
			} else if isTrue(resolveRef(objects, st.Dict["/ImageMask"])) {
				stencil(now.ctm)
			}
		case "BI":
			if dict, _ := at(op, 0).(pdfDict); isTrue(dict["/ImageMask"]) { // the parser writes keys out
				stencil(now.ctm)
			}
		}
	}

	for _, use := range tilings {
		hidden, err := use.hidden(regions, budget.tilingWorkOf())
		if err != nil {
			return nil, fmt.Errorf("tiling pattern %q: %w", use.name, err)
		}
		if len(hidden) > 0 {
			sources = append(sources, paintSource{kind: "/Pattern", name: use.name, st: use.cell, num: use.num, base: use.m, regions: hidden})
		}
	}
	return sources, nil
}

// streamMatrix returns the /Matrix of a form or a pattern.
func streamMatrix(objects map[int]*pdfObject, st *pdfStream) [6]float64 {
	if v := shFloats(objects, st.Dict["/Matrix"]); len(v) == 6 {
		return [6]float64(v)
	}
	return identityMatrix()
}

// tilingUse is a tiling pattern and what a content stream paints with it.
type tilingUse struct {
	cell   *pdfStream
	name   string
	num    int
	paints []tilingPaint
	seen   map[tilingPaint]bool

	// Where the tiles lie. The lattice is the space of the cell, in which tile
	// i, j is the cell moved by i and j steps; m maps it to the space of the
	// regions, and the cell of a tile to where that tile is.
	box          *Rectangle // the /BBox, nil without one
	m, inv       [6]float64
	paintsNone   bool    // m does not invert
	xstep, ystep float64 // 0 for a cell that is not repeated
}

// tilingPaint is something painted with a pattern: the box around it in the
// space of the regions, and the one in the lattice, which is the closer one
// when a shape leans as its pattern does.
type tilingPaint struct {
	box, lattice Rectangle
	dropped      bool // it lies under the regions, and will not be painted
}

func newTilingUse(objects map[int]*pdfObject, cell *pdfStream, base [6]float64) *tilingUse {
	u := &tilingUse{
		cell: cell, seen: map[tilingPaint]bool{},
		box:   streamBox(objects, cell, identityMatrix()),
		m:     matMul(streamMatrix(objects, cell), base),
		xstep: math.Abs(operandFloat(resolveRef(objects, cell.Dict["/XStep"]))),
		ystep: math.Abs(operandFloat(resolveRef(objects, cell.Dict["/YStep"]))),
	}
	var ok bool
	u.inv, ok = invertMatrix(u.m)
	u.paintsNone = !ok
	return u
}

// within returns the box in the lattice around what is painted inside box and
// half a line around the points, when there are any.
func (u *tilingUse) within(box Rectangle, points [][2]float64, half float64) Rectangle {
	in := rectUnder(box, u.inv)
	if len(points) == 0 {
		return in
	}
	var around pointBox
	for _, p := range points {
		around.include(matApplyPoint(u.inv, p[0], p[1]))
	}
	return intersectRects(in, widened(around.box, half*math.Hypot(u.inv[0], u.inv[2]), half*math.Hypot(u.inv[1], u.inv[3])))
}

// maxTilingWork bounds how many tiles and pieces are looked at to tell what of
// the cells the regions of one page hide. It is a variable for the tests.
var maxTilingWork = 20_000_000

// maxTilesCut bounds how many tiles that a region cuts are kept in memory.
var maxTilesCut = 200_000

// hidden returns what the regions hide of the cell, where its first tile lies:
// the part that is under a region in one tile, and is not shown outside the
// regions in any. nil when there is no such part.
//
// Where something is painted is known by its boxes, so in a cell shown more
// than once a part may pass for shown that the shape itself leaves out.
func (u *tilingUse) hidden(regions []QuadPoint, work *int) ([]QuadPoint, error) {
	touched, stays := false, false
	for _, p := range u.paints {
		touched = touched || underAny(p.box, regions)
		stays = stays || !p.dropped
	}
	if !touched || !stays {
		return nil, nil // nothing of it is cut, or none of it stays in use
	}
	if u.box == nil {
		return nil, errCellBox
	}
	if u.paintsNone {
		return nil, nil
	}

	// over returns a box that lies over a tile as it lies over the first one.
	over := func(at tileAt, r Rectangle) Rectangle {
		dx, dy := at.i*u.xstep, at.j*u.ystep
		return moved(r, -(dx*u.m[0] + dy*u.m[2]), -(dx*u.m[1] + dy*u.m[3]))
	}
	// The tiles that show in what is painted. What lies wholly under the
	// regions is not painted any more, and shows none. There may be millions,
	// so what none of them shows outside the regions is worked out on the way,
	// and only those a region cuts are kept.
	hidden := []Rectangle{rectUnder(*u.box, u.m)}
	var first tileAt
	count := 0 // of the tiles, 2 for any more than one
	var cut []tileAt
	isCut := map[tileAt]bool{}
	wholly, tooMany := false, false // a tile lies under a region, more are cut than are kept

	for _, beside := range []bool{true, false} { // first where a whole tile is soon found
		for _, p := range u.paints {
			if p.dropped || underAny(p.box, regions) == beside {
				continue
			}
			i0, i1, j0, j1 := u.span(p.lattice)
			// Each row then has a tile, which counts, also where past 2^53 a
			// step no longer moves on. The box in the lattice is empty where
			// the matrices put its sides apart.
			if !(i0 <= i1 && j0 <= j1) {
				continue
			}
			for j := j0; j <= j1; j++ {
				for i := i0; i <= i1; i++ {
					if *work += 1 + len(regions); *work > maxTilingWork {
						return nil, errCellCount
					}
					at := tileAt{i, j}
					tile := moved(*u.box, i*u.xstep, j*u.ystep)
					whole := rectUnder(tile, u.m)
					if !overlap(tile, p.lattice) || !overlap(whole, p.box) {
						continue
					}
					if count == 0 {
						first, count = at, 1
					} else if at != first {
						count = 2
					}
					if slices.ContainsFunc(regions, func(q QuadPoint) bool { return contains(rectOfQuad(q), whole) }) {
						wholly = true
						continue
					}
					if underAny(whole, regions) {
						if !isCut[at] && len(cut) < maxTilesCut {
							isCut[at] = true
							cut = append(cut, at)
						}
						tooMany = tooMany || !isCut[at]
					} else if contains(p.lattice, tile) && contains(p.box, whole) {
						return nil, nil // a whole tile shows
					}
					// A viewer paints the pixels at the rim of a shape too.
					shown := []Rectangle{widened(intersectRects(p.box, rectUnder(intersectRects(tile, p.lattice), u.m)), 1, 1)}
					for _, q := range regions {
						shown = cutOut(shown, rectOfQuad(q))
						*work += len(shown)
					}
					for _, s := range shown {
						*work += len(hidden)
						hidden = cutOut(hidden, over(at, s))
					}
					if len(hidden) == 0 {
						return nil, nil // all of it shows, if in several tiles
					}
				}
			}
		}
	}
	var out []QuadPoint
	if count == 1 {
		for _, q := range regions {
			out = append(out, rectAsQuadPoint(over(first, rectOfQuad(q))))
		}
		return out, nil
	}
	// Of what none shows, what lies under a region in one.
	if tooMany && !wholly {
		return nil, errCellCount
	}
	for _, r := range hidden {
		under := func(at tileAt) bool {
			*work += len(regions)
			return slices.ContainsFunc(regions, func(q QuadPoint) bool { return overlap(r, over(at, rectOfQuad(q))) })
		}
		if wholly || slices.ContainsFunc(cut, under) {
			out = append(out, rectAsQuadPoint(r))
		}
		if *work > maxTilingWork {
			return nil, errCellCount
		}
	}
	return out, nil
}

// tileAt is the place of a tile: how many steps it is from the first. Whole
// numbers, in a type that holds any count.
type tileAt struct{ i, j float64 }

// span returns the tiles that may reach a box in the lattice.
func (u *tilingUse) span(r Rectangle) (i0, i1, j0, j1 float64) {
	steps := func(from, to, low, high, step float64) (float64, float64) {
		if step == 0 {
			return 0, 0
		}
		return math.Floor((from - high) / step), math.Ceil((to - low) / step)
	}
	i0, i1 = steps(r.LLX, r.URX, u.box.LLX, u.box.URX, u.xstep)
	j0, j1 = steps(r.LLY, r.URY, u.box.LLY, u.box.URY, u.ystep)
	return i0, i1, j0, j1
}

// underAny reports whether a region reaches into r.
func underAny(r Rectangle, regions []QuadPoint) bool {
	return classifyBbox(r.LLX, r.LLY, r.URX, r.URY, regions) != keepDo
}

func rectOfQuad(q QuadPoint) Rectangle {
	x0, y0, x1, y1 := boundsOfQuad(q)
	return Rectangle{LLX: x0, LLY: y0, URX: x1, URY: y1}
}

// rectUnder returns the box around r under m.
func rectUnder(r Rectangle, m [6]float64) Rectangle {
	return rectOfQuad(transformQuad(rectAsQuadPoint(r), m))
}

func moved(r Rectangle, dx, dy float64) Rectangle {
	return Rectangle{LLX: r.LLX + dx, LLY: r.LLY + dy, URX: r.URX + dx, URY: r.URY + dy}
}

func widened(r Rectangle, dx, dy float64) Rectangle {
	return Rectangle{LLX: r.LLX - dx, LLY: r.LLY - dy, URX: r.URX + dx, URY: r.URY + dy}
}

// slack is how far two edges that meet may be apart, or lie in one another,
// after a matrix and back: a millionth of the size.
func slack(r Rectangle) (dx, dy float64) {
	return 1e-6 * (r.URX - r.LLX), 1e-6 * (r.URY - r.LLY)
}

// overlap reports whether two rectangles share more than an edge.
func overlap(a, b Rectangle) bool {
	ax, ay := slack(a)
	bx, by := slack(b)
	c := intersectRects(a, b)
	return c.URX-c.LLX > math.Min(ax, bx) && c.URY-c.LLY > math.Min(ay, by)
}

// contains reports whether r holds in, but for a slack.
func contains(r, in Rectangle) bool {
	dx, dy := slack(in)
	return in.LLX >= r.LLX-dx && in.URX <= r.URX+dx && in.LLY >= r.LLY-dy && in.URY <= r.URY+dy
}

// cutOut returns the rectangles without the part hole covers, as rectangles.
func cutOut(rects []Rectangle, hole Rectangle) []Rectangle {
	var out []Rectangle
	for _, r := range rects {
		if !overlap(r, hole) {
			out = append(out, r)
			continue
		}
		h := intersectRects(r, hole)
		dx, dy := slack(r)
		if h.LLX-r.LLX > dx {
			out = append(out, Rectangle{LLX: r.LLX, LLY: r.LLY, URX: h.LLX, URY: r.URY})
		}
		if r.URX-h.URX > dx {
			out = append(out, Rectangle{LLX: h.URX, LLY: r.LLY, URX: r.URX, URY: r.URY})
		}
		if h.LLY-r.LLY > dy {
			out = append(out, Rectangle{LLX: h.LLX, LLY: r.LLY, URX: h.URX, URY: h.LLY})
		}
		if r.URY-h.URY > dy {
			out = append(out, Rectangle{LLX: h.LLX, LLY: h.URY, URX: h.URX, URY: r.URY})
		}
	}
	return out
}
