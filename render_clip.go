// SPDX-License-Identifier: MIT

package asposepdf

// applyPendingClip intersects the current path into the graphics-state clip if a
// W / W* was seen since the last paint. n calls it before the path is cleared.
// The clip is a per-pixel coverage mask in [0,1]; nil means unclipped. q/Q save
// and restore it with the rest of the graphics state, and because intersectClip
// allocates a fresh mask we never mutate a saved one.
func (rd *renderer) applyPendingClip() { rd.clipAfterPaint()() }

// clipAfterPaint takes the pending W / W* with the current path and returns
// what applies it, for a painting operator to call once it has painted: the
// clip changes only after the path-painting operation that follows the clip
// operator, and does not cut what that operation paints (ISO 32000-1 §8.5.4).
// A stroke clipped to its own path came out half as wide.
func (rd *renderer) clipAfterPaint() func() {
	if rd.pendingClip == 0 {
		return func() {}
	}
	rule := fillNonZero
	if rd.pendingClip == 2 {
		rule = fillEvenOdd
	}
	rd.pendingClip = 0
	path := rd.fl.path()
	var vecPath string
	if rd.vec != nil {
		vecPath = rd.vec.pathData()
	}
	return func() {
		cov, bx0, by0, bx1, by1 := rd.ras.coverageBBox(path, rule)
		rd.gs.clip = intersectClipBBox(rd.clipMask(), rd.gs.clip, cov, bx0, by0, bx1, by1, rd.w)
		if rd.vec != nil {
			// Mirror the clip as an SVG <clipPath> chained onto the current one.
			// The raster clip above stays live too — patches paint through it.
			rd.gs.vecClip = rd.vec.addClip(vecPath, rule, rd.gs.vecClip)
		}
	}
}

// applyTextClip is called at ET: if any glyphs were drawn under a clipping text
// rendering mode (4-7) since BT, their combined outline (nonzero winding)
// intersects the graphics-state clip (ISO 32000-1 §9.4.3). The clip then
// constrains subsequent painting until the enclosing q/Q restores it — the
// mechanism behind "show glyphs as a clip, then paint an image through them".
func (rd *renderer) applyTextClip() {
	if len(rd.textClip) == 0 {
		return
	}
	cov := rd.ras.coverage(&devPath{subs: rd.textClip}, fillNonZero)
	rd.gs.clip = intersectClip(rd.gs.clip, cov)
	if rd.vec != nil {
		rd.gs.vecClip = rd.vec.addClip(devPathData(&devPath{subs: rd.textClip}), fillNonZero, rd.gs.vecClip)
	}
	rd.textClip = nil
}

// maxFreeClips bounds the masks kept for reuse.
var maxFreeClips = 8 // a variable only so tests can turn reuse off

// clipMask returns a zeroed frame-sized mask, reusing one a finished tiling
// cell left behind. A cell setting a clip made a mask per tile, and the
// collector spent most of a page's render (37340_1.pdf) reclaiming them.
func (rd *renderer) clipMask() []float32 {
	var m []float32
	if n := len(rd.clipFree); n > 0 && len(rd.clipFree[n-1]) == rd.w*rd.h {
		m, rd.clipFree = rd.clipFree[n-1], rd.clipFree[:n-1]
		clear(m)
	} else {
		m = make([]float32, rd.w*rd.h)
	}
	if rd.clipLive != nil {
		*rd.clipLive = append(*rd.clipLive, m)
	}
	return m
}

// releaseClips makes masks nothing refers to any more available for reuse.
func (rd *renderer) releaseClips(ms [][]float32) {
	for _, m := range ms {
		if len(rd.clipFree) >= maxFreeClips {
			return
		}
		rd.clipFree = append(rd.clipFree, m)
	}
}
