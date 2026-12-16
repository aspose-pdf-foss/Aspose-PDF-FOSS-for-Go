// SPDX-License-Identifier: MIT

package asposepdf

import (
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

// TextExtractionMode selects how ExtractText orders the extracted text. Mirrors
// the intent of Aspose.PDF for .NET's TextExtractionOptions.TextFormattingMode.
type TextExtractionMode int

const (
	// TextExtractReading returns text in visual reading order (fragments sorted
	// top-to-bottom, left-to-right, grouped into lines). This is the default.
	TextExtractReading TextExtractionMode = iota
	// TextExtractRaw returns text in the order the content stream emits it,
	// without visual sorting — useful when the emission order is significant or
	// when the reading-order heuristics reorder columned/overlapping content.
	TextExtractRaw
	// TextExtractFlatten lays the page out on a fixed-pitch character grid:
	// every word keeps its horizontal position, padded with spaces, so
	// columns stay columns and the output reads like the page when shown in a
	// monospace font. Mirrors Aspose.PDF for .NET's TextFormattingMode.Flatten
	// — useful for fixed-format reports, for diffing two revisions of a page,
	// and for tabular text no table detector was asked about.
	TextExtractFlatten
)

// TextExtractOptions configures ExtractText. The zero value is reading order
// over everything the page draws.
type TextExtractOptions struct {
	Mode TextExtractionMode
	// LimitToPageBounds keeps only the glyphs inside the page's visible area
	// (its CropBox), so text drawn off the page is not extracted and a word
	// cut by the page edge keeps its visible letters. Mirrors Aspose.PDF for
	// .NET's TextSearchOptions.LimitToPageBounds.
	LimitToPageBounds bool
	// Rectangle, when set, keeps only the glyphs inside it (and inside the
	// page too with LimitToPageBounds). Mirrors TextSearchOptions.Rectangle.
	// A glyph counts as inside when both ends of its advance along the
	// baseline are.
	Rectangle *Rectangle
}

// ExtractText returns the text content of the page. Characters from fonts with
// unrecognized encodings are replaced with U+FFFD. An optional TextExtractOptions
// selects reading order (default) or raw content-stream order.
func (p *Page) ExtractText(opts ...TextExtractOptions) (string, error) {
	defer p.holdDecoded().release()
	data, err := p.contentStreams()
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", nil
	}

	ops, err := parseContentStream(data)
	if err != nil {
		return "", err
	}

	p.doc.refreshShapedText() // shaped glyphs drawn since the last save map to text (pdf-go-1vv8)
	resources := p.pageResources()
	fonts := resolveFontResources(p.doc.objects, resources)

	ext := newTextExtractor(p.doc.objects, fonts)
	ext.process(ops, resources)
	if len(opts) > 0 {
		region, limited, err := p.extractRegion(opts[0])
		if err != nil {
			return "", err
		}
		if limited {
			ext.flushFragment()
			ext.fragments = clipFragments(ext.fragments, region)
		}
		switch opts[0].Mode {
		case TextExtractRaw:
			return ext.textRaw(), nil
		case TextExtractFlatten:
			return ext.textFlattened(), nil
		}
	}
	return ext.text(), nil
}

// ExtractText returns the text content of each page (one entry per page,
// 0-indexed). An optional TextExtractOptions selects the extraction mode.
func (d *Document) ExtractText(opts ...TextExtractOptions) ([]string, error) {
	defer d.holdDecoded().release()
	pages := d.Pages()
	result := make([]string, len(pages))
	for i, p := range pages {
		text, err := p.ExtractText(opts...)
		if err != nil {
			return nil, err
		}
		result[i] = text
	}
	return result, nil
}

// resolveFontResources resolves all fonts in /Resources /Font.
func resolveFontResources(objects map[int]*pdfObject, resources pdfDict) map[string]fontInfo {
	fonts := make(map[string]fontInfo)
	if resources == nil {
		return fonts
	}
	fontVal, ok := resources["/Font"]
	if !ok {
		return fonts
	}
	fontDict, ok := resolveRefToDict(objects, fontVal)
	if !ok {
		return fonts
	}
	for name, val := range fontDict {
		fd, ok := resolveRefToDict(objects, val)
		if !ok {
			continue
		}
		fi := resolveFont(objects, fd)
		if r, ok := val.(pdfRef); ok {
			fi.ref = r.Num
		}
		fonts[name] = fi
	}
	return fonts
}

// textFragment is a contiguous run of text at a single position.
type textFragment struct {
	text  fragText
	x, y  float64   // device-space position of first rune
	runeX []float64 // device-space x at the start of each rune (len == rune count)
	runeY []float64 // device-space y at the start of each rune
	// runeColor is each rune's fill colour, nil while every rune has the
	// fragment's (colorR/G/B): a colour change does not start a fragment
	// (it would change line text), but the absorber splits segments by it.
	runeColor []Color
	// runeHidden marks the runes the clip hides, nil while none is.
	runeHidden []bool
	endX       float64 // device-space x after last glyph advance
	endY       float64 // device-space y after last glyph advance
	fontName   string
	fontSize   float64 // effective font size (fontSize * textScaleX)
	height     float64 // (ascent - descent) / 1000 * fontSize
	descent    float64 // descent / 1000 * fontSize: how far the text box reaches below the baseline (≤ 0)
	bold       bool
	italic     bool
	// fontRef is the object number of the font every rune was drawn in, 0
	// when unknown or when the runes come from several font objects.
	fontRef   int
	fontMixed bool
	// edited marks text an edit drew (inside a /AsposeTextEdit section).
	edited bool
	// runeRef is each rune's font object, nil while every rune has
	// fontRef: two font objects of one name (subsets) do not start a
	// fragment, but the absorber splits segments there (pdf-go-1vv8).
	runeRef     []int
	charSpacing float64
	colorR      float64 // fill color RGB (0-1)
	colorG      float64
	colorB      float64
	rotation    float64 // baseline angle in degrees CCW (0 = horizontal)
	// run is the rest of the text state the fragment was drawn with, as it
	// was at its first rune; runeRun is each rune's, nil while every rune
	// has run. Like the fill colour, a change does not start a fragment (a
	// shadowed headline alternates fill and stroke glyph by glyph), and the
	// absorber splits segments by the rendering mode.
	run     textRunState
	runeRun []textRunState
}

// textRunState is the part of the text state a found fragment reports and
// extraction itself does not use: word spacing (Tw), horizontal scaling
// (Tz, percent), the rendering mode (Tr) and the stroking colour.
type textRunState struct {
	wordSpacing  float64
	horizScaling float64
	renderMode   int
	stroke       Color
	// fakedBold: bold comes from fill and stroke (Tr 2 or 6 with a line
	// width) over a regular face, not from the font.
	fakedBold bool
}

