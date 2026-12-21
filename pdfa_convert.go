// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// nsPDFAID is the PDF/A identification XMP namespace (ISO 19005, AIIM).
const nsPDFAID = "http://www.aiim.org/pdfa/ns/id/"

// ConvertToPDFA adjusts the document toward a PDF/A "b"-level conformance
// profile and returns a validation report describing any violations that
// remain. It applies the structural and metadata fixes the library can make
// safely in place:
//
//   - removes encryption;
//   - removes the actions PDF/A forbids (JavaScript, Launch, Sound, Movie,
//     ResetForm, named actions other than page navigation, ...) and every
//     additional-actions dictionary, wherever attached;
//   - removes file attachments for PDF/A-1 (including a page-pinned
//     FileAttachmentAnnotation, not just the document-level EmbeddedFiles tree);
//   - rasterizes any page painting transparently for PDF/A-1 (FlattenTransparency;
//     PDF/A-1 forbids it outright, PDF/A-2 and -3 permit it and are left alone).
//     Their text stays as an invisible layer, and so do their thumbnail,
//     /PieceInfo, /Metadata and /SeparationInfo; the report's RasterizedPages
//     names them;
//   - removes the actions of form-field widgets, which PDF/A forbids, so a submit
//     button stops working;
//   - sets annotation flags (Print on, Hidden/NoView off) and leaves each
//     appearance dictionary with only its normal appearance;
//   - turns off image interpolation;
//   - drops XMP properties in undeclared namespaces, makes /Info and XMP agree,
//     and writes a correct /CIDSet (PDF/A-1) or removes it (later parts);
//   - embeds non-embedded simple fonts (Standard-14 and other single-byte
//     Type1/TrueType) using the bundled metric-compatible substitutes;
//   - adds an sRGB ICC OutputIntent (so device colours are colour-managed);
//   - writes an XMP packet carrying the pdfaid identifier (synced from /Info).
//
// Symbol and ZapfDingbats have no Latin substitute and remain a reported
// violation; composite (Type0/CJK) and Type3 fonts are not auto-fixed. DeviceCMYK
// content is not converted and is reported (COLOR_INTENT_MISMATCH), since the
// only profile available is sRGB and recolouring loses the CMYK values; call
// ConvertDeviceCMYKToRGB first to accept that. The returned report lists any
// remaining issues; when
// Conformant is true the document satisfies the checks in ValidatePDFA. Mirrors
// the intent of Aspose.PDF for .NET's Document.Convert(PdfFormat).
//
// The changes are applied to the in-memory document; call Save/WriteTo to write
// the converted file. An error return (from the transparency-flattening step,
// the only one that can fail) can leave the document partway converted —
// pages already rasterized before the failing one keep their new raster
// content, like ApplyRedactions' documented best-effort/partial-state-on-error
// behavior; re-running FlattenTransparency or ConvertToPDFA is safe (already
// vector-content pages that raise no error stay untouched, and an already
// rasterized page is a no-op the second time, per FlattenTransparency's own
// idempotence guarantee).
func (d *Document) ConvertToPDFA(format PDFAFormat) (*PDFAValidationReport, error) {
	defer d.holdDecoded().release()
	// Pending text edits are drawn first: this rewrites page content.
	if err := d.ApplyTextChanges(); err != nil {
		return nil, err
	}
	if len(d.pages) == 0 {
		return nil, fmt.Errorf("ConvertToPDFA: document has no pages")
	}
	// PDF/A-1 is built on PDF 1.4, which has no object streams: clear a
	// CompressObjects set earlier as a convenience. The actual enforcement
	// lives in the writer (buildDocumentPDF, via isPDFA1), which checks the
	// document's XMP at write time — so the guard also holds if Optimize runs
	// again after this call, or for a document opened from an existing
	// PDF/A-1 file that never went through ConvertToPDFA at all.
	if format.part() == 1 {
		d.compressObjects = false
	}
	var rasterized []int
	d.RemoveEncryption()
	d.stripPDFAActions(format)
	d.fixInheritedResources() // before anything reads a form with its own resources
	if format.part() == 1 {
		d.removePDFAEmbeddedFiles()
		// PDF/A-1 forbids transparency outright (ISO 19005-1); flatten it away
		// before the font pass below, which embeds what the text layers still use.
		var err error
		if rasterized, err = d.flattenTransparencyPages(); err != nil {
			return nil, fmt.Errorf("ConvertToPDFA: flatten transparency: %w", err)
		}
	}
	if format.part() == 3 || format.part() == 4 {
		d.associatePDFAEmbeddedFiles()
	}
	d.fixPDFAAnnotations()
	d.dropAppearancesWithoutN()
	d.generatePDFAAppearances()
	d.removeWidgetActions()
	if format.part() > 1 {
		d.generateIconAppearances()
	}
	d.normalizePDFAAppearances()
	d.clearNeedAppearances()
	d.clearImageInterpolation()
	d.removeObjectMetadata()
	d.removeTransferFunctions()
	if format.part() == 1 || format.part() == 4 {
		d.decodeLZWStreams()
	}
	d.fixSharedConformance(format.part() == 4)
	if format.part() > 1 {
		d.fixDeviceNColorants() // PDF/A-1 asks for no /Colorants entries
	}
	d.signaturesRewritten = d.hasSignature()
	d.fixFontDicts(format.part())
	d.embedStandardFonts()
	d.embedCompositeFonts()
	if format.part() == 1 {
		d.embedPredefinedCMaps()
		d.fixTrueTypeEncodings()
	}
	d.fixCIDSets(format.part())
	d.addSRGBOutputIntent()
	if format.part() == 4 {
		d.fixPDFA4()
	}
	if err := d.setPDFAMetadata(format); err != nil {
		return nil, err
	}
	// The report is of the file a save writes now, not of the one opened.
	d.sourceObjects = 0
	rep := d.ValidatePDFA(format)
	rep.RasterizedPages = rasterized
	return rep, nil
}

