// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// nonFinite reports whether v cannot be written as a PDF number at all
// (ISO 32000-1 §7.3.3 defines no NaN/Infinity encoding) — used to reject
// a caller-supplied coordinate/size/angle before it reaches formatFloat,
// which would otherwise write the literal text "NaN"/"+Inf"/"-Inf" into
// a content stream, unparseable PDF syntax no reader can read back
// (GitHub issue #19, shadowhunter1470-svg).
func nonFinite(v float64) bool {
	return math.IsNaN(v) || math.IsInf(v, 0)
}

// fontHasGlyph reports whether font can show r, used by
// applyMissingGlyphPolicy to detect a character that would otherwise
// draw .notdef (or, for Type3, be silently dropped) with no signal at
// all (TextStyle.MissingGlyph, GitHub issue #19 point 2). Mirrors the
// exact per-type glyph resolution fontWidthAndAscent already uses, so
// "has a glyph" here always agrees with what actually gets drawn.
func fontHasGlyph(font Font, r rune) bool {
	switch f := font.(type) {
	case standardFont:
		_, ok := encodeRuneForStandardFont("/"+f.name, r)
		return ok
	case *embeddedFont:
		if f.ttf.glyphID(r) != 0 {
			return true
		}
		// A shaping font draws a character it lacks from its decomposition
		// when it has every piece (normalizeForFont: "ǵ" as g + U+0301), so
		// such a character is not missing (GitHub issue #24 point 3c).
		if !fontHasShaping(f.ttf) {
			return false
		}
		for _, p := range normalizeForFont(f.ttf, []rune{r}) {
			if f.ttf.glyphID(p) == 0 {
				return false
			}
		}
		return true
	case *Type3Font:
		_, ok := f.byRune[r]
		return ok
	case *pageFont:
		_, ok := f.codes[r]
		return ok
	default:
		return false
	}
}

// applyMissingGlyphPolicy implements TextStyle.MissingGlyph. The zero
// value (MissingGlyphAllow) is a no-op — text passes through unchanged,
// so a caller who never sets this field pays nothing for the check.
// Otherwise it scans every rune in text (skipping default-ignorables,
// which draw nothing by design, not because they're missing) for one
// font has no glyph for: MissingGlyphError names the first such
// character and returns an error instead of the text; MissingGlyphReplace
// substitutes style.ReplacementRune (when zero: U+FFFD, or '?' for a font
// without U+FFFD) for each one and
// returns the modified text to draw/measure instead of the original, or an
// error naming the replacement and the font when the font has no glyph for
// the replacement either (GitHub issue #24 point 3b: it drew .notdef).
//
// wraps is set for AddText's path, where wrapText consumes breakable white
// space and line separators (isBreakableSpace) instead of drawing them, so
// they are never flagged there (GitHub issue #24 point 3a); AddTextAt and
// MeasureText draw white space as given and pass false.
func applyMissingGlyphPolicy(font Font, text string, style TextStyle, wraps bool) (string, error) {
	if style.MissingGlyph == MissingGlyphAllow {
		return text, nil
	}
	var sb strings.Builder
	changed, repChecked := false, false
	for _, r := range text {
		if isDefaultIgnorable(r) || (wraps && isBreakableSpace(r)) || fontHasGlyph(font, r) {
			sb.WriteRune(r)
			continue
		}
		if style.MissingGlyph == MissingGlyphError {
			return "", fmt.Errorf("text contains %q (%U), which the font has no glyph for", r, r)
		}
		rep := style.ReplacementRune
		if rep == 0 {
			// The default is U+FFFD, else '?' for a font without it (the
			// Standard-14 faces), so the default policy works with any font.
			rep = '�'
			if !fontHasGlyph(font, rep) {
				rep = '?'
			}
		}
		if !repChecked {
			if !fontHasGlyph(font, rep) {
				return "", fmt.Errorf("replacement %q (%U) for %q (%U) is not in font %s", rep, rep, r, r, font.BaseFont())
			}
			repChecked = true
		}
		sb.WriteRune(rep)
		changed = true
	}
	if !changed {
		return text, nil
	}
	return sb.String(), nil
}

func checkFontSize(context string, size float64) error {
	if nonFinite(size) {
		return fmt.Errorf("%s: font size must be finite, got %v", context, size)
	}
	if size < 0 {
		return fmt.Errorf("%s: font size must be non-negative, got %g", context, size)
	}
	// Asked of the writer itself: 5e-7 as a float64 lies just under the
	// half-unit and is written as 0 (GitHub issue #27).
	if size > 0 && formatFloat(size) == "0" {
		return fmt.Errorf("%s: font size %g is too small to represent (rounds to 0)", context, size)
	}
	return nil
}

// dropDefaultIgnorables removes the default-ignorable characters
// (isDefaultIgnorable: ZWSP, joiners, WORD JOINER, U+FEFF, soft hyphen, ...)
// from s. On the rune-by-rune path (Standard-14, Type3, embedded fonts
// without GSUB/GPOS) they would otherwise be drawn as "?" or glyph 0; the
// OpenType shaper already hides them (hideDefaultIgnorables), so with this
// every font draws them as nothing with zero advance (GitHub issue #24
// point 2). The width and encode callbacks of the Standard-14 and embedded
// fonts skip them too, so wrapping measures them as zero.
func dropDefaultIgnorables(s string) string {
	if !strings.ContainsFunc(s, isDefaultIgnorable) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if isDefaultIgnorable(r) {
			return -1
		}
		return r
	}, s)
}

// widthFn returns advance width in points for a single rune.
type widthFn func(r rune) float64

// lineMeasurer measures candidate text for word-wrap decisions so they
// agree with what will actually be drawn (GitHub issue #14: AddText used
// to wrap by the unshaped per-rune sum even for a font that OpenType-shapes
// — kerning/ligatures then make the drawn line narrower or wider than the
// width used to wrap it, causing an early wrap or a clipped overflow).
//
// For an unshaped font (no GSUB/GPOS, or Standard-14/Type3 — shaper is
// nil) word/space/exact are all the plain per-rune advance sum: that is
// also exactly what gets drawn, so the wrapping decision is already exact
// and output stays byte-identical to before shaping existed.
//
// For a font that shapes (fontHasShaping), word/space are a FAST estimate
// — each word (or a single space) shaped on its own and cached, which is
// exact for everything shaping does WITHIN a word (ligatures, contextual
// forms, intra-word kerning — joining never crosses a space) but can miss
// kerning BETWEEN two glyphs either side of the inter-word space, which a
// font rarely defines. exact always re-shapes the whole candidate exactly
// as renderTextInBuilder's draw loop will, so a caller can verify a
// greedily-packed line before committing to it and back a word off (into
// the next line) on the rare mismatch — see wrapText/nextLine. This keeps
// the common case cheap (one shape call per word, cached; one exact
// reshape per finished line, not per word added to it) instead of
// reshaping a growing candidate line from scratch for every word.
//
// A second, narrower gap (code review of this fix, unconfirmed against a
// real font): shaping a word alone picks its OpenType script from that
// word's own characters (otScriptTag), which could in principle disagree
// with the script the real line-level shape applies to the SAME
// characters, if the word's bidi embedding level in context splits it
// across a run boundary that shaping it alone does not see. The direction
// that matters is an OVERestimate from this: exact's backoff corrects an
// UNDERestimate just fine (a line it let overflow still gets re-measured
// and popped back correctly, since exact always uses the real
// baseLevel/bidi), but it has no way to ADD a word back that the greedy
// pack, discouraged by an inflated word() estimate, never tried to fit in
// the first place — so the only possible symptom is a wrap one word
// earlier than strictly necessary, never an overflow. Whether this is
// reachable at all is not established.
type lineMeasurer struct {
	width     widthFn // unshaped per-rune advance; always set, used as-is when shaper is nil
	shaper    *ttfFont
	size      float64
	baseLevel int
	bidi      bool

	wordCache   map[string]float64
	spaceW      float64
	spaceSet    bool
	shapedCache map[string]shapedLine // populated by exact(); reused by renderTextInBuilder's draw loop so a finished line is shaped only once

	// pre, when set, transforms text before it is measured: the Arabic
	// Presentation-Forms pass AddText applies before wrapping (see
	// arabicFormsFor), for a measurer built from the caller's still
	// unshaped text by lineMeasurerForFont. Never set on the measurer
	// renderTextInBuilder builds — its text is already shaped.
	pre func(string) string
}

