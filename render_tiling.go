// SPDX-License-Identifier: MIT

package asposepdf

import "math"

// tilingPattern is a parsed PatternType 1 pattern: a content stream (the cell)
// tiled across an area by /XStep and /YStep, mapped through /Matrix. PaintType 1
// patterns carry their own colour; PaintType 2 (uncolored) are stencils painted
// in the colour given with the pattern, the fill colour of the graphics state
// when the pattern was selected.
type tilingPattern struct {
	content      []byte
	resources    pdfDict
	matrix       [6]float64 // pattern space → page default (raw /Matrix)
	xstep, ystep float64
	uncoloured   bool      // PaintType 2
	line         lineState // of the cell when it begins
}

// lineState is the part of the graphics state that says how a path is
// stroked. The cell of a tiling pattern is painted with the graphics state in
// effect at the beginning of the pattern's parent content stream (ISO 32000-1
// §8.7.3.1): of that state the cell takes these, as MuPDF does, so a line
// width or a dash set before a path is filled with the pattern is not the
// cell's.
type lineState struct {
	width, miterLimit float64
	cap               LineCap
	join              LineJoin
	dash              []float64
	dashPhase         float64
}

func (g *gstate) line() lineState {
	return lineState{
		width: g.lineWidth, miterLimit: g.miterLimit, cap: g.lineCap, join: g.lineJoin,
		dash: g.dash, dashPhase: g.dashPhase,
	}
}

func (g *gstate) setLine(l lineState) {
	g.lineWidth, g.miterLimit, g.lineCap, g.lineJoin = l.width, l.miterLimit, l.cap, l.join
	g.dash, g.dashPhase = l.dash, l.dashPhase
}

// colourOperator reports whether a content operator sets a colour. The cell
// of an uncoloured pattern is to have none (ISO 32000-1 §8.7.3.3); in one
// that does they are passed over, as MuPDF passes over them, so the whole
// cell is in the pattern's colour.
func colourOperator(op string) bool {
	switch op {
	case "g", "G", "rg", "RG", "k", "K", "sc", "SC", "scn", "SCN":
		return true
	}
	return false
}

// maxTiles bounds the tiling loop so a fine pattern over a large area cannot
// blow up render time; beyond it the fill is left unpainted. maxTileScan
// bounds the cheap lattice pre-scan that rejects tiles outside the fill
// region (a rotated pattern matrix makes the pattern-space lattice bbox
// quadratically pessimistic for a thin band).
const (
	maxTiles    = 20000
	maxTileScan = 4_000_000
)

// setFillColor sets the fill colour from 1/3/4 numeric colour operands.
func (rd *renderer) setFillColor(o []pdfValue) {
	switch len(o) {
	case 1:
		rd.gs.fillR, rd.gs.fillG, rd.gs.fillB = gray8(f(o[0]))
	case 3:
		rd.gs.fillR, rd.gs.fillG, rd.gs.fillB = clamp8(f(o[0])), clamp8(f(o[1])), clamp8(f(o[2]))
	case 4:
		rd.gs.fillR, rd.gs.fillG, rd.gs.fillB = cmykToRGB8(f(o[0]), f(o[1]), f(o[2]), f(o[3]))
	}
}

// setFillPattern resolves a /Pattern resource for filling: PatternType 1 →
// fillTiling, PatternType 2 → fillShading. An unresolved pattern leaves both nil
// (the fill is skipped).
func (rd *renderer) setFillPattern(name string) {
	rd.gs.fillShading, rd.gs.fillTiling = nil, nil
	objects := rd.page.doc.objects
	pats, ok := resolveRefToDict(objects, rd.res["/Pattern"])
	if !ok {
		return
	}
	pd, stream := asDictStream(resolveRef(objects, pats[name]))
	if pd == nil {
		return
	}
	switch int(operandFloat(resolveRef(objects, pd["/PatternType"]))) {
	case 1:
		if stream != nil {
			rd.gs.fillTiling = rd.parseTilingPattern(stream, pd)
		}
	case 2:
		rd.gs.fillShading, rd.gs.fillShadingM = rd.resolveShadingPattern(name)
	}
}