// fragText is a fragment's text. Fragments are copied by value (slices
// grow, clipping clones them), which a used strings.Builder must never be:
// it records its own address, and a copy made from a local left the heap
// pointing into a dead stack frame, so the garbage collector stopped the
// process (GHSA-gc9q-3vx8-phx2 point 1).
type fragText []byte

func (t *fragText) WriteString(s string) { *t = append(*t, s...) }
func (t *fragText) WriteRune(r rune)     { *t = utf8.AppendRune(*t, r) }
func (t *fragText) String() string       { return string(*t) }
func (t *fragText) Len() int             { return len(*t) }

type textExtractor struct {
	// tints keeps each colour space's tintFunc for the walk (tintCache).
	tints   tintCache
	objects map[int]*pdfObject
	fonts   map[string]fontInfo
	// fontPtrs interns fonts: e.font and every q/Q snapshot point at one
	// shared fontInfo per name instead of carrying ~3 KB copies (see
	// textGState in redact_apply_text.go, pdf-go-ifpy point 3). Swapped
	// together with fonts by doFormXObject.
	fontPtrs    *fontInterner
	defaultFont *fontInfo // lazily built defaultFontInfo, shared

	// Form-XObject recursion guard (see doFormXObject).
	formDepth   int
	activeForms map[int]bool
	formWork    *formWorkBudget

	// Text state.
	font         *fontInfo
	fontSize     float64
	charSpace    float64
	wordSpace    float64
	leading      float64
	horizScaling float64    // Tz / 100; default 1.0
	renderMode   int        // Tr
	lineWidth    float64    // w; default 1.0
	tm           [6]float64 // text matrix
	lm           [6]float64 // line matrix
	ctm          [6]float64 // current transformation matrix
	gsStack      []extractorGState
	// clipT follows the rectangular clip, so a glyph it hides is marked
	// (textFragment.runeHidden, pdf-go-64zt).
	clipT clipTracker

	// Fill color (for text rendering).
	fillR, fillG, fillB float64 // RGB, 0-1
	// Stroking colour, reported with found text (rendering modes 1, 2).
	strokeR, strokeG, strokeB float64
	// fillTint and strokeTint convert sc/scn and SC/SCN operands in the
	// colour space cs/CS set (Separation, DeviceN, a non-sRGB ICCBased),
	// nil for a device space: the renderer's csTintConverter.
	fillTint, strokeTint tintFunc

	// Marked content stack for ActualText support (BDC/BMC/EMC).
	mcStack []markedContentEntry
	// actualTexts counts the entries of mcStack with /ActualText, so a
	// glyph need not search the stack (GHSA-rfwg-hxcj-7pp5 point 8).
	actualTexts int
	// edits counts the /AsposeTextEdit sections open (textEditTag).
	edits int
	// outerActual is the stack index of the outermost /ActualText entry
	// while actualTexts > 0: its text is the one emitted.
	outerActual int
	// forcePos, when set, is where emitRune lays its rune down instead of
	// the text position (an /ActualText span's characters).
	forcePos *[2]float64

	// Output: collected text fragments.
	fragments []textFragment
	curFrag   *textFragment // current fragment being built
	lastX     float64       // x after last glyph advance
	lastY     float64       // y after last glyph advance
	hasPos    bool
}

// extractorGState is the slice of state that q/Q save and restore. Per ISO
// 32000-1 Table 52 the text-state parameters (font, size, char/word spacing,
// leading, horizontal scaling) and the fill colour are part of the graphics
// state, so q/Q must roll them back along with the CTM. The text matrices
// (tm/lm) are text-object state, not graphics state, so they are NOT saved here
// — a q/Q may nest inside a BT/ET block. Without restoring the font, text drawn
// after a "q … /Fsub Tf … Q" block kept the inner font and decoded through the
// wrong encoding (Binder1.pdf: TOTAL rows became "3?3>;").
type extractorGState struct {
	ctm          [6]float64
	clip         *Rectangle
	font         *fontInfo
	fontSize     float64
	charSpace    float64
	wordSpace    float64
	leading      float64
	horizScaling float64
	renderMode   int
	lineWidth    float64
	fillR        float64
	fillG        float64
	fillB        float64
	strokeR      float64
	strokeG      float64
	strokeB      float64
	fillTint     tintFunc
	strokeTint   tintFunc
}

// markedContentEntry tracks a BDC/BMC nesting level.
// When actualText is non-nil, glyphs inside are suppressed and the pointed-to
// string is emitted instead when the matching EMC is encountered.
type markedContentEntry struct {
	actualText *string // nil means no /ActualText replacement
	edit       bool    // a /AsposeTextEdit section: text an edit drew
	// glyphs the replacement stands for, as shown: where the replacement
	// text is laid down.
	glyphs []spanGlyph
}

// maxSpanGlyphs bounds the glyphs recorded for one /ActualText span.
const maxSpanGlyphs = 1 << 16

// spanGlyph is a character shown inside an /ActualText span: its text, its
// start, the text position after its advance, and its effective size.
type spanGlyph struct {
	r              rune
	sx, sy, ex, ey float64
	size           float64
}

func newTextExtractor(objects map[int]*pdfObject, fonts map[string]fontInfo) *textExtractor {
	return &textExtractor{
		objects:      objects,
		fonts:        fonts,
		fontPtrs:     newFontInterner(fonts),
		font:         emptyFontInfo,
		ctm:          identityMatrix(),
		horizScaling: 1.0,
		lineWidth:    1.0,
		formWork:     newFormWorkBudget(),
	}
}

func identityMatrix() [6]float64 {
	return [6]float64{1, 0, 0, 1, 0, 0}
}

// noteSpanEnd records, inside an /ActualText span whose glyphs have
// started, where the glyph just shown ends.
func (e *textExtractor) noteSpanEnd() {
	if e.actualTexts == 0 {
		return
	}
	if span := &e.mcStack[e.outerActual]; len(span.glyphs) > 0 {
		g := &span.glyphs[len(span.glyphs)-1]
		g.ex, g.ey = e.lastX, e.lastY
	}
}

// spanRuns splits a span's glyphs where one does not continue from the
// last: a new line, or a jump along it. Each run is drawn as one piece.
func spanRuns(gs []spanGlyph) [][2]int {
	var runs [][2]int
	start := 0
	for i := 1; i < len(gs); i++ {
		p, g := gs[i-1], gs[i]
		size := math.Max(math.Max(p.size, g.size), 1e-6)
		dx, dy := g.sx-p.ex, g.sy-p.ey
		if g.sx == p.sx && g.sy == p.sy {
			continue // several characters of one glyph
		}
		if math.Abs(dy) > size*0.5 || dx > size*0.3 || dx < -size*0.25 {
			runs = append(runs, [2]int{start, i})
			start = i
		}
	}
	return append(runs, [2]int{start, len(gs)})
}

