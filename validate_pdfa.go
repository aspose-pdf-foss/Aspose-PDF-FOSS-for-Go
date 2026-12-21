// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"regexp"
	"strings"
)

// PDFAFormat identifies a PDF/A conformance level. The "b" (basic) levels cover
// visual reproducibility; the "a" (accessible) levels add the PDF/A "a"
// requirement of a Tagged PDF logical structure tree (author one with
// (*Document).TaggedContent). Mirrors the PDF/A members of Aspose.PDF for .NET's
// PdfFormat enum.
type PDFAFormat int

const (
	PDFA1B PDFAFormat = iota // PDF/A-1b (ISO 19005-1, PDF 1.4)
	PDFA2B                   // PDF/A-2b (ISO 19005-2, PDF 1.7)
	PDFA3B                   // PDF/A-3b (ISO 19005-3, PDF 1.7; allows embedded files)
	PDFA1A                   // PDF/A-1a (ISO 19005-1, accessible/tagged)
	PDFA2A                   // PDF/A-2a (ISO 19005-2, accessible/tagged)
	PDFA3A                   // PDF/A-3a (ISO 19005-3, accessible/tagged)
	PDFA2U                   // PDF/A-2u (ISO 19005-2; 2b, and all text maps to Unicode)
	PDFA3U                   // PDF/A-3u (ISO 19005-3; 3b, and all text maps to Unicode)
	PDFA4                    // PDF/A-4 (ISO 19005-4, PDF 2.0)
	PDFA4E                   // PDF/A-4e (ISO 19005-4; allows 3D and RichMedia annotations)
	PDFA4F                   // PDF/A-4f (ISO 19005-4; embeds at least one file, of any kind)
)

// String returns the human-readable conformance name, e.g. "PDF/A-1B" or "PDF/A-4".
func (f PDFAFormat) String() string {
	return fmt.Sprintf("PDF/A-%d%s", f.part(), f.conformance())
}

// part returns the PDF/A part number (1 to 4) the format belongs to.
func (f PDFAFormat) part() int {
	switch f {
	case PDFA1B, PDFA1A:
		return 1
	case PDFA2B, PDFA2A, PDFA2U:
		return 2
	case PDFA3B, PDFA3A, PDFA3U:
		return 3
	case PDFA4, PDFA4E, PDFA4F:
		return 4
	default:
		return 0
	}
}

// conformance returns the conformance-level letter ("A", "U" or "B"; "E", "F" or
// nothing for part 4, where plain PDF/A-4 has no level).
func (f PDFAFormat) conformance() string {
	switch f {
	case PDFA1A, PDFA2A, PDFA3A:
		return "A"
	case PDFA2U, PDFA3U:
		return "U"
	case PDFA4:
		return ""
	case PDFA4E:
		return "E"
	case PDFA4F:
		return "F"
	default:
		return "B"
	}
}

// PDFAIssue describes a single PDF/A conformance violation.
type PDFAIssue struct {
	Rule    string // short stable code, e.g. "FONT_NOT_EMBEDDED"
	Message string
}

// PDFAValidationReport is returned by (*Document).ValidatePDFA.
type PDFAValidationReport struct {
	Format PDFAFormat
	// Conformant is true when no violations were found for the requested level.
	Conformant bool
	Issues     []PDFAIssue
	// RasterizedPages lists, on the report ConvertToPDFA returns, the 1-based pages
	// that had to become images because PDF/A-1 forbids their transparency. They
	// look the same and their text can still be searched and copied, through an
	// invisible layer, but it no longer zooms sharply as vector drawing does.
	RasterizedPages []int
}

func (r *PDFAValidationReport) add(rule, msg string) {
	r.Conformant = false
	r.Issues = append(r.Issues, PDFAIssue{Rule: rule, Message: msg})
}