func (rd *renderer) parseTilingPattern(stream *pdfStream, pd pdfDict) *tilingPattern {
	objects := rd.page.doc.objects
	xs := operandFloat(resolveRef(objects, pd["/XStep"]))
	ys := operandFloat(resolveRef(objects, pd["/YStep"]))
	if xs == 0 || ys == 0 {
		return nil
	}
	m := identityMatrix()
	if pm := shFloats(objects, pd["/Matrix"]); len(pm) == 6 {
		m = [6]float64{pm[0], pm[1], pm[2], pm[3], pm[4], pm[5]}
	}
	res, _ := resolveRefToDict(objects, pd["/Resources"])
	return &tilingPattern{
		content:    decodedStreamData(stream),
		resources:  res,
		matrix:     matMul(m, rd.patCTM), // to user space, from the space it is set in
		xstep:      math.Abs(xs),
		ystep:      math.Abs(ys),
		uncoloured: int(operandFloat(resolveRef(objects, pd["/PaintType"]))) == 2,
		line:       rd.streamLine, // of the stream it is selected in
	}
}

// fillTilingPattern paints the current path with a tiling pattern: the cell
// content stream is executed once per tile position covering the path's device
// bounding box, clipped to the path ∩ current clip.
func (rd *renderer) fillTilingPattern(tp *tilingPattern, rule fillRule) {
	if rd.depth >= 8 {
		return
	}
	dp := rd.fl.path()
	bx0, by0, bx1, by1, ok := pathDeviceBounds(dp)
	if !ok {
		return
	}
	// Clip every tile to the fill region (path ∩ existing clip).
	clip := intersectClip(rd.effectiveClip(), rd.ras.coverage(dp, rule))

	// pattern space → device, and its inverse to find which tiles are visible.
	m := matMul(tp.matrix, rd.base)
	inv, ok := invertMatrix(m)
	if !ok {
		return
	}
	pu0, pv0 := math.Inf(1), math.Inf(1)
	pu1, pv1 := math.Inf(-1), math.Inf(-1)
	for _, c := range [4][2]float64{{bx0, by0}, {bx1, by0}, {bx1, by1}, {bx0, by1}} {
		u, v := applyPt(inv, c[0], c[1])
		pu0, pu1 = math.Min(pu0, u), math.Max(pu1, u)
		pv0, pv1 = math.Min(pv0, v), math.Max(pv1, v)
	}
	i0 := int(math.Floor(pu0/tp.xstep)) - 1
	i1 := int(math.Ceil(pu1/tp.xstep)) + 1
	j0 := int(math.Floor(pv0/tp.ystep)) - 1
	j1 := int(math.Ceil(pv1/tp.ystep)) + 1
	// The lattice bbox in pattern space can be hugely pessimistic: a rotated
	// pattern matrix turns a thin device-space band into a large square up
	// here (rotated-bbox blowup), so most lattice cells never touch the path.
	// Scan the lattice cheaply, keep only tiles whose device bbox intersects
	// the fill region, and bound both phases separately.
	if float64(i1-i0+1)*float64(j1-j0+1) > maxTileScan {
		return // pattern too fine for the area — skip rather than stall
	}
	// Margin: the cell /BBox may overhang its X/YStep cell, so expand the fill
	// bbox by one cell's device diagonal.
	cd := math.Hypot(m[0]*tp.xstep, m[1]*tp.xstep) + math.Hypot(m[2]*tp.ystep, m[3]*tp.ystep)
	rx0, ry0, rx1, ry1 := bx0-cd, by0-cd, bx1+cd, by1+cd
	type tileIJ struct{ i, j int }
	var tiles []tileIJ
	for j := j0; j <= j1; j++ {
		for i := i0; i <= i1; i++ {
			u0, v0 := float64(i)*tp.xstep, float64(j)*tp.ystep
			tx0, ty0 := math.Inf(1), math.Inf(1)
			tx1, ty1 := math.Inf(-1), math.Inf(-1)
			for _, c := range [4][2]float64{{u0, v0}, {u0 + tp.xstep, v0}, {u0 + tp.xstep, v0 + tp.ystep}, {u0, v0 + tp.ystep}} {
				x, y := applyPt(m, c[0], c[1])
				tx0, ty0 = math.Min(tx0, x), math.Min(ty0, y)
				tx1, ty1 = math.Max(tx1, x), math.Max(ty1, y)
			}
			if tx1 < rx0 || tx0 > rx1 || ty1 < ry0 || ty0 > ry1 {
				continue // tile never touches the fill region
			}
			if len(tiles) >= maxTiles {
				return // genuinely too many visible tiles — skip rather than stall
			}
			tiles = append(tiles, tileIJ{i, j})
		}
	}

	if rd.formWork.exhausted() {
		return
	}
	ops, err := parseContentStream(tp.content)
	if err != nil || !rd.formWork.spend(len(ops)*len(tiles)) {
		return
	}
	savedGS, savedRes, savedStack, savedFl := rd.gs, rd.res, len(rd.stack), rd.fl
	savedPat := rd.patCTM
	rd.depth++
	if tp.uncoloured {
		rd.stencil++
	}
	savedLive := rd.clipLive
	var live [][]float32
	for _, t := range tiles {
		// Masks a tile's clips make are dropped with its state at the end
		// of the tile: reuse them for the next (render_clip.go, clipMask).
		live = live[:0]
		rd.clipLive = &live
		rd.gs = savedGS // each tile starts from the state of the fill, but for:
		rd.gs.fillPattern, rd.gs.fillShading, rd.gs.fillTiling = false, nil, nil
		rd.gs.setLine(tp.line)
		// The pattern is the colour of a fill: what its cell strokes has the
		// alpha of fills too.
		rd.gs.strokeA = rd.gs.fillA
		if tp.uncoloured {
			// What the cell strokes is in the pattern's colour too.
			rd.gs.strokeR, rd.gs.strokeG, rd.gs.strokeB = rd.gs.fillR, rd.gs.fillG, rd.gs.fillB
			rd.gs.strokePattern = false
		} else {
			// A cell that sets no colour fills in black, whatever the fill
			// colour was before the pattern.
			rd.gs.fillR, rd.gs.fillG, rd.gs.fillB = 0, 0, 0
		}
		// The soft mask of the fill is in clip already.
		rd.gs.clip, rd.gs.softMask = clip, nil
		rd.gs.ctm = matMul(translateMatrix(float64(t.i)*tp.xstep, float64(t.j)*tp.ystep), tp.matrix)
		rd.patCTM = rd.gs.ctm // a pattern the cell selects is set in this tile
		if tp.resources != nil {
			rd.res = tp.resources
		}
		rd.fl = newFlattener(0.2)
		rd.exec(ops)
		// An unbalanced q in the cell must not carry this tile's state, or
		// a mask about to be reused, into the next.
		if len(rd.stack) > savedStack {
			rd.stack = rd.stack[:savedStack]
		}
		rd.gs = savedGS
		rd.releaseClips(live)
	}
	rd.clipLive = savedLive
	rd.depth--
	if tp.uncoloured {
		rd.stencil--
	}
	rd.gs, rd.res, rd.fl = savedGS, savedRes, savedFl
	rd.patCTM = savedPat
	if len(rd.stack) > savedStack {
		rd.stack = rd.stack[:savedStack]
	}
}

// pathDeviceBounds returns the device-space bounding box of a flattened path.
func pathDeviceBounds(dp *devPath) (x0, y0, x1, y1 float64, ok bool) {
	x0, y0 = math.Inf(1), math.Inf(1)
	x1, y1 = math.Inf(-1), math.Inf(-1)
	for _, sp := range dp.subs {
		for _, p := range sp.pts {
			x0, y0 = math.Min(x0, p.x), math.Min(y0, p.y)
			x1, y1 = math.Max(x1, p.x), math.Max(y1, p.y)
		}
	}
	return x0, y0, x1, y1, x1 >= x0 && y1 >= y0
}
