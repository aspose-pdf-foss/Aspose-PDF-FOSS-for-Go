// SPDX-License-Identifier: MIT

package asposepdf

import "math"

// JPEG2000 tier-2: tile/resolution/subband/precinct/code-block geometry, the
// packet iterators (all five progression orders), tag trees for code-block
// inclusion and zero-bit-planes, and the packet-header parser. A port of
// pdf.js (jpx.js), but for the orders that go by position (jpxPositionPackets).

type jpxResolution struct {
	trx0, try0, trx1, try1 int
	resLevel               int
	precinct               jpxPrecinctParams
	subbands               []*jpxSubband
}

type jpxPrecinctParams struct {
	precinctWidth, precinctHeight                    int
	numprecinctswide, numprecinctshigh, numprecincts int
	precinctWidthInSubband, precinctHeightInSubband  int
}

type jpxSubband struct {
	typ                       string // "LL","HL","LH","HH"
	tbx0, tby0, tbx1, tby1    int
	resolution                *jpxResolution
	codeblocks                []*jpxCodeblock
	precincts                 map[int]*jpxPrecinct
	cbWidthLog2, cbHeightLog2 int
}

type jpxChunk struct {
	data         []byte
	start, end   int
	codingpasses int
}

type jpxCodeblock struct {
	cbx, cby                   int
	tbx0, tby0, tbx1, tby1     int
	tbx0_, tby0_, tbx1_, tby1_ int
	precinctNumber             int
	subbandType                string
	Lblock                     int
	includedSet                bool
	zeroBitPlanes              int
	data                       []jpxChunk
	precinct                   *jpxPrecinct
}

type jpxPrecinct struct {
	cbxMin, cbyMin, cbxMax, cbyMax int
	inclusionTree                  *jpxInclusionTree
	zeroBitPlanesTree              *jpxTagTree
	hasTrees                       bool
	codeblocks                     []*jpxCodeblock
}

type jpxPacket struct {
	layerNumber int
	codeblocks  []*jpxCodeblock
}

// jpxInitializeTile lays out the components of a tile and gives each its coding
// style. Only a tile the codestream has data for is laid out.
func jpxInitializeTile(ctx *jpxContext, tileIndex int) {
	tile := ctx.tiles[tileIndex]
	x0, y0, x1, y1 := ctx.SIZ.tileArea(tileIndex)
	tile.components = make([]*jpxTileComp, ctx.SIZ.Csiz)
	for c, of := range ctx.components {
		comp := &jpxTileComp{
			tcx0: ceilDivJ(x0, of.XRsiz), tcy0: ceilDivJ(y0, of.YRsiz),
			tcx1: ceilDivJ(x1, of.XRsiz), tcy1: ceilDivJ(y1, of.YRsiz),
		}
		comp.width = comp.tcx1 - comp.tcx0
		comp.height = comp.tcy1 - comp.tcy0
		tile.components[c] = comp
		comp.quant = jpxStyle(c, tile.QCC, tile.QCD, ctx.QCC, ctx.QCD)
		comp.coding = jpxStyle(c, tile.COC, tile.COD, ctx.COC, ctx.COD)
	}
	// What only a COD gives (markers, order, layers, the component
	// transform) is read from here, never from a component's COC.
	tile.codingStyleDefault = jpxFirst(tile.COD, ctx.COD)
}

// jpxStyle is what a component of a tile is coded or quantized with: the
// tile's own value for it, else the tile's default, else the main header's
// value for it, else its default (A.6). A main header's value for a
// component used to stand before the tile's default.
func jpxStyle[T any](c int, own []*T, tileDefault *T, main []*T, mainDefault *T) *T {
	if c < len(own) && own[c] != nil {
		return own[c]
	}
	if tileDefault != nil {
		return tileDefault
	}
	if c < len(main) && main[c] != nil {
		return main[c]
	}
	return mainDefault
}

func jpxFirst[T any](a, b *T) *T {
	if a != nil {
		return a
	}
	return b
}

type jpxBlocksDim struct{ PPx, PPy, xcb_, ycb_ int }

