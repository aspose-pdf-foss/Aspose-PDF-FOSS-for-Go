// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
)

// ValidationIssue describes a single problem found in a PDF file.
type ValidationIssue struct {
	Code    string // e.g. "INVALID_HEADER", "XREF_ERROR", "OBJECT_ERROR", "PAGE_TREE_ERROR", "ENCRYPTED"
	Message string
}

// ValidationReport is returned by Validate and summarises the structural integrity of a PDF.
type ValidationReport struct {
	// Valid is true when no issues were found.
	Valid  bool
	Issues []ValidationIssue
}

func (r *ValidationReport) add(code, msg string) {
	r.Valid = false
	r.Issues = append(r.Issues, ValidationIssue{Code: code, Message: msg})
}

// Validate checks a PDF file for structural integrity.
// It verifies the file header, cross-reference table, all indirect objects,
// and the page tree. Encrypted documents are flagged with an ENCRYPTED issue
// but are not treated as invalid.
//
// Scope: this is a structural-integrity check (is the file parseable and
// internally consistent), NOT a standards-conformance check. It does not
// validate PDF/A or PDF/UA. This differs from Aspose.PDF for .NET's
// Document.Validate, which checks PDF/A and PDF/UA compliance and writes an
// XML report; the corresponding capability here is intentionally narrower.
//
// A non-nil error is returned only for I/O failures (file not found, etc.).
// PDF-level problems are reported inside ValidationReport.Issues.
//
// Example:
//
//	report, err := asposepdf.Validate("document.pdf")
//	if err != nil {
//	    log.Fatal(err)
//	}
//	if !report.Valid {
//	    for _, issue := range report.Issues {
//	        fmt.Println(issue.Code, issue.Message)
//	    }
//	}
func Validate(inputPath string) (*ValidationReport, error) {
	data, err := readFile(inputPath)
	if err != nil {
		return nil, err
	}

	report := &ValidationReport{Valid: true}

	// 1. Check PDF header.
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		report.add("INVALID_HEADER", "file does not begin with %PDF-")
	}

	// 2. Parse xref and trailer (structural check).
	doc, err := openDocumentFromBytes(data)
	if err != nil {
		report.add("XREF_ERROR", err.Error())
		// Cannot proceed further without a valid document structure.
		return report, nil
	}

	// 3. Detect encryption.
	if _, ok := doc.trailer["/Encrypt"]; ok {
		report.add("ENCRYPTED", "document is password-protected")
	}

	// 4. Verify every non-free object in the xref is readable.
	for objNum, entry := range doc.xref.entries {
		if entry.Free {
			continue
		}
		if _, err := doc.getObject(objNum); err != nil {
			report.add("OBJECT_ERROR", fmt.Sprintf("object %d: %s", objNum, err))
		}
	}

	// 5. Validate the page tree.
	if _, err := doc.pages(); err != nil {
		report.add("PAGE_TREE_ERROR", err.Error())
	}

	// 6. Check for orphaned /Pages objects — objects with /Type /Pages that are
	// not reachable from the root page tree. This can happen when a splitter bug
	// copies the original page tree nodes into the output alongside the new /Pages node.
	if err := validateNoOrphanedPagesNodes(doc, report); err != nil {
		report.add("PAGE_TREE_ERROR", fmt.Sprintf("orphan check failed: %s", err))
	}

	// 7. Verify that every /Page object's /Parent resolves to a /Pages node.
	// A misremapped /Parent reference (e.g. pointing to a content stream) would
	// cause Acrobat to reject the file even though the page tree traversal succeeds.
	validatePageParentRefs(doc, report)

	// 8. Detect streams whose /Filter was stripped but data is still compressed.
	// This happens when a writer copies a stream it could not decode (e.g. DCTDecode/
	// JPEG) and then removes the /Filter entry, leaving opaque bytes with no encoding
	// declaration — Acrobat reports "Insufficient data for an image".
	validateStreamFilters(doc, report)

	// 9. Image XObjects must declare /ColorSpace and /BitsPerComponent
	// (ISO 32000-1 §8.9.5), except image masks and JPXDecode images. A producer
	// that omits them yields a blank image in Acrobat (we infer them tolerantly).
	validateImageXObjects(doc, report)

	return report, nil
}

