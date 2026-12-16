// SPDX-License-Identifier: MIT

package asposepdf

// jbig2Ctx holds the per-segment arithmetic coding contexts: one integer-decoder
// context per IAx procedure, the shared generic-region (GB) context, and the
// IAID symbol-ID context sized to the symbol code length.
type jbig2Ctx struct {
	iadh, iadw, iaex, iaai           *mqIntCtx
	iadt, iafs, iads, iait           *mqIntCtx
	iari, iardw, iardh, iardx, iardy *mqIntCtx
	gb                               []byte
	gr                               []byte
	iaid                             []byte
}

func newJBIG2Ctx(symCodeLen int) *jbig2Ctx {
	if symCodeLen < 1 {
		symCodeLen = 1
	}
	return &jbig2Ctx{
		iadh: newMQIntCtx(), iadw: newMQIntCtx(), iaex: newMQIntCtx(), iaai: newMQIntCtx(),
		iadt: newMQIntCtx(), iafs: newMQIntCtx(), iads: newMQIntCtx(), iait: newMQIntCtx(),
		iari: newMQIntCtx(), iardw: newMQIntCtx(), iardh: newMQIntCtx(),
		iardx: newMQIntCtx(), iardy: newMQIntCtx(),
		gb:   make([]byte, 1<<16),
		gr:   make([]byte, 1<<13),
		iaid: make([]byte, 1<<uint(symCodeLen+1)),
	}
}

// jbig2Log2 returns ceil(log2(x)), the number of bits that tell x things apart:
// the length of a symbol ID in arithmetic coding (SBSYMCODELEN, ITU-T T.88
// §6.4.10, §6.5.8.2.3) and the number of bitplanes of a halftone (HBPP,
// §6.6.5). One thing takes no bits: a text region over a single symbol codes
// no ID at all, and reading a bit for it there takes every later decision of
// the arithmetic decoder out of step.
func jbig2Log2(x int) int {
	n := 0
	for x > (1 << uint(n)) {
		n++
	}
	return n
}

// symbolDictParams gathers the symbol-dictionary parameters for decoding.
type symbolDictParams struct {
	template   int
	at         []jbig2Point
	refagg     bool         // SDREFAGG: new symbols coded by refinement/aggregation
	rTemplate  int          // SDRTEMPLATE
	rat        []jbig2Point // SDRAT refinement adaptive pixels
	symCodeLen int          // SDSYMCODELEN, for IAID in the refagg path
	numNew     int
	numEx      int
}

// decodeSymbolDict decodes a symbol dictionary segment (ITU-T T.88 §6.5) in the
// arithmetic path: symbols are grouped into height classes. Each symbol bitmap is
// decoded either as a generic region (refagg off) or — when SDREFAGG is set — by
// refining a previously-decoded symbol (REFAGGNINST==1) or by an aggregate text
// region (REFAGGNINST>1). An export run-length list (IAEX) then selects which
// input+new symbols this dictionary exports.
func (dec *mqDecoder) decodeSymbolDict(wk *codecWork, ctx *jbig2Ctx, p symbolDictParams, inputSymbols []jbig2Bitmap) []jbig2Bitmap {
	numNew, numEx := p.numNew, p.numEx
	// The count of new symbols is the segment's: the list grows as they are
	// decoded, each charged its place in it.
	var newSymbols []jbig2Bitmap
	currentHeight := 0
	// A height class may hold no symbol, and nothing else ends a run of such
	// classes: each is charged as it is read.
	for len(newSymbols) < numNew && wk.take(jbig2RowCost) {
		dh, _ := dec.decodeInt(ctx.iadh)
		currentHeight += dh
		if currentHeight <= 0 || currentHeight > 1<<20 {
			break
		}
		currentWidth := 0
		for {
			dw, oob := dec.decodeInt(ctx.iadw)
			if oob {
				break // end of this height class
			}
			currentWidth += dw
			if currentWidth <= 0 || currentWidth > 1<<20 || len(newSymbols) >= numNew || !wk.take(jbig2RowCost) {
				break
			}
			var bm jbig2Bitmap
			if p.refagg {
				bm = dec.decodeRefAggSymbol(wk, ctx, p, currentWidth, currentHeight, inputSymbols, newSymbols)
			} else {
				bm = decodeGenericBitmap(wk, currentWidth, currentHeight, p.template, false, nil, p.at, dec, ctx.gb)
			}
			newSymbols = append(newSymbols, bm)
		}
	}

	if wk.spent() {
		return nil
	}
	total := len(inputSymbols) + len(newSymbols)
	all := append(append(make([]jbig2Bitmap, 0, total), inputSymbols...), newSymbols...)
	flags := make([]bool, 0, total)
	cur := false
	guard := 0
	for len(flags) < total {
		run, _ := dec.decodeInt(ctx.iaex)
		if run < 0 {
			break
		}
		for k := 0; k < run && len(flags) < total; k++ {
			flags = append(flags, cur)
		}
		cur = !cur
		if guard++; guard > total+8 {
			break
		}
	}
	return jbig2Exported(all, flags, numEx)
}

// jbig2Exported is the symbols of all a dictionary exports: those flagged.
// numEx is the count the segment gives, which is only a hint here: the list
// was allocated for it, any 32-bit number, before a single flag was looked at.
func jbig2Exported(all []jbig2Bitmap, flags []bool, numEx int) []jbig2Bitmap {
	exported := make([]jbig2Bitmap, 0, max(0, min(numEx, len(all))))
	for i := 0; i < len(all) && i < len(flags); i++ {
		if flags[i] {
			exported = append(exported, all[i])
		}
	}
	return exported
}

// decodeRefAggSymbol decodes one symbol in a refinement/aggregate dictionary
// (SDREFAGG): REFAGGNINST==1 refines a single referenced symbol; >1 aggregates
// several via a refining text region (ITU-T T.88 §6.5.8.2).
func (dec *mqDecoder) decodeRefAggSymbol(wk *codecWork, ctx *jbig2Ctx, p symbolDictParams, width, height int, input, newSyms []jbig2Bitmap) jbig2Bitmap {
	nInst, _ := dec.decodeInt(ctx.iaai)
	if nInst == 1 {
		id := dec.decodeIAID(ctx.iaid, p.symCodeLen)
		rdx, _ := dec.decodeInt(ctx.iardx)
		rdy, _ := dec.decodeInt(ctx.iardy)
		var ref jbig2Bitmap
		if id >= 0 {
			if id < len(input) {
				ref = input[id]
			} else if id-len(input) < len(newSyms) {
				ref = newSyms[id-len(input)]
			}
		}
		return decodeRefinement(wk, width, height, p.rTemplate, ref, rdx, rdy, p.rat, dec, ctx.gr)
	}
	// REFAGGNINST > 1: aggregate via a refining text region over all symbols
	// available so far, listed anew for each symbol made this way.
	if !wk.take(jbig2RowCost * (len(input) + len(newSyms))) {
		return jbig2Bitmap{}
	}
	all := append(append([]jbig2Bitmap{}, input...), newSyms...)
	return dec.decodeTextRegion(wk, ctx, all, textRegionParams{
		width: width, height: height, numInstances: nInst, symCodeLen: p.symCodeLen,
		logStrips: 0, refCorner: jbig2RefTopLeft, transposed: false,
		combOp: 0, dsOffset: 0, defPixel: 0, refine: true, rTemplate: p.rTemplate, rat: p.rat,
	})
}
