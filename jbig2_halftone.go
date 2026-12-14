// SPDX-License-Identifier: MIT

package asposepdf

import "encoding/binary"

// Pattern dictionaries and halftone regions (ITU-T T.88 §6.6, §6.7). A pattern
// dictionary holds a set of equal-size pattern bitmaps (a collective bitmap split
// by index); a halftone region decodes a grayscale image (Gray-coded bitplanes)
// and stamps the indexed pattern at each grid position.

func (st *jbig2State) handlePatternDict(s jbig2Segment) {
	d := s.data
	if len(d) < 7 {
		return
	}
	flags := d[0]
	hdmmr := flags & 1
	hdTemplate := int(flags>>1) & 3
	hdpw := int(d[1])
	hdph := int(d[2])
	grayMax := int(binary.BigEndian.Uint32(d[3:]))
	if hdpw <= 0 || hdph <= 0 || grayMax < 0 || grayMax > 1<<16 {
		return
	}
	n := grayMax + 1
	collW := n * hdpw
	var collective jbig2Bitmap
	if hdmmr == 1 {
		collective = jbig2MMRDecode(st.work, d[7:], collW, hdph)
	} else {
		at := []jbig2Point{{-hdpw, 0}, {-3, -1}, {2, -2}, {-2, -2}}
		if hdTemplate != 0 {
			at = []jbig2Point{{-hdpw, 0}}
		}
		ctx := newJBIG2Ctx(1)
		dec := newMQDecoder(d, 7, len(d))
		collective = decodeGenericBitmap(st.work, collW, hdph, hdTemplate, false, nil, at, dec, ctx.gb)
	}
	// The patterns are cut from the collective bitmap, so there are none
	// when it could not be made: 65,537 patterns of 255 by 255 were made of
	// seven bytes that way, 4 GB of them.
	if len(collective) != hdph {
		return
	}
	patterns := make([]jbig2Bitmap, n)
	for i := 0; i < n; i++ {
		pat := st.work.bitmap(hdpw, hdph)
		if len(pat) != hdph {
			return
		}
		for y := 0; y < hdph; y++ {
			copy(pat[y], collective[y][i*hdpw:])
		}
		patterns[i] = pat
	}
	st.patterns[s.number] = patterns
}

func (st *jbig2State) handleHalftoneRegion(s jbig2Segment) {
	d := s.data
	if len(d) < 17+1+16 {
		return
	}
	rw := int(binary.BigEndian.Uint32(d[0:]))
	rh := int(binary.BigEndian.Uint32(d[4:]))
	rx := int(binary.BigEndian.Uint32(d[8:]))
	ry := int(binary.BigEndian.Uint32(d[12:]))
	regionCombo := int(d[16]) & 7
	p := 17

	hflags := d[p]
	p++
	hmmr := hflags & 1
	hTemplate := int(hflags>>1) & 3
	hEnableSkip := (hflags>>3)&1 == 1
	hCombOp := int(hflags>>4) & 7
	hDefPixel := int(hflags>>7) & 1

	hgw := int(binary.BigEndian.Uint32(d[p:]))
	hgh := int(binary.BigEndian.Uint32(d[p+4:]))
	hgx := int(int32(binary.BigEndian.Uint32(d[p+8:])))
	hgy := int(int32(binary.BigEndian.Uint32(d[p+12:])))
	p += 16
	if p+4 > len(d) {
		return
	}
	hrx := int(binary.BigEndian.Uint16(d[p:]))
	hry := int(binary.BigEndian.Uint16(d[p+2:]))
	p += 4

	// Patterns come from the referred-to pattern dictionary.
	var patterns []jbig2Bitmap
	for _, r := range s.refs {
		if pats, ok := st.patternsOf(r); ok {
			patterns = pats
			break
		}
	}
	if len(patterns) == 0 || rw <= 0 || rh <= 0 || hgw <= 0 || hgh <= 0 ||
		rw > 1<<20 || rh > 1<<20 || hgw > 1<<20 || hgh > 1<<20 {
		return
	}
	hpw := len(patterns[0][0])
	hph := len(patterns[0])

	// Optional skip bitmap: grid cells whose pattern lies entirely off-region.
	var skip jbig2Bitmap
	if hEnableSkip {
		skip = st.work.bitmap(hgw, hgh)
		if len(skip) != hgh {
			return // a grid no bitmap can hold: its cells were written to anyway
		}
		for m := 0; m < hgh; m++ {
			for nn := 0; nn < hgw; nn++ {
				x := (hgx + m*hry + nn*hrx) >> 8
				y := (hgy + m*hrx - nn*hry) >> 8
				if x+hpw <= 0 || x >= rw || y+hph <= 0 || y >= rh {
					skip[m][nn] = 1
				}
			}
		}
	}

	bpp := jbig2Log2(len(patterns))
	planes := st.decodeGrayscale(d, p, hgw, hgh, bpp, hmmr, hTemplate, skip)

	region := st.work.bitmap(rw, rh)
	if hDefPixel != 0 {
		for i := range region {
			for j := range region[i] {
				region[i][j] = 1
			}
		}
	}
	// A cell's value is read from the planes as the cell is drawn. The values
	// were first put in a table of a machine word a cell, of the size the
	// segment gives whether or not a plane of that size could be made: a grid
	// of 70,000 by 1,000 took 540 MB, a larger one all the memory there is.
	for m := 0; m < hgh && len(region) > 0 && st.work.take(hgw); m++ {
		for nn := 0; nn < hgw; nn++ {
			if skip != nil && skip[m][nn] != 0 {
				continue
			}
			gi := jbig2GrayValue(planes, m, nn)
			if gi >= len(patterns) {
				continue
			}
			x := (hgx + m*hry + nn*hrx) >> 8
			y := (hgy + m*hrx - nn*hry) >> 8
			st.work.blit(region, patterns[gi], x, y, hCombOp)
		}
	}
	st.composite(region, rx, ry, regionCombo)
}