// embedStandardFonts replaces every non-embedded simple font (Standard-14 or any
// other single-byte Type1/TrueType) with an embedded TrueType built from the
// bundled metric-compatible substitute (Arimo↔Helvetica, Tinos↔Times,
// Cousine↔Courier, …) so the document carries its own glyph programs. The
// existing character codes and encoding are preserved, so content streams are
// untouched. Symbol and ZapfDingbats have no Latin substitute and are left as a
// reported violation; composite (Type0) and Type3 fonts are out of scope.
func (d *Document) embedStandardFonts() {
	used := d.pdfaUsedFonts()
	usedCodes := map[int]map[uint32]bool{}
	for _, gf := range d.glyphFontsInUse() {
		usedCodes[gf.num] = gf.seen
		maps.Copy(gf.seen, gf.seenTr3)
	}
	// In the order of the object numbers: each font embedded takes the next
	// numbers for its descriptor and program, and in the order a map gives
	// the fonts the file written differed from run to run.
	for _, num := range sortedObjectIDs(d.objects) {
		obj := d.objects[num]
		dict, ok := obj.Value.(pdfDict)
		if !ok || dictGetName(dict, "/Type") != "/Font" {
			continue
		}
		switch dictGetName(dict, "/Subtype") {
		case "/Type1", "/TrueType", "/MMType1":
		default:
			continue
		}
		if fontDescriptorHasFile(d.objects, dict) {
			continue // already embedded
		}
		if !used[obj.Num] {
			// Nothing draws with it, so PDF/A does not ask for it to be
			// embedded and a font program would only add weight.
			continue
		}
		fi := resolveFont(d.objects, dict)
		f := fallbackFontFor(fi)
		// A Latin substitute carries a real /Encoding (WinAnsi/Differences)
		// and must be Nonsymbolic; symbolFaceFor's Symbol/ZapfDingbats face
		// has no /Encoding and keeps the Symbolic flag — see
		// buildFontDescriptor and buildEmbeddedSimpleFont (GitHub issue #12).
		nonsymbolic := f != nil
		if f == nil {
			f = symbolFaceFor(fi)
		}
		if f == nil {
			continue // no substitute and no installed face to embed
		}
		obj.Value = d.buildEmbeddedSimpleFont(dict, fi, f, nonsymbolic, usedCodes[obj.Num])
	}
}

