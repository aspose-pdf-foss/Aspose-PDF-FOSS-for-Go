// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

// objHeaderRE matches an indirect-object header "N G obj", with any white space
// ISO 32000-1 §7.2.2 allows between the parts (NUL, HT, LF, FF, CR, SP): a file
// writing "7\n 0 obj" lost that object when its table was rebuilt.
var objHeaderRE = regexp.MustCompile(`(\d+)[\x00\t\n\f\r ]+(\d+)[\x00\t\n\f\r ]+obj\b`)

// isAlphaNum reports whether b is an ASCII letter or digit.
func isAlphaNum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// reconstructXRef rebuilds a cross-reference table by scanning the raw
// file for indirect-object headers ("N G obj"), used as a recovery path
// when the file's own xref is missing, corrupt, or inconsistent (e.g. an
// off-by-one subsection start). The latest occurrence of each object
// number wins, matching how incremental updates supersede earlier
// revisions. The trailer is taken from the file's last `trailer`
// dictionary or, failing that, its last /XRef stream; /Root otherwise comes
// from the first object whose /Type is /Catalog.
//
// Objects stored inside object streams have no header of their own; they are
// found by reading the header of every /Type /ObjStm stream the scan finds
// (recoverObjectStreamMembers), so a file whose catalog or page tree lives
// only there still opens with its pages. What that decodes is within budget.
func reconstructXRef(data []byte, trailerSynthesised *bool, budget *openBudget) (*xrefTable, pdfDict, error) {
	table := &xrefTable{entries: map[int]xrefEntry{}}
	for _, loc := range objHeaderRE.FindAllSubmatchIndex(data, -1) {
		start := loc[0]
		// Skip a digit run that is part of a longer token (e.g. inside a
		// word or a bigger number in binary stream data): a genuine object
		// header is never preceded by an alphanumeric byte. Delimiters
		// (>, ], ), }), whitespace, EOL, or start-of-file are all accepted,
		// which tolerates files that drop the EOL before "N G obj" or wedge
		// a little garbage (e.g. "…endobj\nGS>4 0 obj") ahead of it.
		if start > 0 && isAlphaNum(data[start-1]) {
			continue
		}
		num, err := strconv.Atoi(string(data[loc[2]:loc[3]]))
		if err != nil || num == 0 { // 0 is never an object's number (entryIsFree)
			continue
		}
		table.entries[num] = xrefEntry{Offset: int64(start)} // last wins
	}
	if len(table.entries) == 0 {
		return nil, nil, fmt.Errorf("reconstruct xref: no objects found")
	}
	recoverObjectStreamMembers(data, table, budget)

	trailer, synthesised := reconstructTrailer(data, table, budget)
	if synthesised {
		*trailerSynthesised = true
	}
	if trailer == nil {
		return nil, nil, fmt.Errorf("reconstruct xref: no /Root catalog found")
	}
	return table, trailer, nil
}

// recoverObjectStreamMembers adds to table the objects stored in object
// streams, which have no header of their own for the scan to find. The file's
// cross-reference streams say which numbers are stored where, and their
// compressed entries are usually intact when only the offsets are wrong (a file
// edited after it was written), so they decide: among them a later stream wins,
// and one overrides a header only when the header comes before it, as an
// incremental update supersedes what it follows. Numbers no cross-reference
// stream mentions are taken from the object streams' own headers, but only
// where the scan found no header: an object stream may hold an old revision of
// an object written again at the top level, and lie later in the file than it.
// Each object stream decodes within maxEagerDecode, and they and the
// cross-reference streams within the open budget for structure: every object
// with /XRef in its first bytes was read as a cross-reference stream outside
// any budget (GHSA-j4cj-9rcv-35mc point 2).
func recoverObjectStreamMembers(data []byte, table *xrefTable, budget *openBudget) {
	raw := dictionaryReader(data, table, budget)
	var objStms, xrefs []int
	for num, e := range table.entries {
		head := data[e.Offset:min(len(data), int(e.Offset)+512)]
		if bytes.Contains(head, []byte("/ObjStm")) {
			objStms = append(objStms, num)
		}
		if bytes.Contains(head, []byte("/XRef")) {
			xrefs = append(xrefs, num)
		}
	}
	byOffset := func(a, b int) int { return int(table.entries[a].Offset - table.entries[b].Offset) }
	slices.SortFunc(objStms, byOffset)
	slices.SortFunc(xrefs, byOffset)

	// What the cross-reference streams say, a later stream winning.
	type stored struct {
		stream int
		pos    int64
	}
	listed := map[int]stored{}
	for _, num := range xrefs {
		pos := table.entries[num].Offset
		xt := newXrefTable()
		if _, err := parseXRefStream(data, pos, xt, budget); err != nil {
			continue
		}
		for m, e := range xt.entries {
			switch {
			case e.Compressed:
				listed[m] = stored{stream: e.StreamObjNum, pos: pos}
			default:
				delete(listed, m) // written at the top level from this revision on
			}
		}
	}

	members := map[int]int{}
	for _, num := range objStms {
		obj, err := raw.getObject(num)
		if err != nil {
			continue
		}
		st, ok := obj.Value.(*pdfStream)
		if !ok || dictGetName(st.Dict, "/Type") != "/ObjStm" {
			continue
		}
		body, err := raw.objStmData(st)
		if err != nil {
			continue
		}
		n, first := dictGetInt(st.Dict, "/N"), dictGetInt(st.Dict, "/First")
		if n <= 0 || first <= 0 || first > len(body) {
			continue
		}
		hl := newLexer(body[:first])
		for range n {
			t1, _ := hl.Next()
			t2, _ := hl.Next()
			if t1.kind != tokInt || t2.kind != tokInt {
				break
			}
			if m := toIntBytes(t1.raw); m > 0 && m != num {
				members[m] = num // a later stream wins
			}
		}
	}

	headers := map[int]int64{}
	for m, e := range table.entries {
		if !e.Compressed {
			headers[m] = e.Offset
		}
	}
	isStream := func(s int) bool {
		e, ok := table.entries[s]
		return ok && !e.Compressed
	}
	for m, s := range members {
		if _, ok := listed[m]; ok {
			continue
		}
		if _, ok := headers[m]; ok || !isStream(s) {
			continue
		}
		table.entries[m] = xrefEntry{Compressed: true, StreamObjNum: s}
	}
	for m, l := range listed {
		if off, ok := headers[m]; ok && off > l.pos {
			continue // written again after this cross-reference stream
		}
		if !isStream(l.stream) {
			continue
		}
		table.entries[m] = xrefEntry{Compressed: true, StreamObjNum: l.stream}
	}
}