// newLineMeasurer wraps a plain unshaped widthFn: word/space/exact are all
// the existing per-rune sum, so output for an unshaped font is unchanged.
func newLineMeasurer(width widthFn) *lineMeasurer {
	return &lineMeasurer{width: width}
}

// newShapedLineMeasurer measures through the OpenType shaper (shaper must
// have fontHasShaping), so wrapping decisions match what
// renderTextInBuilder actually draws. baseLevel/bidi are the same values
// the draw loop uses for this text (see bidiBaseLevel/bidiHasStrongRTL).
func newShapedLineMeasurer(shaper *ttfFont, size float64, baseLevel int, bidi bool, width widthFn) *lineMeasurer {
	return &lineMeasurer{
		width: width, shaper: shaper, size: size, baseLevel: baseLevel, bidi: bidi,
		wordCache: make(map[string]float64),
	}
}

// lineMeasurerForFont builds the measurer that matches how AddText would
// wrap and draw text in this font/size: shaped when the font has GSUB/GPOS
// tables, otherwise the plain unshaped sum. For use by any caller that
// must measure or pre-wrap text before handing it to AddText — table row
// heights, Flow paragraphs, TOC entries, text flowing around floats, …—
// so the line breaks it predicts agree with what AddText actually draws.
//
// The caller keeps its own (unshaped) text and hands pieces of it to
// AddText, which applies the Arabic Presentation-Forms pass to each piece
// before wrapping; the measurer applies the same pass to whatever it
// measures (pdf-go-qxsz), so its widths are the drawn ones. Arabic joining
// never crosses a space, so shaping a word alone gives the same forms as
// shaping the line it ends up in. One remaining divergence: a word too
// long for the line is split by the caller before AddText sees it, so its
// pieces take the forms of separate words.
func lineMeasurerForFont(font Font, size float64, text string, rtl bool, width widthFn) *lineMeasurer {
	var m *lineMeasurer
	ef, ok := font.(*embeddedFont)
	if !ok || !fontHasShaping(ef.ttf) {
		m = newLineMeasurer(width)
	} else {
		needBidi := rtl || bidiHasStrongRTL(text)
		baseLevel := 0
		if needBidi {
			baseLevel = bidiBaseLevel(text, rtl)
		}
		m = newShapedLineMeasurer(ef.ttf, size, baseLevel, needBidi, width)
	}
	if bidiHasArabic(text) && needsArabicForms(font) {
		m.pre = shapeArabic
	}
	return m
}

// needsArabicForms reports whether AddText applies the synthetic Arabic
// Presentation-Forms pass for font: every font except one whose own GSUB
// shapes Arabic (that one would otherwise be handed glyphs already shaped).
func needsArabicForms(font Font) bool {
	if ef, ok := font.(*embeddedFont); ok && fontHasShaping(ef.ttf) {
		return !fontShapesArabic(ef.ttf)
	}
	return true
}

// arabicFormsFor applies the Presentation-Forms pass to text exactly when
// AddText would: Arabic text in a font that does not shape Arabic itself.
func arabicFormsFor(font Font, text string) string {
	if bidiHasArabic(text) && needsArabicForms(font) {
		return shapeArabic(text)
	}
	return text
}

// shapedOrPlainWidth returns s's width exactly as AddText would draw it in
// this font/size: OpenType-shaped for a font with GSUB/GPOS tables,
// otherwise the plain per-rune sum. For callers that measure a single
// finished string (not a word-wrap decision) — TOC title/number widths,
// Markdown code lines and list labels — where the full lineMeasurer's
// word/space/exact split isn't needed.
func shapedOrPlainWidth(font Font, size float64, s string, width widthFn) float64 {
	s = arabicFormsFor(font, s)
	if ef, ok := font.(*embeddedFont); ok && fontHasShaping(ef.ttf) {
		return shapeLine(ef.ttf, s, 0, false).width(size)
	}
	return measureString(s, width)
}

// word returns a fast width estimate for a single word (no internal
// whitespace): exact for an unshaped font, shaped-in-isolation (cached)
// for a shaped font — see lineMeasurer.
func (m *lineMeasurer) word(s string) float64 {
	if m.pre != nil {
		s = m.pre(s)
	}
	if m.shaper == nil {
		return measureString(s, m.width)
	}
	if w, ok := m.wordCache[s]; ok {
		return w
	}
	// A right-to-left word is shaped right to left, as it is drawn: shaped
	// the other way its cursive attachments come out with other advances
	// (pdf-go-1vv8).
	level, bidi := 0, false
	if bidiHasStrongRTL(s) {
		level, bidi = bidiBaseLevel(s, false), true
	}
	w := shapeLine(m.shaper, s, level, bidi).width(m.size)
	m.wordCache[s] = w
	return w
}

// space returns the fast width estimate for one inter-word space.
func (m *lineMeasurer) space() float64 {
	if m.shaper == nil {
		return m.width(' ')
	}
	if !m.spaceSet {
		m.spaceW = shapeLine(m.shaper, " ", 0, false).width(m.size)
		m.spaceSet = true
	}
	return m.spaceW
}

// exact returns a finished candidate line's real drawn width — exactly
// what renderTextInBuilder's shapeLine call will produce — so a caller can
// verify a greedily-packed line before committing to it. The shapedLine it
// computes along the way is cached (keyed by s) so the draw loop, which
// needs the same shapedLine to emit glyphs, doesn't reshape it a second
// time; see shapedLineFor.
func (m *lineMeasurer) exact(s string) float64 {
	if m.pre != nil {
		s = m.pre(s)
	}
	if m.shaper == nil {
		return measureString(s, m.width)
	}
	if m.shapedCache != nil {
		if sl, ok := m.shapedCache[s]; ok {
			return sl.width(m.size)
		}
	} else {
		m.shapedCache = make(map[string]shapedLine)
	}
	sl := shapeLine(m.shaper, s, m.baseLevel, m.bidi)
	m.shapedCache[s] = sl
	return sl.width(m.size)
}

// shapedLineFor returns the shapedLine for a finished wrapped line,
// reusing the result exact() already computed for it during wrapping when
// available (so a line already measured once during wrapText isn't
// reshaped again at draw time).
func (m *lineMeasurer) shapedLineFor(line string) shapedLine {
	if m.shapedCache != nil {
		if sl, ok := m.shapedCache[line]; ok {
			return sl
		}
	}
	return shapeLine(m.shaper, line, m.baseLevel, m.bidi)
}

// encodeFn returns a PDF string operand for s — "(...)" for single-byte
// encoding, "<...>" for hex glyph IDs.
type encodeFn func(s string) string

// fontResolver registers a font into the caller's /Resources dict (when
// resources is non-nil) and returns the local resource name (e.g. "/F1")
// plus per-font callbacks. Page.AddText supplies a page-level resolver
// that delegates to p.ensureStandardFontResource /
// p.ensureEmbeddedFontResource; FreeText/Stamp /AP rendering will supply
// an XObject-level resolver in later tasks.
type fontResolver func(font Font, resources pdfDict) (resName string, width widthFn, encode encodeFn, ascent, descent float64, err error)