func jpxGetBlocksDimensions(comp *jpxTileComp, r int) jpxBlocksDim {
	cod := comp.coding
	var d jpxBlocksDim
	if !cod.entropyCoderWithCustomPrecincts {
		d.PPx, d.PPy = 15, 15
	} else {
		d.PPx = cod.precinctsSizes[r].PPx
		d.PPy = cod.precinctsSizes[r].PPy
	}
	if r > 0 {
		d.xcb_ = minI(cod.xcb, d.PPx-1)
		d.ycb_ = minI(cod.ycb, d.PPy-1)
	} else {
		d.xcb_ = minI(cod.xcb, d.PPx)
		d.ycb_ = minI(cod.ycb, d.PPy)
	}
	return d
}

func jpxBuildPrecincts(res *jpxResolution, d jpxBlocksDim) {
	precinctWidth := 1 << uint(d.PPx)
	precinctHeight := 1 << uint(d.PPy)
	isZeroRes := res.resLevel == 0
	sub := 0
	if !isZeroRes {
		sub = -1
	}
	res.precinct = jpxPrecinctParams{
		precinctWidth:           precinctWidth,
		precinctHeight:          precinctHeight,
		precinctWidthInSubband:  1 << uint(d.PPx+sub),
		precinctHeightInSubband: 1 << uint(d.PPy+sub),
	}
	if res.trx1 > res.trx0 {
		res.precinct.numprecinctswide = int(math.Ceil(float64(res.trx1)/float64(precinctWidth))) - floorDivI(res.trx0, precinctWidth)
	}
	if res.try1 > res.try0 {
		res.precinct.numprecinctshigh = int(math.Ceil(float64(res.try1)/float64(precinctHeight))) - floorDivI(res.try0, precinctHeight)
	}
	res.precinct.numprecincts = res.precinct.numprecinctswide * res.precinct.numprecinctshigh
}

func floorDivI(a, b int) int { return int(math.Floor(float64(a) / float64(b))) }

func jpxBuildCodeblocks(work *codecWork, sb *jpxSubband, d jpxBlocksDim) {
	xcb_, ycb_ := d.xcb_, d.ycb_
	cbW := 1 << uint(xcb_)
	cbH := 1 << uint(ycb_)
	cbx0 := sb.tbx0 >> uint(xcb_)
	cby0 := sb.tby0 >> uint(ycb_)
	cbx1 := (sb.tbx1 + cbW - 1) >> uint(xcb_)
	cby1 := (sb.tby1 + cbH - 1) >> uint(ycb_)
	pp := sb.resolution.precinct
	work.need(jpxWorkBand, 1)
	if cbx1 > cbx0 && cby1 > cby0 {
		work.need((cbx1-cbx0)*(cby1-cby0), jpxWorkCodeblock)
	}
	sb.precincts = map[int]*jpxPrecinct{}
	sb.cbWidthLog2, sb.cbHeightLog2 = xcb_, ycb_
	for j := cby0; j < cby1; j++ {
		for i := cbx0; i < cbx1; i++ {
			cb := &jpxCodeblock{
				cbx: i, cby: j,
				tbx0: cbW * i, tby0: cbH * j,
				tbx1: cbW * (i + 1), tby1: cbH * (j + 1),
				Lblock: 3, subbandType: sb.typ,
			}
			cb.tbx0_ = maxI(sb.tbx0, cb.tbx0)
			cb.tby0_ = maxI(sb.tby0, cb.tby0)
			cb.tbx1_ = minI(sb.tbx1, cb.tbx1)
			cb.tby1_ = minI(sb.tby1, cb.tby1)
			// Precincts are counted from the origin of the reference grid, not
			// from the corner of the tile.
			pi := floorDivI(cb.tbx0_, pp.precinctWidthInSubband) - floorDivI(sb.resolution.trx0, pp.precinctWidth)
			pj := floorDivI(cb.tby0_, pp.precinctHeightInSubband) - floorDivI(sb.resolution.try0, pp.precinctHeight)
			precinctNumber := pi + pj*pp.numprecinctswide
			cb.precinctNumber = precinctNumber
			if cb.tbx1_ <= cb.tbx0_ || cb.tby1_ <= cb.tby0_ {
				continue
			}
			sb.codeblocks = append(sb.codeblocks, cb)
			pr := sb.precincts[precinctNumber]
			if pr != nil {
				if i < pr.cbxMin {
					pr.cbxMin = i
				} else if i > pr.cbxMax {
					pr.cbxMax = i
				}
				if j < pr.cbyMin {
					pr.cbyMin = j
				} else if j > pr.cbyMax {
					pr.cbyMax = j
				}
			} else {
				pr = &jpxPrecinct{cbxMin: i, cbyMin: j, cbxMax: i, cbyMax: j}
				sb.precincts[precinctNumber] = pr
			}
			cb.precinct = pr
			pr.codeblocks = append(pr.codeblocks, cb)
		}
	}
}