// ValidatePDFA checks the document against a PDF/A "b"-level conformance profile
// and returns a report of violations. It is a diagnostic: it changes nothing a
// save writes or a call reads; use ConvertToPDFA to produce a conformant file.
// What earlier calls removed (a deleted page, cleared metadata) is dropped first,
// as a save drops it, so that the report is of the file the document saves to.
// Validations may run at once, also with ValidatePDFUA; alongside other calls
// only when nothing has been removed since the document was opened, saved or
// validated.
//
// Checks performed (ISO 19005-1/2/3, basic level): an XMP metadata packet with a
// matching pdfaid:part/conformance; every font embedded (no Standard-14
// reliance); no encryption; no JavaScript or Launch actions; an ICC OutputIntent
// when device colours are used; no transparency for PDF/A-1; annotation flags
// (Print set, Hidden/NoView clear) and appearance streams; an uncompressed
// /Metadata stream; no LZWDecode (PDF/A-1); no embedded files for PDF/A-1; and what
// the embedded font programs say about the glyphs drawn (pdfa_glyphs.go); and for
// PDF/A-4 what ISO 19005-4 asks of /Info, actions and attachments (pdfa4.go). These
// do not cover every rule of the standards: veraPDF has the last word.
//
// A stream is decoded within limits (1 GiB for a stream, and for a call 1 GiB
// and 2,048 bytes for each byte of the file). What is past them is not read, and
// the report then has a STREAM_NOT_DECODED issue: the document is not called
// conformant on the strength of content nobody looked at.
//
// Scope: the "a" (tagged/accessible) levels are not validated. This mirrors the
// intent of Aspose.PDF for .NET's Document.Validate(PdfFormat) but returns a
// structured report instead of writing an XML log.
func (d *Document) ValidatePDFA(format PDFAFormat) *PDFAValidationReport {
	defer d.holdDecoded().release()
	r := &PDFAValidationReport{Format: format, Conformant: true}
	// The checks read every object, and the file will not have what calls
	// have taken out of the document.
	d.dropUnlinked()
	d.pdfaCheckXMP(format, r)
	d.pdfaCheckEncryption(r)
	d.pdfaCheckFonts(r)
	d.pdfaCheckActions(format, r)
	d.pdfaCheckColor(r)
	d.pdfaCheckTransparency(format, r)
	d.pdfaCheckAnnotations(format, r)
	d.pdfaCheckMetadata(r)
	d.pdfaCheckFilters(format, r)
	d.pdfaCheckEmbeddedFiles(format, r)
	d.pdfaCheckAssociatedFiles(format, r)
	d.pdfaCheckTagged(format, r)
	d.pdfaCheckConformity(format, r)
	if msg := d.contentNotRead(); msg != "" {
		r.add("STREAM_NOT_DECODED", msg)
	}
	return r
}

// contentNotRead says, for a report, what the running call did not read for
// a decoding limit: the streams the call's allowance or the size a stream may
// decode to left encoded, and the pages whose content together is past that
// size. Nothing was checked in them, so the report cannot call the document
// conformant. Called last, and in a conversion after its passes, it counts
// what they were refused as well: the fonts a pass did not see were not
// embedded. Empty when everything was read.
func (d *Document) contentNotRead() string {
	n := d.decodes().unread()
	if n == 0 {
		return ""
	}
	what := "streams or pages were"
	if n == 1 {
		what = "stream or page was"
	}
	return fmt.Sprintf("%d %s not decoded, being past the decoding limits; what is drawn there was not checked", n, what)
}

var (
	rePDFAPartAttr = regexp.MustCompile(`pdfaid:part\s*=\s*["'](\d+)["']`)
	rePDFAPartElem = regexp.MustCompile(`<pdfaid:part\s*>\s*(\d+)`)
	rePDFAConfAttr = regexp.MustCompile(`pdfaid:conformance\s*=\s*["']([A-Za-z])["']`)
	rePDFAConfElem = regexp.MustCompile(`<pdfaid:conformance\s*>\s*([A-Za-z])`)
	rePDFARevAttr  = regexp.MustCompile(`pdfaid:rev\s*=\s*["'](\d+)["']`)
	rePDFARevElem  = regexp.MustCompile(`<pdfaid:rev\s*>\s*(\d+)`)
)