// jbig2GrayValue is the value of cell (m, n) of a halftone's grayscale image,
// from its Gray-coded bitplanes, the lowest first (ITU-T T.88 Annex C.5). A
// plane that could not be made reads as zeros.
func jbig2GrayValue(planes []jbig2Bitmap, m, n int) int {
	bit, val := 0, 0
	for j := len(planes) - 1; j >= 0; j-- {
		if m < len(planes[j]) && n < len(planes[j][m]) {
			bit ^= int(planes[j][m][n])
		}
		val = val<<1 | bit
	}
	return val
}

// decodeGrayscale decodes the bpp Gray-coded bitplanes of a halftone grayscale
// image (ITU-T T.88 Annex C.5), the lowest first.
func (st *jbig2State) decodeGrayscale(d []byte, off, hgw, hgh, bpp int, hmmr byte, hTemplate int, skip jbig2Bitmap) []jbig2Bitmap {
	planes := make([]jbig2Bitmap, bpp)
	at := []jbig2Point{{3, -1}, {-3, -1}, {2, -2}, {-2, -2}}
	if hTemplate >= 2 {
		at = []jbig2Point{{2, -1}}
	} else if hTemplate == 1 {
		at = []jbig2Point{{3, -1}}
	}

	if hmmr == 1 {
		// All planes are MMR-coded consecutively (each terminated by EOFB); decode
		// from a single advancing reader over the data.
		pos := off
		for j := bpp - 1; j >= 0; j-- {
			planes[j] = jbig2MMRDecodeAdvance(st.work, d, &pos, hgw, hgh)
		}
	} else {
		ctx := newJBIG2Ctx(1)
		dec := newMQDecoder(d, off, len(d))
		for j := bpp - 1; j >= 0; j-- {
			planes[j] = decodeGenericBitmap(st.work, hgw, hgh, hTemplate, false, skip, at, dec, ctx.gb)
		}
	}
	return planes
}

// jbig2MMRDecodeAdvance decodes one MMR (Group 4) bitplane starting at *pos and
// advances *pos past the bytes consumed (byte-aligned, skipping a trailing EOFB),
// so consecutive halftone bitplanes can be decoded from one buffer.
func jbig2MMRDecodeAdvance(wk *jbig2Work, d []byte, pos *int, width, height int) jbig2Bitmap {
	bm := wk.bitmap(width, height)
	if len(bm) != height || width <= 0 {
		return bm
	}
	br := &ccittBits{data: d[*pos:]}
	ref := newCCITTLine(nil, width)
	var spare []int
	for y := 0; y < height; y++ {
		// A row has a changing element a column at most; damaged data can
		// repeat one without end, so twice that is where a row is given up.
		cur, ok, err := ccittDecodeRow(br, ref, width, -1, ccittFreeChanges+2*width, spare)
		if err != nil || !ok {
			break
		}
		row := bm[y]
		color := 0
		p := 0
		for _, c := range cur {
			if c > width {
				c = width
			}
			if color == 1 {
				for x := p; x < c; x++ {
					row[x] = 1
				}
			}
			p = c
			color ^= 1
			if p >= width {
				break
			}
		}
		spare = ref.at
		ref = newCCITTLine(cur, width)
	}
	// A plane ends with an EOFB (two EOL codes, 000000000001 twice) and is then
	// padded to a whole byte: the next plane starts after both.
	save := *br
	eofb := 0
	for i := 0; i < 24; i++ {
		eofb = eofb<<1 | br.bit()
	}
	if eofb != 0x001001 {
		*br = save
	}
	br.align()
	*pos += br.pos
	return bm
}
