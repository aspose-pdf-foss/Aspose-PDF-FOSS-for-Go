// SPDX-License-Identifier: MIT

package asposepdf

import (
	"math"
	"sort"
	"unicode/utf8"
)

// fragmentIndex answers which fragments may have glyphs inside a rectangle,
// so that clipping one page's text to many rectangles does not test every
// fragment for each (GHSA-gc9q-3vx8-phx2). clipFragments keeps a glyph only
// when its start lies in the rectangle (a fragment without per-glyph
// positions, only when its own start does), so the index holds those start
// points, sorted by height: a fragment none of whose starts lies in a
// rectangle has nothing in it. Indexing each fragment by its whole box let a
// fragment as tall as the page, turned on its side, be a candidate for every
// rectangle, and many of them made a visit quadratic again
// (GHSA-rjcr-8c3j-4jpm point 6).
type fragmentIndex struct {
	frags []textFragment
	py    []float64 // start points by height
	px    []float64
	pf    []int // the fragment each point starts a glyph of
}

func newFragmentIndex(frags []textFragment) *fragmentIndex {
	ix := &fragmentIndex{frags: frags}
	type point struct {
		x, y float64
		f    int
	}
	var pts []point
	add := func(x, y float64, f int) {
		if !math.IsNaN(x) && !math.IsNaN(y) {
			pts = append(pts, point{x, y, f})
		}
	}
	for i := range frags {
		f := &frags[i]
		n := utf8.RuneCount(f.text)
		if n == len(f.runeX) && n == len(f.runeY) {
			for k := range f.runeX {
				add(f.runeX[k], f.runeY[k], i)
			}
		} else {
			add(f.x, f.y, i)
		}
	}
	sort.SliceStable(pts, func(a, b int) bool { return pts[a].y < pts[b].y })
	ix.py = make([]float64, len(pts))
	ix.px = make([]float64, len(pts))
	ix.pf = make([]int, len(pts))
	for k, p := range pts {
		ix.py[k], ix.px[k], ix.pf[k] = p.y, p.x, p.f
	}
	return ix
}

// clip is clipFragments(frags, r) over the fragments that can contribute,
// in their original order.
func (ix *fragmentIndex) clip(r Rectangle) []textFragment {
	hits := ix.candidates(r)
	sub := make([]textFragment, len(hits))
	for k, i := range hits {
		sub[k] = ix.frags[i]
	}
	return clipFragments(sub, r)
}

// candidates returns, in increasing order, the indexes of the fragments
// with a glyph start in r.
func (ix *fragmentIndex) candidates(r Rectangle) []int {
	const tol = 0.01 // as clipFragments
	lo, hi := r.LLY-tol, r.URY+tol
	from := sort.SearchFloat64s(ix.py, lo)
	seen := map[int]bool{}
	var hits []int
	for k := from; k < len(ix.py) && ix.py[k] <= hi; k++ {
		if x := ix.px[k]; x >= r.LLX-tol && x <= r.URX+tol && !seen[ix.pf[k]] {
			seen[ix.pf[k]] = true
			hits = append(hits, ix.pf[k])
		}
	}
	sort.Ints(hits)
	return hits
}
