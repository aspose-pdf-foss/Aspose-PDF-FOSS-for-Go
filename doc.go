// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"maps"
	"slices"
)

// toIntBytes converts a byte slice of ASCII digits to int.
func toIntBytes(raw []byte) int {
	n := 0
	for _, b := range raw {
		if b >= '0' && b <= '9' {
			n = n*10 + int(b-'0')
		}
	}
	return n
}

// newRawDocument constructs a rawDocument with empty caches and a budget of
// its own.
func newRawDocument(data []byte, xref *xrefTable, trailer pdfDict) *rawDocument {
	return newRawDocumentBudget(data, xref, trailer, newOpenBudget(len(data)))
}

// newRawDocumentBudget is newRawDocument reading within budget, which the
// caller shares with whatever else it reads of the same file.
func newRawDocumentBudget(data []byte, xref *xrefTable, trailer pdfDict, budget *openBudget) *rawDocument {
	return &rawDocument{
		data:       data,
		xref:       xref,
		trailer:    trailer,
		cache:      make(map[int]*pdfObject),
		objStreams: make(map[int]map[int]*pdfObject),
		eager:      budget.streams,
		budget:     budget,
	}
}

// parseAllObjectsFrom walks the xref and resolves every non-free object,
// returning the populated objects map. Decryption (if enabled on raw) is
// applied per-object inside raw.getObject.
//
// An object that fails to parse (a corrupt stream, a bad offset, an
// unreadable dict) is skipped rather than failing the whole document, so a
// file with one damaged object still opens with everything else intact —
// the catalog and page tree downstream tolerate the resulting gaps. Valid
// files are unaffected (every object resolves, so nothing is skipped).
func parseAllObjectsFrom(raw *rawDocument) (map[int]*pdfObject, error) {
	objects := make(map[int]*pdfObject, len(raw.xref.entries))
	// In object-number order: every stream decoded on the way draws on the
	// open budget, so which ones are left encoded, and so the bytes a save
	// writes, followed map order (GitHub issue #31 point 4).
	for _, num := range slices.Sorted(maps.Keys(raw.xref.entries)) {
		entry := raw.xref.entries[num]
		if entry.Free {
			continue
		}
		obj, err := raw.getObject(num)
		if err != nil {
			continue // skip the unreadable object, keep the rest
		}
		objects[num] = obj
	}
	return objects, nil
}

