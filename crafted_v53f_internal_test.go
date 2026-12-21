// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"image"
	"image/color"
	imggif "image/gif"
	"image/png"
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

// GHSA-v53f-qf8p-f9r4 point 8: a PNG or GIF held in a /DCTDecode stream was
// held to the pixel limit, and a 16-bit RGBA PNG of 938 KB within it took
// 1.4 GB. What decoding takes is held to maxDecodedStream: the pixels in the
// model the decoder makes, and again as NRGBA. Each model here just within
// and just past 4 MiB.
func TestDecodedImageWithinItsBytes(t *testing.T) {
	defer func(v int) { maxDecodedStream = v }(maxDecodedStream)
	maxDecodedStream = 4 << 20
	encode := func(m image.Image, as string) []byte {
		var b bytes.Buffer
		if as == "gif" {
			mustT(t, imggif.Encode(&b, m, nil))
		} else {
			mustT(t, png.Encode(&b, m))
		}
		return b.Bytes()
	}
	for _, c := range []struct {
		name string
		each int // bytes a pixel, the NRGBA made of it included
		make func(r image.Rectangle) image.Image
		as   string
	}{
		{"gray PNG", 5, func(r image.Rectangle) image.Image { return image.NewGray(r) }, "png"},
		{"GIF", 5, func(r image.Rectangle) image.Image { return image.NewPaletted(r, color.Palette{color.Gray{}}) }, "gif"},
		{"16-bit gray PNG", 6, func(r image.Rectangle) image.Image { return image.NewGray16(r) }, "png"},
		{"opaque PNG", 8, func(r image.Rectangle) image.Image {
			m := image.NewRGBA(r)
			for i := 3; i < len(m.Pix); i += 4 {
				m.Pix[i] = 0xff
			}
			return m
		}, "png"},
		{"PNG with alpha", 4, func(r image.Rectangle) image.Image { return image.NewNRGBA(r) }, "png"},
		{"16-bit opaque PNG", 12, func(r image.Rectangle) image.Image {
			m := image.NewRGBA64(r)
			for i := 6; i < len(m.Pix); i += 8 {
				m.Pix[i], m.Pix[i+1] = 0xff, 0xff
			}
			return m
		}, "png"},
		{"16-bit PNG with alpha", 12, func(r image.Rectangle) image.Image { return image.NewNRGBA64(r) }, "png"},
	} {
		side := int(math.Sqrt(float64(maxDecodedStream / c.each)))
		for _, n := range []int{side, side + 2} {
			data := encode(c.make(image.Rect(0, 0, n, n)), c.as)
			var err error
			got := allocatedDuring(func() { _, err = decodeExtracted(&Image{Data: data}) })
			if within := n*n*c.each <= maxDecodedStream; (err == nil) != within {
				t.Errorf("%s of %dx%d: %v, want decoded %v", c.name, n, n, err, within)
			} else if err != nil && got > 1<<20 {
				t.Errorf("%s of %dx%d: %d bytes allocated", c.name, n, n, got)
			}
		}
	}
}

// GHSA-v53f-qf8p-f9r4 point 9: a stroke cut at a region kept the corners and
// ends whose miter or square cap could reach out of it, whatever the stroke's
// join and cap: a round join reaches half the width, and so do a round or a
// butt cap, so a corner 25 units inside a region was kept for a line of
// 10. Each case lists the deepest point left inside the region it may keep.
func TestRedactionOfAStrokeByItsJoinAndCap(t *testing.T) {
	region := []Rectangle{{LLX: 100, LLY: 0, URX: 200, URY: 50}}
	corner := " 50 25 m 150 25 l 53.14 49.87 l S" // turned at 150 25, 25 deep
	end := " 50 25 m 106 25 l S"                  // ending 6 deep
	for _, c := range []struct {
		name, content string
		deepest       float64 // how far right of the region's edge a point may lie
	}{
		{"miter join", "10 w 0 j" + corner, 50},
		{"round join", "10 w 1 j" + corner, 5},
		{"bevel join", "10 w 2 j" + corner, 5},
		{"round join set by a state", "10 w /R gs" + corner, 5},
		{"butt cap", "10 w 0 J" + end, 5},
		{"round cap", "10 w 1 J" + end, 5},
		{"square cap", "10 w 2 J" + end, 6},
		{"square cap set by a state", "10 w /S gs" + end, 6},
		{"butt cap after a square one", "10 w 2 J q 0 J" + end + " Q", 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, p := paintedPage(t, c.content)
			p.pageObj().Value.(pdfDict)["/Resources"] = pdfDict{"/ExtGState": pdfDict{
				"/R": pdfDict{"/LJ": 1},
				"/S": pdfDict{"/LC": 2},
			}}
			mustT(t, redactPageContent(p, quadsOf(region), false, nil))
			data, err := p.contentStreams()
			mustT(t, err)
			ops, err := parseContentStream(data)
			mustT(t, err)
			deepest := 0.0
			for _, op := range ops {
				switch op.Operator {
				case "m", "l", "c":
					for i := 0; i+1 < len(op.Operands); i += 2 {
						deepest = math.Max(deepest, operandFloat(op.Operands[i])-100)
					}
				}
			}
			if deepest > c.deepest+1e-6 || deepest < c.deepest-0.01 {
				t.Errorf("a point %v right of the edge, want %v: %s", deepest, c.deepest, data)
			}
		})
	}
}

// A round join is the wedge on the outer side of the corner (ISO 32000-1
// §8.4.3.4). It was drawn as a whole disc, which showed past the butt end of
// a segment shorter than half the width: dashes along a curve, flattened
// into short segments, had round ends under 1 j.
func TestRenderOfARoundJoinBesideAButtEnd(t *testing.T) {
	// A corner turned 45 degrees at 150 100, its last segment 5.7 long.
	_, p := paintedPage(t, "20 w 1 j 0 J 50 100 m 150 100 l 154 104 l S")
	img, err := p.RenderImage(RenderOptions{DPI: 72})
	mustT(t, err)
	h := img.Bounds().Dy()
	for _, c := range []struct {
		x, y   int
		inked  bool
		reason string
	}{
		{140, 100, true, "the line"},
		{153, 93, true, "the join's wedge, on the outer side"},
		{156, 106, false, "past the butt end"},
		{154, 89, false, "past the wedge's arc"},
	} {
		r, _, _, _ := img.At(c.x, h-c.y).RGBA()
		if inked := r < 0x8000; inked != c.inked {
			t.Errorf("%s (%d, %d): inked %v", c.reason, c.x, c.y, inked)
		}
	}
}