var jpxSubbandGainLog2 = map[string]int{"LL": 0, "LH": 1, "HL": 1, "HH": 2}

func jpxBuildPackets(ctx *jpxContext) {
	tile := ctx.currentTile
	for c := 0; c < ctx.SIZ.Csiz; c++ {
		comp := tile.components[c]
		NL := comp.coding.decompositionLevelsCount
		for r := 0; r <= NL; r++ {
			d := jpxGetBlocksDimensions(comp, r)
			res := &jpxResolution{resLevel: r}
			scale := float64(int(1) << uint(NL-r))
			res.trx0 = int(math.Ceil(float64(comp.tcx0) / scale))
			res.try0 = int(math.Ceil(float64(comp.tcy0) / scale))
			res.trx1 = int(math.Ceil(float64(comp.tcx1) / scale))
			res.try1 = int(math.Ceil(float64(comp.tcy1) / scale))
			jpxBuildPrecincts(res, d)
			if r == 0 {
				sb := &jpxSubband{typ: "LL", tbx0: res.trx0, tby0: res.try0, tbx1: res.trx1, tby1: res.try1, resolution: res}
				jpxBuildCodeblocks(ctx.work, sb, d)
				res.subbands = []*jpxSubband{sb}
			} else {
				bscale := float64(int(1) << uint(NL-r+1))
				mk := func(typ string, ox, oy float64) *jpxSubband {
					sb := &jpxSubband{
						typ:        typ,
						tbx0:       int(math.Ceil(float64(comp.tcx0)/bscale - ox)),
						tby0:       int(math.Ceil(float64(comp.tcy0)/bscale - oy)),
						tbx1:       int(math.Ceil(float64(comp.tcx1)/bscale - ox)),
						tby1:       int(math.Ceil(float64(comp.tcy1)/bscale - oy)),
						resolution: res,
					}
					jpxBuildCodeblocks(ctx.work, sb, d)
					return sb
				}
				res.subbands = []*jpxSubband{mk("HL", 0.5, 0), mk("LH", 0, 0.5), mk("HH", 0.5, 0.5)}
			}
			comp.resolutions = append(comp.resolutions, res)
		}
	}
	tile.packets = newJPXPacketIterator(ctx)
}

func jpxCreatePacket(work *codecWork, res *jpxResolution, precinctNumber, layerNumber int) *jpxPacket {
	var cbs []*jpxCodeblock
	for _, sb := range res.subbands {
		if pr := sb.precincts[precinctNumber]; pr != nil {
			work.need(len(pr.codeblocks), 1)
			cbs = append(cbs, pr.codeblocks...)
		}
	}
	work.need(jpxWorkPacket, 1)
	return &jpxPacket{layerNumber: layerNumber, codeblocks: cbs}
}

// jpxPacketIterator yields packets in the tile's progression order.
type jpxPacketIterator struct {
	next func() *jpxPacket
}

func (it *jpxPacketIterator) nextPacket() *jpxPacket { return it.next() }

