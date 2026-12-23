// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"math"
)

// JPEG2000 tier-1 → coefficients (copyCoefficients), the inverse wavelet
// transforms (5/3 reversible and 9/7 irreversible) and the inverse RCT/ICT
// colour transform plus DC level shift. Faithful port of pdf.js.

// jpxCopyCoefficients decodes every code-block of a subband (tier-1) and writes
// its dequantized coefficients into the resolution-level coefficient grid.
func jpxCopyCoefficients(work *codecWork, coefficients []float32, levelWidth, levelHeight int, sb *jpxSubband, delta float64, mb int, reversible, segmentationSymbolUsed, resetContextProbabilities bool) {
	x0 := sb.tbx0
	y0 := sb.tby0
	width := sb.tbx1 - sb.tbx0
	// Low-pass samples lie at even places of the reference grid and high-pass
	// ones at odd places: a level that begins at an odd place begins with a
	// high-pass sample.
	right := sb.resolution.trx0 & 1
	if sb.typ[0] == 'H' {
		right ^= 1
	}
	bottom := (sb.resolution.try0 & 1) * levelWidth
	if sb.typ[1] == 'H' {
		bottom = levelWidth - bottom
	}
	interleave := sb.typ != "LL"
	for _, cb := range sb.codeblocks {
		blockWidth := cb.tbx1_ - cb.tbx0_
		blockHeight := cb.tby1_ - cb.tby0_
		if blockWidth == 0 || blockHeight == 0 || len(cb.data) == 0 {
			continue
		}
		currentCodingpassType := 2
		totalLength := 0
		codingpasses := 0
		for _, ch := range cb.data {
			totalLength += ch.end - ch.start
			codingpasses += ch.codingpasses
		}
		work.need(jpxWorkModelState+codingpasses, blockWidth*blockHeight)
		bm := newJPXBitModel(blockWidth, blockHeight, cb.subbandType, cb.zeroBitPlanes)
		encoded := make([]byte, totalLength)
		pos := 0
		for _, ch := range cb.data {
			copy(encoded[pos:], ch.data[ch.start:ch.end])
			pos += ch.end - ch.start
		}
		dec := newMQDecoder(encoded, 0, totalLength)
		bm.setDecoder(dec)
		for j := 0; j < codingpasses; j++ {
			switch currentCodingpassType {
			case 0:
				bm.runSignificancePropagationPass()
			case 1:
				bm.runMagnitudeRefinementPass()
			case 2:
				bm.runCleanupPass()
				if segmentationSymbolUsed {
					bm.checkSegmentationSymbol()
				}
			}
			if resetContextProbabilities {
				bm.reset()
			}
			currentCodingpassType = (currentCodingpassType + 1) % 3
		}
		offset := cb.tbx0_ - x0 + (cb.tby0_-y0)*width
		sign := bm.sign
		magnitude := bm.magnitude
		bitsDecoded := bm.bitsDecoded
		magnitudeCorrection := 0.5
		if reversible {
			magnitudeCorrection = 0
		}
		p := 0
		for j := 0; j < blockHeight; j++ {
			row := offset / width
			levelOffset := 2*row*(levelWidth-width) + right + bottom
			for k := 0; k < blockWidth; k++ {
				n := float64(magnitude[p])
				if n != 0 {
					nb := int(bitsDecoded[p])
					correction := magnitudeCorrection
					if reversible && nb < mb {
						// The bit-planes not sent leave an interval: its middle,
						// as OpenJPEG and MuPDF take it, not its lower end
						// (pdf-go-vvc3).
						correction = 0.5
					}
					n = (n + correction) * delta
					if sign[p] != 0 {
						n = -n
					}
					var coeffPos int
					if interleave {
						coeffPos = levelOffset + (offset << 1)
					} else {
						coeffPos = offset
					}
					if reversible && nb >= mb {
						coefficients[coeffPos] = float32(n)
					} else {
						coefficients[coeffPos] = float32(n * float64(int(1)<<uint(mb-nb)))
					}
				}
				offset++
				p++
			}
			offset += width - blockWidth
		}
	}
}

type jpxSubbandCoeffs struct {
	x0, y0        int // where the level begins on its reference grid
	width, height int
	items         []float32
}