// xmpPDFAPart returns the pdfaid:part value found in an XMP packet (as
// either an attribute or an element), or "" when absent. Shared by
// pdfaCheckXMP and isPDFA1.
func xmpPDFAPart(s string) string {
	return firstSubmatch(s, rePDFAPartAttr, rePDFAPartElem)
}

// isPDFA1 reports whether the document's current XMP packet identifies it as
// PDF/A-1 (pdfaid:part "1"), regardless of the "a"/"b" conformance letter.
// PDF/A-1 is built on PDF 1.4, which has neither object streams nor
// cross-reference streams — buildDocumentPDF consults this before taking the
// object-stream branch so the restriction holds no matter how
// Optimize/ConvertToPDFA were called or in what order, and also for a
// document opened from an existing PDF/A-1 file (whose XMP already carries
// the identifier without any ConvertToPDFA call at all).
func (d *Document) isPDFA1() bool {
	return d.claimedPDFAPart() == "1"
}

// claimedPDFAPart returns the pdfaid:part the document's XMP states, or "".
func (d *Document) claimedPDFAPart() string {
	raw, err := d.XMPRaw()
	if err != nil || len(raw) == 0 {
		return ""
	}
	return xmpPDFAPart(string(raw))
}

func (d *Document) pdfaCheckXMP(format PDFAFormat, r *PDFAValidationReport) {
	raw, err := d.XMPRaw()
	if err != nil || len(raw) == 0 {
		r.add("XMP_MISSING", "no XMP metadata packet (/Catalog/Metadata); PDF/A requires one carrying the pdfaid identifier")
		return
	}
	if !xmpWellFormed(raw) {
		r.add("XMP_MALFORMED", "the XMP metadata packet is not well-formed XML; PDF/A requires a parsable XMP packet")
	}
	s := string(raw)
	part := xmpPDFAPart(s)
	conf := firstSubmatch(s, rePDFAConfAttr, rePDFAConfElem)
	if part == "" || (conf == "" && format.conformance() != "") {
		r.add("XMP_PDFAID_MISSING", "XMP packet lacks the pdfaid:part/pdfaid:conformance identifier required by PDF/A")
		return
	}
	if want := fmt.Sprintf("%d", format.part()); part != want {
		r.add("XMP_PART_MISMATCH", fmt.Sprintf("XMP pdfaid:part is %q but %s requires %q", part, format, want))
	}
	if want := format.conformance(); !strings.EqualFold(conf, want) {
		r.add("XMP_CONFORMANCE_MISMATCH", fmt.Sprintf("XMP pdfaid:conformance is %q but %s requires %q", conf, format, want))
	}
	if rev := firstSubmatch(s, rePDFARevAttr, rePDFARevElem); format.part() == 4 && rev != "2020" {
		r.add("XMP_REV_MISMATCH", fmt.Sprintf("XMP pdfaid:rev is %q but PDF/A-4 requires \"2020\"", rev))
	}
}

// pdfaCheckTagged enforces the additional Tagged-PDF requirements of the
// accessible ("a") conformance levels.
func (d *Document) pdfaCheckTagged(format PDFAFormat, r *PDFAValidationReport) {
	if format.conformance() != "A" {
		return
	}
	marked := false
	if mi, ok := resolveRefToDict(d.objects, d.catalog["/MarkInfo"]); ok {
		if b, ok := resolveRef(d.objects, mi["/Marked"]).(bool); ok && b {
			marked = true
		}
	}
	if !marked {
		r.add("NOT_TAGGED", fmt.Sprintf("%s requires a Tagged PDF (/MarkInfo /Marked true)", format))
	}
	if _, ok := resolveRefToDict(d.objects, d.catalog["/StructTreeRoot"]); !ok {
		r.add("NO_STRUCT_TREE", fmt.Sprintf("%s requires a logical structure tree (/StructTreeRoot)", format))
	}
	if pdfStringValue(resolveRef(d.objects, d.catalog["/Lang"])) == "" {
		r.add("NO_LANG", fmt.Sprintf("%s requires a default natural language (/Catalog/Lang)", format))
	}
}