// symbolFaceFor finds a face to embed for a font the bundled metric-compatible
// clones do not cover — Symbol and ZapfDingbats, whose glyphs no Latin
// substitute carries. A face registered through AddFontFile/AddFontFolder wins;
// otherwise an installed one of the same name is used, as Acrobat does. The
// font's own embedding permissions are respected, so a face its vendor marks
// as non-embeddable is left alone and the document keeps the violation.
func symbolFaceFor(fi fontInfo) *ttfFont {
	f := fontRepo.find(fi)
	if f == nil {
		f = fontRepo.findSystemExact(fi)
	}
	if f == nil {
		f = fontRepo.findSystemFamily(normalizeFontName(fi.name))
	}
	if f == nil || !f.embeddingAllowed() {
		return nil
	}
	return f
}

// buildEmbeddedSimpleFont constructs an embedded simple TrueType font dict that
// substitutes f for the non-embedded font orig, preserving its character codes
// and per-code widths. Text is laid out by /Widths, so a width the document gives
// a code it draws is kept and the program's advance is set to match
// (fitAdvances), which PDF/A requires them to do: the substitute need not have
// the metrics of the font it stands for. nonsymbolic flags the descriptor
// Nonsymbolic instead of Symbolic and governs whether /Encoding is written at
// all (ISO 32000-1 §9.6.6.2 requires exactly one of: Nonsymbolic + /Encoding,
// or Symbolic + no /Encoding) — true for a Latin substitute (fallbackFontFor),
// which keeps orig's original code→glyph mapping or defaults to
// /WinAnsiEncoding; false for Symbol/ZapfDingbats (symbolFaceFor), which omits
// /Encoding entirely. An earlier version of this fix (GitHub issue #12) wrote
// /Encoding unconditionally, which still left the Symbol/ZapfDingbats branch
// violating the same rule the fix was meant to close — caught in review.
func (d *Document) buildEmbeddedSimpleFont(orig pdfDict, fi fontInfo, f *ttfFont, nonsymbolic bool, usedCodes map[uint32]bool) pdfDict {
	if nonsymbolic {
		f = fitAdvances(f, d.documentAdvances(orig, fi, f, usedCodes))
	}
	scale := func(w uint16) int {
		return int(float64(w)*1000.0/float64(f.unitsPerEm) + 0.5)
	}
	widths := make(pdfArray, 256)
	for c := 0; c < 256; c++ {
		w := 0
		if gid := substituteGlyphFor(f, fi, c); int(gid) < len(f.glyphWidths) {
			w = scale(f.glyphWidths[gid])
		}
		widths[c] = w
	}
	fontFileID := d.addObject(buildFontFile2Stream(f))
	descID := d.addObject(buildFontDescriptor(f, "/FontFile2", fontFileID, !nonsymbolic))

	out := pdfDict{
		"/Type":           pdfName("/Font"),
		"/Subtype":        pdfName("/TrueType"),
		"/BaseFont":       pdfName("/" + f.postScriptName),
		"/FirstChar":      0,
		"/LastChar":       255,
		"/Widths":         widths,
		"/FontDescriptor": pdfRef{Num: descID},
	}
	// The text has to keep extracting: /ToUnicode may be all that says what the
	// codes mean. A symbol font has no /Encoding to go by once embedded, so what
	// its standard encoding says goes into one.
	if tu, ok := orig["/ToUnicode"]; ok {
		out["/ToUnicode"] = tu
	} else if !nonsymbolic {
		if st := simpleToUnicode(fi); st != nil {
			out["/ToUnicode"] = pdfRef{Num: d.addObject(st)}
		}
	}
	if nonsymbolic {
		if name, ok := resolveRef(d.objects, orig["/Encoding"]).(pdfName); ok {
			out["/Encoding"] = name // keep the original code→glyph mapping
		} else if enc, ok := resolveRefToDict(d.objects, orig["/Encoding"]); ok {
			if _, hasBase := enc["/BaseEncoding"]; hasBase {
				out["/Encoding"] = enc
			} else {
				out["/Encoding"] = fullDifferencesEncoding(resolvedEntries(d.objects, enc), fi)
			}
		} else {
			// No /Encoding means the font's own, StandardEncoding for these: 0xAE
			// is "fi" there and "registered" in WinAnsi. The codes it draws keep
			// their characters.
			out["/Encoding"] = pdfName("/WinAnsiEncoding")
			drawn := fi
			for c := range drawn.encoding {
				if !usedCodes[uint32(c)] {
					drawn.encoding[c] = 0
				}
			}
			if enc := fullDifferencesEncoding(pdfDict{}, drawn); enc["/Differences"] != nil {
				out["/Encoding"] = enc
			}
		}
	}
	// nonsymbolic == false (Symbol/ZapfDingbats, symbolFaceFor): ISO
	// 32000-1 §9.6.6.2 requires a Symbolic simple font to have NO
	// /Encoding -- codes already reach glyphs through f's own built-in
	// cmap via substituteGlyphFor, which reads fi.encoding (derived from
	// orig during resolveFont) and never consults this dict's /Encoding
	// key, so omitting it here changes nothing about which glyph is
	// drawn. Review of GitHub issue #12's fix caught that this branch
	// still wrote /Encoding unconditionally, which combined with the
	// Symbolic flag reproduced the exact violation this fix exists for.
	return out
}