// renderTextInBuilder draws wrapped/aligned text into b. Font references
// are accumulated into resources["/Font"] via the resolver. The caller is
// responsible for rotation wrapping (style.Rotation) and the
// behind-content flag (style.Behind); this helper emits only the
// clipping / background / text / underline / strikethrough operators,
// wrapped in one q … Q block.
//
// textGSName and bgGSName are optional ExtGState resource names for
// fill-opacity transparency (empty string = opaque). Page-level callers
// set these up via ensureExtGState before calling; XObject callers pass
// empty strings.
func renderTextInBuilder(
	b *appearanceBuilder,
	resources pdfDict,
	text string,
	style TextStyle,
	rect Rectangle,
	resolve fontResolver,
	textGSName, bgGSName string,
) error {
	if text == "" {
		return nil
	}
	if err := rect.validate(); err != nil {
		return fmt.Errorf("render text: %w", err)
	}
	if err := checkFontSize("render text", style.Size); err != nil {
		return err
	}
	if nonFinite(style.Skew) {
		return fmt.Errorf("render text: skew must be finite, got %v", style.Skew)
	}
	if err := checkTextStyleValues("render text", style); err != nil {
		return err
	}

	font := style.Font
	if font == nil {
		font = FontHelvetica
	}
	text, err := applyMissingGlyphPolicy(font, text, style, true)
	if err != nil {
		return fmt.Errorf("render text: %w", err)
	}
	fontSize := style.Size
	if fontSize == 0 {
		fontSize = 12
	}
	lineSpacing := style.LineSpacing
	if lineSpacing == 0 {
		lineSpacing = 1.2
	}
	textColor := Color{R: 0, G: 0, B: 0, A: 1}
	if style.Color != nil {
		textColor = *style.Color
	}

	rectWidth := rect.URX - rect.LLX
	rectHeight := rect.URY - rect.LLY

	resName, width, encode, ascentFactor, _, err := resolve(font, resources)
	if err != nil {
		return err
	}

	// OpenType shaping (phase 3): an embedded font with GSUB/GPOS tables
	// shapes each line itself — contextual forms, ligatures, kerning, mark
	// positioning. Every other font keeps the rune-by-rune path.
	var shaper *embeddedFont
	if ef, ok := font.(*embeddedFont); ok && fontHasShaping(ef.ttf) {
		shaper = ef
	}

	// Arabic contextual shaping (phase 2): map letters to their Presentation
	// Forms-B glyphs in logical order, before wrapping and BiDi reordering —
	// unless the font's own GSUB chooses the forms, which would otherwise be
	// handed glyphs that are already shaped.
	text = arabicFormsFor(font, text)

	// Bidirectional (RTL) layout: when the text is explicitly RTL or contains
	// any strong right-to-left character, reorder each line into visual order
	// (so the left-to-right glyph emission below draws it correctly) and flip
	// the default alignment to the right for an RTL base paragraph. Computed
	// before wrapping (not just before the draw loop) so the lineMeasurer
	// below verifies wrapped lines' EXACT width with the same baseLevel/bidi
	// the draw loop itself uses — wrapping decisions must agree with what
	// gets drawn (GitHub issue #14).
	needBidi := style.RTL || bidiHasStrongRTL(text)
	baseLevel := 0
	if needBidi {
		baseLevel = bidiBaseLevel(text, style.RTL)
	}
	hAlign := style.HAlign
	if baseLevel%2 == 1 && hAlign == HAlignLeft {
		hAlign = HAlignRight
	}

	var m *lineMeasurer
	if shaper != nil {
		m = newShapedLineMeasurer(shaper.ttf, fontSize, baseLevel, needBidi, width)
	} else {
		m = newLineMeasurer(width)
	}
	lines := wrapText(text, m, rectWidth)
	if len(lines) == 0 {
		return nil
	}

	// Line height and total text height.
	lineHeight := fontSize * lineSpacing
	totalTextHeight := float64(len(lines)) * lineHeight

	// Vertical start position (top of first line, in PDF coordinates).
	var startY float64
	switch style.VAlign {
	case VAlignMiddle:
		startY = rect.URY - (rectHeight-totalTextHeight)/2
	case VAlignBottom:
		startY = rect.LLY + totalTextHeight
	default: // VAlignTop
		startY = rect.URY
	}

	// Save state.
	b.PushState()

	// Clipping path.
	b.buf.WriteString(fmt.Sprintf("%s %s %s %s re W n\n",
		formatFloat(rect.LLX), formatFloat(rect.LLY),
		formatFloat(rectWidth), formatFloat(rectHeight)))

	// Background fill.
	if style.Background != nil && style.Background.A > 0 {
		if bgGSName != "" {
			b.buf.WriteString(fmt.Sprintf("%s gs\n", bgGSName))
		}
		b.buf.WriteString(fmt.Sprintf("%s %s %s rg\n",
			formatFloat(style.Background.R), formatFloat(style.Background.G), formatFloat(style.Background.B)))
		b.buf.WriteString(fmt.Sprintf("%s %s %s %s re f\n",
			formatFloat(rect.LLX), formatFloat(rect.LLY),
			formatFloat(rectWidth), formatFloat(rectHeight)))
	}

	// Text opacity.
	if textGSName != "" {
		b.buf.WriteString(fmt.Sprintf("%s gs\n", textGSName))
	}

	// Text block.
	b.buf.WriteString("BT\n")
	if style.Invisible {
		b.buf.WriteString("3 Tr\n")
	}
	b.buf.WriteString(fmt.Sprintf("%s %s Tf\n", resName, formatFloat(fontSize)))
	b.buf.WriteString(fmt.Sprintf("%s %s %s rg\n",
		formatFloat(textColor.R), formatFloat(textColor.G), formatFloat(textColor.B)))

	// Track positions for underline/strikethrough.
	type linePos struct {
		x, y, width float64
	}
	var linePositions []linePos

	for i, line := range lines {
		if line == "" {
			continue
		}
		var shaped shapedLine
		var lineWidth float64
		if shaper != nil {
			shaped = m.shapedLineFor(line) // reuses the shapedLine wrapText already computed verifying this line's exact width, if any
			lineWidth = shaped.width(fontSize)
		} else {
			if needBidi {
				line = bidiVisualString(line, baseLevel)
			}
			lineWidth = measureString(line, width)
		}

		// Horizontal alignment.
		var x float64
		switch hAlign {
		case HAlignCenter:
			x = rect.LLX + (rectWidth-lineWidth)/2
		case HAlignRight:
			x = rect.LLX + (rectWidth - lineWidth)
		default: // HAlignLeft
			x = rect.LLX
		}

		// Baseline Y: top of line area minus ascent.
		ascent := ascentFactor * fontSize
		y := startY - float64(i)*lineHeight - ascent

		if style.Skew != 0 {
			// Synthetic oblique: an absolute text matrix with a shear
			// component per line, so glyphs slant about their own baseline
			// (browser-style faux italic) instead of the whole block
			// leaning.
			tan := math.Tan(style.Skew * math.Pi / 180)
			b.buf.WriteString(fmt.Sprintf("1 0 %s 1 %s %s Tm\n",
				formatFloat(tan), formatFloat(x), formatFloat(y)))
		} else if len(linePositions) == 0 {
			b.buf.WriteString(fmt.Sprintf("%s %s Td\n", formatFloat(x), formatFloat(y)))
		} else {
			prevX := linePositions[len(linePositions)-1].x
			prevY := linePositions[len(linePositions)-1].y
			b.buf.WriteString(fmt.Sprintf("%s %s Td\n", formatFloat(x-prevX), formatFloat(y-prevY)))
		}

		if shaper != nil {
			b.buf.WriteString(shaped.showOps(shaper, fontSize))
		} else {
			b.buf.WriteString(fmt.Sprintf("%s Tj\n", encode(line)))
		}
		linePositions = append(linePositions, linePos{x: x, y: y, width: lineWidth})
	}

	b.buf.WriteString("ET\n")

	// Underline. Suppressed for invisible text: the decorations are plain
	// fills, not glyphs, so mode 3 would not hide them.
	if style.Underline && !style.Invisible && len(linePositions) > 0 {
		b.buf.WriteString(fmt.Sprintf("%s %s %s rg\n",
			formatFloat(textColor.R), formatFloat(textColor.G), formatFloat(textColor.B)))
		thickness := fontSize * 0.05
		for _, lp := range linePositions {
			ulY := lp.y - fontSize*0.1
			b.buf.WriteString(fmt.Sprintf("%s %s %s %s re f\n",
				formatFloat(lp.x), formatFloat(ulY),
				formatFloat(lp.width), formatFloat(thickness)))
		}
	}

	// Strikethrough. Suppressed for invisible text (see Underline above).
	if style.Strikethrough && !style.Invisible && len(linePositions) > 0 {
		b.buf.WriteString(fmt.Sprintf("%s %s %s rg\n",
			formatFloat(textColor.R), formatFloat(textColor.G), formatFloat(textColor.B)))
		thickness := fontSize * 0.05
		for _, lp := range linePositions {
			stY := lp.y + fontSize*0.3
			b.buf.WriteString(fmt.Sprintf("%s %s %s %s re f\n",
				formatFloat(lp.x), formatFloat(stY),
				formatFloat(lp.width), formatFloat(thickness)))
		}
	}

	// Restore state.
	b.PopState()

	return nil
}

