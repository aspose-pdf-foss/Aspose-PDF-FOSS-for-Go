// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"maps"
	"sort"
)

// What a call takes out of the document (a page, a metadata stream, an
// attachment, the value a catalog entry had) must leave it with what that
// value alone kept in use: the writer saves every object the document holds,
// used or not, so the saved file would still carry what the caller removed.
//
// The call only records the objects the value named (unlink); they are
// dropped by dropUnlinked, which every writer runs first. Finding out what
// else still uses an object takes a walk over the whole document, and a walk
// per call made deleting the pages or the annotations of a large document
// one by one quadratic.
//
// Document.unlinked maps the number of each such object to the document's
// next object number at the time (the latest, for one named twice). Nothing
// numbered from there on was part of what was removed: a reference in a file
// may name an object the file does not have, and an object made later can
// get that number. What is kept is numbers, not the values: a tree written
// anew on every call (the attachments, the scripts) would otherwise keep
// every earlier state of itself until the next save.

// unlink records what the values a call has taken out of the document name.
// What that reaches and nothing else in the document uses is dropped before
// the next save.
func (d *Document) unlink(values ...pdfValue) {
	for _, v := range values {
		d.unlinkBelow(v, d.nextID, 0)
	}
}

// takeOut deletes entries of a dictionary that is in the document and unlinks
// their values. It returns how many there were.
func (d *Document) takeOut(dict pdfDict, keys ...string) int {
	n := 0
	for _, key := range keys {
		if v, ok := dict[key]; ok {
			d.unlink(v)
			delete(dict, key)
			n++
		}
	}
	return n
}

// unlinkDepth bounds the nesting of a value written in place.
const unlinkDepth = 64

// unlinkBelow is unlink of a value taken out when the document's next object
// was to have the number limit.
func (d *Document) unlinkBelow(v pdfValue, limit, depth int) {
	if depth > unlinkDepth {
		return
	}
	switch val := v.(type) {
	case pdfRef:
		if d.unlinked == nil {
			d.unlinked = map[int]int{}
		}
		d.unlinked[val.Num] = max(limit, d.unlinked[val.Num])
	case pdfDict:
		for _, dv := range val {
			d.unlinkBelow(dv, limit, depth+1)
		}
	case pdfArray:
		for _, av := range val {
			d.unlinkBelow(av, limit, depth+1)
		}
	case *pdfStream:
		d.unlinkBelow(val.Dict, limit, depth+1)
	}
}

// unlinkPage takes a page that is no longer among d.pages out of the
// document. The page object goes at once: a bookmark, a link, a named
// destination or a structure element may still name it, and through it the
// page's content stayed in use for good, RemoveUnusedObjects included. Such a
// reference is written as one to no object, which is the null object.
func (d *Document) unlinkPage(page *pdfObject) {
	d.noteGonePage(page)
	d.noteGoneWidgets(page)
	if d.objects[page.Num] == page {
		delete(d.objects, page.Num)
	}
	dict, ok := page.Value.(pdfDict)
	if !ok {
		d.unlink(page.Value)
		return
	}
	d.unlinkedPages = append(d.unlinkedPages, takenOut{dict, d.nextID})
	// Not /Parent: it names the page-tree node of the file, which is not
	// among the objects, and whose number a new object may have taken.
	for k, v := range dict {
		if k != "/Parent" {
			d.unlink(v)
		}
	}
}

// unlinkPageContent takes what a page draws out of the document, for a call
// that puts a picture of the page in its place. It is unlinkPage for a page
// that stays, with its annotations: what other resources still list of what
// it drew goes, and what the structure tree holds for it, and what the page
// itself says of it: its thumbnail, a picture of the page as it was, its
// metadata, the private data of the program that made it, its viewports.
//
// The caller gives the page its new /Resources and /Contents.
func (d *Document) unlinkPageContent(page *pdfObject) {
	dict, ok := page.Value.(pdfDict)
	if !ok {
		return
	}
	was := maps.Clone(dict)
	delete(was, "/Annots")
	d.unlinkedPages = append(d.unlinkedPages, takenOut{was, d.nextID})
	if gone := d.goneRecord(); gone != nil {
		gone.pages[page.Num] = true
		if key, ok := resolveRef(d.objects, dict["/StructParents"]).(int); ok {
			gone.keys[key] = true
		}
	}
	d.takeOut(dict, "/Contents", "/Resources", "/Group", "/Thumb", "/StructParents",
		"/Metadata", "/PieceInfo", "/LastModified", "/SeparationInfo", "/VP", "/LGIDict")
}

