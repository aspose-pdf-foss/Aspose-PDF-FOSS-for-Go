// SPDX-License-Identifier: MIT

package asposepdf

import (
	"image"
	"runtime"
	"strings"
	"testing"
)

// GHSA-v53f-qf8p-f9r4 point 7: a dash pattern had no lower bound. A line of
// 200 units dashed every 1/40,000 unit made four million dashes, 1.8 GB at
// 36 DPI, and so did fifty lines of 200,000 units dashed every unit. A
// pattern finer than a quarter of a pixel is drawn solid, few dashes as it
// may make, and so are the lines of a page past maxDashRuns dashes.
func TestRenderOfDashesWithoutBound(t *testing.T) {
	for name, content := range map[string]string{
		"fine":     "4 w [0.000025] 0 d 0 100 m 200 100 l S",
		"fine few": "4 w [0.001] 0 d 0 100 m 200 100 l S",
		"long":     "4 w " + strings.Repeat("[1] 0 d -100000 100 m 100000 100 l S ", 50),
	} {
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
			// 99 and 100, drawn solid over its 100 pixels, not grey.
			drawn := 0
			for x := range 150 {
				if r, _, _, _ := img.At(x, 100).RGBA(); r < 0x2000 {
					drawn++
				}
			}
			if drawn < 100 {
				t.Errorf("%d pixels of the line drawn, want 100", drawn)
			}
		})
	}
}
