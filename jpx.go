// SPDX-License-Identifier: MIT

package asposepdf

import (
	"encoding/binary"
	"fmt"
	"math"
)

// JPEG2000 (ISO/IEC 15444-1) decoding for the PDF /JPXDecode filter. This is a
// faithful pure-Go port of the pdf.js JpxImage decoder: codestream parsing,
// tier-2 packet parsing with tag trees, tier-1 EBCOT (sharing the MQ arithmetic
// decoder with JBIG2, jbig2_mq.go), inverse 5/3 / 9/7 wavelet transforms and the
// RCT/ICT colour transform. Epic pdf-go-8ju. Supported subset: any tile grid,
// scalar quantization, standard (non-bypass) code-blocks, the five progression
// orders; not supported: arithmetic-coding bypass / per-pass termination /
// vertically causal (these set jpxErr), and POC, PPM, PPT and RGN, which are
// skipped.

// --- parsed codestream structures (mirroring pdf.js context) ---

type jpxSIZ struct {
	Xsiz, Ysiz, XOsiz, YOsiz     int
	XTsiz, YTsiz, XTOsiz, YTOsiz int
	Csiz                         int
}

type jpxComp struct {
	precision                     int
	isSigned                      bool
	XRsiz, YRsiz                  int
	x0, x1, y0, y1, width, height int
}

type jpxCOD struct {
	entropyCoderWithCustomPrecincts bool
	sopMarkerUsed, ephMarkerUsed    bool
	progressionOrder                int
	layersCount                     int
	multipleComponentTransform      int
	decompositionLevelsCount        int
	xcb, ycb                        int
	resetContextProbabilities       bool
	segmentationSymbolUsed          bool
	bypass, termEachPass            bool
	vertStripe, predictableTerm     bool
	reversibleTransformation        bool
	precinctsSizes                  []jpxPP
}

type jpxPP struct{ PPx, PPy int }

type jpxSPqcd struct{ epsilon, mu int }

type jpxQuant struct {
	noQuantization  bool
	scalarExpounded bool
	guardBits       int
	SPqcds          []jpxSPqcd
}

type jpxContext struct {
	SIZ         jpxSIZ
	COD         *jpxCOD
	QCD         *jpxQuant
	COC         []*jpxCOD
	QCC         []*jpxQuant
	components  []*jpxComp
	tiles       []*jpxTile
	currentTile *jpxTile
	mainHeader  bool
	stream      *pdfStream // whose document's calls the work is taken from, or nil
	work        *codecWork
}

type jpxTile struct {
	index      int
	started    bool // its first tile-part was read
	dataEnd    int
	partIndex  int
	partsCount int
	// What the tile's own header says; the main header's, in ctx, stand
	// behind it (jpxStyle).
	COD        *jpxCOD
	COC        []*jpxCOD
	QCD        *jpxQuant
	QCC        []*jpxQuant
	components []*jpxTileComp

	codingStyleDefault *jpxCOD
	packets            *jpxPacketIterator
}

type jpxTileComp struct {
	tcx0, tcy0, tcx1, tcy1 int
	width, height          int
	resolutions            []*jpxResolution
	coding                 *jpxCOD
	quant                  *jpxQuant
}

// jpxImageOut is the final image, all tiles in place (RGB-ish interleaved bytes).
type jpxImageOut struct {
	width, height, components int
	items                     []byte
}

var jpxErr = fmt.Errorf("jpx: unsupported codestream feature")

// jpxDecode decodes a /JPXDecode stream into interleaved 8-bit samples, the
// component count and the size of the image: always w*h*comps samples.
func jpxDecode(data []byte) (pixels []byte, comps int, w int, h int, err error) {
	return jpxDecodeStream(nil, data)
}

// jpxDecodeStream is jpxDecode for data of the stream s: within a call that
// reads content, what it takes is charged to the call (jpx_work.go).
func jpxDecodeStream(s *pdfStream, data []byte) (pixels []byte, comps int, w int, h int, err error) {
	ctx := &jpxContext{stream: s}
	defer func() {
		r := recover()
		ctx.work.settle(s)
		switch {
		case ctx.work.spent():
			err = ctx.work.err()
		case r != nil:
			err = fmt.Errorf("jpx: decode panic: %v", r)
		}
		if err != nil {
			pixels, comps, w, h = nil, 0, 0, 0
		}
	}()
	cs := jpxParseBoxes(data)
	if cs == nil {
		return nil, 0, 0, 0, fmt.Errorf("jpx: no codestream")
	}
	out, e := jpxParseCodestream(ctx, cs)
	if e != nil {
		return nil, 0, 0, 0, e
	}
	return out.items, out.components, out.width, out.height, nil
}