// isNoBreakSpace reports whether r is one of the no-break spaces of
// Unicode line-breaking class GL (U+00A0, U+202F, U+2007): white space
// that must not become a line break and is drawn as itself.
func isNoBreakSpace(r rune) bool {
	return r == '\u00a0' || r == '\u202f' || r == '\u2007'
}

// isBreakableSpace reports whether wrapText treats r as white space between
// words: unicode.IsSpace minus the no-break spaces (GitHub issue #24 point
// 1). Runs of these collapse to one space when a paragraph is wrapped.
func isBreakableSpace(r rune) bool {
	return unicode.IsSpace(r) && !isNoBreakSpace(r)
}

// isLineSeparator reports whether r forces a line break (Unicode classes
// BK, CR, LF, NL): LF, CR, NEL, LINE SEPARATOR, PARAGRAPH SEPARATOR.
func isLineSeparator(r rune) bool {
	return r == '\n' || r == '\r' || r == '\u0085' || r == '\u2028' || r == '\u2029'
}

// splitParagraphs splits text at every forced line break: CRLF, CR, LF,
// NEL (U+0085), LINE SEPARATOR (U+2028) and PARAGRAPH SEPARATOR (U+2029).
// CRLF counts as one break.
func splitParagraphs(text string) []string {
	if !strings.ContainsFunc(text, isLineSeparator) {
		return []string{text}
	}
	var out []string
	start := 0
	for i, r := range text {
		if i < start || !isLineSeparator(r) {
			continue
		}
		out = append(out, text[start:i])
		start = i + utf8.RuneLen(r)
		if r == '\r' && strings.HasPrefix(text[start:], "\n") {
			start++
		}
	}
	return append(out, text[start:])
}

// splitWords splits one paragraph into words at breakable white space
// (isBreakableSpace); no-break spaces stay inside the word they join.
func splitWords(para string) []string {
	return strings.FieldsFunc(para, isBreakableSpace)
}

// wrapText splits text into lines that fit within maxWidth points, as
// measured by m. It breaks at breakable white space (isBreakableSpace —
// never at a no-break space); words longer than maxWidth are broken on
// rune boundaries. CRLF, CR, LF, NEL, U+2028 and U+2029 force a line
// break (splitParagraphs).
//
// For a shaped font (m.shaper != nil) the greedy packing below uses m's
// fast per-word/per-space estimate, then verifies the finished line's
// EXACT shaped width (m.exact) and backs the last word off onto the next
// line if cross-word kerning pushed it over maxWidth — see lineMeasurer.
// For an unshaped font this reduces to exactly the old per-rune-sum
// wrapping (m.word/m.space/m.exact are all measureString, and the verify
// step is skipped since it can never disagree).
func wrapText(text string, m *lineMeasurer, maxWidth float64) []string {
	if text == "" {
		return nil
	}

	var result []string
	paragraphs := splitParagraphs(text)

	for _, para := range paragraphs {
		if para == "" {
			result = append(result, "")
			continue
		}
		words := splitWords(para)
		if len(words) == 0 {
			result = append(result, "")
			continue
		}

		var lineWidth float64
		var lineWords []string

		// finalizeLine commits the accumulated line to result. For a
		// shaped font it re-verifies the exact shaped width and pops
		// words off the end — each one reconsidered for the next line,
		// via rewinding wi — until what remains actually fits.
		var wi int
		finalizeLine := func() {
			kept := lineWords
			pushedBack := 0
			if m.shaper != nil {
				for {
					candidate := strings.Join(kept, " ")
					if m.exact(candidate) <= maxWidth || len(kept) <= 1 {
						break
					}
					kept = kept[:len(kept)-1]
					pushedBack++
				}
			}
			result = append(result, strings.Join(kept, " "))
			wi -= pushedBack
			lineWords, lineWidth = nil, 0
		}

		for wi = 0; wi < len(words) || len(lineWords) > 0; {
			if wi >= len(words) {
				finalizeLine()
				continue
			}
			word := words[wi]
			wordWidth := m.word(word)

			// len(lineWords) == 0, not lineWidth == 0, decides whether a
			// line is pending: a zero-ADVANCE word (ZWSP, an unmapped
			// glyph, a combining mark) must still occupy a slot in
			// lineWords, or it — and any line consisting only of such
			// words — is silently dropped instead of committed by
			// finalizeLine (code review of this fix).
			if len(lineWords) == 0 {
				if wordWidth <= maxWidth {
					lineWords = []string{word}
					lineWidth = wordWidth
					wi++
				} else {
					broken := breakWordMeasured(word, m, maxWidth)
					for i, part := range broken {
						if i < len(broken)-1 {
							result = append(result, part)
						} else {
							lineWords = []string{part}
							lineWidth = m.word(part)
						}
					}
					wi++
				}
			} else {
				spaceWidth := m.space()
				if lineWidth+spaceWidth+wordWidth <= maxWidth {
					lineWords = append(lineWords, word)
					lineWidth += spaceWidth + wordWidth
					wi++
				} else {
					// The line is full; finalize it (word is NOT consumed
					// — wi still points at it, or at an earlier word if
					// backoff pushed one back) and loop around to start a
					// fresh line at the current wi.
					finalizeLine()
				}
			}
		}
	}

	return result
}

// measureString returns the width of a string in points.
func measureString(s string, width widthFn) float64 {
	var w float64
	for _, r := range s {
		w += width(r)
	}
	return w
}

// breakWordMeasured breaks a single word that does not fit within maxWidth
// into parts that each do. Before cutting at an arbitrary rune it breaks at
// a break opportunity inside the word (hyphenBreak: after a hyphen, or at a
// soft hyphen, which then shows as a hyphen at the end of the line; GitHub
// issue #24 point 5). A word without one is cut on rune boundaries as
// before, so multi-byte UTF-8 is never cut mid-sequence.
//
// For a shaped font (m.shaper != nil) each growing candidate piece is
// checked by its real shaped width (m.word) instead of the plain per-rune
// sum — so a forced split still respects kerning/ligatures within the word
// (e.g. two letters that kern wider together than their unshaped advances
// sum to would otherwise both land in one piece that, once shaped, is
// still too wide for maxWidth; see GitHub issue #14). An unshaped font
// sums m.width per rune.
//
// Cost: this is only reached for a single word that alone exceeds
// maxWidth — rare in prose. Each candidate's own length is capped by
// however many runes fit under maxWidth, not by the word's total length,
// so a long unbroken shaped token (e.g. a URL with no spaces) costs one
// bounded-length shaped-width call per rune — O(n) shape calls for an
// n-rune word.
//
// A single glyph whose own width already exceeds maxWidth is still
// emitted alone and overflows when drawn — inherent, not something any
// wrap-level fix can correct.
func breakWordMeasured(word string, m *lineMeasurer, maxWidth float64) []string {
	fits := func(s string) bool { return m.word(s) <= maxWidth }
	var parts []string
	for word != "" {
		n := m.fitPrefix(word, maxWidth)
		if n >= len(word) {
			parts = append(parts, word)
			break
		}
		if head, next, ok := hyphenBreak(word, n, fits); ok {
			parts = append(parts, head)
			word = word[next:]
			continue
		}
		parts = append(parts, word[:n])
		word = word[n:]
	}
	return parts
}