// validateImageXObjects reports an OBJECT_ERROR for every image XObject missing
// a required /ColorSpace or /BitsPerComponent. Image masks (/ImageMask true)
// need neither, and JPXDecode (JPEG2000) images may derive both from the
// codestream, so both are exempt. Rendering stays tolerant — this is diagnostics
// for Acrobat compatibility.
func validateImageXObjects(doc *rawDocument, report *ValidationReport) {
	for objNum, entry := range doc.xref.entries {
		if entry.Free {
			continue
		}
		obj, err := doc.getObject(objNum)
		if err != nil {
			continue
		}
		s, ok := obj.Value.(*pdfStream)
		if !ok || dictGetName(s.Dict, "/Subtype") != "/Image" {
			continue
		}
		if isImageMaskDict(doc, s.Dict) || streamHasFilter(s.Dict, "/JPXDecode") {
			continue
		}
		if _, ok := s.Dict["/ColorSpace"]; !ok {
			report.add("OBJECT_ERROR", fmt.Sprintf(
				"object %d: image XObject missing required /ColorSpace (ISO 32000-1 §8.9.5)", objNum))
		}
		if _, ok := s.Dict["/BitsPerComponent"]; !ok {
			report.add("OBJECT_ERROR", fmt.Sprintf(
				"object %d: image XObject missing required /BitsPerComponent (ISO 32000-1 §8.9.5)", objNum))
		}
	}
}

// isImageMaskDict reports whether an image dict is a stencil mask (/ImageMask
// true), accepting an indirect boolean.
func isImageMaskDict(doc *rawDocument, d pdfDict) bool {
	v := d["/ImageMask"]
	if ref, ok := v.(pdfRef); ok {
		if o, err := doc.getObject(ref.Num); err == nil {
			v = o.Value
		}
	}
	b, _ := v.(bool)
	return b
}