// jpxParseBoxes extracts the contiguous codestream (jp2c) from a JP2-boxed file,
// or returns the input unchanged when it is already a raw codestream (SOC).
func jpxParseBoxes(data []byte) []byte {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0x4F {
		return data
	}
	p := 0
	for p+8 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[p:]))
		typ := string(data[p+4 : p+8])
		hdr := 8
		if length == 1 {
			if p+16 > len(data) {
				break
			}
			length = int(binary.BigEndian.Uint64(data[p+8:]))
			hdr = 16
		}
		// A length that cannot be one, 0 among them, is the rest of the file.
		end := len(data)
		if length >= hdr && length < len(data)-p {
			end = p + length
		}
		if typ == "jp2c" {
			return data[p+hdr : end]
		}
		p = end
	}
	return nil
}

func maxI(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func minI(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func ru16(b []byte, p int) int { return int(binary.BigEndian.Uint16(b[p:])) }
func ru32(b []byte, p int) int { return int(int32(binary.BigEndian.Uint32(b[p:]))) }

// jpxParseCodestream walks the codestream markers, builds the context, decodes
// the tile packets and returns the colour-transformed result.
func jpxParseCodestream(ctx *jpxContext, data []byte) (*jpxImageOut, error) {
	pos := 0
	end := len(data)
	for pos+1 < end {
		code := ru16(data, pos)
		pos += 2
		length := 0
		switch code {
		case 0xff4f: // SOC
			ctx.mainHeader = true
		case 0xffd9: // EOC: some files have more bytes after it
			return jpxTransformComponents(ctx)
		case 0xff51: // SIZ
			if ctx.tiles != nil {
				return nil, fmt.Errorf("jpx: second SIZ marker at %d", pos-2)
			}
			length = ru16(data, pos)
			siz := jpxSIZ{
				Xsiz: ru32(data, pos+4), Ysiz: ru32(data, pos+8),
				XOsiz: ru32(data, pos+12), YOsiz: ru32(data, pos+16),
				XTsiz: ru32(data, pos+20), YTsiz: ru32(data, pos+24),
				XTOsiz: ru32(data, pos+28), YTOsiz: ru32(data, pos+32),
				Csiz: ru16(data, pos+36),
			}
			if err := siz.check(); err != nil {
				return nil, err
			}
			ctx.SIZ = siz
			ctx.work = codecWorkFor(ctx.stream, jpxWorkLimit(siz.samples(), len(data)))
			j := pos + 38
			for i := 0; i < siz.Csiz; i++ {
				c := &jpxComp{
					precision: int(data[j]&0x7f) + 1,
					isSigned:  data[j]&0x80 != 0,
					XRsiz:     int(data[j+1]), YRsiz: int(data[j+2]),
				}
				j += 3
				if c.XRsiz == 0 || c.YRsiz == 0 {
					return nil, fmt.Errorf("jpx: component %d has no sampling step", i)
				}
				jpxCalcCompDims(c, &siz)
				ctx.components = append(ctx.components, c)
			}
			ctx.tiles = make([]*jpxTile, siz.tilesWide()*siz.tilesHigh())
			for i := range ctx.tiles {
				ctx.tiles[i] = &jpxTile{index: i}
			}
			ctx.QCC = nil
			ctx.COC = nil
		case 0xff5c: // QCD
			length = ru16(data, pos)
			q := jpxReadQuant(data, pos+2, pos+length)
			if ctx.mainHeader {
				ctx.QCD = q
			} else {
				ctx.currentTile.QCD = q
			}
		case 0xff5d: // QCC
			length = ru16(data, pos)
			j := pos + 2
			var cqcc int
			if ctx.SIZ.Csiz < 257 {
				cqcc = int(data[j])
				j++
			} else {
				cqcc = ru16(data, j)
				j += 2
			}
			if cqcc >= ctx.SIZ.Csiz {
				break // of no component; a tile would copy a list this long
			}
			q := jpxReadQuant(data, j, pos+length)
			if ctx.mainHeader {
				ctx.QCC = jpxSetAt(ctx.QCC, cqcc, q)
			} else {
				ctx.currentTile.QCC = jpxSetAt(ctx.currentTile.QCC, cqcc, q)
			}
		case 0xff52: // COD
			length = ru16(data, pos)
			cod, e := jpxReadCOD(data, pos+2, pos+length)
			if e != nil {
				return nil, e
			}
			if ctx.mainHeader {
				ctx.COD = cod
			} else {
				ctx.currentTile.COD = cod
			}
		case 0xff53: // COC
			length = ru16(data, pos)
			j := pos + 2
			var ccoc int
			if ctx.SIZ.Csiz < 257 {
				ccoc = int(data[j])
				j++
			} else {
				ccoc = ru16(data, j)
				j += 2
			}
			cod := &jpxCOD{entropyCoderWithCustomPrecincts: data[j]&1 != 0}
			if e := jpxReadSPcod(cod, data, j+1, pos+length); e != nil {
				return nil, e
			}
			if ctx.mainHeader {
				ctx.COC = jpxSetAt(ctx.COC, ccoc, cod)
			} else {
				ctx.currentTile.COC = jpxSetAt(ctx.currentTile.COC, ccoc, cod)
			}
		case 0xff90: // SOT
			length = ru16(data, pos)
			t := &jpxTile{
				index:      ru16(data, pos+2),
				partIndex:  int(data[pos+8]),
				partsCount: int(data[pos+9]),
			}
			// The length counts from the SOT marker; 0 is the last tile-part,
			// up to the end of the data. Taken as a length, 0 sent the parser
			// back to this marker for ever.
			switch psot := ru32(data, pos+4); {
			case psot == 0:
				t.dataEnd = end
				if end-pos >= 2 && ru16(data, end-2) == 0xffd9 {
					t.dataEnd = end - 2
				}
			case psot < 0 || psot > end-(pos-2):
				t.dataEnd = end
			default:
				t.dataEnd = psot + pos - 2
			}
			ctx.mainHeader = false
			ctx.work.need(jpxWorkTilePart+8*len(ctx.QCC), 1)
			ctx.currentTile = ctx.tiles[t.index]
			ctx.currentTile.dataEnd = t.dataEnd
			ctx.currentTile.partIndex = t.partIndex
		case 0xff93: // SOD
			tile := ctx.currentTile
			if tile.dataEnd < pos {
				return nil, fmt.Errorf("jpx: tile-part ends before its data at %d", pos-2)
			}
			length = tile.dataEnd - pos
			if tile.partIndex == 0 {
				if tile.started {
					break // a second beginning of the same tile
				}
				tile.started = true
				jpxInitializeTile(ctx, tile.index)
				jpxBuildPackets(ctx)
			}
			jpxParseTilePackets(ctx, data, pos, length)
		case 0xff55, 0xff57, 0xff58, 0xff64, 0xff5e, 0xff5f, 0xff60, 0xff61, 0xff63: // TLM/PLM/PPM/COM/RGN/POC/PPT/PLT/CRG: skip
			length = ru16(data, pos)
		default:
			return nil, fmt.Errorf("jpx: unknown marker %04x at %d", code, pos-2)
		}
		pos += length
	}
	return jpxTransformComponents(ctx)
}

// maxJPXTiles is the most tiles a codestream can have: a tile-part names its
// tile in 16 bits.
const maxJPXTiles = 65535

// check refuses an image that has no area, is over the limit of decoded pixels
// (four components at maxImagePixels), or whose tile grid does not cover it.
func (siz *jpxSIZ) check() error {
	w, h := siz.Xsiz-siz.XOsiz, siz.Ysiz-siz.YOsiz
	if w <= 0 || h <= 0 || siz.Csiz == 0 {
		return fmt.Errorf("jpx: image of %dx%d pixels, %d components", w, h, siz.Csiz)
	}
	if imageTooLarge(w, h) || int64(w)*int64(h)*int64(siz.Csiz) > 4*int64(maxImagePixels) {
		return fmt.Errorf("jpx: image of %dx%d pixels, %d components is over the limit", w, h, siz.Csiz)
	}
	if siz.XTOsiz < 0 || siz.YTOsiz < 0 ||
		siz.XTOsiz > siz.XOsiz || siz.YTOsiz > siz.YOsiz ||
		siz.XOsiz-siz.XTOsiz >= siz.XTsiz || siz.YOsiz-siz.YTOsiz >= siz.YTsiz {
		return fmt.Errorf("jpx: the tile grid does not cover the image")
	}
	if int64(siz.tilesWide())*int64(siz.tilesHigh()) > maxJPXTiles {
		return fmt.Errorf("jpx: %dx%d tiles", siz.tilesWide(), siz.tilesHigh())
	}
	return nil
}

func (siz *jpxSIZ) samples() int {
	return (siz.Xsiz - siz.XOsiz) * (siz.Ysiz - siz.YOsiz) * siz.Csiz
}

func (siz *jpxSIZ) tilesWide() int { return (siz.Xsiz-siz.XTOsiz-1)/siz.XTsiz + 1 }
func (siz *jpxSIZ) tilesHigh() int { return (siz.Ysiz-siz.YTOsiz-1)/siz.YTsiz + 1 }

// tileArea is the part of the image tile i covers, on the reference grid.
func (siz *jpxSIZ) tileArea(i int) (x0, y0, x1, y1 int) {
	side := func(n, origin, size, from, to int) (int, int) {
		start := int64(origin) + int64(n)*int64(size)
		return int(max(start, int64(from))), int(min(start+int64(size), int64(to)))
	}
	x0, x1 = side(i%siz.tilesWide(), siz.XTOsiz, siz.XTsiz, siz.XOsiz, siz.Xsiz)
	y0, y1 = side(i/siz.tilesWide(), siz.YTOsiz, siz.YTsiz, siz.YOsiz, siz.Ysiz)
	return x0, y0, x1, y1
}

func jpxSetAt[T any](s []T, i int, v T) []T {
	for len(s) <= i {
		var z T
		s = append(s, z)
	}
	s[i] = v
	return s
}

func jpxCalcCompDims(c *jpxComp, siz *jpxSIZ) {
	c.x0 = ceilDivJ(siz.XOsiz, c.XRsiz)
	c.x1 = ceilDivJ(siz.Xsiz, c.XRsiz)
	c.y0 = ceilDivJ(siz.YOsiz, c.YRsiz)
	c.y1 = ceilDivJ(siz.Ysiz, c.YRsiz)
	c.width = c.x1 - c.x0
	c.height = c.y1 - c.y0
}

func ceilDivJ(a, b int) int {
	return int(math.Ceil(float64(a) / float64(b)))
}

func jpxReadQuant(data []byte, j, end int) *jpxQuant {
	sqcd := int(data[j])
	j++
	q := &jpxQuant{guardBits: sqcd >> 5}
	var spqcdSize int
	switch sqcd & 0x1f {
	case 0:
		spqcdSize, q.scalarExpounded, q.noQuantization = 8, true, true
	case 1:
		spqcdSize, q.scalarExpounded = 16, false
	case 2:
		spqcdSize, q.scalarExpounded = 16, true
	default:
		spqcdSize = 16
	}
	for j < end {
		var sp jpxSPqcd
		if spqcdSize == 8 {
			sp.epsilon = int(data[j]) >> 3
			j++
		} else {
			sp.epsilon = int(data[j]) >> 3
			sp.mu = (int(data[j]&0x7) << 8) | int(data[j+1])
			j += 2
		}
		q.SPqcds = append(q.SPqcds, sp)
	}
	return q
}

func jpxReadCOD(data []byte, j, end int) (*jpxCOD, error) {
	cod := &jpxCOD{}
	scod := int(data[j])
	j++
	cod.entropyCoderWithCustomPrecincts = scod&1 != 0
	cod.sopMarkerUsed = scod&2 != 0
	cod.ephMarkerUsed = scod&4 != 0
	cod.progressionOrder = int(data[j])
	j++
	cod.layersCount = ru16(data, j)
	j += 2
	cod.multipleComponentTransform = int(data[j])
	j++
	if err := jpxReadSPcod(cod, data, j, end); err != nil {
		return nil, err
	}
	return cod, nil
}

// jpxReadSPcod reads what a COD and a COC both give (A.6.1, A.6.2): levels,
// code-blocks, their style, the transform, the precincts.
func jpxReadSPcod(cod *jpxCOD, data []byte, j, end int) error {
	cod.decompositionLevelsCount = int(data[j])
	j++
	cod.xcb = int(data[j]&0xf) + 2
	j++
	cod.ycb = int(data[j]&0xf) + 2
	j++
	bs := int(data[j])
	j++
	cod.bypass = bs&1 != 0
	cod.resetContextProbabilities = bs&2 != 0
	cod.termEachPass = bs&4 != 0
	cod.vertStripe = bs&8 != 0
	cod.predictableTerm = bs&16 != 0
	cod.segmentationSymbolUsed = bs&32 != 0
	cod.reversibleTransformation = data[j] != 0
	j++
	if cod.entropyCoderWithCustomPrecincts {
		for j < end {
			ps := int(data[j])
			j++
			cod.precinctsSizes = append(cod.precinctsSizes, jpxPP{PPx: ps & 0xf, PPy: ps >> 4})
		}
	}
	// The limits of the standard (A.6.1, B.6, B.7): code-blocks of 4,096 samples
	// and no side under 4, and above the lowest level precincts that halve.
	if cod.decompositionLevelsCount > 32 || cod.xcb+cod.ycb > 12 {
		return fmt.Errorf("jpx: %d levels, code-blocks of 2^%d by 2^%d", cod.decompositionLevelsCount, cod.xcb, cod.ycb)
	}
	for r, pp := range cod.precinctsSizes {
		if r > 0 && (pp.PPx == 0 || pp.PPy == 0) {
			return fmt.Errorf("jpx: precincts of one sample at level %d", r)
		}
	}
	// Predictable termination (D.4.2) is how the coder ends a pass, so that
	// damage can be told; the data reads the same (OpenJPEG only checks it).
	if cod.bypass || cod.termEachPass || cod.vertStripe {
		return jpxErr
	}
	return nil
}