func firstSubmatch(s string, res ...*regexp.Regexp) string {
	for _, re := range res {
		if m := re.FindStringSubmatch(s); m != nil {
			return m[1]
		}
	}
	return ""
}

func (d *Document) pdfaCheckEncryption(r *PDFAValidationReport) {
	if d.preserved != nil || d.encrypt != nil {
		r.add("ENCRYPTED", "document is encrypted; PDF/A prohibits encryption")
	}
}

func (d *Document) pdfaCheckFonts(r *PDFAValidationReport) {
	used := d.pdfaUsedFonts()
	for _, num := range sortedObjectIDs(d.objects) { // in one order every run
		obj := d.objects[num]
		dict, ok := obj.Value.(pdfDict)
		if !ok || !used[obj.Num] { // a font nothing renders with is not asked about
			continue
		}
		switch dictGetName(dict, "/Subtype") {
		case "/CIDFontType0", "/CIDFontType2":
			continue // checked via the parent Type0 font
		}
		if !pdfaFontEmbedded(d.objects, dict) {
			name := fontBaseName(d.objects, dict)
			if name == "" {
				name = fmt.Sprintf("object %d", obj.Num)
			}
			r.add("FONT_NOT_EMBEDDED", fmt.Sprintf("font %s is not embedded; PDF/A requires all fonts to be embedded", name))
		}
	}
}

// pdfaUsedFonts returns the object numbers of the fonts that a content stream
// actually selects with Tf. PDF/A requires embedding for the fonts used to
// render text (ISO 19005-1 §6.3.4), not for every face a resource dictionary
// happens to name: an Acrobat form keeps ZapfDingbats in /AcroForm/DR whether
// or not anything draws with it, and flagging that reports a violation no
// conforming validator raises.
func (d *Document) pdfaUsedFonts() map[int]bool {
	used := map[int]bool{}
	scan := func(data []byte, res pdfDict) {
		if len(data) == 0 || res == nil {
			return
		}
		fonts, ok := resolveRefToDict(d.objects, res["/Font"])
		if !ok {
			return
		}
		ops, err := parseContentStream(data)
		if err != nil {
			return
		}
		for _, op := range ops {
			if op.Operator != "Tf" || len(op.Operands) == 0 {
				continue
			}
			name, ok := op.Operands[0].(pdfName)
			if !ok {
				continue
			}
			if ref, ok := fonts[string(name)].(pdfRef); ok && d.objects[ref.Num] != nil {
				used[ref.Num] = true
			}
		}
	}

	d.forEachContentStream(scan)
	return used
}

func pdfaFontEmbedded(objects map[int]*pdfObject, fontDict pdfDict) bool {
	switch dictGetName(fontDict, "/Subtype") {
	case "/Type3":
		return true // glyphs are content streams in /CharProcs
	case "/Type0":
		descs, ok := resolveRefToArray(objects, fontDict["/DescendantFonts"])
		if !ok || len(descs) == 0 {
			return false
		}
		cid, ok := resolveRefToDict(objects, descs[0])
		if !ok {
			return false
		}
		return fontDescriptorHasFile(objects, cid)
	default:
		return fontDescriptorHasFile(objects, fontDict)
	}
}

func fontDescriptorHasFile(objects map[int]*pdfObject, fontDict pdfDict) bool {
	fd, ok := resolveRefToDict(objects, fontDict["/FontDescriptor"])
	if !ok {
		return false
	}
	for _, k := range []string{"/FontFile", "/FontFile2", "/FontFile3"} {
		if _, ok := fd[k]; ok {
			return true
		}
	}
	return false
}