// unlinkPages takes out the pages of removed that d.pages does not list any
// more: Reorder passes every page there was, and a page it repeated is still
// listed after one of its places is deleted.
func (d *Document) unlinkPages(removed []*pdfObject) {
	if len(removed) == 0 {
		return
	}
	var out []*pdfObject
	if len(removed) <= 4 {
		// Pages deleted one at a time: no map for each call.
		for i, p := range removed {
			if !containsPage(d.pages, p) && !containsPage(removed[:i], p) {
				out = append(out, p)
			}
		}
	} else {
		gone := make(map[*pdfObject]bool, len(removed))
		for _, p := range removed {
			gone[p] = true
		}
		for _, p := range d.pages {
			if gone[p] {
				delete(gone, p)
			}
		}
		for _, p := range removed {
			if gone[p] {
				delete(gone, p)
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		return
	}
	for _, p := range out {
		d.unlinkPage(p)
	}
}

func containsPage(pages []*pdfObject, page *pdfObject) bool {
	for _, p := range pages {
		if p == page {
			return true
		}
	}
	return false
}

// unlinkRebuilt takes out of the catalog the trees the writer builds anew
// once they were loaded into memory: the bookmarks (Outlines) and the named
// destinations (NamedDestinations). The ones read from the file are not the
// document's any more, and left where they were they were saved beside the
// new ones, removed entries included; with every named destination removed
// no new tree is written, and the old one brought them all back.
//
// It is done here, before a save, and not when the tree is loaded: loading
// happens on reading too, which must not change the document.
func (d *Document) unlinkRebuilt() {
	if d.catalog == nil {
		return
	}
	if d.outlinesRoot != nil {
		if v, ok := d.catalog["/Outlines"]; ok {
			d.unlink(v)
			delete(d.catalog, "/Outlines")
		}
	}
	if d.namedDests != nil {
		if v, ok := d.catalog["/Dests"]; ok {
			d.unlink(v)
			delete(d.catalog, "/Dests")
		}
		// The writer saves the names in a dictionary of its own, with the
		// new tree: one that is an object would be saved beside it, used by
		// nothing. The catalog holds it in place from here on.
		if ref, ok := d.catalog["/Names"].(pdfRef); ok {
			if names, ok := resolveRefToDict(d.objects, ref); ok {
				d.catalog["/Names"] = names
				d.unlink(ref)
			}
		}
		if names, ok := d.catalog["/Names"].(pdfDict); ok {
			if v, ok := names["/Dests"]; ok {
				d.unlink(v)
				delete(names, "/Dests")
			}
		}
	}
}

// tookOut reports whether a call has taken something out of the document that
// dropUnlinked has not dropped yet.
func (d *Document) tookOut() bool {
	return len(d.unlinked)+len(d.unlinkedPages)+len(d.unlinkedAnnots)+len(d.replaced) > 0
}

// dropUnusedLater is dropUnreachable for a call made once a page, such as
// removing a page's text or a table: the objects are dropped before the next
// save (dropUnlinked), those that nothing uses then. A walk over the whole
// document on every call made such calls over the pages of a document
// quadratic in the pages (GitHub issue #38 point 9). Unlike unlink, what the
// objects reach is not dropped with them: a form a live XForm handle places
// may be among it.
func (d *Document) dropUnusedLater(ids []int) {
	for _, id := range ids {
		if o := d.objects[id]; o != nil {
			if d.replaced == nil {
				d.replaced = map[int]*pdfObject{}
			}
			d.replaced[id] = o
		}
	}
}

// dropReplacedUnused drops what dropUnusedLater recorded that nothing in
// live uses, and no live XForm handle places. An object that is no longer
// the one recorded, its number taken by another, stays.
func (d *Document) dropReplacedUnused(live map[int]bool) int {
	if len(d.replaced) == 0 {
		return 0
	}
	keep := d.liveFormGraph()
	n := 0
	for id, o := range d.replaced {
		if !live[id] && !keep[id] && d.objects[id] == o {
			delete(d.objects, id)
			n++
		}
	}
	d.replaced = nil
	return n
}

// dropUnlinked deletes the objects that only what calls have taken out of
// the document (unlink) still used. It returns how many.
func (d *Document) dropUnlinked() int {
	d.dropMu.Lock()
	defer d.dropMu.Unlock()
	d.dropGoneFields()
	d.pruneStructure()
	d.unlinkRebuilt()
	if !d.tookOut() {
		return 0
	}
	// A font loaded in this session that only a removed page drew with goes
	// too, with the characters recorded for it; the next text drawn with it
	// embeds it again. One not used yet is not reached from what was removed.
	live := d.reachableIDs(false)
	if d.dropUndrawn(live) {
		live = d.reachableIDs(false)
	}
	pending := d.unlinked
	d.unlinked = nil
	// The record with the latest limit first: what it reaches is then marked
	// by the rule that takes the most, whatever else reaches it too, and the
	// outcome does not depend on the order of a map.
	nums := make([]int, 0, len(pending))
	for num := range pending {
		nums = append(nums, num)
	}
	sort.Slice(nums, func(i, j int) bool {
		if pending[nums[i]] != pending[nums[j]] {
			return pending[nums[i]] > pending[nums[j]]
		}
		return nums[i] < nums[j]
	})
	dead := map[int]bool{}
	for _, num := range nums {
		d.markUnlinked(pdfRef{Num: num}, pending[num], live, dead)
	}
	for id := range dead {
		delete(d.objects, id)
	}
	n := len(dead) + d.dropReplacedUnused(live)
	d.forgetLostFonts()
	return n
}

// forgetLostFonts clears what was recorded for the session fonts whose
// objects are gone: the glyphs were drawn on pages that are gone, and the
// next text drawn with such a font embeds it again (embeddedFont.objectID).
func (d *Document) forgetLostFonts() {
	for _, ef := range d.embeddedFonts {
		if ef != nil && !ef.present() {
			ef.forget()
		}
	}
}

// markUnlinked collects into dead the objects v reaches that are not live.
// It does not go through a live object: what that one reaches is live too.
func (d *Document) markUnlinked(v pdfValue, limit int, live, dead map[int]bool) {
	valueWalk{objects: d.objects, follow: func(num int, _ *pdfObject) bool {
		if num >= limit || live[num] || dead[num] {
			return false
		}
		dead[num] = true
		return true
	}, skip: func(dict pdfDict, key string, stream bool) bool {
		// A page's /Parent is not followed, as in unlinkPage.
		return !stream && key == "/Parent" && dictGetName(dict, "/Type") == "/Page"
	}}.run(v)
}

// errHandleObjectGone is the error of placing something whose object the
// document dropped: the only pages that used it were deleted, or
// RemoveUnusedObjects ran while nothing used it. Its handle used to place a
// reference to no object, and the page showed nothing there.
func errHandleObjectGone(what string) error {
	return fmt.Errorf("the %s is not in the document any more: nothing used it when the pages that did were deleted or unused objects were removed", what)
}

// reachableIDs returns the objects the document uses: those its pages and
// its catalog reach, the entries the writer rebuilds aside
// (catalogKeyRebuiltByWriter), and what the bookmarks loaded into memory
// still take from the file. With keepSessionFonts, also the fonts loaded
// into the document in this session, which no page may use yet.
func (d *Document) reachableIDs(keepSessionFonts bool) map[int]bool {
	reachable := collectReachableIDs(d.objects, d.pages)
	if keepSessionFonts {
		for _, ef := range d.embeddedFonts {
			if ef != nil && ef.present() {
				markReachable(d.objects, pdfRef{Num: ef.fontObjectID}, reachable)
			}
		}
	}
	for key, v := range d.catalog {
		if !catalogKeyRebuiltByWriter(d, key) {
			markReachable(d.objects, v, reachable)
		}
	}
	if d.outlinesRoot != nil {
		d.outlinesRoot.markFileValues(reachable)
	}
	return reachable
}