// streamHasFilter reports whether the stream dict's /Filter (a name or array of
// names) includes the given filter name.
func streamHasFilter(d pdfDict, name string) bool {
	switch f := d["/Filter"].(type) {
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

// validateStreamFilters reports a STREAM_ERROR for every stream that has no
// /Filter in its dict but whose data begins with a known compression magic
// sequence (zlib or JPEG), indicating that the filter was incorrectly stripped.
func validateStreamFilters(doc *rawDocument, report *ValidationReport) {
	for objNum, entry := range doc.xref.entries {
		if entry.Free {
			continue
		}
		obj, err := doc.getObject(objNum)
		if err != nil {
			continue
		}
		s, ok := obj.Value.(*pdfStream)
		if !ok {
			continue
		}
		// Only streams that declare no filter are candidates.
		if _, hasFilter := s.Dict["/Filter"]; hasFilter {
			continue
		}
		if looksCompressed(s.Data) {
			report.add("STREAM_ERROR", fmt.Sprintf(
				"object %d: stream has no /Filter but data appears compressed (filter may have been stripped)",
				objNum,
			))
		}
	}
}

// looksCompressed returns true when data begins with a well-known compression
// magic sequence that should never appear in raw (unencoded) PDF stream content.
func looksCompressed(data []byte) bool {
	if len(data) < 3 {
		return false
	}
	// JPEG: FF D8 FF
	if data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return true
	}
	// zlib (deflate): first byte 0x78, second byte one of 01 / 5E / 9C / DA
	if data[0] == 0x78 {
		switch data[1] {
		case 0x01, 0x5E, 0x9C, 0xDA:
			return true
		}
	}
	return false
}

// validatePageParentRefs checks that every /Type /Page object has a /Parent that
// resolves to an object with /Type /Pages.
func validatePageParentRefs(doc *rawDocument, report *ValidationReport) {
	for objNum, entry := range doc.xref.entries {
		if entry.Free {
			continue
		}
		obj, err := doc.getObject(objNum)
		if err != nil {
			continue
		}
		d, ok := obj.Value.(pdfDict)
		if !ok {
			continue
		}
		if dictGetName(d, "/Type") != "/Page" {
			continue
		}
		parentVal, ok := d["/Parent"]
		if !ok {
			report.add("PAGE_TREE_ERROR", fmt.Sprintf("page object %d has no /Parent", objNum))
			continue
		}
		parentDict, err := doc.resolveDict(parentVal)
		if err != nil {
			report.add("PAGE_TREE_ERROR", fmt.Sprintf("page object %d: /Parent cannot be resolved: %s", objNum, err))
			continue
		}
		if dictGetName(parentDict, "/Type") != "/Pages" {
			report.add("PAGE_TREE_ERROR", fmt.Sprintf("page object %d: /Parent does not point to a /Pages node", objNum))
		}
	}
}

// validateNoOrphanedPagesNodes reports a PAGE_TREE_ERROR for every /Pages object
// that exists in the xref but is not reachable from the root page tree.
func validateNoOrphanedPagesNodes(doc *rawDocument, report *ValidationReport) error {
	// Collect all /Pages node numbers reachable from the Catalog.
	reachable := make(map[int]bool)
	rootRef, ok := doc.trailer["/Root"]
	if !ok {
		return nil // already caught by page-tree check
	}
	catalog, err := doc.resolveDict(rootRef)
	if err != nil {
		return nil
	}
	pagesRef, ok := catalog["/Pages"]
	if !ok {
		return nil
	}
	collectPagesNodes(doc, pagesRef, reachable, 0)

	// Scan every non-free object for /Type /Pages.
	orphans := 0
	for objNum, entry := range doc.xref.entries {
		if entry.Free {
			continue
		}
		obj, err := doc.getObject(objNum)
		if err != nil {
			continue
		}
		d, ok := obj.Value.(pdfDict)
		if !ok {
			continue
		}
		if dictGetName(d, "/Type") == "/Pages" && !reachable[objNum] {
			orphans++
		}
	}
	if orphans > 0 {
		report.add("PAGE_TREE_ERROR", fmt.Sprintf("%d orphaned /Pages object(s) not reachable from catalog", orphans))
	}
	return nil
}

// collectPagesNodes recursively collects object numbers of /Pages nodes reachable from ref.
func collectPagesNodes(doc *rawDocument, ref pdfValue, out map[int]bool, depth int) {
	r, ok := ref.(pdfRef)
	if !ok || depth > maxPageTreeDepth {
		return
	}
	if out[r.Num] {
		return
	}
	d, err := doc.resolveDict(ref)
	if err != nil {
		return
	}
	if dictGetName(d, "/Type") != "/Pages" {
		return
	}
	out[r.Num] = true
	kids, ok := d["/Kids"]
	if !ok {
		return
	}
	resolved, err := doc.resolve(kids) // /Kids may be an indirect reference
	if err != nil {
		return
	}
	arr, ok := resolved.(pdfArray)
	if !ok {
		return
	}
	for _, kid := range arr {
		collectPagesNodes(doc, kid, out, depth+1)
	}
}

// openDocumentFromBytes is like openDocument but reuses already-read bytes.
func openDocumentFromBytes(data []byte) (*rawDocument, error) {
	startOff, err := findStartXRef(data)
	if err != nil {
		return nil, err
	}
	budget := newOpenBudget(len(data))
	xref, trailer, err := parseXRef(data, startOff, budget)
	if err != nil {
		return nil, err
	}
	return newRawDocumentBudget(data, xref, trailer, budget), nil
}

// rawDocument is a parsed PDF used internally by Validate and the
// password-aware Open path. It is distinct from the public Document type.
type rawDocument struct {
	data    []byte
	xref    *xrefTable
	trailer pdfDict
	cache   map[int]*pdfObject
	// objStreams holds the members of each object stream read so far, by
	// object number (a linear search made opening m members cost m², GHSA-
	// rfwg-hxcj-7pp5 point 10).
	objStreams map[int]map[int]*pdfObject
	// resolving marks the objects getObject is reading, so a cycle through
	// object streams ends in an error instead of exhausting the stack.
	resolving map[int]bool
	// Decryption (set up by the password-aware Open path before any
	// non-/Encrypt object is fetched). When non-nil, getObject decrypts
	// every parsed object except the one at encryptObjNum.
	encState      *encryptState
	encryptObjNum int
	// invalidData is the first object that is no ciphertext under
	// OpenOptions.StrictDecryption: it fails the open.
	invalidData error
	// hints are the offsets of the linearization hint streams, which are
	// read as they are (hintStreams).
	hints map[int64]bool
	// eager is the budget streams are decoded within while the document
	// is opened: budget.streams, or nothing for a reader of dictionaries.
	eager *eagerBudget
	// budget is everything opening the document may decode; object streams
	// are decoded within budget.structure. Nil leaves the per-stream limit.
	budget *openBudget
	// nesting counts the object streams being read for an entry of another
	// one's dictionary (resolveObjStmEntries).
	nesting int
	// misplaced holds the numbers whose entry does not lead to their object:
	// at its offset is another object's header, or none. Nothing is read
	// for them (see getObject).
	misplaced map[int]bool
	// lengths holds the numbers indirect /Length entries lead to, -1 for
	// none; inLength is set while one is looked up (lengthOf).
	lengths  map[int]int
	inLength bool
}

// lengthOf returns the number an indirect /Length leads to, -1 for none. An
// object is asked for once, whether it can be read or not, and not on the way
// to another length: a file may have a million streams, each with its length in
// the next.
func (d *rawDocument) lengthOf(ref pdfRef) int {
	if n, ok := d.lengths[ref.Num]; ok {
		return n
	}
	if d.inLength {
		return -1
	}
	d.inLength = true
	defer func() { d.inLength = false }()
	length := -1
	if obj, err := d.getObject(ref.Num); err == nil {
		if n, ok := obj.Value.(int); ok {
			length = n
		}
	}
	if d.lengths == nil {
		d.lengths = map[int]int{}
	}
	d.lengths[ref.Num] = length
	return length
}

func (d *rawDocument) getObject(num int) (*pdfObject, error) {
	if obj, ok := d.cache[num]; ok {
		return obj, nil
	}
	entry, ok := d.xref.entries[num]
	if !ok {
		return nil, fmt.Errorf("object %d not in xref", num)
	}
	if entry.Free {
		return nil, fmt.Errorf("object %d is free", num)
	}
	if d.resolving[num] {
		return nil, fmt.Errorf("object %d refers to itself through object streams", num)
	}
	if d.resolving == nil {
		d.resolving = map[int]bool{}
	}
	d.resolving[num] = true
	defer delete(d.resolving, num)
	var obj *pdfObject
	var err error
	if entry.Compressed {
		// Compressed (inside an ObjStm). The outer stream is decrypted
		// when getObject(streamObjNum) recurses below; inner objects are
		// not separately encrypted per ISO 32000-1 §7.5.7.
		obj, err = d.getFromObjStream(entry.StreamObjNum, num)
	} else {
		// The entry leads to its object only where a header with its number
		// stands. At another object's the file has no object of this number
		// there, and readers take none for it: read as the object found, it
		// was one object under two numbers, and pages collected by type
		// listed it twice.
		if at, ok := objectNumberAt(d.data, entry.Offset); !ok || at != num {
			if d.misplaced == nil {
				d.misplaced = map[int]bool{}
			}
			d.misplaced[num] = true
			if !ok {
				return nil, fmt.Errorf("entry %d is at no object", num)
			}
			return nil, fmt.Errorf("entry %d is at object %d", num, at)
		}
		obj, err = parseIndirectObjectIn(d.data, entry.Offset, d.eager, d.lengthOf)
		if err == nil && d.encState != nil && num != d.encryptObjNum && !d.hints[entry.Offset] {
			d.encState.eager = d.eager
			if err := decryptObject(obj, d.encState); err != nil {
				err = fmt.Errorf("decrypt object %d: %w", num, err)
				if d.invalidData == nil && errors.Is(err, ErrInvalidEncryptedData) {
					d.invalidData = err
				}
				return nil, err
			}
		}
	}
	if err != nil {
		return nil, err
	}
	d.cache[num] = obj
	return obj, nil
}

// decryptWith sets up decryption of the objects read from here on: with
// state, all but the encryption dictionary encNum and the hint streams of a
// linearized file.
func (d *rawDocument) decryptWith(state *encryptState, encNum int) {
	d.encState, d.encryptObjNum, d.hints = state, encNum, hintStreams(d.data)
}

// objectNumberAt returns the number in the object header ("N G obj") at
// offset, without reading the object; false when no header is there.
func objectNumberAt(data []byte, offset int64) (int, bool) {
	if offset < 0 || offset >= int64(len(data)) {
		return 0, false
	}
	l := newLexerAt(data, int(offset))
	tok, err := l.Next()
	if err != nil || tok.kind != tokInt {
		return 0, false
	}
	if gen, err := l.Next(); err != nil || gen.kind != tokInt {
		return 0, false
	}
	if kw, err := l.Next(); err != nil || kw.kind != tokKeyword || string(kw.raw) != "obj" {
		return 0, false
	}
	n, err := strconv.Atoi(string(tok.raw))
	if err != nil {
		return -1, true // past the range of an int: no entry's number
	}
	return n, true
}

// usesMisplaced reports whether anything reached from roots refers to a
// number whose entry does not lead to its object: the table is then wrong
// about an object the document uses.
func (d *rawDocument) usesMisplaced(objects map[int]*pdfObject, roots ...pdfValue) bool {
	if len(d.misplaced) == 0 {
		return false
	}
	seen := map[int]bool{}
	stack := append([]pdfValue(nil), roots...)
	for len(stack) > 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch val := v.(type) {
		case pdfRef:
			if d.misplaced[val.Num] {
				return true
			}
			if seen[val.Num] {
				continue
			}
			seen[val.Num] = true
			if obj := objects[val.Num]; obj != nil {
				stack = append(stack, obj.Value)
			}
		case pdfDict:
			for _, x := range val {
				stack = append(stack, x)
			}
		case pdfArray:
			stack = append(stack, val...)
		case *pdfStream:
			for _, x := range val.Dict {
				stack = append(stack, x)
			}
		}
	}
	return false
}