func (d *Document) pdfaCheckActions(format PDFAFormat, r *PDFAValidationReport) {
	hasJS, hasLaunch := false, false
	flag := func(s string) {
		switch s {
		case "/JavaScript":
			hasJS = true
		case "/Launch":
			hasLaunch = true
		}
	}
	if names, ok := resolveRefToDict(d.objects, d.catalog["/Names"]); ok {
		if _, ok := names["/JavaScript"]; ok {
			hasJS = true
		}
	}
	if dict, ok := resolveRefToDict(d.objects, d.catalog["/OpenAction"]); ok {
		flag(dictGetName(dict, "/S"))
	}
	for _, obj := range d.objects {
		if dict, ok := obj.Value.(pdfDict); ok {
			flag(dictGetName(dict, "/S"))
		}
	}
	if hasJS && format.part() != 4 { // PDF/A-4 allows it
		r.add("JAVASCRIPT", "document contains JavaScript; PDF/A prohibits JavaScript actions")
	}
	if hasLaunch {
		r.add("LAUNCH_ACTION", "document contains a Launch action; PDF/A prohibits launching external applications")
	}
}

func (d *Document) pdfaCheckColor(r *PDFAValidationReport) {
	if d.hasOutputIntent() {
		return
	}
	if op, page := d.firstDeviceColorUse(); op != "" {
		r.add("COLOR_NO_OUTPUT_INTENT", fmt.Sprintf("page %d uses a device colour (operator %q) but the document has no ICC OutputIntent; PDF/A requires a matching output intent", page, op))
	}
}

// hasOutputIntent reports whether the catalog declares an OutputIntent with a
// destination ICC profile.
func (d *Document) hasOutputIntent() bool {
	arr, ok := resolveRefToArray(d.objects, d.catalog["/OutputIntents"])
	if !ok {
		return false
	}
	for _, e := range arr {
		if oi, ok := resolveRefToDict(d.objects, e); ok {
			if _, ok := oi["/DestOutputProfile"]; ok {
				return true
			}
		}
	}
	return false
}

// firstDeviceColorUse scans page content streams for a device-colour-setting
// operator and returns the operator and 1-based page number, or "" if none.
func (d *Document) firstDeviceColorUse() (string, int) {
	deviceOps := map[string]bool{"rg": true, "RG": true, "g": true, "G": true, "k": true, "K": true}
	for i, page := range d.pages {
		dict, ok := page.Value.(pdfDict)
		if !ok {
			continue
		}
		for _, data := range d.pageContentStreams(dict) {
			ops, err := parseContentStream(data)
			if err != nil {
				continue
			}
			for _, op := range ops {
				if deviceOps[op.Operator] {
					return op.Operator, i + 1
				}
			}
		}
	}
	return "", 0
}

// pageContentStreams returns the decoded content-stream bytes for a page.
func (d *Document) pageContentStreams(pageDict pdfDict) [][]byte {
	var out [][]byte
	add := func(v pdfValue) {
		if s, ok := resolveRef(d.objects, v).(*pdfStream); ok {
			out = append(out, pdfaStreamBytes(s))
		}
	}
	switch c := pageDict["/Contents"].(type) {
	case pdfArray:
		for _, e := range c {
			add(e)
		}
	default:
		if arr, ok := resolveRefToArray(d.objects, pageDict["/Contents"]); ok {
			for _, e := range arr {
				add(e)
			}
		} else {
			add(pageDict["/Contents"])
		}
	}
	return out
}

func pdfaStreamBytes(s *pdfStream) []byte {
	return decodedStreamData(s)
}