// substituteGlyphFor maps one character code of the original font onto a glyph
// of the substitute. A text face is reached through Unicode; a symbol face has
// no Unicode cmap at all — the installed Symbol and Dingbats fonts carry a
// (3,0) "symbol" cmap keyed by the raw code in the 0xF000 page — so the code
// itself is looked up when the character does not resolve.
func substituteGlyphFor(f *ttfFont, fi fontInfo, code int) uint16 {
	if r := fi.encoding[code]; r != 0 {
		if gid := f.glyphID(r); gid != 0 {
			return gid
		}
	}
	if gid, ok := f.codeToGlyph[uint16(0xF000|code)]; ok {
		return gid
	}
	if gid, ok := f.codeToGlyph[uint16(code)]; ok {
		return gid
	}
	return 0
}

// stripPDFAActions removes every action PDF/A forbids, wherever it is attached.
func (d *Document) stripPDFAActions(format PDFAFormat) {
	if names, ok := resolveRefToDict(d.objects, d.catalog["/Names"]); ok && format.part() != 4 {
		d.takeOut(names, "/JavaScript")
	}
	d.removeForbiddenActions(format)
	// Drop now-orphaned action objects so a re-scan sees no forbidden actions.
	for num, obj := range d.objects {
		dict, ok := obj.Value.(pdfDict)
		if !ok || !isPDFAForbiddenAction(dict, format) {
			continue
		}
		if dictGetName(dict, "/Type") == "/Page" {
			// A page carrying an action's keys is still the page.
			d.takeOut(dict, "/S", "/JS")
			continue
		}
		d.unlink(obj.Value)
		delete(d.objects, num)
	}
}