func (d *rawDocument) getFromObjStream(streamObjNum, targetNum int) (*pdfObject, error) {
	if objs, ok := d.objStreams[streamObjNum]; ok {
		if o := objs[targetNum]; o != nil {
			return o, nil
		}
		return nil, fmt.Errorf("object %d not found in stream %d", targetNum, streamObjNum)
	}
	// An object stream is never itself stored in an object stream (ISO
	// 32000-1 §7.5.7); one listed so could name itself, and resolving it
	// recursed until the stack ran out (GHSA-rfwg-hxcj-7pp5 point 2).
	if e, ok := d.xref.entries[streamObjNum]; ok && e.Compressed {
		return nil, fmt.Errorf("object stream %d is listed inside an object stream", streamObjNum)
	}
	streamObj, err := d.getObject(streamObjNum)
	if err != nil {
		return nil, fmt.Errorf("object stream %d: %w", streamObjNum, err)
	}
	s, ok := streamObj.Value.(*pdfStream)
	if !ok {
		return nil, fmt.Errorf("object %d is not a stream", streamObjNum)
	}
	data, err := d.objStmData(s)
	if err != nil {
		// Remembered as empty: every entry naming this stream decoded it
		// again, a few bytes of cross-reference stream each
		// (GHSA-6246-g7hc-m9qm point 1).
		d.objStreams[streamObjNum] = map[int]*pdfObject{}
		return nil, fmt.Errorf("object stream %d: %w", streamObjNum, err)
	}
	s = &pdfStream{Dict: s.Dict, Data: data, Decoded: true}
	n := dictGetInt(s.Dict, "/N")
	first := dictGetInt(s.Dict, "/First")
	if n < 0 || first < 0 || first > len(s.Data) {
		return nil, fmt.Errorf("object stream %d: invalid /N or /First", streamObjNum)
	}
	headerData := s.Data[:first]
	hl := newLexer(headerData)
	type objOffset struct {
		num    int
		offset int
	}
	offsets := make([]objOffset, 0, min(n, len(headerData)/2+1))
	for i := 0; i < n; i++ {
		t1, _ := hl.Next()
		t2, _ := hl.Next()
		if t1.kind != tokInt || t2.kind != tokInt {
			break
		}
		oNum := toIntBytes(t1.raw)
		oOff := toIntBytes(t2.raw)
		if oOff < 0 || oOff > len(s.Data)-first {
			continue
		}
		offsets = append(offsets, objOffset{num: oNum, offset: first + oOff})
	}
	// The members together are about as long as the stream, so reading them
	// takes about one pass over it, and twice that is where the reading
	// stops: a member is read from its offset on, wherever the next begins
	// (a header with wrong offsets still gives the members it gets right),
	// so one never closed took in those after it, and a header listing one
	// offset under many numbers had the same member read, and kept, once
	// for each.
	room := 2*len(s.Data) + 4096
	objs := make(map[int]*pdfObject, len(offsets))
	for _, oo := range offsets {
		if _, dup := objs[oo.num]; dup {
			continue // the first entry for a number wins, as the scan did
		}
		if room <= 0 {
			break
		}
		l := newLexer(s.Data[oo.offset:])
		l.eager = noEagerDecode()
		val, err := parseValue(l)
		room -= l.pos
		if err != nil {
			continue
		}
		// A stream is never stored in an object stream (ISO 32000-1 §7.5.7).
		// One read here was decoded outside the open budget and kept: 6.5 KB
		// held 2.5 GB (GHSA-j4cj-9rcv-35mc point 3).
		if _, isStream := val.(*pdfStream); isStream {
			continue
		}
		objs[oo.num] = &pdfObject{Num: oo.num, Value: val}
	}
	d.objStreams[streamObjNum] = objs
	if o := objs[targetNum]; o != nil {
		return o, nil
	}
	return nil, fmt.Errorf("object %d not found in stream %d", targetNum, streamObjNum)
}