// emitActualText emits an /ActualText span's text. Where the span showed
// glyphs, its characters are laid along them: a search finds the text where
// it is drawn, so removing it reaches the glyphs (GHSA-5497-vcm7-rxqr point
// 3; it used to be found at a point of no width where the span ends). Glyphs
// drawn in several pieces — lines, or parts apart on one — each get a share
// of the characters, at least one, in proportion to their glyphs; with
// fewer characters than pieces the glyphs' own text is emitted instead, as
// no laying of the replacement would cover them all. A span with no glyphs
// is emitted where the text position is, as before.
func (e *textExtractor) emitActualText(span markedContentEntry) {
	if len(span.glyphs) == 0 {
		e.emitCluster(*span.actualText)
		return
	}
	runes := []rune(*span.actualText)
	if len(runes) == 0 {
		return
	}
	defer func() { e.forcePos = nil }()
	runs := spanRuns(span.glyphs)
	if len(runes) < len(runs) {
		for _, g := range span.glyphs {
			e.layRunes([]rune{g.r}, g.sx, g.sy, g.ex, g.ey)
		}
		return
	}
	share := spanShares(runs, len(runes))
	rtl := len(runes) > 1 && clusterIsRTL(runes)
	k := 0
	for i, run := range runs {
		part := append([]rune(nil), runes[k:k+share[i]]...)
		k += share[i]
		if rtl {
			slices.Reverse(part)
		}
		a, b := span.glyphs[run[0]], span.glyphs[run[1]-1]
		e.layRunes(part, a.sx, a.sy, b.ex, b.ey)
	}
}

// spanShares divides n characters among runs: one each, the rest in
// proportion to their glyph counts (largest remainder, earlier first).
func spanShares(runs [][2]int, n int) []int {
	share := make([]int, len(runs))
	total := 0
	for i, r := range runs {
		share[i] = 1
		total += r[1] - r[0]
	}
	rest := n - len(runs)
	rem := make([]float64, len(runs))
	given := 0
	for i, r := range runs {
		exact := float64(rest) * float64(r[1]-r[0]) / float64(total)
		share[i] += int(exact)
		given += int(exact)
		rem[i] = exact - float64(int(exact))
	}
	// The characters left go to the largest remainders, the earlier run first
	// on a tie: one sort, not a search over every run per character
	// (GHSA-6246-g7hc-m9qm point 5).
	order := make([]int, len(runs))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case rem[a] > rem[b]:
			return -1
		case rem[a] < rem[b]:
			return 1
		}
		return 0
	})
	for k := 0; given < rest; given, k = given+1, k+1 {
		if k < len(order) {
			share[order[k]]++
		} else {
			share[0]++
		}
	}
	return share
}

// layRunes emits runes spread evenly from (sx, sy) to (ex, ey), each
// rune's advance running to the next one's place.
func (e *textExtractor) layRunes(runes []rune, sx, sy, ex, ey float64) {
	n := len(runes)
	for k, r := range runes {
		t := float64(k) / float64(n)
		pos := [2]float64{sx + (ex-sx)*t, sy + (ey-sy)*t}
		e.forcePos = &pos
		e.emitRune(r)
		t1 := float64(k+1) / float64(n)
		e.lastX, e.lastY = sx+(ex-sx)*t1, sy+(ey-sy)*t1
	}
}

// insideActualText returns true if the extractor is currently inside a
// marked content sequence that carries /ActualText (glyph emission suppressed).
func (e *textExtractor) insideActualText() bool {
	return e.actualTexts > 0
}

func (e *textExtractor) text() string {
	e.flushFragment()
	return cleanExtractedText(buildTextFromFragments(e.fragments))
}

// textFlattened returns the fragments laid out on a fixed-pitch character
// grid, so horizontal positions survive as runs of spaces.
func (e *textExtractor) textFlattened() string {
	e.flushFragment()
	return cleanExtractedText(buildFlattenedTextFromFragments(e.fragments))
}

// textRaw returns the fragments joined in content-stream emission order (no
// visual sorting), inserting a newline on a vertical shift and a space on a
// horizontal gap.
func (e *textExtractor) textRaw() string {
	e.flushFragment()
	return cleanExtractedText(buildRawTextFromFragments(e.fragments))
}

// buildRawTextFromFragments joins fragments in their emission order. A newline
// is inserted when a fragment's baseline shifts from the previous one by more
// than half its font size; otherwise a space is inserted when there is a
// positive horizontal gap.
func buildRawTextFromFragments(frags []textFragment) string {
	var buf strings.Builder
	var prev *textFragment
	for i := range frags {
		f := &frags[i]
		s := f.text.String()
		if s == "" {
			continue
		}
		if prev != nil {
			fs := f.fontSize
			if fs == 0 {
				fs = 12
			}
			dy := prev.y - f.y
			if dy > fs*0.5 || dy < -fs*0.5 {
				buf.WriteByte('\n')
			} else if f.x-prev.endX > fs*0.2 {
				buf.WriteByte(' ')
			}
		}
		buf.WriteString(s)
		prev = f
	}
	return buf.String()
}