// jpxTransformTile dequantizes and inverse-transforms one component of the tile,
// returning the spatial-domain samples.
func jpxTransformTile(ctx *jpxContext, tile *jpxTile, c int) *jpxSubbandCoeffs {
	comp := tile.components[c]
	cod := comp.coding
	q := comp.quant
	NL := cod.decompositionLevelsCount
	reversible := cod.reversibleTransformation
	precision := ctx.components[c].precision

	ctx.work.need(comp.width*comp.height, jpxWorkSample)

	var subbandCoefficients []*jpxSubbandCoeffs
	b := 0
	for i := 0; i <= NL; i++ {
		res := comp.resolutions[i]
		width := res.trx1 - res.trx0
		height := res.try1 - res.try0
		coeffs := make([]float32, width*height)
		for _, sb := range res.subbands {
			var mu, epsilon int
			if !q.scalarExpounded {
				mu = q.SPqcds[0].mu
				epsilon = q.SPqcds[0].epsilon
				if i > 0 {
					epsilon += 1 - i
				}
			} else {
				mu = q.SPqcds[b].mu
				epsilon = q.SPqcds[b].epsilon
				b++
			}
			gainLog2 := jpxSubbandGainLog2[sb.typ]
			var delta float64
			if reversible {
				delta = 1
			} else {
				delta = math.Pow(2, float64(precision+gainLog2-epsilon)) * (1 + float64(mu)/2048)
			}
			mb := q.guardBits + epsilon - 1
			jpxCopyCoefficients(ctx.work, coeffs, width, height, sb, delta, mb, reversible, cod.segmentationSymbolUsed, cod.resetContextProbabilities)
		}
		subbandCoefficients = append(subbandCoefficients, &jpxSubbandCoeffs{x0: res.trx0, y0: res.try0, width: width, height: height, items: coeffs})
	}
	filter := jpxIrreversibleFilter
	if reversible {
		filter = jpxReversibleFilter
	}
	ll := subbandCoefficients[0]
	for _, band := range subbandCoefficients[1:] {
		ll = jpxIterate(ll, band, filter)
	}
	return ll
}

// jpxTransformComponents decodes every tile and puts it in its place in the
// image, as interleaved 8-bit samples. A tile without data stays 0.
func jpxTransformComponents(ctx *jpxContext) (*jpxImageOut, error) {
	siz := ctx.SIZ
	width, height, ncomp := siz.Xsiz-siz.XOsiz, siz.Ysiz-siz.YOsiz, siz.Csiz
	var out []byte
	for _, tile := range ctx.tiles {
		if !tile.started {
			continue
		}
		if out == nil {
			ctx.work.need(siz.samples(), 1)
			out = make([]byte, width*height*ncomp)
		}
		planes := jpxTileSamples(ctx, tile)
		x0, y0, x1, y1 := siz.tileArea(tile.index)
		for c, plane := range planes {
			of, tc := ctx.components[c], tile.components[c]
			if tc.width <= 0 || tc.height <= 0 {
				continue
			}
			for y := y0; y < y1; y++ {
				// A subsampled component is spread over the reference grid.
				row := plane[(max(y/of.YRsiz, tc.tcy0)-tc.tcy0)*tc.width:][:tc.width]
				pos := ((y-siz.YOsiz)*width+x0-siz.XOsiz)*ncomp + c
				for x := x0; x < x1; x++ {
					out[pos] = row[max(x/of.XRsiz, tc.tcx0)-tc.tcx0]
					pos += ncomp
				}
			}
		}
	}
	if out == nil {
		return nil, fmt.Errorf("jpx: no tile data")
	}
	return &jpxImageOut{width: width, height: height, components: ncomp, items: out}, nil
}

// jpxTileSamples decodes the components of one tile and applies the colour
// transform and the level shift: one plane of 8-bit samples per component.
func jpxTileSamples(ctx *jpxContext, tile *jpxTile) [][]byte {
	transformed := make([][]float32, len(tile.components))
	planes := make([][]byte, len(tile.components))
	for c := range tile.components {
		transformed[c] = jpxTransformTile(ctx, tile, c).items
		planes[c] = make([]byte, len(transformed[c]))
	}
	// A sample of p bits, its level shifted, in [0, 2^p - 1]: the share of
	// the colour range it stands for, as for any image of fewer bits, made a
	// byte (pdf-go-q313: under 8 bits the level was shifted by 128 and the
	// sample taken as it was, a flat grey). More bits are cut to 8.
	clamp := func(v float64, p int) byte {
		iv := int64(v)
		top := int64(1)<<uint(p) - 1
		iv = min(max(iv, 0), top)
		switch {
		case p > 8:
			return byte(iv >> uint(p-8))
		case p < 8:
			return byte((iv*255 + top/2) / top)
		}
		return byte(iv)
	}
	offset := func(p int) float64 { return float64(int64(1)<<uint(p-1)) + 0.5 }
	plain := 0 // the first component the colour transform does not cover
	if tile.codingStyleDefault.multipleComponentTransform != 0 && len(planes) >= 3 &&
		len(planes[0]) == len(planes[1]) && len(planes[0]) == len(planes[2]) {
		plain = 3
		y0i, y1i, y2i := transformed[0], transformed[1], transformed[2]
		p := ctx.components[0].precision
		dc := offset(p)
		reversible := tile.components[0].coding.reversibleTransformation
		for j := range y0i {
			y0 := float64(y0i[j]) + dc
			y1 := float64(y1i[j])
			y2 := float64(y2i[j])
			if !reversible {
				planes[0][j] = clamp(y0+1.402*y2, p)
				planes[1][j] = clamp(y0-0.34413*y1-0.71414*y2, p)
				planes[2][j] = clamp(y0+1.772*y1, p)
			} else {
				g := y0 - math.Floor((y2+y1)/4)
				planes[0][j] = clamp(g+y2, p)
				planes[1][j] = clamp(g, p)
				planes[2][j] = clamp(g+y1, p)
			}
		}
	}
	for c := plain; c < len(planes); c++ {
		p := ctx.components[c].precision
		dc := offset(p)
		for j, v := range transformed[c] {
			planes[c][j] = clamp(float64(v)+dc, p)
		}
	}
	return planes
}