// removePDFAEmbeddedFiles drops the /Names/EmbeddedFiles name tree, the
// catalog /AF array, and every page-pinned FileAttachmentAnnotation's /FS
// (PDF/A-1 prohibits file attachments outright, wherever they're reachable
// from — pdf-go-tdx5: a filespec reached only through a page annotation used
// to survive this, undetected by pdfaCheckEmbeddedFiles too). All three are
// needed: /AF keeps its file specifications — and through them the embedded
// file streams — reachable, so dropping only the name tree would leave the
// attachment in the saved file, merely harder to find; same for a page
// annotation's /FS. Any other object may have an /AF of its own (a page, an
// image, a structure element), and a multimedia annotation or an action may
// name a file too: the first goes, and a file specification left anywhere
// loses the files it holds (/EF, and /RF with files related to them), which
// PDF/A-1 does not allow it to have.
func (d *Document) removePDFAEmbeddedFiles() {
	if names, ok := resolveRefToDict(d.objects, d.catalog["/Names"]); ok {
		d.takeOut(names, "/EmbeddedFiles")
	}
	for _, fa := range d.pdfaFileAttachmentAnnotations() {
		d.takeOut(fa.dict, "/FS")
	}
	d.pdfaWalkDicts(func(dict pdfDict) {
		d.takeOut(dict, "/AF")
		if _, ok := dict["/EF"]; ok {
			d.takeOut(dict, "/EF", "/RF")
		}
	})

	// A file may hold such objects with nothing referring to them, left by
	// another program's edits: they are dropped too, which a save does only
	// for what a call has taken out.
	reachable := d.reachableIDs(false)
	for num, obj := range d.objects {
		if reachable[num] {
			continue
		}
		var dict pdfDict
		switch v := obj.Value.(type) {
		case pdfDict:
			dict = v
		case *pdfStream:
			dict = v.Dict
		}
		switch dictGetName(dict, "/Type") {
		case "/Filespec", "/EmbeddedFile":
			delete(d.objects, num)
		}
	}
}

// associatePDFAEmbeddedFiles gives every attachment the association PDF/A-3
// requires: an existing /AFRelationship is kept, a missing one becomes
// Unspecified, and each file is listed in the catalog /AF with a /ModDate in
// its parameters. Covers both the document-level EmbeddedFiles name tree and
// every page-pinned FileAttachmentAnnotation (pdf-go-tdx5).
func (d *Document) associatePDFAEmbeddedFiles() {
	for _, f := range d.EmbeddedFiles().All() {
		f.SetAFRelationship(f.AFRelationship())
		if st := f.stream(); st != nil {
			params, _ := st.Dict["/Params"].(pdfDict)
			if params == nil {
				params = pdfDict{}
				st.Dict["/Params"] = params
			}
			if _, ok := params["/ModDate"]; !ok {
				params["/ModDate"] = pdfDateString(time.Now())
			}
		}
	}
	for _, fa := range d.pdfaFileAttachmentAnnotations() {
		fa.SetAFRelationship(fa.AFRelationship())
		if stream := fa.resolveEmbeddedFile(); stream != nil {
			params, _ := stream.Dict["/Params"].(pdfDict)
			if params == nil {
				params = pdfDict{}
				stream.Dict["/Params"] = params
			}
			if _, ok := params["/ModDate"]; !ok {
				params["/ModDate"] = pdfDateString(time.Now())
			}
		}
	}
	// A file specification neither of those reaches counts all the same. One nothing
	// refers to, such as what a removed Launch action leaves, is simply gone.
	d.dropUnreachable(d.filespecObjects())
	for _, id := range d.filespecObjects() {
		fs := d.objects[id].Value.(pdfDict)
		if _, has := fs["/AFRelationship"]; !has {
			fs["/AFRelationship"] = AFUnspecified.pdfName()
		}
		d.addAssociatedFile(pdfRef{Num: id})
	}
	for _, s := range d.embeddedFileStreams() {
		if validEmbeddedFileMIME(s) {
			continue
		}
		// Versions of this library wrote the type escaped twice; read as it was meant.
		s.Dict["/Subtype"] = pdfName("/" + unescapePDFName(strings.TrimPrefix(dictGetName(s.Dict, "/Subtype"), "/")))
		if !validEmbeddedFileMIME(s) {
			// What ISO 19005-3 §6.8 says to use when the type is not known.
			s.Dict["/Subtype"] = pdfName("/application/octet-stream")
		}
	}
}

// filespecObjects returns the objects that are file specifications, in order. veraPDF
// holds each to the PDF/A-3 rules, embedding a file or not.
func (d *Document) filespecObjects() []int {
	var out []int
	for _, id := range slices.Sorted(maps.Keys(d.objects)) {
		if fs, ok := d.objects[id].Value.(pdfDict); ok && (fs["/EF"] != nil || dictGetName(fs, "/Type") == "/Filespec") {
			out = append(out, id)
		}
	}
	return out
}

