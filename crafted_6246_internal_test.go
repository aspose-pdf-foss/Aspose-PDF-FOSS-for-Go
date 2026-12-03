// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// GHSA-6246-g7hc-m9qm point 1: an object stream that does not decode within
// maxEagerDecode was decoded again for every cross-reference entry naming it,
// and a failed decode at open was not charged to the open budget.
func TestFailedObjectStreamDecodedOnce(t *testing.T) {
	big := flateTwice(t, make([]byte, maxEagerDecode+1))
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	off := buf.Len()
	fmt.Fprintf(&buf, "1 0 obj << /Type /ObjStm /N 1 /First 4 /Filter [/FlateDecode /FlateDecode] /Length %d >> stream\n%s\nendstream endobj\n", len(big), big)
	entries := map[int]xrefEntry{1: {Offset: int64(off)}}
	for n := 2; n < 18; n++ {
		entries[n] = xrefEntry{Compressed: true, StreamObjNum: 1, StreamIndex: n - 2}
	}
	raw := newRawDocument(buf.Bytes(), &xrefTable{entries: entries}, pdfDict{})
	if n := allocatedBy(func() { _, _ = parseAllObjectsFrom(raw) }); n > 8*maxEagerDecode {
		t.Errorf("16 entries in an object stream decoding past %d bytes allocated %d", maxEagerDecode, n)
	}

	st := &pdfStream{Dict: pdfDict{"/Filter": pdfArray{pdfName("/FlateDecode"), pdfName("/FlateDecode")}}, Data: big}
	b := &eagerBudget{left: maxEagerTotal}
	b.decode(st)
	if st.Decoded || b.left != maxEagerTotal-maxEagerDecode {
		t.Errorf("a stream past the limit: decoded %v, budget left %d, want %d", st.Decoded, b.left, maxEagerTotal-maxEagerDecode)
	}
}

// bigSpaces is a stream, double Flate, decoding to more than maxEagerDecode
// bytes of white space: left encoded at open.
func bigSpaces(t *testing.T) string {
	t.Helper()
	data := flateTwice(t, bytes.Repeat([]byte{' '}, maxEagerDecode+1<<20))
	return fmt.Sprintf("<< /Filter [/FlateDecode /FlateDecode] /Length %d >> stream\n%s\nendstream", len(data), data)
}

// Point 2: a /ToUnicode stream left encoded at open was decoded again for
// every font dictionary naming it.
func TestSharedToUnicodeDecodedOnce(t *testing.T) {
	big := bigSpaces(t)
	cost := func(fonts int) uint64 {
		var res, content strings.Builder
		content.WriteString("BT ")
		for i := 0; i < fonts; i++ {
			fmt.Fprintf(&res, "/G%d %d 0 R ", i, 6+i)
			fmt.Fprintf(&content, "/G%d 12 Tf 1 0 0 1 20 %d Tm (x) Tj ", i, 180-i*10)
		}
		content.WriteString("ET")
		objs := pageWith("", "", "<< /Font << "+res.String()+" >> >>", content.String())
		objs = append(objs, big) // object 5
		for i := 0; i < fonts; i++ {
			objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /ToUnicode 5 0 R >>")
		}
		p := mustPage(t, openHardening(t, hardeningPDF(objs...)))
		return allocatedBy(func() { _, _ = p.ExtractText() })
	}
	if one, many := cost(1), cost(16); many > 2*one {
		t.Errorf("16 fonts sharing a /ToUnicode left encoded allocated %d, one font %d", many, one)
	}
}

// Point 3: a Form XObject left encoded at open was decoded again at every Do,
// and a form of white space charges nothing to the operator budget.
func TestFormDecodedOncePerWalk(t *testing.T) {
	form := strings.Replace(bigSpaces(t), "<< ", "<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] ", 1)
	page := func(n int) *Page {
		objs := pageWith("", "", "<< /XObject << /X 5 0 R >> >>", strings.Repeat("/X Do\n", n))
		return mustPage(t, openHardening(t, hardeningPDF(append(objs, form)...)))
	}
	one, many := page(1), page(40)
	for _, walk := range []struct {
		name string
		run  func(p *Page)
	}{
		{"text", func(p *Page) { _, _ = p.ExtractText() }},
		{"images", func(p *Page) { _, _ = p.ImageInfos() }},
		{"render", func(p *Page) { _, _ = p.RenderImage(RenderOptions{DPI: 18}) }},
	} {
		if a, b := allocatedBy(func() { walk.run(one) }), allocatedBy(func() { walk.run(many) }); b > 2*a {
			t.Errorf("%s: 40 placements of a form left encoded allocated %d, one %d", walk.name, b, a)
		}
	}
}