// maxObjStmNesting bounds how many object streams are read one for the
// other: each may have its /First in the next.
const maxObjStmNesting = 8

// resolveObjStmEntries puts the values in place that reading an object stream
// takes from its dictionary, where the file has references to them: one
// producer writes /First so. Read as 0, it left the stream without objects,
// and the document silently lost all of them. The value may lie in another
// object stream. A filter array is taken up to the length of any real one,
// since every object stream of a file may name it.
func (d *rawDocument) resolveObjStmEntries(dict pdfDict) {
	if d.nesting >= maxObjStmNesting {
		return
	}
	d.nesting++
	defer func() { d.nesting-- }()
	for _, key := range []string{"/N", "/First", "/Filter", "/DecodeParms", "/DP"} {
		ref, ok := dict[key].(pdfRef)
		if !ok {
			continue
		}
		obj, err := d.getObject(ref.Num)
		if err != nil {
			continue
		}
		if arr, ok := obj.Value.(pdfArray); ok && len(arr) > 8 {
			continue
		}
		dict[key] = obj.Value
	}
}

// objStmData returns an object stream's data, with the entries of its
// dictionary resolved (resolveObjStmEntries), decoded if parsing left it as
// stored: within maxEagerDecode, since an object stream holds small objects
// and one decoding to a gigabyte was decoded on open (GHSA-rjcr-8c3j-4jpm
// point 2), and within the open budget for structure, which this decoding
// was outside of, so the budget did not bound the object streams of a file:
// 59 KB of them took 41 GB to open (GHSA-j4cj-9rcv-35mc point 4). What it
// decodes to is kept in the budget for the readers that come after. Every
// object stream read, one decoded as it was parsed included, is charged to
// the budget's packed bytes, since what it holds is parsed whole.
func (d *rawDocument) objStmData(s *pdfStream) ([]byte, error) {
	d.resolveObjStmEntries(s.Dict)
	_, filtered := s.Dict["/Filter"]
	ready := s.Decoded || !filtered
	if !ready && (hasIndirectFilter(s.Dict["/Filter"]) || hasIndirectParms(s.Dict["/DecodeParms"]) || hasIndirectParms(s.Dict["/DP"])) {
		// Not remembered as one that does not decode: while a table is
		// rebuilt, the object stream with the value may not be known yet.
		return nil, fmt.Errorf("indirect /Filter or /DecodeParms")
	}
	if d.budget == nil {
		if ready {
			return s.Data, nil
		}
		return decodeStreamLimit(s.Dict, s.Data, maxEagerDecode)
	}
	var key *byte
	if len(s.Data) > 0 {
		key = &s.Data[0]
	}
	if body, known := d.budget.bodies[key]; known && key != nil {
		if body == nil {
			return nil, fmt.Errorf("does not decode")
		}
		return body, nil
	}
	if ready {
		if len(s.Data) > d.budget.packed {
			return nil, fmt.Errorf("past the open budget")
		}
		d.budget.packed -= len(s.Data)
		if key != nil {
			d.budget.bodies[key] = s.Data
		}
		return s.Data, nil
	}
	limit := min(maxEagerDecode, d.budget.structure.left, d.budget.packed)
	if limit <= 0 {
		return nil, fmt.Errorf("past the open budget")
	}
	body, spent, err := decodeStreamSpent(s.Dict, s.Data, limit)
	d.budget.structure.left -= spent
	d.budget.packed -= spent
	if err != nil {
		body = nil
	} else if body == nil {
		body = []byte{}
	}
	if key != nil {
		d.budget.bodies[key] = body
	}
	return body, err
}