// cleanExtractedText trims trailing whitespace from each line and
// collapses runs of more than two consecutive blank lines into two.
func cleanExtractedText(s string) string {
	lines := strings.Split(s, "\n")
	blank := 0
	var out []string
	for _, line := range lines {
		line = strings.TrimRight(line, " \t")
		if line == "" {
			blank++
			if blank > 2 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// process reads the content of a page or form. As when it is drawn, states are
// saved and restored within it: a Q with no q of this content does nothing.
func (e *textExtractor) process(ops []contentOp, resources pdfDict) {
	base := len(e.gsStack)
	defer func() { e.gsStack = e.gsStack[:base] }()
	for _, op := range ops {
		e.clipT.op(op, e.ctm)
		switch op.Operator {
		case "BT":
			e.tm = identityMatrix()
			e.lm = identityMatrix()

		case "ET":
			// End of text object.

		case "Tf":
			if len(op.Operands) >= 2 {
				fontName := operandName(op.Operands[0])
				if _, ok := e.fonts[fontName]; ok {
					e.font = e.fontPtrs.get(fontName)
				} else {
					// Font absent from /Resources/Font (e.g. an empty dict,
					// 44963.pdf): viewers substitute a default text face
					// rather than dropping the text — decode via Helvetica.
					if e.defaultFont == nil {
						d := defaultFontInfo(e.objects)
						e.defaultFont = &d
					}
					e.font = e.defaultFont
				}
				e.fontSize = operandFloat(op.Operands[1])
			}

		case "Td":
			if len(op.Operands) >= 2 {
				tx := operandFloat(op.Operands[0])
				ty := operandFloat(op.Operands[1])
				e.lm = matMul(translateMatrix(tx, ty), e.lm)
				e.tm = e.lm
			}

		case "TD":
			if len(op.Operands) >= 2 {
				tx := operandFloat(op.Operands[0])
				ty := operandFloat(op.Operands[1])
				e.leading = -ty
				e.lm = matMul(translateMatrix(tx, ty), e.lm)
				e.tm = e.lm
			}

		case "Tm":
			if len(op.Operands) >= 6 {
				for i := 0; i < 6; i++ {
					e.tm[i] = operandFloat(op.Operands[i])
				}
				e.lm = e.tm
			}

		case "T*":
			e.lm = matMul(translateMatrix(0, -e.leading), e.lm)
			e.tm = e.lm

		case "Tj":
			if len(op.Operands) >= 1 {
				e.showString(op.Operands[0])
			}

		case "TJ":
			if len(op.Operands) >= 1 {
				e.showTJ(op.Operands[0])
			}

		case "'":
			e.lm = matMul(translateMatrix(0, -e.leading), e.lm)
			e.tm = e.lm
			if len(op.Operands) >= 1 {
				e.showString(op.Operands[0])
			}

		case "\"":
			if len(op.Operands) >= 3 {
				e.wordSpace = operandFloat(op.Operands[0])
				e.charSpace = operandFloat(op.Operands[1])
				e.lm = matMul(translateMatrix(0, -e.leading), e.lm)
				e.tm = e.lm
				e.showString(op.Operands[2])
			}

		case "Tc":
			if len(op.Operands) >= 1 {
				e.charSpace = operandFloat(op.Operands[0])
			}

		case "Tw":
			if len(op.Operands) >= 1 {
				e.wordSpace = operandFloat(op.Operands[0])
			}

		case "TL":
			if len(op.Operands) >= 1 {
				e.leading = operandFloat(op.Operands[0])
			}

		case "Tz":
			if len(op.Operands) >= 1 {
				e.horizScaling = operandFloat(op.Operands[0]) / 100.0
			}

		case "cm":
			if len(op.Operands) >= 6 {
				var m [6]float64
				for i := 0; i < 6; i++ {
					m[i] = operandFloat(op.Operands[i])
				}
				e.ctm = matMul(m, e.ctm)
			}

		case "q":
			e.gsStack = append(e.gsStack, extractorGState{
				ctm: e.ctm, font: e.font, fontSize: e.fontSize,
				charSpace: e.charSpace, wordSpace: e.wordSpace, leading: e.leading,
				horizScaling: e.horizScaling, fillR: e.fillR, fillG: e.fillG, fillB: e.fillB,
				strokeR: e.strokeR, strokeG: e.strokeG, strokeB: e.strokeB,
				fillTint: e.fillTint, strokeTint: e.strokeTint,
				renderMode: e.renderMode, lineWidth: e.lineWidth,
				clip: e.clipT.clip,
			})

		case "Q":
			if n := len(e.gsStack); n > base {
				s := e.gsStack[n-1]
				e.gsStack = e.gsStack[:n-1]
				e.ctm, e.font, e.fontSize = s.ctm, s.font, s.fontSize
				e.charSpace, e.wordSpace, e.leading = s.charSpace, s.wordSpace, s.leading
				e.horizScaling = s.horizScaling
				e.fillR, e.fillG, e.fillB = s.fillR, s.fillG, s.fillB
				e.strokeR, e.strokeG, e.strokeB = s.strokeR, s.strokeG, s.strokeB
				e.fillTint, e.strokeTint = s.fillTint, s.strokeTint
				e.renderMode, e.lineWidth = s.renderMode, s.lineWidth
				e.clipT.clip = s.clip
			}

		case "Tr":
			if len(op.Operands) >= 1 {
				e.renderMode = int(operandFloat(op.Operands[0]))
			}

		case "w":
			if len(op.Operands) >= 1 {
				e.lineWidth = operandFloat(op.Operands[0])
			}

		case "BMC":
			entry := markedContentEntry{}
			if len(op.Operands) >= 1 && op.Operands[0] == pdfName(textEditTag) {
				entry.edit = true
				e.edits++
			}
			e.mcStack = append(e.mcStack, entry)

		case "BDC":
			entry := markedContentEntry{}
			if len(op.Operands) >= 2 {
				entry.actualText = e.resolveActualText(op.Operands[1], resources)
			}
			e.mcStack = append(e.mcStack, entry)
			if entry.actualText != nil {
				if e.actualTexts == 0 {
					e.outerActual = len(e.mcStack) - 1
				}
				e.actualTexts++
			}

		case "EMC":
			if len(e.mcStack) > 0 {
				top := e.mcStack[len(e.mcStack)-1]
				e.mcStack = e.mcStack[:len(e.mcStack)-1]
				if top.actualText != nil {
					e.actualTexts--
				}
				if top.edit {
					e.edits--
				}
				if top.actualText != nil {
					e.emitActualText(top)
				}
			}

		case "Do":
			if len(op.Operands) >= 1 {
				e.doFormXObject(op.Operands[0], resources)
			}

		// Fill colour (text is filled with it) and stroking colour.
		case "g", "rg", "k":
			if r, g, b, ok := deviceColorOperands(op.Operands, op.Operator); ok {
				e.fillR, e.fillG, e.fillB = r, g, b
				e.fillTint = nil
			}
		case "G", "RG", "K":
			if r, g, b, ok := deviceColorOperands(op.Operands, op.Operator); ok {
				e.strokeR, e.strokeG, e.strokeB = r, g, b
				e.strokeTint = nil
			}
		case "cs", "CS":
			// Separation, DeviceN and non-sRGB ICCBased spaces convert their
			// operands as the renderer does; text filled with a spot colour
			// used to read as gray (tint 1 = white), and an edit redrew it so
			// (pdf-go-n0c5).
			if len(op.Operands) >= 1 {
				tint := e.tints.get(e.objects, e.namedColorSpace(operandName(op.Operands[0]), resources))
				if op.Operator == "cs" {
					e.fillTint = tint
				} else {
					e.strokeTint = tint
				}
			}
		case "sc", "scn": // generic fill color: 1, 3 or 4 components
			if r, g, b, ok := spaceColorOperands(op.Operands, e.fillTint); ok {
				e.fillR, e.fillG, e.fillB = r, g, b
			}
		case "SC", "SCN":
			if r, g, b, ok := spaceColorOperands(op.Operands, e.strokeTint); ok {
				e.strokeR, e.strokeG, e.strokeB = r, g, b
			}
		}
	}
}

// namedColorSpace resolves a cs/CS operand: nil for a device space or
// Pattern, else the entry of the resources' /ColorSpace.
func (e *textExtractor) namedColorSpace(name string, resources pdfDict) pdfValue {
	switch name {
	case "/DeviceRGB", "/DeviceGray", "/DeviceCMYK", "/Pattern", "/G", "/RGB", "/CMYK", "":
		return nil
	}
	if csd, ok := resolveRefToDict(e.objects, resources["/ColorSpace"]); ok {
		return csd[name]
	}
	return nil
}

// spaceColorOperands reads sc/scn operands: through tint when the colour
// space has one, else as a device colour by count.
func spaceColorOperands(ops []pdfValue, tint tintFunc) (r, g, b float64, ok bool) {
	if tint != nil {
		var n []float64
		for _, v := range ops {
			switch v.(type) {
			case int, float64:
				n = append(n, operandFloat(v))
			}
		}
		if len(n) == 0 {
			return 0, 0, 0, false
		}
		r8, g8, b8 := tint(n)
		return float64(r8) / 255, float64(g8) / 255, float64(b8) / 255, true
	}
	return deviceColorOperands(ops, "")
}

// deviceColorOperands reads a colour operator's operands as RGB: gray,
// RGB or CMYK by the operator (g/G, rg/RG, k/K), or, for sc/scn (op ""),
// by the operand count. A pattern name operand is ignored.
func deviceColorOperands(ops []pdfValue, op string) (r, g, b float64, ok bool) {
	var n []float64
	for _, v := range ops {
		switch v.(type) {
		case int, float64:
			n = append(n, operandFloat(v))
		}
	}
	want := len(n)
	switch op {
	case "g", "G":
		want = 1
	case "rg", "RG":
		want = 3
	case "k", "K":
		want = 4
	}
	if len(n) < want {
		return 0, 0, 0, false
	}
	switch want {
	case 1:
		return n[0], n[0], n[0], true
	case 3:
		return n[0], n[1], n[2], true
	case 4:
		c, m, y, k := n[0], n[1], n[2], n[3]
		return (1 - c) * (1 - k), (1 - m) * (1 - k), (1 - y) * (1 - k), true
	}
	return 0, 0, 0, false
}

func (e *textExtractor) advanceGlyph(code byte) {
	w0 := e.font.widths[code]
	tx := (w0/1000.0*e.fontSize + e.charSpace) * e.horizScaling
	if code == 32 {
		tx += e.wordSpace * e.horizScaling
	}
	e.tm = matMul(translateMatrix(tx, 0), e.tm)
	// Update lastX/lastY to the post-advance position so that the next
	// emitRune sees only the true inter-glyph gap (not the glyph width).
	e.lastX, e.lastY = e.currentPos()
	e.noteSpanEnd()
}

func (e *textExtractor) showString(operand pdfValue) {
	s, ok := operand.(string)
	if !ok {
		return
	}
	if e.font.isType0 {
		e.showStringMultiByte(s)
	} else {
		e.showStringSingleByte(s)
	}
}

func (e *textExtractor) showStringSingleByte(s string) {
	for i := 0; i < len(s); i++ {
		code := s[i]
		r := e.font.encoding[code]
		// If toUnicode is available, prefer it for single-byte fonts too.
		if e.font.toUnicode != nil {
			if tr, ok := e.font.toUnicode[uint16(code)]; ok {
				r = tr
			}
		}
		if r == 0 {
			r = '\uFFFD'
		}
		e.emitMapped(uint16(code), r)
		e.advanceGlyph(code)
	}
}

func (e *textExtractor) showStringMultiByte(s string) {
	if e.font.cidCMap != nil {
		e.showStringCMap(s)
		return
	}
	// Identity-H/V: two-byte codes, code == CID.
	for i := 0; i+1 < len(s); i += 2 {
		code := uint16(s[i])<<8 | uint16(s[i+1])
		r := rune(0)
		if e.font.toUnicode != nil {
			r = e.font.toUnicode[code]
		}
		// An Adobe-ordered descendant (GB1, Japan1, ...): the code is the
		// Adobe CID, so its ordering table names the character (pdf-go-q2nq).
		if r == 0 && e.font.cidToUni != nil {
			r = e.font.cidToUni[code]
		}
		if r == 0 {
			r = '\uFFFD'
		}
		e.emitCID(code, code, r)
		e.advanceGlyphCID(code, 2)
	}
}

// showStringCMap decodes a string through a composite font's CMap, where the
// codespace dictates each code's byte length (mixed 1-byte Latin / 2-byte CJK).
func (e *textExtractor) showStringCMap(s string) {
	b := []byte(s)
	for len(b) > 0 {
		code, cid, n := e.font.cidCMap.next(b)
		r := rune(0)
		if e.font.toUnicode != nil {
			r = e.font.toUnicode[uint16(code)]
		}
		if r == 0 && e.font.cidToUni != nil {
			r = e.font.cidToUni[cid]
		}
		// Latin inside a CJK font: many CMaps map ASCII to proportional-Latin
		// CIDs that carry no Unicode in Adobe's tables \u2014 use the code itself.
		if r == 0 && n == 1 && code >= 0x20 && code < 0x7f {
			r = rune(code)
		}
		if r == 0 {
			r = '\uFFFD'
		}
		e.emitCID(uint16(code), cid, r)
		e.advanceGlyphCID(cid, n)
		b = b[n:]
	}
}

// emitCID records a composite font's glyph where it is drawn: a vertical one hangs
// from the text position by its position vector.
func (e *textExtractor) emitCID(code, cid uint16, r rune) {
	if !e.font.vertical {
		e.emitMapped(code, r)
		return
	}
	saved := e.tm
	e.tm = matMul(e.font.verticalDisplacement(cid, e.fontSize, e.horizScaling), saved)
	e.emitMapped(code, r)
	e.tm = saved
}

func (e *textExtractor) advanceGlyphCID(cid uint16, nbytes int) {
	if e.font.vertical {
		w1y, _, _ := e.font.verticalMetrics(cid)
		ty := w1y/1000.0*e.fontSize + e.charSpace
		if nbytes == 1 && cid == 32 {
			ty += e.wordSpace
		}
		e.tm = matMul(translateMatrix(0, ty), e.tm)
		e.lastX, e.lastY = e.currentPos()
		e.noteSpanEnd()
		return
	}
	w0 := e.font.defaultW
	if cw, ok := e.font.cidWidths[cid]; ok {
		w0 = cw
	}
	tx := (w0/1000.0*e.fontSize + e.charSpace) * e.horizScaling
	if nbytes == 1 && cid == 32 {
		tx += e.wordSpace * e.horizScaling
	}
	e.tm = matMul(translateMatrix(tx, 0), e.tm)
	// Update lastX/lastY to the post-advance position so that the next
	// emitRune sees only the true inter-glyph gap (not the glyph width).
	e.lastX, e.lastY = e.currentPos()
	e.noteSpanEnd()
}

func (e *textExtractor) showTJ(operand pdfValue) {
	arr, ok := operand.(pdfArray)
	if !ok {
		return
	}
	for _, elem := range arr {
		switch v := elem.(type) {
		case string:
			if e.font.isType0 {
				e.showStringMultiByte(v)
			} else {
				e.showStringSingleByte(v)
			}
		case int:
			if e.font.vertical {
				e.tm = matMul(translateMatrix(0, -float64(v)/1000.0*e.fontSize), e.tm)
				continue
			}
			// ISO 32000-1 §9.4.4: every term of tx, including this
			// numeric TJ adjustment, is scaled by horizScaling (Tz/100)
			// — the same scaling advanceGlyph/advanceGlyphCID already
			// apply to ordinary glyph advances just below. Omitting it
			// here (as this line used to) drifts e.tm out of sync with
			// those advances whenever Tz != 100 and the TJ array already
			// contains kerning, which is near-universal in TJ output —
			// so every fragment/match position AFTER such a kerning
			// entry (SearchText, ExtractTextWithLayout, and by extension
			// any RedactAnnotation built from a SearchText match) can be
			// wrong. Found via an independent review of the analogous
			// bug already fixed in redact_apply_text.go's filterTJArray.
			displacement := -float64(v) / 1000.0 * e.fontSize * e.horizScaling
			e.tm = matMul(translateMatrix(displacement, 0), e.tm)
		case float64:
			if e.font.vertical {
				e.tm = matMul(translateMatrix(0, -v/1000.0*e.fontSize), e.tm)
				continue
			}
			displacement := -v / 1000.0 * e.fontSize * e.horizScaling
			e.tm = matMul(translateMatrix(displacement, 0), e.tm)
		}
	}
}

// emitMapped emits the text of one glyph: every character of a multi-
// character ToUnicode destination (a ligature such as "fi"), otherwise r.
// The characters share the glyph's position; the caller advances once.
func (e *textExtractor) emitMapped(code uint16, r rune) {
	if seq := e.font.toUnicodeSeq[code]; len(seq) > 1 {
		e.emitCluster(string(seq))
		return
	}
	e.emitRune(r)
}

// emitCluster emits the characters that one glyph — or one /ActualText span —
// stands for. A right-to-left cluster is laid down in reverse: its characters
// are recorded in logical order, while the line around them is collected in
// visual order and restored to logical order as a whole afterwards (see
// bidiVisualToLogical). Without this a lam-alef ligature, whose one glyph
// stands for two letters, would come back with those letters swapped.
func (e *textExtractor) emitCluster(s string) {
	runes := []rune(s)
	if len(runes) > 1 && clusterIsRTL(runes) {
		for i := len(runes) - 1; i >= 0; i-- {
			e.emitRune(runes[i])
		}
		return
	}
	for _, r := range runes {
		e.emitRune(r)
	}
}

// clusterIsRTL reports whether a cluster's first strong character is
// right-to-left.
func clusterIsRTL(runes []rune) bool {
	for _, r := range runes {
		switch bidiClass(r) {
		case clsR, clsAL:
			return true
		case clsL:
			return false
		}
	}
	return false
}

func (e *textExtractor) emitRune(r rune) {
	// Suppress glyph output inside /ActualText marked content spans.
	// The replacement text is emitted at EMC instead.
	if e.insideActualText() {
		// Past maxSpanGlyphs the last one's end keeps moving instead
		// (noteSpanEnd), so a span's record stays bounded.
		if span := &e.mcStack[e.outerActual]; len(span.glyphs) < maxSpanGlyphs {
			x, y := e.currentPos()
			span.glyphs = append(span.glyphs, spanGlyph{r: r, sx: x, sy: y, ex: x, ey: y,
				size: e.fontSize * e.textScaleX()})
		}
		return
	}

	x, y := e.currentPos()
	if e.forcePos != nil {
		x, y = e.forcePos[0], e.forcePos[1]
	}
	effectiveFontSize := e.fontSize * e.textScaleX()
	fontName := e.font.name
	rotation := e.currentRotation()

	// Fill then stroke (Tr 2, or 6 with clipping) over a regular face is how
	// producers fake bold (pdf-go-nhcz).
	bold := e.font.bold || ((e.renderMode == 2 || e.renderMode == 6) && e.lineWidth > 0)
	// A text matrix leaning the glyphs forward over an upright face is how
	// producers (and an edit setting FontStyleItalic) fake italic.
	italic := e.font.italic || e.slanted()

	run := textRunState{
		wordSpacing:  e.wordSpace,
		horizScaling: e.horizScaling * 100,
		renderMode:   e.renderMode,
		stroke:       Color{R: e.strokeR, G: e.strokeG, B: e.strokeB, A: 1},
		fakedBold:    bold && !e.font.bold,
	}

	needNew := e.curFrag == nil ||
		fontName != e.curFrag.fontName ||
		bold != e.curFrag.bold ||
		italic != e.curFrag.italic ||
		math.Abs(effectiveFontSize-e.curFrag.fontSize) > 0.01 ||
		math.Abs(rotation-e.curFrag.rotation) > 0.5 ||
		(e.edits > 0) != e.curFrag.edited

	if !needNew && e.hasPos {
		// Measured along the baseline and across it (pdf-go-lvm2): on a turned
		// baseline the advance runs along page Y, where a gap read as page X
		// went unseen. Upright text keeps the page axes exactly.
		ux, uy := 1.0, 0.0
		if rotation != 0 {
			m := matMul(e.tm, e.ctm)
			if n := math.Hypot(m[0], m[1]); n > 0 {
				ux, uy = m[0]/n, m[1]/n
			}
		}
		px, py := x-e.lastX, y-e.lastY
		dy := py*ux - px*uy
		if math.Abs(dy) > effectiveFontSize*0.5 {
			needNew = true
		}
		dx := px*ux + py*uy
		spaceWidth := e.computeSpaceWidth()
		scale := e.textScaleX()
		// Forward gap wider than ~a third of a space, or a significant backward
		// jump (the next glyph sits well left of the previous — out-of-order
		// content, e.g. text drawn over an erased run), starts a new fragment so
		// visual ordering stays correct.
		backward := dx < -spaceWidth*scale
		if backward && rotation != 0 && !e.font.vertical && e.curFrag != nil && len(e.curFrag.runeX) > 0 {
			// A turned line is not regrouped by position afterwards as an
			// upright one is: a glyph tucked back under the advance of the one
			// before (compressed CJK punctuation) but starting past its start
			// still goes on along the line.
			n := len(e.curFrag.runeX) - 1
			if dx >= -0.75*effectiveFontSize && (x-e.curFrag.runeX[n])*ux+(y-e.curFrag.runeY[n])*uy > 0 {
				backward = false
			}
		}
		if dx > spaceWidth*scale*0.3 || backward {
			needNew = true
		}
	}

	if needNew {
		e.flushFragment()
		height := effectiveFontSize // fallback
		descent := 0.0
		if e.font.ascent != 0 || e.font.descent != 0 {
			height = (e.font.ascent - e.font.descent) / 1000.0 * effectiveFontSize
			descent = e.font.descent / 1000.0 * effectiveFontSize
		}
		frag := textFragment{
			x:           x,
			y:           y,
			fontName:    fontName,
			fontSize:    effectiveFontSize,
			height:      height,
			descent:     descent,
			bold:        bold,
			italic:      italic,
			fontRef:     e.font.ref,
			charSpacing: e.charSpace,
			colorR:      e.fillR,
			colorG:      e.fillG,
			colorB:      e.fillB,
			rotation:    rotation,
			run:         run,
			edited:      e.edits > 0,
		}
		e.fragments = append(e.fragments, frag)
		e.curFrag = &e.fragments[len(e.fragments)-1]
	}

	if e.font.ref != e.curFrag.fontRef {
		e.curFrag.fontMixed = true
	}
	e.curFrag.recordRef(e.font.ref)
	e.curFrag.recordColor(e.fillR, e.fillG, e.fillB)
	e.curFrag.recordRun(run)
	e.curFrag.recordHidden(e.clipT.hides(x, y))
	e.curFrag.text.WriteRune(r)
	e.curFrag.runeX = append(e.curFrag.runeX, x) // exact glyph-start X for sub-fragment positioning
	e.curFrag.runeY = append(e.curFrag.runeY, y)
	e.lastX = x
	e.lastY = y
	e.hasPos = true
}

// recordColor notes the fill colour of the rune about to be added. The
// per-rune list is only allocated once a rune's colour differs from the
// fragment's.
func (f *textFragment) recordColor(r, g, b float64) {
	if f.runeColor == nil {
		if r == f.colorR && g == f.colorG && b == f.colorB {
			return
		}
		n := len(f.runeX)
		f.runeColor = make([]Color, n, n+8)
		for i := range f.runeColor {
			f.runeColor[i] = Color{R: f.colorR, G: f.colorG, B: f.colorB, A: 1}
		}
	}
	f.runeColor = append(f.runeColor, Color{R: r, G: g, B: b, A: 1})
}

// recordRef notes the font object of the rune about to be added; the
// per-rune list is only allocated once a rune's differs from the
// fragment's first.
func (f *textFragment) recordRef(ref int) {
	if f.runeRef == nil {
		if ref == f.fontRef {
			return
		}
		f.runeRef = make([]int, len(f.runeX), len(f.runeX)+8)
		for i := range f.runeRef {
			f.runeRef[i] = f.fontRef
		}
	}
	f.runeRef = append(f.runeRef, ref)
}

// recordHidden notes whether the clip hides the rune about to be added;
// the per-rune list is only allocated once a rune is hidden.
func (f *textFragment) recordHidden(h bool) {
	if f.runeHidden == nil {
		if !h {
			return
		}
		f.runeHidden = make([]bool, len(f.runeX), len(f.runeX)+8)
	}
	f.runeHidden = append(f.runeHidden, h)
}

// recordRun notes the text state of the rune about to be added, as
// recordColor does the fill colour.
func (f *textFragment) recordRun(rs textRunState) {
	if f.runeRun == nil {
		if rs == f.run {
			return
		}
		n := len(f.runeX)
		f.runeRun = make([]textRunState, n, n+8)
		for i := range f.runeRun {
			f.runeRun[i] = f.run
		}
	}
	f.runeRun = append(f.runeRun, rs)
}

func (e *textExtractor) flushFragment() {
	if e.curFrag != nil {
		e.curFrag.endX = e.lastX
		e.curFrag.endY = e.lastY
		e.curFrag = nil
	}
}

// computeSpaceWidth returns the space character width in text space units.
//
// The width is taken in ems and then scaled: with "1 Tf" and the size in the
// text matrix (as Acrobat and Word write), every space is under one text-space
// unit, and a floor of 1 unit made it an em, so word gaps of 0.2-0.3 em in a
// TJ never started a fragment and the words ran together (pdf-go-q04p). A
// missing width counts as 0.25 em, and one over half an em — a subset font's
// code 32 is often some other glyph — as half an em.
func (e *textExtractor) computeSpaceWidth() float64 {
	var em float64
	if e.font.isType0 {
		if sw, ok := e.font.cidWidths[0x0020]; ok {
			em = sw / 1000.0
		} else {
			em = e.font.defaultW / 1000.0
		}
	} else {
		em = e.font.widths[32] / 1000.0
	}
	if em < 0.1 {
		em = 0.25
	}
	if em > 0.5 {
		em = 0.5
	}
	spaceWidth := em * math.Abs(e.fontSize)
	if spaceWidth <= 0 {
		spaceWidth = 1
	}
	return spaceWidth
}

func (e *textExtractor) currentPos() (float64, float64) {
	m := matMul(e.tm, e.ctm)
	return m[4], m[5]
}

// currentRotation returns the baseline angle of the combined text matrix in
// degrees CCW, snapped to 0 for effectively-horizontal text.
// slanted reports whether the combined text matrix leans the glyphs forward
// by 5 to 40 degrees off the perpendicular of their baseline (a sheared,
// faked italic).
func (e *textExtractor) slanted() bool {
	m := matMul(e.tm, e.ctm)
	bx, by, ux, uy := m[0], m[1], m[2], m[3]
	blen := math.Hypot(bx, by)
	if blen == 0 {
		return false
	}
	along := (ux*bx + uy*by) / blen
	perp := (bx*uy - by*ux) / blen
	if perp <= 0 {
		return false
	}
	lean := along / perp
	return lean > 0.087 && lean < 0.84 // tan 5Â° .. tan 40Â°
}

func (e *textExtractor) currentRotation() float64 {
	m := matMul(e.tm, e.ctm)
	deg := math.Atan2(m[1], m[0]) * 180 / math.Pi
	if math.Abs(deg) < 0.5 {
		return 0
	}
	return deg
}

// textScaleX returns the horizontal scale factor from text space to device space.
// This accounts for both the text matrix (Tm) and current transformation matrix (CTM).
func (e *textExtractor) textScaleX() float64 {
	m := matMul(e.tm, e.ctm)
	sx := math.Sqrt(m[0]*m[0] + m[1]*m[1])
	if sx < 0.001 {
		return 1
	}
	return sx
}

// maxFormDepth bounds Form-XObject nesting during text extraction — malformed
// files with self- or mutually-referencing forms would otherwise recurse until
// the goroutine stack is exhausted (unrecoverable in Go).
const maxFormDepth = 32

func (e *textExtractor) doFormXObject(operand pdfValue, parentResources pdfDict) {
	name := operandName(operand)
	if name == "" || parentResources == nil {
		return
	}

	xobjVal, ok := parentResources["/XObject"]
	if !ok {
		return
	}
	xobjDict, ok := resolveRefToDict(e.objects, xobjVal)
	if !ok {
		return
	}
	formVal, ok := xobjDict[name]
	if !ok {
		return
	}
	resolved := resolveRef(e.objects, formVal)
	stream, ok := resolved.(*pdfStream)
	if !ok {
		return
	}
	if dictGetName(stream.Dict, "/Subtype") != "/Form" {
		return
	}

	// Cycle/depth guard: skip a form already on the call stack, and cap
	// pathological nesting.
	if e.formDepth >= maxFormDepth {
		return
	}
	if ref, isRef := formVal.(pdfRef); isRef {
		if e.activeForms == nil {
			e.activeForms = map[int]bool{}
		}
		if e.activeForms[ref.Num] {
			return
		}
		e.activeForms[ref.Num] = true
		defer delete(e.activeForms, ref.Num)
	}
	e.formDepth++
	defer func() { e.formDepth-- }()

	if e.formWork.exhausted() {
		return
	}
	// A form decoding past maxEagerDecode was left encoded at open: its text
	// was read as nothing (GHSA-rjcr-8c3j-4jpm point 5).
	ops, err := e.formWork.formOps(stream, false)
	if err != nil || !e.formWork.spend(len(ops)) {
		return
	}

	// Form resources override parent.
	formResources := parentResources
	if resVal, ok := stream.Dict["/Resources"]; ok {
		if rd, ok := resolveRefToDict(e.objects, resVal); ok {
			formResources = rd
		}
	}

	formFonts := resolveFontResources(e.objects, formResources)

	// Save state.
	savedCTM := e.ctm
	savedFonts := e.fonts
	savedClip := e.clipT.clip

	// Apply form's /Matrix if present.
	if matVal, ok := stream.Dict["/Matrix"]; ok {
		if arr, ok := matVal.(pdfArray); ok && len(arr) == 6 {
			var fm [6]float64
			for i := 0; i < 6; i++ {
				fm[i] = operandFloat(arr[i])
			}
			e.ctm = matMul(fm, e.ctm)
		}
	}

	// Merge fonts (form takes precedence).
	merged := make(map[string]fontInfo, len(e.fonts)+len(formFonts))
	for k, v := range e.fonts {
		merged[k] = v
	}
	for k, v := range formFonts {
		merged[k] = v
	}
	savedFontPtrs := e.fontPtrs
	e.fonts = merged
	e.fontPtrs = newFontInterner(merged)

	e.process(ops, formResources)

	e.fonts = savedFonts
	e.fontPtrs = savedFontPtrs
	e.ctm = savedCTM
	e.clipT.clip = savedClip
}

// resolveActualText extracts /ActualText from a BDC property operand.
// The operand is either an inline dict or a name referencing /Properties in resources.
func (e *textExtractor) resolveActualText(operand pdfValue, resources pdfDict) *string {
	var props pdfDict

	switch v := operand.(type) {
	case pdfDict:
		props = v
	case pdfName:
		// Look up in /Properties resource dict.
		if resources == nil {
			return nil
		}
		propsVal, ok := resources["/Properties"]
		if !ok {
			return nil
		}
		propsDict, ok := resolveRefToDict(e.objects, propsVal)
		if !ok {
			return nil
		}
		entryVal, ok := propsDict[string(v)]
		if !ok {
			return nil
		}
		d, ok := resolveRefToDict(e.objects, entryVal)
		if !ok {
			return nil
		}
		props = d
	default:
		return nil
	}

	atVal, ok := props["/ActualText"]
	if !ok {
		return nil
	}
	s, ok := resolveRef(e.objects, atVal).(string)
	if !ok {
		return nil
	}
	// Decode UTF-16BE BOM if present.
	s = decodeTextString(s)
	return &s
}

// decodeTextString converts a PDF text string to Go string.
// If it starts with UTF-16BE BOM (0xFE 0xFF), it is decoded as UTF-16BE;
// otherwise it is decoded as PDFDocEncoding (pdfDocToString).
func decodeTextString(s string) string {
	if len(s) >= 2 && s[0] == 0xFE && s[1] == 0xFF {
		runes := make([]rune, 0, (len(s)-2)/2)
		for i := 2; i+1 < len(s); i += 2 {
			code := uint16(s[i])<<8 | uint16(s[i+1])
			runes = append(runes, rune(code))
		}
		return string(runes)
	}
	return pdfDocToString(s)
}

// operandName extracts a PDF name string from an operand.
func operandName(v pdfValue) string {
	if n, ok := v.(pdfName); ok {
		return string(n)
	}
	return ""
}

// operandFloat extracts a float64 from an operand (int or float64).
func operandFloat(v pdfValue) float64 {
	switch n := v.(type) {
	case int:
		return float64(n)
	case float64:
		return n
	}
	return 0
}

// Matrix operations for 3x3 affine transforms stored as [a b c d e f].
// The full matrix is:
//
//	| a b 0 |
//	| c d 0 |
//	| e f 1 |

func translateMatrix(tx, ty float64) [6]float64 {
	return [6]float64{1, 0, 0, 1, tx, ty}
}

func matMul(a, b [6]float64) [6]float64 {
	return [6]float64{
		a[0]*b[0] + a[1]*b[2],
		a[0]*b[1] + a[1]*b[3],
		a[2]*b[0] + a[3]*b[2],
		a[2]*b[1] + a[3]*b[3],
		a[4]*b[0] + a[5]*b[2] + b[4],
		a[4]*b[1] + a[5]*b[3] + b[5],
	}
}