func newJPXPacketIterator(ctx *jpxContext) *jpxPacketIterator {
	tile := ctx.currentTile
	layers := tile.codingStyleDefault.layersCount
	ncomp := ctx.SIZ.Csiz
	maxLevels := 0
	for q := 0; q < ncomp; q++ {
		if n := tile.components[q].coding.decompositionLevelsCount; n > maxLevels {
			maxLevels = n
		}
	}
	prog := tile.codingStyleDefault.progressionOrder
	it := &jpxPacketIterator{}

	switch prog {
	case 0: // LRCP
		l, r, i, k := 0, 0, 0, 0
		it.next = func() *jpxPacket {
			for ; l < layers; l++ {
				for ; r <= maxLevels; r++ {
					for ; i < ncomp; i++ {
						ctx.work.need(1, 1)
						comp := tile.components[i]
						if r > comp.coding.decompositionLevelsCount {
							continue
						}
						res := comp.resolutions[r]
						if k < res.precinct.numprecincts {
							p := jpxCreatePacket(ctx.work, res, k, l)
							k++
							return p
						}
						k = 0
					}
					i = 0
				}
				r = 0
			}
			return nil
		}
	case 1: // RLCP
		r, l, i, k := 0, 0, 0, 0
		it.next = func() *jpxPacket {
			for ; r <= maxLevels; r++ {
				for ; l < layers; l++ {
					for ; i < ncomp; i++ {
						ctx.work.need(1, 1)
						comp := tile.components[i]
						if r > comp.coding.decompositionLevelsCount {
							continue
						}
						res := comp.resolutions[r]
						if k < res.precinct.numprecincts {
							p := jpxCreatePacket(ctx.work, res, k, l)
							k++
							return p
						}
						k = 0
					}
					i = 0
				}
				l = 0
			}
			return nil
		}
	case 2, 3, 4: // RPCL, PCRL, CPRL
		it.next = jpxPositionPackets(ctx, prog, layers, maxLevels)
	default: // no such order: read as LRCP
		l, r, i, k := 0, 0, 0, 0
		it.next = func() *jpxPacket {
			for ; l < layers; l++ {
				for ; r <= maxLevels; r++ {
					for ; i < ncomp; i++ {
						ctx.work.need(1, 1)
						comp := tile.components[i]
						if r > comp.coding.decompositionLevelsCount {
							continue
						}
						res := comp.resolutions[r]
						if k < res.precinct.numprecincts {
							p := jpxCreatePacket(ctx.work, res, k, l)
							k++
							return p
						}
						k = 0
					}
					i = 0
				}
				r = 0
			}
			return nil
		}
	}
	return it
}

// jpxPrecinctRef names a precinct of a tile: component, resolution, number.
type jpxPrecinctRef struct{ c, r, k int }