func (d *Document) pdfaCheckTransparency(format PDFAFormat, r *PDFAValidationReport) {
	if format.part() != 1 {
		return // PDF/A-2 and -3 allow transparency
	}
	for _, obj := range d.objects {
		if pdfaValueHasTransparency(d.objects, obj.Value) {
			r.add("TRANSPARENCY", "document uses transparency (group, blend mode, soft mask or constant alpha); PDF/A-1 prohibits transparency")
			return
		}
	}
}

// pdfaValueHasTransparency looks through an object's direct contents as well: a
// producer can write an ExtGState straight into a page's /Resources.
func pdfaValueHasTransparency(objects map[int]*pdfObject, v pdfValue) bool {
	switch x := v.(type) {
	case pdfDict:
		if pdfaDictHasTransparency(objects, x) {
			return true
		}
		for _, e := range x {
			if pdfaValueHasTransparency(objects, e) {
				return true
			}
		}
	case pdfArray:
		for _, e := range x {
			if pdfaValueHasTransparency(objects, e) {
				return true
			}
		}
	case *pdfStream:
		return pdfaValueHasTransparency(objects, x.Dict)
	}
	return false
}

func pdfaDictHasTransparency(objects map[int]*pdfObject, dict pdfDict) bool {
	// Transparency group (page or Form XObject).
	return dictHasTransparencyGroup(objects, dict) || dictPaintsTransparently(objects, dict)
}

func dictHasTransparencyGroup(objects map[int]*pdfObject, dict pdfDict) bool {
	grp, ok := resolveRefToDict(objects, dict["/Group"])
	return ok && dictGetName(grp, "/S") == "/Transparency"
}

// dictPaintsTransparently reports what changes how content paints. A group alone
// does not: the content of a page group with nothing translucent in it composites
// exactly as it would without one, and many producers write one on every page.
func dictPaintsTransparently(objects map[int]*pdfObject, dict pdfDict) bool {
	// Soft mask — an image /SMask stream or an ExtGState /SMask other than /None.
	if sm, ok := dict["/SMask"]; ok {
		if pdfaResolveName(objects, sm) != "/None" {
			return true
		}
	}
	// Non-normal blend mode (ExtGState /BM).
	if bm, ok := dict["/BM"]; ok && pdfaBlendNonNormal(bm) {
		return true
	}
	// Constant alpha below 1 (ExtGState /ca, /CA).
	for _, k := range []string{"/ca", "/CA"} {
		if v, ok := dict[k]; ok {
			if f, err := toFloat(v); err == nil && f < 1.0 {
				return true
			}
		}
	}
	return false
}

// pdfaResolveName returns the name of v (resolving an indirect reference), or ""
// if v is not a name.
func pdfaResolveName(objects map[int]*pdfObject, v pdfValue) string {
	if n, ok := resolveRef(objects, v).(pdfName); ok {
		return string(n)
	}
	return ""
}

// pdfaBlendNonNormal reports whether a /BM value (a name or an array of names)
// selects any blend mode other than Normal/Compatible.
func pdfaBlendNonNormal(v pdfValue) bool {
	check := func(n pdfName) bool {
		s := string(n)
		return s != "" && s != "/Normal" && s != "/Compatible"
	}
	switch t := v.(type) {
	case pdfName:
		return check(t)
	case pdfArray:
		for _, e := range t {
			if n, ok := e.(pdfName); ok && check(n) {
				return true
			}
		}
	}
	return false
}