// --- inverse wavelet transform ---

// jpxBufferPadding is how far a line is mirrored past both ends for the filters.
const jpxBufferPadding = 4

func jpxTransformExtend(buf []float32, size int) {
	first, last := jpxBufferPadding, jpxBufferPadding+size-1
	for i := 1; i <= jpxBufferPadding; i++ {
		buf[first-i] = buf[first+i]
		buf[last+i] = buf[last-i]
	}
}

// jpxFilterLine undoes the wavelet transform of one line, which lies in buf
// after the padding and begins at place start of its reference grid. The
// filters take a line that begins with a low-pass sample, at an even place; a
// line from an odd place is given to them with the mirrored sample before it.
func jpxFilterLine(buf []float32, start, size int, filter func(x []float32, offset, length int)) {
	if size == 1 {
		if start&1 != 0 {
			buf[jpxBufferPadding] *= 0.5
		}
		return
	}
	jpxTransformExtend(buf, size)
	odd := start & 1
	filter(buf, jpxBufferPadding-odd, size+odd)
}

// jpxIterate performs one resolution-level inverse DWT combining ll with the
// hl/lh/hh detail band, using the supplied 1-D filter.
func jpxIterate(ll, band *jpxSubbandCoeffs, filter func(x []float32, offset, length int)) *jpxSubbandCoeffs {
	width, height, items := band.width, band.height, band.items
	if width == 0 || height == 0 {
		return band
	}
	for i, k := 0, 0; i < ll.height; i++ {
		l := (i*2+band.y0&1)*width + band.x0&1
		for j := 0; j < ll.width; j++ {
			items[l] = ll.items[k]
			k++
			l += 2
		}
	}
	buf := make([]float32, width+2*jpxBufferPadding)
	line := buf[jpxBufferPadding:][:width]
	for k := 0; k < len(items); k += width {
		copy(line, items[k:])
		jpxFilterLine(buf, band.x0, width, filter)
		copy(items[k:], line)
	}
	buf = make([]float32, height+2*jpxBufferPadding)
	line = buf[jpxBufferPadding:][:height]
	for u := 0; u < width; u++ {
		for v := range line {
			line[v] = items[u+v*width]
		}
		jpxFilterLine(buf, band.y0, height, filter)
		for v := range line {
			items[u+v*width] = line[v]
		}
	}
	return band
}

func jpxIrreversibleFilter(x []float32, offset, length int) {
	ln := length >> 1
	const alpha = -1.586134342059924
	const beta = -0.052980118572961
	const gamma = 0.882911075530934
	const delta = 0.443506852043971
	const K = 1.230174104914001
	const K_ = 1 / K
	j := offset - 3
	for n := ln + 4; n > 0; n-- {
		x[j] *= float32(K_)
		j += 2
	}
	j = offset - 2
	current := delta * float64(x[j-1])
	for n := ln + 3; n > 0; n-- {
		next := delta * float64(x[j+1])
		x[j] = float32(K*float64(x[j]) - current - next)
		j += 2
		n--
		if n <= 0 {
			break
		}
		current = delta * float64(x[j+1])
		x[j] = float32(K*float64(x[j]) - current - next)
		j += 2
	}
	j = offset - 1
	current = gamma * float64(x[j-1])
	for n := ln + 2; n > 0; n-- {
		next := gamma * float64(x[j+1])
		x[j] -= float32(current + next)
		j += 2
		n--
		if n <= 0 {
			break
		}
		current = gamma * float64(x[j+1])
		x[j] -= float32(current + next)
		j += 2
	}
	j = offset
	current = beta * float64(x[j-1])
	for n := ln + 1; n > 0; n-- {
		next := beta * float64(x[j+1])
		x[j] -= float32(current + next)
		j += 2
		n--
		if n <= 0 {
			break
		}
		current = beta * float64(x[j+1])
		x[j] -= float32(current + next)
		j += 2
	}
	if ln != 0 {
		j = offset + 1
		current = alpha * float64(x[j-1])
		for n := ln; n > 0; n-- {
			next := alpha * float64(x[j+1])
			x[j] -= float32(current + next)
			j += 2
			n--
			if n <= 0 {
				break
			}
			current = alpha * float64(x[j+1])
			x[j] -= float32(current + next)
			j += 2
		}
	}
}

func jpxReversibleFilter(x []float32, offset, length int) {
	ln := length >> 1
	j := offset
	for n := ln + 1; n > 0; n-- {
		x[j] -= float32((int(x[j-1]) + int(x[j+1]) + 2) >> 2)
		j += 2
	}
	j = offset + 1
	for n := ln; n > 0; n-- {
		x[j] += float32((int(x[j-1]) + int(x[j+1])) >> 1)
		j += 2
	}
}