// jpxPositionPackets yields the packets of the tile in an order that goes by
// position, RPCL (2), PCRL (3) or CPRL (4), as ISO/IEC 15444-1 B.12.1.3-5 and
// OpenJPEG have it: positions on the reference grid of the tile, stepped by the
// smallest precinct in that grid, each component and resolution taking the
// precinct that starts there, and its layers in turn. They were read as LRCP (pdf-go-vvc3), which pdf.js does for
// none of them but goes by precinct number for RPCL, wrong when precincts of
// components or resolutions do not line up.
func jpxPositionPackets(ctx *jpxContext, prog, layers, maxLevels int) func() *jpxPacket {
	tile := ctx.currentTile
	ncomp := ctx.SIZ.Csiz
	tx0, ty0, tx1, ty1 := ctx.SIZ.tileArea(tile.index)
	X0, Y0, X1, Y1 := int64(tx0), int64(ty0), int64(tx1), int64(ty1)
	// log2 of a precinct's size in its resolution.
	log2 := func(v int) int64 {
		n := int64(0)
		for v > 1 {
			v >>= 1
			n++
		}
		return n
	}
	// A shift past what a tile can span stands for a step no tile reaches.
	shl := func(v, n int64) int64 {
		if n > 40 {
			n = 40
		}
		return v << uint(n)
	}
	// The step: the smallest precinct of any component and resolution, in the
	// reference grid. A smaller one would give the same order, more slowly.
	sx, sy := int64(math.MaxInt64), int64(math.MaxInt64)
	for c := 0; c < ncomp; c++ {
		comp := tile.components[c]
		of := ctx.components[c]
		nl := comp.coding.decompositionLevelsCount
		for r := 0; r <= nl; r++ {
			pp := comp.resolutions[r].precinct
			sx = min(sx, shl(int64(of.XRsiz), log2(pp.precinctWidth)+int64(nl-r)))
			sy = min(sy, shl(int64(of.YRsiz), log2(pp.precinctHeight)+int64(nl-r)))
		}
	}
	seen := make([][][]bool, ncomp)
	for c := range seen {
		seen[c] = make([][]bool, len(tile.components[c].resolutions))
	}
	var order []jpxPrecinctRef
	// at adds the precinct of component c and resolution r starting at x, y.
	at := func(c, r int, x, y int64) {
		ctx.work.need(1, 1)
		comp := tile.components[c]
		nl := comp.coding.decompositionLevelsCount
		if r > nl {
			return
		}
		res := comp.resolutions[r]
		pp := res.precinct
		if pp.numprecincts == 0 {
			return
		}
		of := ctx.components[c]
		level := int64(nl - r)
		dx, dy := int64(of.XRsiz), int64(of.YRsiz)
		pdx, pdy := log2(pp.precinctWidth), log2(pp.precinctHeight)
		trx0, try0 := int64(res.trx0), int64(res.try0)
		if !(y%shl(dy, pdy+level) == 0 || y == Y0 && shl(try0, level)%shl(1, pdy+level) != 0) {
			return
		}
		if !(x%shl(dx, pdx+level) == 0 || x == X0 && shl(trx0, level)%shl(1, pdx+level) != 0) {
			return
		}
		ceil := func(a, b int64) int64 { return (a + b - 1) / b }
		prci := ceil(x, shl(dx, level))>>uint(pdx) - trx0>>uint(pdx)
		prcj := ceil(y, shl(dy, level))>>uint(pdy) - try0>>uint(pdy)
		k := prci + prcj*int64(pp.numprecinctswide)
		if prci < 0 || prcj < 0 || prci >= int64(pp.numprecinctswide) || k >= int64(pp.numprecincts) {
			return
		}
		if seen[c][r] == nil {
			seen[c][r] = make([]bool, pp.numprecincts)
		}
		if seen[c][r][k] {
			return
		}
		seen[c][r][k] = true
		order = append(order, jpxPrecinctRef{c, r, int(k)})
	}
	// positions calls f at each position of the tile.
	positions := func(f func(x, y int64)) {
		for y := Y0; y < Y1; y += sy - y%sy {
			for x := X0; x < X1; x += sx - x%sx {
				f(x, y)
			}
		}
	}
	switch prog {
	case 2: // RPCL
		for r := 0; r <= maxLevels; r++ {
			positions(func(x, y int64) {
				for c := 0; c < ncomp; c++ {
					at(c, r, x, y)
				}
			})
		}
	case 3: // PCRL
		positions(func(x, y int64) {
			for c := 0; c < ncomp; c++ {
				for r := 0; r <= maxLevels; r++ {
					at(c, r, x, y)
				}
			}
		})
	case 4: // CPRL
		for c := 0; c < ncomp; c++ {
			positions(func(x, y int64) {
				for r := 0; r <= maxLevels; r++ {
					at(c, r, x, y)
				}
			})
		}
	}
	i, l := 0, 0
	return func() *jpxPacket {
		if i >= len(order) {
			return nil
		}
		p := order[i]
		packet := jpxCreatePacket(ctx.work, tile.components[p.c].resolutions[p.r], p.k, l)
		if l++; l >= layers {
			i, l = i+1, 0
		}
		return packet
	}
}