// Point 4: a glyph band's baseline was sampled every half point, its length
// taken from the file: a line with a glyph at x = 1e17 never finished saving
// after an edit elsewhere on the page.
func TestLongBaselineSampledBounded(t *testing.T) {
	long := []QuadPoint{glyphBand(0, 0, 1e17, 10, 0)}
	withinDeadline(t, 10*time.Second, func() {
		if baselinesIn(long, []QuadPoint{glyphBand(0, 100, 10, 10, 0)}) {
			t.Error("a band reaches a region 100 points above it")
		}
		if !baselinesIn(long, []QuadPoint{glyphBand(5e16, 0, 1e14, 10, 0)}) {
			t.Error("a band misses a region on its own baseline")
		}
	})

	objs := pageWith("", "", "<< /Font << /F1 5 0 R >> >>",
		"BT /F1 10 Tf 1 0 0 1 10 150 Tm (Edit me) Tj ET\nBT /F1 10 Tf 1 0 0 1 10 100 Tm (a) Tj 1 0 0 1 100000000000000000 100 Tm (b) Tj ET")
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	d := openHardening(t, hardeningPDF(objs...))
	a := NewTextFragmentAbsorber("Edit me")
	if err := a.Visit(mustPage(t, d)); err != nil || len(a.TextFragments()) != 1 {
		t.Fatalf("found %d fragments, %v", len(a.TextFragments()), err)
	}
	a.TextFragments()[0].Text = "Edited"
	withinDeadline(t, hardeningDeadline, func() {
		if _, err := d.WriteTo(&bytes.Buffer{}); err != nil {
			t.Error(err)
		}
	})
}

// Point 5a: spanShares searched every run for each character left over. It
// gives the shares the search gave, by one sort.
func TestSpanSharesLargestRemainder(t *testing.T) {
	reference := func(runs [][2]int, n int) []int {
		share := make([]int, len(runs))
		total := 0
		for i, r := range runs {
			share[i] = 1
			total += r[1] - r[0]
		}
		rest, given := n-len(runs), 0
		rem := make([]float64, len(runs))
		for i, r := range runs {
			exact := float64(rest) * float64(r[1]-r[0]) / float64(total)
			share[i] += int(exact)
			given += int(exact)
			rem[i] = exact - float64(int(exact))
		}
		for ; given < rest; given++ {
			best := 0
			for i := range rem {
				if rem[i] > rem[best] {
					best = i
				}
			}
			share[best]++
			rem[best] = -1
		}
		return share
	}
	rng := rand.New(rand.NewSource(1))
	for c := 0; c < 2000; c++ {
		var runs [][2]int
		at := 0
		for k := 1 + rng.Intn(12); k > 0; k-- {
			s := 1 + rng.Intn(6)
			runs = append(runs, [2]int{at, at + s})
			at += s
		}
		n := len(runs) + rng.Intn(3*at+1)
		if got, want := spanShares(runs, n), reference(runs, n); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("spanShares(%v, %d) = %v, want %v", runs, n, got, want)
		}
	}
	runs := make([][2]int, 1<<18)
	for i := range runs {
		runs[i] = [2]int{i, i + 1}
	}
	withinDeadline(t, 10*time.Second, func() { spanShares(runs, 2*len(runs)-1) })
}

// Point 5b: joinRotatedRuns compared every rotated run with every later one
// once one of them was marked as edited, which any file can do.
func TestJoinRotatedRunsBounded(t *testing.T) {
	var rest []textFragment
	for i := 0; i < 100000; i++ {
		f := textFragment{x: float64(i % 500), y: float64(i / 500), fontSize: 2,
			rotation: 10 + float64(i/500)*3, edited: i == 0}
		f.text.WriteString("r")
		rest = append(rest, f)
	}
	withinDeadline(t, hardeningDeadline, func() { joinRotatedRuns(nil, rest) })
}

// Point 6a: ReplaceText with paragraph reflow read the page's rules and its
// paragraphs again for every match.
func TestReflowWorkPerPage(t *testing.T) {
	page := func(n int) *Page {
		var b strings.Builder
		b.WriteString("BT /F1 10 Tf\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "1 0 0 1 %d %d Tm (a) Tj\n", 20+(i%10)*20, 800-(i/10)*12)
		}
		b.WriteString("ET")
		objs := pageWith("", "", "<< /Font << /F1 5 0 R >> >>", b.String())
		objs[2] = strings.Replace(objs[2], "[0 0 200 200]", "[0 0 595 842]", 1)
		objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
		return mustPage(t, openHardening(t, hardeningPDF(objs...)))
	}
	cost := func(n int) uint64 {
		p := page(n)
		return allocatedBy(func() {
			if _, err := p.ReplaceText("a", "b", ReplaceOptions{Adjustment: ReplaceAdjustmentWholeWordsHyphenation}); err != nil {
				t.Fatal(err)
			}
		})
	}
	small, large := cost(250), cost(1000)
	// Four times the matches on a page four times as full: linear work is
	// 4x and more, quadratic 16x.
	if large > 10*small {
		t.Errorf("1000 matches allocated %d, 250 allocated %d", large, small)
	}
}

