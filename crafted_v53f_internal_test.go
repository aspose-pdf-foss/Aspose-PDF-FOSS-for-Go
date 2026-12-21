// SPDX-License-Identifier: MIT

package asposepdf

import (
	"image"
	"math"
	"runtime"
	"strings"
	"testing"
)

// GHSA-v53f-qf8p-f9r4 point 7: a dash pattern had no lower bound. A line of
// 200 units dashed every 1/40,000 unit made four million dashes, 1.8 GB at
// 36 DPI, and so did fifty lines of 200,000 units dashed every unit. A
// pattern finer than a quarter of a pixel is drawn solid in the share of its
// colour the dashes cover, half here, few dashes as it may make, and in the
// whole of it when their caps cover the gaps; the lines of a page past
// maxDashRuns dashes are drawn solid.
func TestRenderOfDashesWithoutBound(t *testing.T) {
	for name, c := range map[string]struct {
		content string
		lo, hi  uint32 // the red of the line's pixels
	}{
		"fine":        {"4 w [0.000025] 0 d 0 100 m 200 100 l S", 0x7000, 0x9000},
		"fine few":    {"4 w [0.001] 0 d 0 100 m 200 100 l S", 0x7000, 0x9000},
		"fine capped": {"2 J 4 w [0.000025] 0 d 0 100 m 200 100 l S", 0, 0x2000},
		"long":        {"4 w " + strings.Repeat("[1] 0 d -100000 100 m 100000 100 l S ", 50), 0, 0x2000},
	} {
		content := c.content
		t.Run(name, func(t *testing.T) {
			_, p := paintedPage(t, content)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			var img image.Image
			withinDeadline(t, quick, func() {
				var err error
				img, err = p.RenderImage(RenderOptions{DPI: 36})
				mustT(t, err)
			})
			runtime.ReadMemStats(&after)
			if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 512 {
				t.Errorf("rendering allocated %d MB", mb)
			}
			// The page is 150 pixels square at 36 DPI; the line is on rows
			// 99 and 100, drawn solid over its 100 pixels.
			drawn := 0
			for x := range 150 {
				if r, _, _, _ := img.At(x, 100).RGBA(); r >= c.lo && r <= c.hi {
					drawn++
				}
			}
			if drawn < 100 {
				t.Errorf("%d pixels of the line drawn, want 100", drawn)
			}
		})
	}
}

// The share of a line a pattern too fine to draw covers is what its alpha is
// multiplied by, so caps longer than the gaps make it 1, never more.
func TestDashCoverOfAFinePattern(t *testing.T) {
	line := &devPath{subs: []subpath{{pts: []point{{0, 0}, {200, 0}}}}}
	half := func(dx, dy float64) float64 { return 2 * math.Hypot(dx, dy) } // a pixel is two units
	for _, c := range []struct {
		capPx, want float64
	}{{0, 0.5}, {0.0025, 0.75}, {4, 1}} {
		dp, cover := applyDash(line, []float64{0.01}, 0, half, c.capPx, nil)
		if dp != line || math.Abs(cover-c.want) > 1e-9 {
			t.Errorf("caps of %v px: cover %v (path kept: %v), want %v", c.capPx, cover, dp == line, c.want)
		}
	}
}