func (d *rawDocument) resolve(v pdfValue) (pdfValue, error) {
	ref, ok := v.(pdfRef)
	if !ok {
		return v, nil
	}
	obj, err := d.getObject(ref.Num)
	if err != nil {
		return nil, err
	}
	return obj.Value, nil
}

func (d *rawDocument) resolveDict(v pdfValue) (pdfDict, error) {
	rv, err := d.resolve(v)
	if err != nil {
		return nil, err
	}
	switch rd := rv.(type) {
	case pdfDict:
		return rd, nil
	case *pdfStream:
		return rd.Dict, nil
	}
	return nil, fmt.Errorf("expected dict, got %T", rv)
}

func (d *rawDocument) pages() ([]*pageInfo, error) {
	rootRef, ok := d.trailer["/Root"]
	if !ok {
		return nil, fmt.Errorf("trailer missing /Root")
	}
	catalog, err := d.resolveDict(rootRef)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	pagesRef, ok := catalog["/Pages"]
	if !ok {
		return nil, fmt.Errorf("catalog missing /Pages")
	}
	var result []*pageInfo
	if err := d.walkPageTree(pagesRef, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// pageInfo describes a single PDF page reached while walking the page
// tree.
type pageInfo struct {
	objNum int
}

func (d *rawDocument) walkPageTree(nodeRef pdfValue, result *[]*pageInfo) error {
	return d.walkPageTreeNode(nodeRef, result, map[int]bool{}, map[int]bool{}, 0)
}

// maxPageTreeDepth is how deep a page tree is walked, as Open walks it
// (walkPageTreeRec): one level a call, a chain of nodes each the only kid of
// the one before ended the process (GHSA-47rr-m6qm-r2rh).
const maxPageTreeDepth = 256

// walkPageTreeNode walks one node. An intermediate node that is its own
// ancestor is an error; one reached again through another branch was walked
// already and is skipped, as a crafted tree naming one node many times at each
// of many levels would otherwise be walked once per path.
func (d *rawDocument) walkPageTreeNode(nodeRef pdfValue, result *[]*pageInfo, active, done map[int]bool, depth int) error {
	ref, ok := nodeRef.(pdfRef)
	if !ok {
		return fmt.Errorf("page tree node is not a ref")
	}
	nodeDict, err := d.resolveDict(nodeRef)
	if err != nil {
		return err
	}
	nodeType := dictGetName(nodeDict, "/Type")
	switch nodeType {
	case "/Pages":
		if depth > maxPageTreeDepth {
			return fmt.Errorf("page tree deeper than %d levels", maxPageTreeDepth)
		}
		if active[ref.Num] {
			return fmt.Errorf("page tree node %d is its own ancestor", ref.Num)
		}
		if done[ref.Num] {
			return nil
		}
		active[ref.Num] = true
		defer func() { delete(active, ref.Num); done[ref.Num] = true }()
		kids, ok := nodeDict["/Kids"]
		if !ok {
			return fmt.Errorf("Pages node missing /Kids")
		}
		resolvedKids, err := d.resolve(kids) // /Kids may be an indirect reference
		if err != nil {
			return fmt.Errorf("/Kids: %w", err)
		}
		arr, ok := resolvedKids.(pdfArray)
		if !ok {
			return fmt.Errorf("/Kids is not an array")
		}
		for _, kid := range arr {
			if err := d.walkPageTreeNode(kid, result, active, done, depth+1); err != nil {
				return err
			}
		}
	case "/Page", "":
		*result = append(*result, &pageInfo{objNum: ref.Num})
	default:
		return fmt.Errorf("unknown page tree node type: %s", nodeType)
	}
	return nil
}