// fitPrefix returns the byte length of the longest prefix of word that fits
// within maxWidth, at least one rune.
func (m *lineMeasurer) fitPrefix(word string, maxWidth float64) int {
	if m.shaper != nil {
		return longestFit(word, maxWidth, m.word)
	}
	n := 0
	var w float64
	for i, r := range word {
		end := i + utf8.RuneLen(r)
		if r == utf8.RuneError {
			end = i + 1
		}
		w += m.width(r)
		if n > 0 && w > maxWidth {
			break
		}
		n = end
	}
	return n
}

// longestFit returns the byte length of the longest prefix of word, at least
// one rune, whose width is at most maxW, for a width that grows with the
// prefix. Measuring every prefix in turn costs the square of the length
// when glyphs have no width and the prefix keeps fitting (GHSA-gc9q-3vx8-
// phx2), so it doubles the prefix while it fits and then bisects; runes are
// decoded only as far as that reaches, so a word cut into many pieces stays
// linear.
func longestFit(word string, maxW float64, width func(string) float64) int {
	var ends []int // ends[k] is the byte end of the prefix of k+1 runes
	pos := 0
	have := func(k int) bool {
		for len(ends) <= k && pos < len(word) {
			_, size := utf8.DecodeRuneInString(word[pos:])
			pos += size
			ends = append(ends, pos)
		}
		return len(ends) > k
	}
	if !have(0) {
		return 0
	}
	fits := func(k int) bool { return width(word[:ends[k]]) <= maxW }
	good, bad := 0, -1 // the prefix of good+1 runes fits, of bad+1 does not
	for step := 1; bad < 0; step *= 2 {
		k := good + step
		if !have(k) {
			k = len(ends) - 1
			if k == good || fits(k) {
				return ends[k]
			}
			bad = k
			break
		}
		if fits(k) {
			good = k
		} else {
			bad = k
		}
	}
	for bad-good > 1 {
		if mid := (good + bad) / 2; fits(mid) {
			good = mid
		} else {
			bad = mid
		}
	}
	return ends[good]
}

// isHyphenBreak reports whether a word may break after r: HYPHEN-MINUS and
// HYPHEN (Unicode line-breaking classes HY and BA).
func isHyphenBreak(r rune) bool {
	return r == '-' || r == '\u2010'
}

// hyphenBreak finds the last break opportunity inside word whose head fits
// within the first n bytes (the part of word that fits on the line): after
// a hyphen (isHyphenBreak) — the hyphen stays at the end of the head — or
// at a soft hyphen (U+00AD), whose head is the text before it plus a
// hyphen-minus, checked with fits since the hyphen adds width. Something
// must stand before and after the break. It returns the head, the byte
// offset where the rest of word starts, and whether there is such a break.
func hyphenBreak(word string, n int, fits func(string) bool) (head string, next int, ok bool) {
	// The last hyphen that leaves something after it always serves; a soft
	// hyphen after it serves if its head fits. Soft hyphens draw nothing, so
	// many of them can lie within n while no head with its hyphen fits:
	// trying them one by one from the last measured a head of the whole
	// length for each (GHSA-gc9q-3vx8-phx2). The heads grow with the offset,
	// so the last one that fits is found by bisection.
	hard := -1      // offset of the hard break after the last usable hyphen
	var softs []int // offsets of the usable soft hyphens after it
	for i, r := range word {
		if i == 0 {
			continue
		}
		if i > n {
			break
		}
		switch {
		case r == '\u00ad':
			if i+utf8.RuneLen('\u00ad') < len(word) {
				softs = append(softs, i)
			}
		case isHyphenBreak(r) && i+utf8.RuneLen(r) <= n:
			if end := i + utf8.RuneLen(r); end < len(word) {
				hard, softs = end, softs[:0]
			}
		}
	}
	good := -1 // the last soft hyphen known to fit
	for lo, hi := 0, len(softs); lo < hi; {
		mid := (lo + hi) / 2
		if fits(word[:softs[mid]] + "-") {
			good, lo = mid, mid+1
		} else {
			hi = mid
		}
	}
	if good >= 0 {
		at := softs[good]
		return word[:at] + "-", at + utf8.RuneLen('\u00ad'), true
	}
	if hard >= 0 {
		return word[:hard], hard, true
	}
	return "", 0, false
}