// embeddedFileStreams returns the streams of every file specification, in order.
func (d *Document) embeddedFileStreams() []*pdfStream {
	var out []*pdfStream
	seen := map[*pdfStream]bool{}
	d.pdfaWalkDicts(func(dict pdfDict) {
		ef, ok := resolveRefToDict(d.objects, dict["/EF"])
		if !ok {
			return
		}
		for _, key := range slices.Sorted(maps.Keys(ef)) {
			if s, ok := resolveRef(d.objects, ef[key]).(*pdfStream); ok && !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	})
	return out
}

var reMIMEType = regexp.MustCompile(`^/[-\w+.]+/[-\w+.]+$`)

// validEmbeddedFileMIME reports an embedded file stream naming its MIME type.
func validEmbeddedFileMIME(s *pdfStream) bool {
	return reMIMEType.MatchString(dictGetName(s.Dict, "/Subtype"))
}

// fixPDFAAnnotations sets the Print flag and clears Hidden/NoView on every
// non-Popup annotation.
func (d *Document) fixPDFAAnnotations() {
	const (
		flagHidden = 1 << 1
		flagPrint  = 1 << 2
		flagNoView = 1 << 5
	)
	for _, page := range d.pages {
		pd, ok := page.Value.(pdfDict)
		if !ok {
			continue
		}
		annots, ok := resolveRefToArray(d.objects, pd["/Annots"])
		if !ok {
			continue
		}
		for _, a := range annots {
			ad, ok := resolveRefToDict(d.objects, a)
			if !ok || dictGetName(ad, "/Subtype") == "/Popup" {
				continue
			}
			flags := toInt(resolveRef(d.objects, ad["/F"]))
			ad["/F"] = (flags | flagPrint) &^ (flagHidden | flagNoView)
		}
	}
}

// generatePDFAAppearances draws the normal appearance (/AP/N) of every
// annotation that lacks one. PDF/A requires each visible annotation but a Link
// to carry its own appearance, because a conforming reader is not allowed to
// synthesize one — a checkbox with no /AP would simply disappear in an
// archival viewer. Form-field widgets are drawn by the AcroForm appearance
// generators, and the drawing and markup annotations regenerate their own.
// Icon annotations (/Text sticky notes, /FileAttachment) draw no appearance of
// their own — viewers supply the icon — and stay a reported violation, as do
// subtypes this library does not draw.
func (d *Document) generatePDFAAppearances() {
	var form *Form
	for _, page := range d.Pages() {
		for _, a := range page.Annotations().All() {
			base := a.annotationBaseRef()
			if base == nil || base.dict == nil {
				continue
			}
			switch dictGetName(base.dict, "/Subtype") {
			case "/Link", "/Popup":
				continue
			case "/Widget":
				if _, ok := resolveRefToDict(d.objects, base.dict["/AP"]); ok {
					continue
				}
				if form == nil {
					form = d.Form()
				}
				regenerateWidgetAppearance(form, base.dict)
				continue
			}
			if _, ok := resolveRefToDict(d.objects, base.dict["/AP"]); ok {
				continue
			}
			if r, ok := a.(interface{ RegenerateAppearance() }); ok {
				r.RegenerateAppearance()
			}
		}
	}
}

// clearNeedAppearances turns off the AcroForm flag that asks a viewer to build
// field appearances itself. PDF/A forbids it: an archival file has to carry
// the appearances it is meant to show, which generatePDFAAppearances has just
// made sure of.
func (d *Document) clearNeedAppearances() {
	acro, ok := resolveRefToDict(d.objects, d.catalog["/AcroForm"])
	if !ok {
		return
	}
	delete(acro, "/NeedAppearances")
}

// addSRGBOutputIntent adds an sRGB ICC OutputIntent to the catalog (idempotent).
func (d *Document) addSRGBOutputIntent() {
	if d.hasOutputIntent() {
		return
	}
	icc := srgbICCProfile()
	iccStream := &pdfStream{Dict: pdfDict{"/N": 3}, Data: icc, Decoded: true}
	iccID := d.nextID
	d.nextID++
	d.objects[iccID] = &pdfObject{Num: iccID, Value: iccStream}

	oi := pdfDict{
		"/Type":                      pdfName("/OutputIntent"),
		"/S":                         pdfName("/GTS_PDFA1"),
		"/OutputConditionIdentifier": encodeFormString("sRGB IEC61966-2.1"),
		"/Info":                      encodeFormString("sRGB IEC61966-2.1"),
		"/DestOutputProfile":         pdfRef{Num: iccID},
	}
	oiID := d.nextID
	d.nextID++
	d.objects[oiID] = &pdfObject{Num: oiID, Value: oi}

	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/OutputIntents"] = pdfArray{pdfRef{Num: oiID}}
}

// setPDFAMetadata writes an XMP packet carrying the pdfaid identifier for the
// requested level, preserving existing XMP/Info-derived fields.
func (d *Document) setPDFAMetadata(format PDFAFormat) error {
	var extensions []string
	if raw, err := d.XMPRaw(); err == nil && len(raw) > 0 {
		extensions, _ = xmpExtensionBlocks(string(raw))
	}
	meta, _ := d.XMP()
	d.reconcileInfoAndXMP(&meta)
	if format.part() == 4 {
		d.moveInfoToXMP(&meta)
	}
	// Replace the pdfaid properties, and drop anything else in the PDF/A
	// namespaces: extension schemas travel as whole blocks (below), never as
	// loose properties.
	var custom []XMPProperty
	for _, p := range meta.Custom {
		if p.Prefix != "pdfaid" && !strings.HasPrefix(p.Namespace, nsPDFAPrefix) {
			custom = append(custom, p)
		}
	}
	custom = append(custom, XMPProperty{Namespace: nsPDFAID, Prefix: "pdfaid", Name: "part", Value: fmt.Sprintf("%d", format.part())})
	if c := format.conformance(); c != "" {
		custom = append(custom, XMPProperty{Namespace: nsPDFAID, Prefix: "pdfaid", Name: "conformance", Value: c})
	}
	if format.part() == 4 {
		// PDF/A-4 no longer asks that a schema declare every property, so nothing goes.
		custom = append(custom, XMPProperty{Namespace: nsPDFAID, Prefix: "pdfaid", Name: "rev", Value: "2020"})
	} else {
		custom, _ = splitDeclaredXMP(custom, extensions)
	}
	meta.Custom = preferExtensionSchemaPrefixes(custom, extensions)
	if err := d.SetXMP(meta); err != nil {
		return err
	}
	if len(extensions) == 0 {
		return nil
	}
	raw, err := d.XMPRaw()
	if err != nil {
		return err
	}
	return d.SetXMPRaw([]byte(insertXMPDescriptions(string(raw), extensions)))
}

// srgbICCProfile builds a minimal but valid ICC v2.1 RGB display profile for the
// sRGB colour space (D50-adapted primaries, gamma ~2.2 tone curves). Used as the
// DestOutputProfile of the PDF/A OutputIntent so no external file is required.
func srgbICCProfile() []byte {
	fix := func(f float64) uint32 { return uint32(int32(f*65536 + 0.5)) }
	be32 := func(b *bytes.Buffer, v uint32) {
		b.Write([]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
	}
	xyz := func(x, y, z float64) []byte {
		var b bytes.Buffer
		b.WriteString("XYZ ")
		be32(&b, 0)
		be32(&b, fix(x))
		be32(&b, fix(y))
		be32(&b, fix(z))
		return b.Bytes()
	}
	curv := func() []byte {
		var b bytes.Buffer
		b.WriteString("curv")
		be32(&b, 0)
		be32(&b, 1)                 // one entry → a single u8Fixed8 gamma
		b.Write([]byte{0x02, 0x33}) // 2.2
		return b.Bytes()
	}
	desc := func(s string) []byte {
		var b bytes.Buffer
		b.WriteString("desc")
		be32(&b, 0)
		ascii := s + "\x00"
		be32(&b, uint32(len(ascii)))
		b.WriteString(ascii)
		be32(&b, 0)           // unicode language
		be32(&b, 0)           // unicode count
		b.Write([]byte{0, 0}) // macintosh script code
		b.WriteByte(0)        // macintosh count
		b.Write(make([]byte, 67))
		return b.Bytes()
	}
	text := func(s string) []byte {
		var b bytes.Buffer
		b.WriteString("text")
		be32(&b, 0)
		b.WriteString(s + "\x00")
		return b.Bytes()
	}

	curvData := curv()
	tags := []struct {
		sig  string
		data []byte
	}{
		{"desc", desc("sRGB IEC61966-2.1")},
		{"wtpt", xyz(0.9642, 1.0, 0.8249)},
		{"rXYZ", xyz(0.43607, 0.22249, 0.01392)},
		{"gXYZ", xyz(0.38515, 0.71687, 0.09708)},
		{"bXYZ", xyz(0.14307, 0.06061, 0.71410)},
		{"rTRC", curvData},
		{"gTRC", curvData},
		{"bTRC", curvData},
		{"cprt", text("Public Domain")},
	}

	n := len(tags)
	dataStart := 128 + 4 + 12*n
	offsets := map[string]uint32{}
	var dataBuf bytes.Buffer
	blockOffset := func(data []byte) (uint32, uint32) {
		key := string(data)
		if off, ok := offsets[key]; ok {
			return off, uint32(len(data))
		}
		off := uint32(dataStart + dataBuf.Len())
		offsets[key] = off
		dataBuf.Write(data)
		for dataBuf.Len()%4 != 0 {
			dataBuf.WriteByte(0)
		}
		return off, uint32(len(data))
	}

	var table bytes.Buffer
	be32(&table, uint32(n))
	for _, t := range tags {
		off, sz := blockOffset(t.data)
		table.WriteString(t.sig)
		be32(&table, off)
		be32(&table, sz)
	}

	totalSize := uint32(dataStart + dataBuf.Len())

	var h bytes.Buffer
	be32(&h, totalSize)   // profile size
	be32(&h, 0)           // preferred CMM
	be32(&h, 0x02100000)  // version 2.1.0
	h.WriteString("mntr") // device class: display
	h.WriteString("RGB ") // data colour space
	h.WriteString("XYZ ") // PCS
	h.Write(make([]byte, 12))
	h.WriteString("acsp") // file signature
	be32(&h, 0)           // platform
	be32(&h, 0)           // flags
	be32(&h, 0)           // device manufacturer
	be32(&h, 0)           // device model
	be32(&h, 0)
	be32(&h, 0) // device attributes (8 bytes)
	be32(&h, 0) // rendering intent: perceptual
	be32(&h, fix(0.9642))
	be32(&h, fix(1.0))
	be32(&h, fix(0.8249)) // PCS illuminant (D50)
	be32(&h, 0)           // profile creator
	h.Write(make([]byte, 44))

	var out bytes.Buffer
	out.Write(h.Bytes())
	out.Write(table.Bytes())
	out.Write(dataBuf.Bytes())
	return out.Bytes()
}

// decodeLZWStreams decodes the LZW streams left encoded, so that they are
// written with Flate: PDF/A-1 and PDF/A-4 forbid LZWDecode. A stream decodes
// on open only up to maxEagerDecode; a larger one stays as stored until
// something needs it (GHSA-rfwg-hxcj-7pp5).
func (d *Document) decodeLZWStreams() {
	for _, obj := range d.objects {
		s, ok := obj.Value.(*pdfStream)
		if !ok || s.Decoded || !pdfaFilterHas(s.Dict["/Filter"], "/LZWDecode") {
			continue
		}
		if decoded, err := decodeStream(s.Dict, s.Data); err == nil {
			s.Data, s.Decoded = decoded, true
		}
	}
}