// reconstructTrailer recovers a trailer dictionary. It prefers the file's
// last `trailer` dict (which carries /Root, and possibly /Encrypt, /ID,
// /Info) since that is usually intact even when the xref offsets are not;
// a file written with only a cross-reference stream has no `trailer`
// keyword, so the dictionary of its last /Type /XRef stream stands in (it
// carries the same trailer entries, ISO 32000-1 §7.5.8.2). Failing both, it
// synthesises a trailer pointing /Root at the first /Catalog object found
// via the reconstructed table.
// The second result reports that the trailer had to be synthesised from a
// catalog object because the file carried none usable.
//
// Whatever the source, a trailer without /Encrypt adopts a security-handler
// dictionary found among the scanned objects: dropping it would open an
// encrypted file as if it were plain, without checking a password. Without
// /ID the RC4/AES-128 handlers then fail, which is the right outcome for a
// file this damaged.
func reconstructTrailer(data []byte, table *xrefTable, budget *openBudget) (pdfDict, bool) {
	raw := dictionaryReader(data, table, budget)
	// Deterministic scan order so the result is stable: the numbers found,
	// sorted. Counting up to the largest took seconds for one object
	// numbered two billion, and never ended for one numbered MaxInt64
	// (GHSA-rfwg-hxcj-7pp5 point 3).
	nums := make([]int, 0, len(table.entries))
	for num := range table.entries {
		nums = append(nums, num)
	}
	slices.Sort(nums)
	var catalog, encrypt int
	var xrefDict pdfDict
	var xrefOff int64 = -1
	for _, num := range nums {
		entry := table.entries[num]
		obj, err := raw.getObject(num)
		if err != nil {
			continue
		}
		var d pdfDict
		switch v := obj.Value.(type) {
		case pdfDict:
			d = v
		case *pdfStream:
			if dictGetName(v.Dict, "/Type") == "/XRef" && entry.Offset > xrefOff {
				xrefDict, xrefOff = v.Dict, entry.Offset
			}
			continue
		default:
			continue
		}
		if catalog == 0 && dictGetName(d, "/Type") == "/Catalog" {
			catalog = num
		}
		if encrypt == 0 && isSecurityHandlerDict(d) {
			encrypt = num
		}
	}

	trailer, synthesised := lastTrailerDict(data), false
	if _, ok := trailer["/Root"]; !ok {
		trailer = nil
		if _, ok := xrefDict["/Root"]; ok {
			trailer = pdfDict{}
			for _, k := range []string{"/Root", "/Encrypt", "/ID", "/Info"} {
				if v, ok := xrefDict[k]; ok {
					trailer[k] = v
				}
			}
		}
	}
	if trailer == nil {
		if catalog == 0 {
			return nil, false
		}
		trailer, synthesised = pdfDict{"/Root": pdfRef{Num: catalog}}, true
	}
	if _, ok := trailer["/Encrypt"]; !ok && encrypt != 0 {
		trailer["/Encrypt"] = pdfRef{Num: encrypt}
	}
	return trailer, synthesised
}

// dictionaryReader reads a file's objects for their dictionaries: streams
// stay as stored, which costs nothing, and object streams are decoded within
// budget. Rebuilding a table read every object twice this way, decoding each
// stream within a budget of its own each time.
func dictionaryReader(data []byte, table *xrefTable, budget *openBudget) *rawDocument {
	raw := newRawDocumentBudget(data, table, pdfDict{}, budget)
	raw.eager = noEagerDecode()
	return raw
}

// isSecurityHandlerDict reports whether d looks like an /Encrypt
// dictionary: a Standard handler with /O and /U, or a public-key handler
// with /Recipients (directly or in a crypt filter).
func isSecurityHandlerDict(d pdfDict) bool {
	switch dictGetName(d, "/Filter") {
	case "/Standard":
		_, o := d["/O"]
		_, u := d["/U"]
		return o && u
	case "/Adobe.PubSec":
		_, r := d["/Recipients"]
		_, cf := d["/CF"]
		return r || cf
	}
	return false
}

// lastTrailerDict parses the dictionary following the file's last
// `trailer` keyword, or returns nil if absent/unparseable.
func lastTrailerDict(data []byte) pdfDict {
	idx := bytes.LastIndex(data, []byte("trailer"))
	if idx < 0 {
		return nil
	}
	l := newLexerAt(data, idx+len("trailer"))
	v, err := parseValue(l)
	if err != nil {
		return nil
	}
	d, _ := v.(pdfDict)
	return d
}