// escapeStringPDF escapes special characters for a PDF literal string.
func escapeStringPDF(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			b.WriteString("\\(")
		case ')':
			b.WriteString("\\)")
		case '\\':
			b.WriteString("\\\\")
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// fontWidthAndAscent returns a per-glyph width function and the ascent
// factor (ascent / unitsPerEm) for a Font, without any side effects on a
// Page. Used by measureText (which has no Page) and informs the values
// returned by resolveFontForPage.
func fontWidthAndAscent(font Font, size float64) (widthFn, float64, error) {
	switch f := font.(type) {
	case standardFont:
		pdfFontName := "/" + f.name
		widths, _ := standard14Widths(pdfFontName)
		encodeRune := func(r rune) (byte, bool) {
			return encodeRuneForStandardFont(pdfFontName, r)
		}
		width := func(r rune) float64 {
			if isDefaultIgnorable(r) {
				return 0 // drawn as nothing: see dropDefaultIgnorables
			}
			code, ok := encodeRune(r)
			if !ok {
				code = byte('?')
			}
			return widths[code] / 1000.0 * size
		}
		return width, 0.8, nil

	case *embeddedFont:
		width := func(r rune) float64 {
			if isDefaultIgnorable(r) {
				return 0 // drawn as nothing: see dropDefaultIgnorables
			}
			gid := f.ttf.glyphID(r)
			if int(gid) >= len(f.ttf.glyphWidths) {
				return 0
			}
			return float64(f.ttf.glyphWidths[gid]) / float64(f.ttf.unitsPerEm) * size
		}
		ascentVal := float64(f.ttf.ascent) / float64(f.ttf.unitsPerEm)
		return width, ascentVal, nil

	case *Type3Font:
		return f.widthFn(size), 0.8, nil

	case *pageFont:
		return f.widthFn(size), f.ascentFactor(), nil

	default:
		return nil, 0, fmt.Errorf("font: unsupported type %T", font)
	}
}

// measureText returns the number of wrapped lines and the per-line height
// (in points) that AddText would produce for the given text + style +
// maxWidth.
//
// Used by table rendering to compute auto-fit row heights without first
// committing the text to the page.
func measureText(text string, style TextStyle, maxWidth float64) (lines int, lineHeight float64, err error) {
	if text == "" {
		return 0, 0, nil
	}
	font := style.Font
	if font == nil {
		font = FontHelvetica
	}
	fontSize := style.Size
	if fontSize == 0 {
		fontSize = 12
	}
	if err := checkTextStyleValues("measure text", style); err != nil {
		return 0, 0, err
	}
	lineSpacing := style.LineSpacing
	if lineSpacing == 0 {
		lineSpacing = 1.2
	}
	width, _, err := fontWidthAndAscent(font, fontSize)
	if err != nil {
		return 0, 0, err
	}
	m := lineMeasurerForFont(font, fontSize, text, style.RTL, width)
	wrapped := wrapText(text, m, maxWidth)
	return len(wrapped), fontSize * lineSpacing, nil
}

// resolveFontForPage handles page-level font registration and returns the
// callbacks needed by renderTextInBuilder. It is extracted from the
// original AddText monolith so that AddText becomes a thin wrapper.
func (p *Page) resolveFontForPage(font Font, size float64) (resName string, width widthFn, encode encodeFn, ascent, descent float64, err error) {
	switch f := font.(type) {
	case standardFont:
		pdfFontName := "/" + f.name
		widths, _ := standard14Widths(pdfFontName)
		// Symbol and ZapfDingbats use their built-in encodings (widths and
		// byte codes share the same native positions). Everything else uses
		// WinAnsi, which matches the /Encoding we set on the font resource.
		encodeRune := func(r rune) (byte, bool) {
			return encodeRuneForStandardFont(pdfFontName, r)
		}
		width = func(r rune) float64 {
			if isDefaultIgnorable(r) {
				return 0 // drawn as nothing: see dropDefaultIgnorables
			}
			code, ok := encodeRune(r)
			if !ok {
				code = byte('?')
			}
			return widths[code] / 1000.0 * size
		}
		encode = func(s string) string {
			var b strings.Builder
			b.WriteByte('(')
			for _, r := range s {
				if isDefaultIgnorable(r) {
					continue
				}
				code, ok := encodeRune(r)
				if !ok {
					code = byte('?')
				}
				switch code {
				case '(', ')', '\\':
					b.WriteByte('\\')
				}
				b.WriteByte(code)
			}
			b.WriteByte(')')
			return b.String()
		}
		name, e := p.ensureStandardFontResource(pdfFontName)
		if e != nil {
			return "", nil, nil, 0, 0, e
		}
		return name, width, encode, 0.8, 0, nil

	case *embeddedFont:
		width = func(r rune) float64 {
			if isDefaultIgnorable(r) {
				return 0 // drawn as nothing: see dropDefaultIgnorables
			}
			gid := f.ttf.glyphID(r)
			if int(gid) >= len(f.ttf.glyphWidths) {
				return 0
			}
			return float64(f.ttf.glyphWidths[gid]) / float64(f.ttf.unitsPerEm) * size
		}
		encode = func(s string) string {
			var b strings.Builder
			b.WriteByte('<')
			for _, r := range s {
				if isDefaultIgnorable(r) {
					continue
				}
				gid := f.ttf.glyphID(r)
				f.useGlyph(gid)
				fmt.Fprintf(&b, "%04X", gid)
			}
			b.WriteByte('>')
			return b.String()
		}
		name, e := p.ensureEmbeddedFontResource(f)
		if e != nil {
			return "", nil, nil, 0, 0, e
		}
		ascentVal := float64(f.ttf.ascent) / float64(f.ttf.unitsPerEm)
		return name, width, encode, ascentVal, 0, nil

	case *Type3Font:
		name, e := p.ensureType3FontResource(f)
		if e != nil {
			return "", nil, nil, 0, 0, e
		}
		return name, f.widthFn(size), f.encodeString, 0.8, 0, nil

	case *pageFont:
		name, e := p.ensurePageFontResource(f)
		if e != nil {
			return "", nil, nil, 0, 0, e
		}
		return name, f.widthFn(size), f.encode, f.ascentFactor(), 0, nil

	default:
		return "", nil, nil, 0, 0, fmt.Errorf("add text: unsupported font type %T", font)
	}
}

// AddText draws text inside the rectangle using the given style.
// Text is wrapped at white space to fit the rectangle width; a no-break
// space (U+00A0, U+202F, U+2007) never breaks, and CR, LF, CRLF, NEL,
// U+2028 and U+2029 force a new line. A word wider than the rectangle
// breaks after a hyphen (U+002D, U+2010) or at a soft hyphen (U+00AD,
// drawn as a hyphen at the end of the line, and as nothing elsewhere)
// before it is cut at an arbitrary character. Content exceeding the
// rectangle height is clipped.
func (p *Page) AddText(text string, style TextStyle, rect Rectangle) error {
	if text == "" {
		return nil
	}
	// Checked here, not only in appendToContentStream below: font
	// resolution (resolveFontForPage, a few lines down) registers the
	// font into /Resources and, via the embedded-font encode closure's
	// useGlyph call, permanently marks glyphs used in the FONT OBJECT
	// ITSELF (a document-wide resource, affecting /ToUnicode and /W at
	// save time) — both happen before this method ever reaches its own
	// appendToContentStream call, so a frozen-canvas rejection there
	// alone would still leave those traces of rejected content in the
	// saved file (GitHub issue #20 point 2, shadowhunter1470-svg).
	if err := p.checkCanvasNotFrozen(); err != nil {
		return err
	}
	if err := rect.validate(); err != nil {
		return fmt.Errorf("add text: %w", err)
	}
	if err := checkFontSize("add text", style.Size); err != nil {
		return err
	}
	if nonFinite(style.Rotation) {
		return fmt.Errorf("add text: rotation must be finite, got %v", style.Rotation)
	}
	if err := checkTextStyleValues("add text", style); err != nil {
		return err
	}

	fontSize := style.Size
	if fontSize == 0 {
		fontSize = 12
	}

	// Build the page-level font resolver closure.
	resolve := func(f Font, _ pdfDict) (string, widthFn, encodeFn, float64, float64, error) {
		return p.resolveFontForPage(f, fontSize)
	}

	// Set up ExtGState resources for transparency (page-level concern).
	textColor := Color{R: 0, G: 0, B: 0, A: 1}
	if style.Color != nil {
		textColor = *style.Color
	}
	var textGSName, bgGSName string
	if textColor.A < 1 {
		name, err := p.ensureExtGState(textColor.A)
		if err != nil {
			return err
		}
		textGSName = name
	}
	if style.Background != nil && style.Background.A > 0 && style.Background.A < 1 {
		name, err := p.ensureExtGState(style.Background.A)
		if err != nil {
			return err
		}
		bgGSName = name
	}

	// Build content stream operators.
	var buf strings.Builder

	// Save state + optional rotation transform.
	buf.WriteString("\nq\n")

	if style.Rotation != 0 {
		// Translate origin to pivot point (LLX, LLY), then rotate.
		buf.WriteString(fmt.Sprintf("1 0 0 1 %s %s cm\n",
			formatFloat(rect.LLX), formatFloat(rect.LLY)))
		rad := style.Rotation * math.Pi / 180.0
		cos := math.Cos(rad)
		sin := math.Sin(rad)
		buf.WriteString(fmt.Sprintf("%s %s %s %s 0 0 cm\n",
			formatFloat(cos), formatFloat(sin), formatFloat(-sin), formatFloat(cos)))
	}

	// When rotation is active, the cm transform already translates the
	// coordinate origin to (rect.LLX, rect.LLY). renderTextInBuilder must
	// therefore use pivot-relative coordinates starting at (0, 0); otherwise
	// the offset would be applied twice (double-translation bug).
	renderRect := rect
	if style.Rotation != 0 {
		width := rect.URX - rect.LLX
		height := rect.URY - rect.LLY
		renderRect = Rectangle{LLX: 0, LLY: 0, URX: width, URY: height}
	}

	// Render the text body into a sub-builder, then embed it.
	b := newAppearanceBuilder()
	if err := renderTextInBuilder(b, pdfDict{}, text, style, renderRect, resolve, textGSName, bgGSName); err != nil {
		return err
	}
	buf.Write(b.Bytes())

	// Close outer state.
	buf.WriteString("Q\n")

	if style.Behind {
		return p.prependToContentStream([]byte(buf.String()))
	}
	return p.appendToContentStream([]byte(buf.String()))
}

// AddTextWatermark adds a text watermark to selected pages of the document.
// If no page numbers are given, the watermark is applied to all pages.
// Page numbers are 1-based. The watermark covers the full page area (MediaBox).
// The caller controls all styling via TextStyle (rotation, behind, color, etc.).
func (d *Document) AddTextWatermark(text string, style TextStyle, pageNums ...int) error {
	if text == "" {
		return nil
	}
	indices, err := resolvePageIndices(len(d.pages), pageNums)
	if err != nil {
		return fmt.Errorf("add text watermark: %w", err)
	}
	for _, i := range indices {
		page := &Page{doc: d, index: i}
		size, err := page.Size()
		if err != nil {
			return fmt.Errorf("add text watermark: page %d: %w", i+1, err)
		}
		rect := Rectangle{LLX: 0, LLY: 0, URX: size.Width, URY: size.Height}
		if err := page.AddText(text, style, rect); err != nil {
			return fmt.Errorf("add text watermark: page %d: %w", i+1, err)
		}
	}
	return nil
}

// prependToContentStream is defined in content_append.go.

// ensureStandardFontResource registers a Type1 font in the page's /Resources /Font dict.
// If a font with the same /BaseFont already exists, its resource name is returned.
func (p *Page) ensureStandardFontResource(pdfFontName string) (string, error) {
	pageDict := p.pageDict()
	if pageDict == nil {
		return "", fmt.Errorf("add text: page has no dict")
	}

	resources := p.pageResources()
	if resources == nil {
		resources = pdfDict{}
		pageDict["/Resources"] = resources
	}

	fontVal := resolveRef(p.doc.objects, resources["/Font"])
	fontDict, _ := fontVal.(pdfDict)
	if fontDict == nil {
		fontDict = pdfDict{}
		resources["/Font"] = fontDict
	}

	// Check if font with this BaseFont already registered.
	if name, ok := leastName(fontDict, func(val pdfValue) bool {
		return p.doc.isStandardFontResource(val, pdfFontName)
	}); ok {
		return name, nil
	}

	// Create new font object. /Encoding must match how AddText encodes strings
	// (WinAnsi); without it viewers fall back to the font's built-in encoding
	// (StandardEncoding for most), where several WinAnsi bytes — e.g. 0x97 em-dash
	// — are undefined and render as a missing glyph. Symbol and ZapfDingbats
	// keep their built-in encodings — WinAnsi is not applicable there.
	fontObjDict := pdfDict{
		"/Type":     pdfName("/Font"),
		"/Subtype":  pdfName("/Type1"),
		"/BaseFont": pdfName(pdfFontName),
	}
	if pdfFontName != "/Symbol" && pdfFontName != "/ZapfDingbats" {
		fontObjDict["/Encoding"] = pdfName("/WinAnsiEncoding")
	}
	fontID := p.doc.nextID
	p.doc.nextID++
	p.doc.objects[fontID] = &pdfObject{Num: fontID, Value: fontObjDict}

	name := nextFontName(fontDict)
	fontDict[name] = pdfRef{Num: fontID}

	return name, nil
}

// standardFontEncodingMatches reports whether an existing font dictionary
// with the BaseFont pdfFontName takes the codes AddText writes: WinAnsi
// (plain, or as the base of an encoding with no /Differences), or the built-in
// encoding for Symbol and ZapfDingbats. A font of the same name with other
// codes (an OCR producer's custom /Differences) must not be reused: the text
// would show other characters.
func (d *Document) standardFontEncodingMatches(dict pdfDict, pdfFontName string) bool {
	enc := resolveRef(d.objects, dict["/Encoding"])
	if pdfFontName == "/Symbol" || pdfFontName == "/ZapfDingbats" {
		return enc == nil
	}
	switch e := enc.(type) {
	case pdfName:
		return string(e) == "/WinAnsiEncoding"
	case pdfDict:
		base, _ := resolveRef(d.objects, e["/BaseEncoding"]).(pdfName)
		_, diff := e["/Differences"]
		return string(base) == "/WinAnsiEncoding" && !diff
	}
	return false
}

// ensureEmbeddedFontResource registers an already-embedded font (created by LoadFont)
// in the page's /Resources /Font dict and returns the resource name.
func (p *Page) ensureEmbeddedFontResource(ef *embeddedFont) (string, error) {
	if ef.doc != p.doc {
		return "", fmt.Errorf("add text: font was loaded into a different document")
	}
	pageDict := p.pageDict()
	if pageDict == nil {
		return "", fmt.Errorf("add text: page has no dict")
	}
	resources := p.pageResources()
	if resources == nil {
		resources = pdfDict{}
		pageDict["/Resources"] = resources
	}
	fontVal := resolveRef(p.doc.objects, resources["/Font"])
	fontDict, _ := fontVal.(pdfDict)
	if fontDict == nil {
		fontDict = pdfDict{}
		resources["/Font"] = fontDict
	}

	fontID := ef.objectID()
	if name, ok := leastName(fontDict, func(val pdfValue) bool {
		ref, ok := val.(pdfRef)
		return ok && ref.Num == fontID
	}); ok {
		return name, nil
	}
	name := nextFontName(fontDict)
	fontDict[name] = pdfRef{Num: fontID}
	return name, nil
}

// leastName is the least of the names in dict whose value match accepts. A
// resource looked up by what it is may be there under several names, and the
// one a map gives first changed from run to run, and with it the bytes of
// the content drawn.
func leastName(dict pdfDict, match func(pdfValue) bool) (string, bool) {
	least, found := "", false
	for name, val := range dict {
		if (!found || name < least) && match(val) {
			least, found = name, true
		}
	}
	return least, found
}

// isStandardFontResource reports whether val, an entry of a font resource
// dictionary, is the standard font pdfFontName in the encoding text is
// written in.
func (d *Document) isStandardFontResource(val pdfValue, pdfFontName string) bool {
	ref, ok := val.(pdfRef)
	if !ok {
		return false
	}
	obj := d.objects[ref.Num]
	if obj == nil {
		return false
	}
	dict, ok := obj.Value.(pdfDict)
	if !ok {
		return false
	}
	bf, ok := dict["/BaseFont"].(pdfName)
	return ok && string(bf) == pdfFontName && d.standardFontEncodingMatches(dict, pdfFontName)
}

// nextFontName returns the next available font resource name.
func nextFontName(fontDict pdfDict) string {
	for i := 0; ; i++ {
		name := fmt.Sprintf("/F%d", i)
		if _, exists := fontDict[name]; !exists {
			return name
		}
	}
}

// ensureExtGState registers an ExtGState with the given opacity for both
// stroking (/CA) and everything else (/ca).
func (p *Page) ensureExtGState(alpha float64) (string, error) {
	return p.ensureExtGStateAlpha(alpha, alpha)
}

// ensureExtGStateAlpha registers an ExtGState with the opacity stroke for
// stroking (/CA) and fill for everything else (/ca), or returns the name of
// the one the page has.
func (p *Page) ensureExtGStateAlpha(stroke, fill float64) (string, error) {
	pageDict := p.pageDict()
	if pageDict == nil {
		return "", fmt.Errorf("add text: page has no dict")
	}

	resources := p.pageResources()
	if resources == nil {
		resources = pdfDict{}
		pageDict["/Resources"] = resources
	}

	gsVal := resolveRef(p.doc.objects, resources["/ExtGState"])
	gsDict, _ := gsVal.(pdfDict)
	if gsDict == nil {
		gsDict = pdfDict{}
		resources["/ExtGState"] = gsDict
	}

	// Check if an ExtGState with matching /ca AND /CA already exists.
	if name, ok := leastName(gsDict, func(val pdfValue) bool {
		ref, ok := val.(pdfRef)
		if !ok {
			return false
		}
		obj := p.doc.objects[ref.Num]
		if obj == nil {
			return false
		}
		dict, ok := obj.Value.(pdfDict)
		if !ok {
			return false
		}
		ca, err := toFloat(dict["/ca"])
		if err != nil {
			return false
		}
		bigCA, err := toFloat(dict["/CA"])
		return err == nil && ca == fill && bigCA == stroke
	}); ok {
		return name, nil
	}

	gsObjDict := pdfDict{
		"/ca": fill,
		"/CA": stroke,
	}
	gsID := p.doc.nextID
	p.doc.nextID++
	p.doc.objects[gsID] = &pdfObject{Num: gsID, Value: gsObjDict}

	name := nextGSName(gsDict)
	gsDict[name] = pdfRef{Num: gsID}

	return name, nil
}

// nextGSName returns the next available ExtGState resource name.
func nextGSName(gsDict pdfDict) string {
	for i := 0; ; i++ {
		name := fmt.Sprintf("/GS%d", i)
		if _, exists := gsDict[name]; !exists {
			return name
		}
	}
}

// ensurePatternResource registers the gradient as a PDF shading pattern in the page's
// /Resources/Pattern dictionary and returns the resource name (e.g. "/P0").
//
// It mirrors ensureExtGState: allocates indirect object numbers via p.doc.nextID,
// stores objects in p.doc.objects, and inserts pdfRef values into the page resources.
//
// The gradient's /Function is registered as one indirect object; the /Shading dict
// as another; the /Pattern dict as a third. The matrix transforms the shading
// coordinate space into page user space (passed as the PDF /Matrix entry).
//
// Returns "" and an error if the gradient type is unsupported or the page has no dict.
func (p *Page) ensurePatternResource(grad svgGradient, matrix svgMatrix) (string, error) {
	pageDict := p.pageDict()
	if pageDict == nil {
		return "", fmt.Errorf("ensurePatternResource: page has no dict")
	}

	resources := p.pageResources()
	if resources == nil {
		resources = pdfDict{}
		pageDict["/Resources"] = resources
	}

	// Ensure /Pattern subdict exists.
	patVal := resolveRef(p.doc.objects, resources["/Pattern"])
	patDict, _ := patVal.(pdfDict)
	if patDict == nil {
		patDict = pdfDict{}
		resources["/Pattern"] = patDict
	}

	// --- Register the function object as an indirect object. ---
	var stops []svgGradientStop
	switch g := grad.(type) {
	case *svgLinearGradient:
		stops = g.stops
	case *svgRadialGradient:
		stops = g.stops
	default:
		return "", fmt.Errorf("ensurePatternResource: unsupported gradient type %T", grad)
	}

	fnObj := buildShadingFunction(stops)
	fnID := p.doc.nextID
	p.doc.nextID++
	fnObj.Num = fnID
	p.doc.objects[fnID] = fnObj

	// --- Build and register the /Shading indirect object. ---
	// We bake `matrix` (gradientUnits + gradientTransform) directly into the
	// shading's /Coords and omit /Matrix on the parent /Pattern dict — this
	// avoids cross-viewer ambiguity around how /Matrix composes with the CTM
	// for Type 3 shadings. See gradientToShadingObject for the full rationale.
	shadingObj := gradientToShadingObject(grad, pdfRef{Num: fnID}, matrix)
	if shadingObj == nil {
		return "", fmt.Errorf("ensurePatternResource: unsupported gradient type %T", grad)
	}
	shadingID := p.doc.nextID
	p.doc.nextID++
	shadingObj.Num = shadingID
	p.doc.objects[shadingID] = shadingObj

	// --- Build and register the /Pattern (shading pattern, PatternType 2) indirect object. ---
	// /Matrix is identity because gradientUnits + gradientTransform are already
	// baked into the shading's /Coords. We still emit identity explicitly: PDF
	// spec lists /Matrix as optional with identity default, but some viewers
	// behave differently when it's omitted, and "[1 0 0 1 0 0]" is unambiguous.
	patternDict := pdfDict{
		"/Type":        pdfName("/Pattern"),
		"/PatternType": 2,
		"/Shading":     pdfRef{Num: shadingID},
		"/Matrix":      pdfArray{1.0, 0.0, 0.0, 1.0, 0.0, 0.0},
	}
	patternID := p.doc.nextID
	p.doc.nextID++
	p.doc.objects[patternID] = &pdfObject{Num: patternID, Value: patternDict}

	// --- Insert into /Resources/Pattern. ---
	name := nextPatternName(patDict)
	patDict[name] = pdfRef{Num: patternID}

	return name, nil
}

// nextPatternName returns the next available Pattern resource name (/P0, /P1, …).
func nextPatternName(patDict pdfDict) string {
	for i := 0; ; i++ {
		name := fmt.Sprintf("/P%d", i)
		if _, exists := patDict[name]; !exists {
			return name
		}
	}
}

// resolveFontForXObject is the fontResolver variant for XObject /AP
// contexts. Registers the font in the supplied resources dict
// (resources["/Font"][resName] = pdfRef{...}) instead of the page's
// /Resources. Returns the local resource name, width/encode callbacks,
// and ascent/descent metrics — same shape as resolveFontForPage.
func resolveFontForXObject(font Font, size float64, doc *Document, resources pdfDict) (resName string, width widthFn, encode encodeFn, ascent, descent float64, err error) {
	// Ensure /Font subdict exists in the supplied resources.
	fontDict, _ := resources["/Font"].(pdfDict)
	if fontDict == nil {
		fontDict = pdfDict{}
		resources["/Font"] = fontDict
	}

	switch f := font.(type) {
	case standardFont:
		pdfFontName := "/" + f.name
		widths, _ := standard14Widths(pdfFontName)
		encodeRune := func(r rune) (byte, bool) {
			return encodeRuneForStandardFont(pdfFontName, r)
		}
		width = func(r rune) float64 {
			if isDefaultIgnorable(r) {
				return 0 // drawn as nothing: see dropDefaultIgnorables
			}
			code, ok := encodeRune(r)
			if !ok {
				code = byte('?')
			}
			return widths[code] / 1000.0 * size
		}
		encode = func(s string) string {
			var b strings.Builder
			b.WriteByte('(')
			for _, r := range s {
				if isDefaultIgnorable(r) {
					continue
				}
				code, ok := encodeRune(r)
				if !ok {
					code = byte('?')
				}
				switch code {
				case '(', ')', '\\':
					b.WriteByte('\\')
				}
				b.WriteByte(code)
			}
			b.WriteByte(')')
			return b.String()
		}

		// Check if this BaseFont is already registered in the XObject resources.
		if name, ok := leastName(fontDict, func(val pdfValue) bool {
			return doc.isStandardFontResource(val, pdfFontName)
		}); ok {
			return name, width, encode, 0.8, 0, nil
		}

		// Create new font object in doc.objects.
		fontObjDict := pdfDict{
			"/Type":     pdfName("/Font"),
			"/Subtype":  pdfName("/Type1"),
			"/BaseFont": pdfName(pdfFontName),
		}
		if pdfFontName != "/Symbol" && pdfFontName != "/ZapfDingbats" {
			fontObjDict["/Encoding"] = pdfName("/WinAnsiEncoding")
		}
		fontID := doc.nextID
		doc.nextID++
		doc.objects[fontID] = &pdfObject{Num: fontID, Value: fontObjDict}

		name := nextFontName(fontDict)
		fontDict[name] = pdfRef{Num: fontID}
		return name, width, encode, 0.8, 0, nil

	case *embeddedFont:
		if f.doc != doc {
			return "", nil, nil, 0, 0, fmt.Errorf("resolve font: font was loaded into a different document")
		}
		width = func(r rune) float64 {
			if isDefaultIgnorable(r) {
				return 0 // drawn as nothing: see dropDefaultIgnorables
			}
			gid := f.ttf.glyphID(r)
			if int(gid) >= len(f.ttf.glyphWidths) {
				return 0
			}
			return float64(f.ttf.glyphWidths[gid]) / float64(f.ttf.unitsPerEm) * size
		}
		encode = func(s string) string {
			var b strings.Builder
			b.WriteByte('<')
			for _, r := range s {
				if isDefaultIgnorable(r) {
					continue
				}
				gid := f.ttf.glyphID(r)
				f.useGlyph(gid)
				fmt.Fprintf(&b, "%04X", gid)
			}
			b.WriteByte('>')
			return b.String()
		}

		// Check if already registered in XObject resources.
		fontID := f.objectID()
		if name, ok := leastName(fontDict, func(val pdfValue) bool {
			ref, ok := val.(pdfRef)
			return ok && ref.Num == fontID
		}); ok {
			ascentVal := float64(f.ttf.ascent) / float64(f.ttf.unitsPerEm)
			return name, width, encode, ascentVal, 0, nil
		}
		name := nextFontName(fontDict)
		fontDict[name] = pdfRef{Num: fontID}
		ascentVal := float64(f.ttf.ascent) / float64(f.ttf.unitsPerEm)
		return name, width, encode, ascentVal, 0, nil

	case *Type3Font:
		if f.doc != doc {
			return "", nil, nil, 0, 0, fmt.Errorf("resolve font: type3 font belongs to a different document")
		}
		id, e := f.ensureBuilt()
		if e != nil {
			return "", nil, nil, 0, 0, e
		}
		name := fmt.Sprintf("/T3F%d", id)
		fontDict[name] = pdfRef{Num: id}
		return name, f.widthFn(size), f.encodeString, 0.8, 0, nil

	default:
		return "", nil, nil, 0, 0, fmt.Errorf("resolve font: unsupported font type %T", font)
	}
}