func (d *Document) pdfaCheckAnnotations(format PDFAFormat, r *PDFAValidationReport) {
	const (
		flagHidden = 1 << 1 // bit 2
		flagPrint  = 1 << 2 // bit 3
		flagNoView = 1 << 5 // bit 6
	)
	reported := map[string]bool{}
	for i, page := range d.pages {
		dict, ok := page.Value.(pdfDict)
		if !ok {
			continue
		}
		annots, ok := resolveRefToArray(d.objects, dict["/Annots"])
		if !ok {
			continue
		}
		for _, a := range annots {
			ad, ok := resolveRefToDict(d.objects, a)
			if !ok {
				continue
			}
			sub := dictGetName(ad, "/Subtype")
			if sub == "/Popup" {
				continue
			}
			flags := toInt(resolveRef(d.objects, ad["/F"]))
			if flags&flagPrint == 0 && !reported["print"] {
				r.add("ANNOTATION_FLAGS", fmt.Sprintf("page %d has an annotation without the Print flag set; PDF/A requires annotations to be printable", i+1))
				reported["print"] = true
			}
			if flags&(flagHidden|flagNoView) != 0 && !reported["hidden"] {
				r.add("ANNOTATION_FLAGS", fmt.Sprintf("page %d has a Hidden or NoView annotation; PDF/A prohibits them", i+1))
				reported["hidden"] = true
			}
			// PDF/A-1 asks an appearance of a form field only; later parts of every
			// annotation but a link and one with no area (ISO 19005-2 §6.3.3).
			needAP := sub == "/Widget"
			if format.part() > 1 && sub != "/Link" && sub != "/Projection" {
				rect, ok := pdfaAnnotRect(d.objects, ad)
				needAP = !ok || rect.URX > rect.LLX || rect.URY > rect.LLY
			}
			if needAP {
				if ap, ok := resolveRefToDict(d.objects, ad["/AP"]); !ok || !d.hasNormalAppearance(ap) {
					if !reported["ap"] {
						r.add("ANNOTATION_NO_AP", fmt.Sprintf("page %d has a %s annotation without a normal appearance (/AP/N); PDF/A requires one", i+1, strings.TrimPrefix(sub, "/")))
						reported["ap"] = true
					}
				}
			}
		}
	}
}

func (d *Document) pdfaCheckMetadata(r *PDFAValidationReport) {
	s, ok := resolveRefToStream(d.objects, d.catalog["/Metadata"])
	if !ok {
		return // absence is reported by the XMP check
	}
	if _, ok := s.Dict["/Filter"]; ok {
		r.add("METADATA_COMPRESSED", "the /Metadata stream is filtered; PDF/A requires the XMP packet to be stored uncompressed")
	}
}

func (d *Document) pdfaCheckFilters(format PDFAFormat, r *PDFAValidationReport) {
	if format.part() == 2 || format.part() == 3 {
		return // LZWDecode is permitted in PDF/A-2 and -3
	}
	for _, obj := range d.objects {
		s, ok := obj.Value.(*pdfStream)
		if !ok {
			continue
		}
		// A decoded stream is written with Flate whatever it came with.
		if !s.Decoded && pdfaFilterHas(s.Dict["/Filter"], "/LZWDecode") {
			r.add("LZW_FILTER", fmt.Sprintf("document uses LZWDecode; PDF/A-%d prohibits the LZW filter", format.part()))
			return
		}
	}
}

func pdfaFilterHas(v pdfValue, name string) bool {
	switch f := v.(type) {
	case pdfName:
		return string(f) == name
	case pdfArray:
		for _, e := range f {
			if n, ok := e.(pdfName); ok && string(n) == name {
				return true
			}
		}
	}
	return false
}

func (d *Document) pdfaCheckEmbeddedFiles(format PDFAFormat, r *PDFAValidationReport) {
	if format.part() != 1 {
		return // PDF/A-2 allows PDF/A attachments; PDF/A-3 allows any
	}
	if names, ok := resolveRefToDict(d.objects, d.catalog["/Names"]); ok {
		if _, ok := names["/EmbeddedFiles"]; ok {
			r.add("EMBEDDED_FILES", "document has embedded files; PDF/A-1 prohibits file attachments (use PDF/A-3 for attachments)")
			return
		}
	}
	// An attachment also reaches the file through the catalog /AF array
	// alone, without a name-tree entry (an associated file).
	if len(d.resolveArray(d.catalog["/AF"])) > 0 {
		r.add("EMBEDDED_FILES", "catalog /AF lists associated files; PDF/A-1 prohibits file attachments (use PDF/A-3 for attachments)")
		return
	}
	// A page-pinned FileAttachmentAnnotation reaches its file through the
	// page's own /Annots, never through the catalog at all (pdf-go-tdx5).
	if len(d.pdfaFileAttachmentAnnotations()) > 0 {
		r.add("EMBEDDED_FILES", "a page has a file-attachment annotation; PDF/A-1 prohibits file attachments (use PDF/A-3 for attachments)")
	}
}

