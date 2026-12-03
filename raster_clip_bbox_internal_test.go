// SPDX-License-Identifier: MIT

package asposepdf

import (
	"math/rand"
	"slices"
	"testing"
)

// A clip intersected over the new path's bounding box is the same mask as one
// intersected over the whole frame, with or without a clip before it, for paths
// inside the frame, crossing its edges, and empty.
func TestIntersectClipBBoxMatchesWholeFrame(t *testing.T) {
	const w, h = 64, 48
	rng := rand.New(rand.NewSource(1))
	ras := newRasterizer(w, h)
	randomPath := func() *devPath {
		f := newFlattener(0.2)
		n := rng.Intn(5) // 0 and 1 points make an empty path
		for i := 0; i < n; i++ {
			x, y := rng.Float64()*100-18, rng.Float64()*80-16
			if i == 0 {
				f.moveTo(x, y)
			} else {
				f.lineTo(x, y)
			}
		}
		f.close()
		return f.path()
	}
	for i := 0; i < 500; i++ {
		var prior []float32
		if i%2 == 1 {
			prior = ras.coverage(randomPath(), fillNonZero)
		}
		dp, rule := randomPath(), fillRule(i%3%2)
		want := intersectClip(prior, ras.coverage(dp, rule))
		cov, bx0, by0, bx1, by1 := ras.coverageBBox(dp, rule)
		if got := intersectClipBBox(make([]float32, w*h), prior, cov, bx0, by0, bx1, by1, w); !slices.Equal(got, want) {
			t.Fatalf("case %d: masks differ", i)
		}
	}
}