func jpxParseTilePackets(ctx *jpxContext, data []byte, offset, dataLength int) int {
	position := 0
	// The bit buffer is 32 bits wide whatever the size of int: masked as an
	// int it did not compile for 32-bit targets (GitHub issue #32).
	var buffer uint32
	var bufferSize int
	skipNextBit := false
	readBits := func(count int) int {
		for bufferSize < count {
			b := uint32(data[offset+position])
			position++
			if skipNextBit {
				buffer = buffer<<7 | b
				bufferSize += 7
				skipNextBit = false
			} else {
				buffer = buffer<<8 | b
				bufferSize += 8
			}
			if b == 0xff {
				skipNextBit = true
			}
		}
		bufferSize -= count
		return int((buffer >> uint(bufferSize)) & (1<<uint(count) - 1))
	}
	alignToByte := func() {
		bufferSize = 0
		if skipNextBit {
			position++
			skipNextBit = false
		}
	}
	skipMarkerIfEqual := func(value byte) bool {
		if position > 0 && data[offset+position-1] == 0xff && data[offset+position] == value {
			position++
			return true
		} else if offset+position+1 < len(data) && data[offset+position] == 0xff && data[offset+position+1] == value {
			position += 2
			return true
		}
		return false
	}
	readCodingpasses := func() int {
		if readBits(1) == 0 {
			return 1
		}
		if readBits(1) == 0 {
			return 2
		}
		v := readBits(2)
		if v < 3 {
			return v + 3
		}
		v = readBits(5)
		if v < 31 {
			return v + 6
		}
		v = readBits(7)
		return v + 37
	}
	tile := ctx.currentTile
	sop := tile.codingStyleDefault.sopMarkerUsed
	eph := tile.codingStyleDefault.ephMarkerUsed
	iter := tile.packets
	for position < dataLength {
		alignToByte()
		if sop && skipMarkerIfEqual(0x91) {
			position += 4
		}
		packet := iter.nextPacket()
		if packet == nil {
			break
		}
		if readBits(1) == 0 {
			// An empty packet's header is followed by EPH too (A.8.2): left
			// there, it hid the next packet's SOP and was read as its header
			// (pdf-go-7g0x). The header is a byte below 0x80, so nothing is
			// stuffed after it.
			if eph {
				skipMarkerIfEqual(0x92)
			}
			continue
		}
		layerNumber := packet.layerNumber
		type qItem struct {
			cb           *jpxCodeblock
			codingpasses int
			dataLength   int
		}
		var queue []qItem
		for _, cb := range packet.codeblocks {
			precinct := cb.precinct
			codeblockColumn := cb.cbx - precinct.cbxMin
			codeblockRow := cb.cby - precinct.cbyMin
			codeblockIncluded := false
			firstTimeInclusion := false
			if cb.includedSet {
				codeblockIncluded = readBits(1) != 0
			} else {
				if !precinct.hasTrees {
					width := precinct.cbxMax - precinct.cbxMin + 1
					height := precinct.cbyMax - precinct.cbyMin + 1
					precinct.inclusionTree = newJPXInclusionTree(width, height, layerNumber)
					precinct.zeroBitPlanesTree = newJPXTagTree(width, height)
					precinct.hasTrees = true
					for l := 0; l < layerNumber; l++ {
						readBits(1) // consume; an invalid tag-tree bit is tolerated
					}
				}
				if precinct.inclusionTree.reset(codeblockColumn, codeblockRow, layerNumber) {
					for {
						if readBits(1) != 0 {
							valueReady := !precinct.inclusionTree.nextLevel()
							if valueReady {
								cb.includedSet = true
								codeblockIncluded = true
								firstTimeInclusion = true
								break
							}
						} else {
							precinct.inclusionTree.incrementValue(layerNumber)
							break
						}
					}
				}
			}
			if !codeblockIncluded {
				continue
			}
			if firstTimeInclusion {
				zbp := precinct.zeroBitPlanesTree
				zbp.reset(codeblockColumn, codeblockRow)
				for {
					if readBits(1) != 0 {
						valueReady := !zbp.nextLevel()
						if valueReady {
							break
						}
					} else {
						zbp.incrementValue()
					}
				}
				cb.zeroBitPlanes = zbp.value
			}
			codingpasses := readCodingpasses()
			for readBits(1) != 0 {
				cb.Lblock++
			}
			cpLog2 := jpxLog2(codingpasses)
			bits := cb.Lblock
			if codingpasses < (1 << uint(cpLog2)) {
				bits += cpLog2 - 1
			} else {
				bits += cpLog2
			}
			codedDataLength := readBits(bits)
			queue = append(queue, qItem{cb: cb, codingpasses: codingpasses, dataLength: codedDataLength})
		}
		alignToByte()
		if eph {
			skipMarkerIfEqual(0x92)
		}
		for _, q := range queue {
			// A length is read from up to 32 bits: what the tile-part does not
			// hold is not there, and a code-block made room for all of it
			// before its data was looked at (GHSA-47rr-m6qm-r2rh).
			n := q.dataLength
			if left := max(dataLength-position, 0); n < 0 || n > left {
				n = left
			}
			q.cb.data = append(q.cb.data, jpxChunk{
				data:         data,
				start:        offset + position,
				end:          offset + position + n,
				codingpasses: q.codingpasses,
			})
			position += n
		}
	}
	return position
}

func jpxLog2(x int) int {
	if x <= 1 {
		return 0
	}
	n := 0
	v := x - 1
	for v > 0 {
		v >>= 1
		n++
	}
	return n
}