// pdfaCheckAssociatedFiles enforces ISO 19005-3 §6.8: every embedded file
// states its relationship to the document and is listed in the catalog /AF —
// both the document-level EmbeddedFiles name tree and every page-pinned
// FileAttachmentAnnotation (pdf-go-tdx5: the latter was invisible to this
// rule before, since it only walked the name tree).
func (d *Document) pdfaCheckAssociatedFiles(format PDFAFormat, r *PDFAValidationReport) {
	if format.part() != 3 {
		return
	}
	for _, f := range d.EmbeddedFiles().All() {
		if !f.hasAFRelationship() || !d.isAssociatedFile(f.ref) {
			r.add("EMBEDDED_FILE_NOT_ASSOCIATED", fmt.Sprintf(
				"embedded file %q has no /AFRelationship or is not listed in the catalog /AF; PDF/A-3 requires both", f.Name()))
		}
	}
	for _, fa := range d.pdfaFileAttachmentAnnotations() {
		ref, fs := fa.resolveFilespecRef()
		if _, hasRel := fs["/AFRelationship"].(pdfName); !hasRel || !d.isAssociatedFile(ref) {
			r.add("EMBEDDED_FILE_NOT_ASSOCIATED", fmt.Sprintf(
				"file-attachment annotation %q has no /AFRelationship or is not listed in the catalog /AF; PDF/A-3 requires both", fa.FileName()))
		}
	}
	// A file specification neither of those reaches counts all the same.
	for _, id := range d.filespecObjects() {
		fs := d.objects[id].Value.(pdfDict)
		if _, hasRel := fs["/AFRelationship"].(pdfName); !hasRel || !d.isAssociatedFile(pdfRef{Num: id}) {
			r.add("EMBEDDED_FILE_NOT_ASSOCIATED", fmt.Sprintf(
				"file specification object %d has no /AFRelationship or is not listed in the catalog /AF; PDF/A-3 requires both", id))
		}
	}
	for _, s := range d.embeddedFileStreams() {
		if !validEmbeddedFileMIME(s) {
			r.add("EMBEDDED_FILE_NO_MIME", fmt.Sprintf("an embedded file's /Subtype is %q, not a MIME type; PDF/A-3 requires one, application/octet-stream if not known", dictGetName(s.Dict, "/Subtype")))
		}
	}
}

// pdfaFileAttachmentAnnotations returns every FileAttachmentAnnotation across
// all pages that has an embedded file (an annotation with no attachment yet
// has no filespec to associate).
func (d *Document) pdfaFileAttachmentAnnotations() []*FileAttachmentAnnotation {
	var out []*FileAttachmentAnnotation
	for _, p := range d.Pages() {
		for _, a := range p.Annotations().All() {
			if fa, ok := a.(*FileAttachmentAnnotation); ok && fa.HasFile() {
				out = append(out, fa)
			}
		}
	}
	return out
}

// valuePaintsTransparently looks through a value's direct contents as well.
func valuePaintsTransparently(objects map[int]*pdfObject, v pdfValue) bool {
	switch x := v.(type) {
	case pdfDict:
		if dictPaintsTransparently(objects, x) {
			return true
		}
		for _, e := range x {
			if valuePaintsTransparently(objects, e) {
				return true
			}
		}
	case pdfArray:
		for _, e := range x {
			if valuePaintsTransparently(objects, e) {
				return true
			}
		}
	case *pdfStream:
		return valuePaintsTransparently(objects, x.Dict)
	}
	return false
}