// Point 6b: pointInQuad tests the bounding box first and accepts an
// axis-aligned rectangle from it. It gives what the vertex-order test gave.
func TestPointInQuadMatchesConvexTest(t *testing.T) {
	reference := func(x, y float64, q QuadPoint) bool {
		pts := [4][2]float64{{q.X1, q.Y1}, {q.X2, q.Y2}, {q.X3, q.Y3}, {q.X4, q.Y4}}
		for _, ord := range [3][4]int{{0, 1, 3, 2}, {0, 1, 2, 3}, {0, 2, 1, 3}} {
			var poly [4][2]float64
			for k, i := range ord {
				poly[k] = pts[i]
			}
			if inside, convex := pointInConvex(x, y, poly); convex {
				return inside
			}
		}
		minX := math.Min(math.Min(q.X1, q.X2), math.Min(q.X3, q.X4))
		maxX := math.Max(math.Max(q.X1, q.X2), math.Max(q.X3, q.X4))
		minY := math.Min(math.Min(q.Y1, q.Y2), math.Min(q.Y3, q.Y4))
		maxY := math.Max(math.Max(q.Y1, q.Y2), math.Max(q.Y3, q.Y4))
		return x >= minX && x <= maxX && y >= minY && y <= maxY
	}
	rng := rand.New(rand.NewSource(2))
	grid := func() float64 { return float64(rng.Intn(9)) }
	for i := 0; i < 200000; i++ {
		var q QuadPoint
		switch i % 3 {
		case 0: // a rectangle, its corners in a random order
			x0, y0 := grid(), grid()
			x1, y1 := x0+1+grid(), y0+1+grid()
			c := [4][2]float64{{x0, y0}, {x1, y0}, {x0, y1}, {x1, y1}}
			rng.Shuffle(4, func(a, b int) { c[a], c[b] = c[b], c[a] })
			q = QuadPoint{c[0][0], c[0][1], c[1][0], c[1][1], c[2][0], c[2][1], c[3][0], c[3][1]}
		case 1: // any four grid points: degenerate, rotated, crossed
			q = QuadPoint{grid(), grid(), grid(), grid(), grid(), grid(), grid(), grid()}
		default: // a turned box
			q = glyphBand(grid(), grid(), 1+grid(), 1+grid(), rng.Float64()*360)
		}
		x, y := grid()+float64(rng.Intn(3))/2-0.5, grid()+float64(rng.Intn(3))/2-0.5
		if got, want := pointInQuad(x, y, q), reference(x, y, q); got != want {
			t.Fatalf("pointInQuad(%g, %g, %+v) = %v, want %v", x, y, q, got, want)
		}
	}
}

// Point 6c: glyphsIn found overprinted copies by comparing each glyph with
// every one counted before. It counts what that comparison counted.
func TestGlyphsInMatchesPairwise(t *testing.T) {
	reference := func(glyphs []editGlyph, regions []QuadPoint) int {
		var seen []editGlyph
		for _, g := range glyphs {
			if !pointInAnyQuad(g.x, g.y, regions) {
				continue
			}
			dup := false
			for _, s := range seen {
				if s.r == g.r && math.Abs(s.x-g.x) <= 0.5 && math.Abs(s.y-g.y) <= 0.5 {
					dup = true
					break
				}
			}
			if !dup {
				seen = append(seen, g)
			}
		}
		return len(seen)
	}
	rng := rand.New(rand.NewSource(3))
	regions := []QuadPoint{rectAsQuadPoint(Rectangle{LLX: 0, LLY: 0, URX: 20, URY: 20})}
	for c := 0; c < 500; c++ {
		var glyphs []editGlyph
		for i := rng.Intn(200); i > 0; i-- {
			glyphs = append(glyphs, editGlyph{r: rune('a' + rng.Intn(3)),
				x: float64(rng.Intn(100)) / 4, y: float64(rng.Intn(100)) / 4})
		}
		if got, want := glyphsIn(glyphs, regions), reference(glyphs, regions); got != want {
			t.Fatalf("case %d: %d, want %d", c, got, want)
		}
	}
	line := make([]editGlyph, 160000)
	for i := range line {
		line[i] = editGlyph{r: rune('a' + i%26), x: float64(i) * 0.06, y: 10}
	}
	long := []QuadPoint{rectAsQuadPoint(Rectangle{LLX: 0, LLY: 0, URX: 1e5, URY: 20})}
	withinDeadline(t, 5*time.Second, func() { glyphsIn(line, long) })
}