// resolvePageTree walks the /Pages tree in catalog and returns the ordered list
// of /Page objects.
func resolvePageTree(objects map[int]*pdfObject, catalog pdfDict) ([]*pdfObject, error) {
	pagesVal, ok := catalog["/Pages"]
	if !ok {
		return nil, fmt.Errorf("catalog missing /Pages")
	}
	var result []*pdfObject
	if err := walkPageTree(objects, pagesVal, inheritedPageAttrs{}, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// recoverPagesWithoutTree collects the /Type /Page objects in object-number
// order, for a page tree that reached none: its root cut short or without
// /Kids (pdf-go-ibfx; a corpus file's root read "<</Type/Pages/Count 1/" and
// stopped). Each takes the inheritable attributes its /Parent chain still
// provides, nearest first, as walking the tree would have given it. Viewers
// rebuild a page list the same way.
func recoverPagesWithoutTree(objects map[int]*pdfObject) []*pdfObject {
	var nums []int
	for num, obj := range objects {
		if d, ok := obj.Value.(pdfDict); ok && dictGetName(d, "/Type") == "/Page" {
			nums = append(nums, num)
		}
	}
	slices.Sort(nums)
	pages := make([]*pdfObject, 0, len(nums))
	for _, num := range nums {
		obj := objects[num]
		page := obj.Value.(pdfDict)
		parent, seen := page["/Parent"], map[int]bool{}
		for range 64 {
			ref, ok := parent.(pdfRef)
			if !ok || seen[ref.Num] {
				break
			}
			seen[ref.Num] = true
			node, ok := resolveRefToDict(objects, ref)
			if !ok {
				break
			}
			for _, key := range []string{"/Resources", "/MediaBox", "/CropBox", "/Rotate"} {
				setIfMissing(page, key, node[key])
			}
			parent = node["/Parent"]
		}
		pages = append(pages, obj)
	}
	return pages
}

// pageTreeDeclaredEmpty reports whether the catalog's page-tree root is a
// dictionary whose /Kids is an empty array: a document that says it has no
// pages, which recoverPagesWithoutTree must not overrule with page objects
// nothing lists (a corpus file keeps five under /Kids []).
func pageTreeDeclaredEmpty(objects map[int]*pdfObject, catalog pdfDict) bool {
	root, ok := resolveRefToDict(objects, catalog["/Pages"])
	if !ok {
		return false
	}
	kids, ok := resolveRefToArray(objects, root["/Kids"])
	return ok && len(kids) == 0
}

// inheritedPageAttrs tracks the inheritable page attributes per
// ISO 32000-1 §7.7.3.4 Table 30. Values propagate down the /Pages tree and
// are copied onto each leaf /Page dict so the page is self-sufficient once
// Open strips the intermediate /Pages nodes from d.objects.
type inheritedPageAttrs struct {
	resources pdfValue
	mediaBox  pdfValue
	cropBox   pdfValue
	rotate    pdfValue
}

func walkPageTree(objects map[int]*pdfObject, nodeVal pdfValue, inherited inheritedPageAttrs, result *[]*pdfObject) error {
	walkPageTreeRec(objects, nodeVal, inherited, result, map[int]bool{}, 0)
	return nil
}

// walkPageTreeRec traverses the /Pages tree tolerantly: structurally
// broken nodes are skipped rather than failing the whole document, so a
// partially-damaged file still yields the pages that are valid. It guards
// against cycles (a visited set) and pathological depth. A node carrying
// /Kids is treated as an intermediate node regardless of its /Type; a
// leaf with /Type /Page (or none) becomes a page. Missing objects,
// non-dict nodes, and non-ref kids are silently skipped.
func walkPageTreeRec(objects map[int]*pdfObject, nodeVal pdfValue, inherited inheritedPageAttrs, result *[]*pdfObject, visited map[int]bool, depth int) {
	if depth > 256 {
		return // runaway / cyclic tree backstop
	}
	ref, ok := nodeVal.(pdfRef)
	if !ok {
		return
	}
	if visited[ref.Num] {
		return // cycle
	}
	visited[ref.Num] = true
	obj, ok := objects[ref.Num]
	if !ok {
		return // dangling reference — skip
	}
	nodeDict, ok := obj.Value.(pdfDict)
	if !ok {
		return
	}

	// Any attribute present on this node overrides the value inherited from
	// ancestors for this subtree. Siblings are unaffected because inherited
	// is passed by value.
	if v, ok := nodeDict["/Resources"]; ok {
		inherited.resources = v
	}
	if v, ok := nodeDict["/MediaBox"]; ok {
		inherited.mediaBox = v
	}
	if v, ok := nodeDict["/CropBox"]; ok {
		inherited.cropBox = v
	}
	if v, ok := nodeDict["/Rotate"]; ok {
		inherited.rotate = v
	}

	// A node with a /Kids array is an intermediate node (even if /Type is
	// missing or wrong); recurse into each kid, skipping any that fail.
	//
	// /Kids may itself be an indirect reference (ISO 32000-1 §7.3.10 allows
	// any dictionary value to be one); Oracle Reports emits page trees this
	// way, so resolve before asserting.
	if kids, ok := resolveRefToArray(objects, nodeDict["/Kids"]); ok {
		for _, kid := range kids {
			walkPageTreeRec(objects, kid, inherited, result, visited, depth+1)
		}
		return
	}

	// Leaf: treat /Page (or an untyped leaf) as a page. A leaf with a wrong
	// /Type (e.g. /Pages, seen in the wild) still counts as a page when it
	// carries /Contents — viewers identify pages structurally, not by /Type.
	// The /Type is normalized to /Page so the structural-node cleanup after
	// open doesn't drop it and the writer emits a conformant dict.
	switch dictGetName(nodeDict, "/Type") {
	case "/Page", "":
	default:
		if _, has := nodeDict["/Contents"]; !has {
			return
		}
		nodeDict["/Type"] = pdfName("/Page")
	}
	setIfMissing(nodeDict, "/Resources", inherited.resources)
	setIfMissing(nodeDict, "/MediaBox", inherited.mediaBox)
	setIfMissing(nodeDict, "/CropBox", inherited.cropBox)
	setIfMissing(nodeDict, "/Rotate", inherited.rotate)
	*result = append(*result, obj)
}

func setIfMissing(d pdfDict, key string, v pdfValue) {
	if v == nil {
		return
	}
	if _, has := d[key]; has {
		return
	}
	d[key] = v
}

// extractInfo reads the /Info dictionary from the trailer, resolving the reference.
// Returns nil if no /Info entry is present.
func extractInfo(objects map[int]*pdfObject, trailer pdfDict) pdfDict {
	infoVal, ok := trailer["/Info"]
	if !ok {
		return nil
	}
	ref, ok := infoVal.(pdfRef)
	if !ok {
		return nil
	}
	obj, ok := objects[ref.Num]
	if !ok {
		return nil
	}
	d, ok := obj.Value.(pdfDict)
	if !ok {
		return nil
	}
	return d
}

// refersTo reports whether the catalog or any object refers to object num. A
// cross-reference stream does not count: its dictionary is the trailer.
func refersTo(objects map[int]*pdfObject, catalog pdfDict, num int) bool {
	stack := []pdfValue{catalog}
	for _, obj := range objects {
		if st, ok := obj.Value.(*pdfStream); ok && dictGetName(st.Dict, "/Type") == "/XRef" {
			continue
		}
		stack = append(stack, obj.Value)
	}
	for len(stack) > 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch val := v.(type) {
		case pdfRef:
			if val.Num == num {
				return true
			}
		case pdfDict:
			for _, x := range val {
				stack = append(stack, x)
			}
		case pdfArray:
			stack = append(stack, val...)
		case *pdfStream:
			stack = append(stack, val.Dict)
		}
	}
	return false
}

// extractCatalog resolves the /Root reference from the trailer.
func extractCatalog(objects map[int]*pdfObject, trailer pdfDict) (pdfDict, error) {
	rootVal, ok := trailer["/Root"]
	if !ok {
		return nil, fmt.Errorf("trailer missing /Root")
	}
	ref, ok := rootVal.(pdfRef)
	if !ok {
		return nil, fmt.Errorf("/Root is not a ref")
	}
	obj, ok := objects[ref.Num]
	if !ok {
		return nil, fmt.Errorf("/Root object %d not found", ref.Num)
	}
	d, ok := obj.Value.(pdfDict)
	if !ok {
		return nil, fmt.Errorf("/Root object %d is not a dict", ref.Num)
	}
	return d, nil
}

// maxObjectID returns the largest object ID in the map.
func maxObjectID(objects map[int]*pdfObject) int {
	max := 0
	for id := range objects {
		if id > max {
			max = id
		}
	}
	return max
}

// collectPageDeps returns a map of all objects needed to render page,
// including the page object itself. Skips /Pages, /Catalog, and /Page nodes
// reached transitively (e.g. via link annotations).
func collectPageDeps(objects map[int]*pdfObject, page *pdfObject) map[int]*pdfObject {
	deps := make(map[int]*pdfObject)
	visited := make(map[int]bool)
	// Add the page itself directly (skip the type guard in collectObjDeps).
	deps[page.Num] = page
	visited[page.Num] = true
	// Its /Parent names the old page-tree node, whose number the next new
	// object may have taken (see collectReachableIDs).
	if d, ok := page.Value.(pdfDict); ok {
		for k, v := range d {
			if k != "/Parent" {
				collectValueDepsDoc(objects, v, deps, visited)
			}
		}
	}
	return deps
}

func collectObjDeps(objects map[int]*pdfObject, num int, deps map[int]*pdfObject, visited map[int]bool) {
	collectValueDepsDoc(objects, pdfRef{Num: num}, deps, visited)
}

// collectValueDepsDoc walks v's PARSED structure only — dict values,
// array elements, a stream's own dict — never a stream's decoded DATA
// bytes (pdf-go-2apc / GHSA-696v-26w4-39vc). A content stream (or any
// other stream's data: a font program, an image, compressed bytes) is
// not PDF syntax; it references resources (fonts, images, nested forms)
// by NAME through /Resources, never by an indirect "N G R" reference
// embedded directly in its bytes. Earlier code also regex-scanned a
// stream's data for anything shaped like "N G R" and treated every
// match as a real dependency — but that shape can appear in ordinary
// page TEXT by pure coincidence (a price list, a cross-reference in the
// prose, a part number), and Extract/Split then pulled in a whole
// unrelated object (confirmed reachable: another page's own content
// stream, confidentiality-impacting for a document split one page per
// recipient) that the page never actually used.
func collectValueDepsDoc(objects map[int]*pdfObject, v pdfValue, deps map[int]*pdfObject, visited map[int]bool) {
	valueWalk{objects: objects, follow: func(num int, obj *pdfObject) bool {
		if visited[num] {
			return false
		}
		// Skip page-tree structural nodes — they are rebuilt by the writer.
		if d, ok := obj.Value.(pdfDict); ok {
			switch dictGetName(d, "/Type") {
			case "/Pages", "/Catalog", "/Page":
				return false
			}
		}
		visited[num] = true
		deps[num] = obj
		return true
	}}.run(v)
}

// maxDirectDepth bounds how deep the walks over direct values go. The
// parser stops at maxValueNesting; only a value containing itself goes
// deeper, and a walk stops there rather than overflow the stack
// (GHSA-rjcr-8c3j-4jpm).
const maxDirectDepth = 4 * maxValueNesting

// valueWalk goes through a value and, through a reference, the object it
// names when follow says so, with a stack of its own: going one call deeper
// at every reference, a chain of objects each naming the next ended the
// process when the stack ran out, which cannot be recovered
// (GHSA-47rr-m6qm-r2rh). skip, when set, leaves out an entry of a
// dictionary. The order is not the order of a recursive walk; what is
// reached is the same.
type valueWalk struct {
	objects map[int]*pdfObject
	follow  func(num int, obj *pdfObject) bool
	skip    func(dict pdfDict, key string) bool
}

func (w valueWalk) run(v pdfValue) {
	type item struct {
		v     pdfValue
		depth int
	}
	stack := []item{{v, 0}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.depth > maxDirectDepth {
			continue
		}
		switch val := it.v.(type) {
		case pdfRef:
			if obj := w.objects[val.Num]; obj != nil && w.follow(val.Num, obj) {
				stack = append(stack, item{obj.Value, 0})
			}
		case pdfDict:
			for k, dv := range val {
				if w.skip == nil || !w.skip(val, k) {
					stack = append(stack, item{dv, it.depth + 1})
				}
			}
		case pdfArray:
			for _, av := range val {
				stack = append(stack, item{av, it.depth + 1})
			}
		case *pdfStream:
			for _, dv := range val.Dict {
				stack = append(stack, item{dv, it.depth + 1})
			}
		}
	}
}

// collectReachableIDs returns the set of object IDs reachable from the given root objects.
// Used by RemoveUnusedObjects to identify orphaned objects.
func collectReachableIDs(objects map[int]*pdfObject, roots []*pdfObject) map[int]bool {
	visited := make(map[int]bool)
	for _, root := range roots {
		visited[root.Num] = true
		// A page's own /Parent names the old page-tree node, which the writer
		// replaces; on a reopened file its number is free and the next new
		// object takes it, so following it would keep that object alive.
		if dict, ok := root.Value.(pdfDict); ok {
			for k, v := range dict {
				if k != "/Parent" {
					markReachable(objects, v, visited)
				}
			}
			continue
		}
		markReachable(objects, root.Value, visited)
	}
	return visited
}

// markReachable walks v's PARSED structure only — see collectValueDepsDoc's
// doc comment (pdf-go-2apc / GHSA-696v-26w4-39vc): a stream's decoded DATA
// bytes are never scanned for reference-shaped digit sequences. Before
// this, RemoveUnusedObjects kept a genuinely dead object alive forever
// whenever its number happened to appear, by pure coincidence, inside
// some unrelated stream's own text/binary data.
func markReachable(objects map[int]*pdfObject, v pdfValue, visited map[int]bool) {
	valueWalk{objects: objects, follow: func(num int, _ *pdfObject) bool {
		if visited[num] {
			return false
		}
		visited[num] = true
		return true
	}}.run(v)
}

// cloneObjects returns a new objects map with every *pdfObject deep-copied.
// Dicts, arrays, streams, and byte-slice strings are recursively duplicated;
// mutations on the returned map do not affect the input and vice versa.
// Used by Split and Extract so that the returned documents are independent
// of the parent, as their API contracts claim.
func cloneObjects(in map[int]*pdfObject) map[int]*pdfObject {
	out := make(map[int]*pdfObject, len(in))
	for id, obj := range in {
		out[id] = &pdfObject{
			Num:   obj.Num,
			Gen:   obj.Gen,
			Value: deepCopyValue(obj.Value),
		}
	}
	return out
}

// deepCopyValue recursively copies v so the result shares no mutable state
// with the original. Immutable kinds (int, float, bool, pdfName, pdfRef,
// pdfNull, string) are returned unchanged.
func deepCopyValue(v pdfValue) pdfValue {
	return deepCopyDepth(v, 0)
}

// deepCopyDepth is deepCopyValue below maxDirectDepth; deeper, a value can
// only be one containing itself, and the copy ends in null there.
func deepCopyDepth(v pdfValue, depth int) pdfValue {
	if depth > maxDirectDepth {
		return pdfNull{}
	}
	switch val := v.(type) {
	case pdfDict:
		out := make(pdfDict, len(val))
		for k, vv := range val {
			out[k] = deepCopyDepth(vv, depth+1)
		}
		return out
	case pdfArray:
		out := make(pdfArray, len(val))
		for i, vv := range val {
			out[i] = deepCopyDepth(vv, depth+1)
		}
		return out
	case *pdfStream:
		nd := make(pdfDict, len(val.Dict))
		for k, dv := range val.Dict {
			nd[k] = deepCopyDepth(dv, depth+1)
		}
		data := append([]byte(nil), val.Data...)
		return &pdfStream{Dict: nd, Data: data, Decoded: val.Decoded, lazy: val.lazy}
	case pdfHexString:
		return append(pdfHexString(nil), val...)
	case pdfRef, pdfDirectRef, pdfName, pdfNull, int, float64, bool:
		// Value-typed kinds: returning by value is already a copy.
		return v
	}
	return v
}

// rewriteRefs returns a deep copy of v with all pdfRef IDs translated
// through idMap. Objects whose IDs are not in idMap are left as-is. A
// stream's decoded DATA bytes are copied verbatim, never rewritten (see
// collectValueDepsDoc's doc comment, pdf-go-2apc / GHSA-696v-26w4-39vc):
// content streams name resources through /Resources, never via a raw
// "N G R" embedded in their own bytes, so there is nothing in stream
// data that this remap could ever legitimately need to touch. Before
// this, Append silently rewrote the APPENDED document's own visible text
// (or font/image binary data) whenever it happened to contain a
// reference-shaped digit sequence naming one of ITS OWN real objects,
// which then got renumbered out from under it — an integrity bug, and
// nondeterministic besides (the replacement numbers depend on whatever
// the target document's own object count happened to be).
func rewriteRefs(v pdfValue, idMap map[int]int) pdfValue {
	return remapRefs(v, idMap, false)
}

// importRefs is rewriteRefs for a graph copied into another document: a
// reference idMap has no entry for names an object the source does not
// have, which is null (ISO 32000-1 §7.3.10); kept as it was it would name
// whatever the target holds under that number (GitHub issue #26 point 4).
func importRefs(v pdfValue, idMap map[int]int) pdfValue {
	return remapRefs(v, idMap, true)
}

func remapRefs(v pdfValue, idMap map[int]int, nullMissing bool) pdfValue {
	switch val := v.(type) {
	case pdfRef:
		if newID, ok := idMap[val.Num]; ok {
			// The object is written under its new number as generation 0
			// (GitHub issue #29: the source's generation was kept).
			return pdfRef{Num: newID}
		}
		if nullMissing {
			return pdfNull{}
		}
		return val
	case pdfDict:
		nd := make(pdfDict, len(val))
		for k, dv := range val {
			nd[k] = remapRefs(dv, idMap, nullMissing)
		}
		return nd
	case pdfArray:
		na := make(pdfArray, len(val))
		for i, av := range val {
			na[i] = remapRefs(av, idMap, nullMissing)
		}
		return na
	case *pdfStream:
		nd := make(pdfDict, len(val.Dict))
		for k, dv := range val.Dict {
			nd[k] = remapRefs(dv, idMap, nullMissing)
		}
		data := append([]byte(nil), val.Data...)
		return &pdfStream{Dict: nd, Data: data, Decoded: val.Decoded, lazy: val.lazy}
	}
	return v
}

// resolveRef follows one level of indirection if v is a pdfRef.
func resolveRef(objects map[int]*pdfObject, v pdfValue) pdfValue {
	ref, ok := v.(pdfRef)
	if !ok {
		return v
	}
	obj, ok := objects[ref.Num]
	if !ok {
		return v
	}
	return obj.Value
}

// maxRefChain bounds resolveRefChain.
const maxRefChain = 32

// resolveRefChain follows references until it reaches a value that is not
// one. An object whose value is itself a reference is unusual but parses; a
// file whose objects name one another in a ring would otherwise be followed
// forever. A chain longer than maxRefChain resolves to nil.
func resolveRefChain(objects map[int]*pdfObject, v pdfValue) pdfValue {
	for range maxRefChain {
		ref, ok := v.(pdfRef)
		if !ok {
			return v
		}
		obj, ok := objects[ref.Num]
		if !ok {
			return nil
		}
		v = obj.Value
	}
	if _, ok := v.(pdfRef); ok {
		return nil
	}
	return v
}

// resolveRefToDict resolves v to a pdfDict, following a ref if needed.
func resolveRefToDict(objects map[int]*pdfObject, v pdfValue) (pdfDict, bool) {
	rv := resolveRef(objects, v)
	d, ok := rv.(pdfDict)
	return d, ok
}

// resolveRefToArray resolves v to a pdfArray, following a ref if needed.
func resolveRefToArray(objects map[int]*pdfObject, v pdfValue) (pdfArray, bool) {
	rv := resolveRef(objects, v)
	a, ok := rv.(pdfArray)
	return a, ok
}
