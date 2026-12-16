// SPDX-License-Identifier: MIT

package asposepdf

// What a deleted page leaves outside itself. Its content goes with it
// (unlinkPage), but two trees of the catalog name what was on it and stay in
// use: the logical structure, whose elements carry the text standing for the
// page's content (/Alt, /ActualText, /E, /T), and the interactive form,
// whose fields carry the values of the widgets that were on the page.
//
// Neither is done by the call that deletes the page: each takes a walk over
// the whole tree, and a walk per call made deleting the pages of a document
// one by one quadratic. The call records what the page had (noteGonePage,
// noteGoneWidgets). The fields go when the form is next read, or before a
// save (dropGoneFields): Form must not list a field of a page that is gone.
// The structure is pruned when what was unlinked is dropped (pruneStructure,
// before a save).

// pagesGone is what the pages and annotations deleted since the structure
// tree was last pruned had that the tree may name. A page replaced by a
// picture of it (unlinkPageContent) is among the pages too, though its object
// and its annotations stay.
type pagesGone struct {
	pages  map[int]bool // the page objects
	annots map[int]bool // the annotations: the pages' and those deleted by themselves
	keys   map[int]bool // their /StructParents and /StructParent: keys of the parent tree
	// The object references to an image or a form its page no longer draws, by
	// dictIdentity: another page may draw it still, with a reference of its own.
	refs map[string]pdfDict
}

// goneRecord returns the record pruneStructure works from, or nil for a
// document with no structure tree, which needs none.
func (d *Document) goneRecord() *pagesGone {
	if _, tagged := d.catalog["/StructTreeRoot"]; !tagged {
		return nil
	}
	if d.gone == nil {
		d.gone = &pagesGone{pages: map[int]bool{}, annots: map[int]bool{}, keys: map[int]bool{}, refs: map[string]pdfDict{}}
	}
	return d.gone
}

// noteGonePage records a deleted page for pruneStructure.
func (d *Document) noteGonePage(page *pdfObject) {
	gone := d.goneRecord()
	if gone == nil {
		return
	}
	gone.pages[page.Num] = true
	dict, _ := page.Value.(pdfDict)
	d.eachStructKey(dict, func(annot, key int, isKey bool) {
		if annot != 0 {
			gone.annots[annot] = true
		}
		if isKey {
			gone.keys[key] = true
		}
	})
}

// dropAnnotation deletes the object of an annotation or a form field that a
// call took off its page, with what only it used: its appearance streams,
// the file it attached. In a tagged document it is recorded for
// pruneStructure: an element may refer to it, and the parent tree has an
// entry under its key.
func (d *Document) dropAnnotation(num int) {
	obj, ok := d.objects[num]
	if !ok {
		return
	}
	if gone := d.goneRecord(); gone != nil {
		gone.annots[num] = true
		dict, _ := obj.Value.(pdfDict)
		if key, ok := resolveRef(d.objects, dict["/StructParent"]).(int); ok {
			gone.keys[key] = true
		}
	}
	if dict, ok := obj.Value.(pdfDict); ok && dict["/AP"] != nil {
		d.unlinkedAnnots = append(d.unlinkedAnnots, takenOut{dict, d.nextID})
	}
	d.unlink(obj.Value)
	delete(d.objects, num)
}

// eachStructKey calls fn for the page's key of the parent tree (annot 0) and
// for each annotation the page lists, with its key when it has one.
func (d *Document) eachStructKey(page pdfDict, fn func(annot, key int, isKey bool)) {
	if key, ok := resolveRef(d.objects, page["/StructParents"]).(int); ok {
		fn(0, key, true)
	}
	annots, _ := resolveRefToArray(d.objects, page["/Annots"])
	for _, a := range annots {
		ref, ok := a.(pdfRef)
		if !ok {
			continue
		}
		dict, _ := resolveRefToDict(d.objects, ref)
		key, isKey := resolveRef(d.objects, dict["/StructParent"]).(int)
		fn(ref.Num, key, isKey)
	}
}

// structDepth bounds the nesting of structure elements that is pruned, and
// treeDepth that of a number or name tree: a file can nest either without
// end, and what lies deeper is left as it is.
const (
	structDepth = 256
	treeDepth   = 64
)

// pruneStructure takes out of the structure tree what stood for the content
// of the pages deleted since it last ran: the references to their marked
// content and to their annotations, the elements left with nothing by that,
// and their entries in the parent tree and the ID tree.
//
// An element with content on a page that stays is kept, with whatever text
// it carries for all of it.
func (d *Document) pruneStructure() {
	d.goneMu.Lock() // the checks that read the structure call it too
	defer d.goneMu.Unlock()
	gone := d.gone
	if gone == nil {
		return
	}
	d.gone = nil
	root, ok := resolveRefToDict(d.objects, d.catalog["/StructTreeRoot"])
	if !ok {
		return
	}
	// What a page that stays lists or uses as its key is not gone: a page
	// may list an annotation another page listed too.
	for _, p := range d.pages {
		dict, _ := p.Value.(pdfDict)
		d.eachStructKey(dict, func(annot, key int, isKey bool) {
			delete(gone.annots, annot)
			if isKey {
				delete(gone.keys, key)
			}
		})
	}

	pr := &structPruner{d: d, gone: gone, removed: map[int]bool{}, seen: map[string]bool{}}
	if d.tagged != nil {
		// Root, the handle every call of this session starts from, stays
		// whatever it is left with.
		pr.fixed = dictIdentity(d.tagged.root.dict)
	}
	pr.kids(root, false, 0)
	d.dropElements(pr.removed)

	if d.tagged != nil {
		d.tagged.forget(gone)
	} else if tree, ok := resolveRefToDict(d.objects, root["/ParentTree"]); ok {
		d.filterTree(tree, "/Nums", func(k, v pdfValue) bool {
			if key, ok := k.(int); ok && gone.keys[key] {
				d.unlink(v)
				return false
			}
			if ref, ok := v.(pdfRef); ok && pr.removed[ref.Num] {
				return false
			}
			// A page's elements by marked-content id, or a form's.
			if arr, ok := resolveRefToArray(d.objects, v); ok {
				scrubbed, left := false, false
				for i, item := range arr {
					if ref, ok := item.(pdfRef); ok && pr.removed[ref.Num] {
						arr[i] = pdfNull{}
						scrubbed = true
					} else if _, null := item.(pdfNull); !null {
						left = true
					}
				}
				if scrubbed && !left {
					// Every element it named went. No record has the key of a
					// form drawn on the deleted pages, and this is its entry.
					d.unlink(v)
					return false
				}
			}
			return true
		}, map[string]bool{}, 0)
	}
	if tree, ok := resolveRefToDict(d.objects, root["/IDTree"]); ok && len(pr.removed) > 0 {
		d.filterTree(tree, "/Names", func(_, v pdfValue) bool {
			ref, ok := v.(pdfRef)
			return !ok || !pr.removed[ref.Num]
		}, map[string]bool{}, 0)
	}
}

// dropElements deletes the objects of structure elements that are out of the
// tree. A bookmark (/SE) or a structure destination (/SD) may still name one,
// and through it the element stayed in use, with its text and, by its /P, the
// tree above it. The bookmark loses its /SE; any other reference is written
// as one to no object, as one to a deleted page is.
func (d *Document) dropElements(nums map[int]bool) {
	if len(nums) == 0 {
		return
	}
	for num := range nums {
		if obj, ok := d.objects[num]; ok {
			d.unlink(obj.Value)
			delete(d.objects, num)
		}
	}
	for _, obj := range d.objects {
		if item, ok := obj.Value.(pdfDict); ok {
			if e, ok := item["/SE"].(pdfRef); ok && nums[e.Num] {
				delete(item, "/SE")
			}
		}
	}
}

type structPruner struct {
	d       *Document
	gone    *pagesGone
	removed map[int]bool // the elements taken out that were objects
	// seen has the elements visited, and for each whether it was taken out:
	// a damaged tree may name an element more than once, or under itself.
	seen  map[string]bool
	fixed string // the element never taken out
}

// kids takes out of e's /K what was on the deleted pages. onGone says e's own
// /Pg is one of them. It reports whether anything went, and whether e is left
// with no kids.
func (pr *structPruner) kids(e pdfDict, onGone bool, depth int) (lost, empty bool) {
	d := pr.d
	k, has := e["/K"]
	if !has {
		return false, true
	}
	arr, ok := resolveRef(d.objects, k).(pdfArray)
	if !ok {
		// One kid, written in place of the array.
		if !pr.kidGone(k, onGone, depth) {
			return false, false
		}
		d.unlink(k)
		delete(e, "/K")
		return true, true
	}
	kept := make(pdfArray, 0, len(arr))
	for _, kid := range arr {
		if pr.kidGone(kid, onGone, depth) {
			d.unlink(kid)
			continue
		}
		kept = append(kept, kid)
	}
	if len(kept) < len(arr) {
		d.setEntry(e, "/K", kept)
	}
	return len(kept) < len(arr), len(kept) == 0
}

// kidGone reports whether a kid of a structure element stood for content of
// a deleted page only: a marked-content id on the element's page, a
// marked-content or object reference there, or an element left with nothing.
// onGone says the page of the element holding the kid is gone; a kid that
// names no page of its own is on that one.
func (pr *structPruner) kidGone(kid pdfValue, onGone bool, depth int) bool {
	if _, mcid := kid.(int); mcid {
		return onGone
	}
	d := pr.d
	dict, ok := resolveRefToDict(d.objects, kid)
	if !ok {
		return false
	}
	if page, ok := dict["/Pg"].(pdfRef); ok {
		onGone = pr.gone.pages[page.Num]
	}
	switch dictGetName(dict, "/Type") {
	case "/MCR":
		return onGone
	case "/OBJR":
		obj, _ := dict["/Obj"].(pdfRef)
		if pr.gone.annots[obj.Num] || pr.gone.refs[dictIdentity(dict)] != nil {
			return true
		}
		// An XObject drawn on the page; an annotation is on the page that
		// lists it, whatever /Pg says.
		if _, drawn := resolveRef(d.objects, obj).(*pdfStream); drawn && onGone {
			return true
		}
		if onGone {
			pr.dropPage(dict)
		}
		return false
	}
	if _, elem := dict["/S"]; !elem || depth >= structDepth {
		return false
	}
	id := dictIdentity(dict)
	if out, visited := pr.seen[id]; visited {
		return out
	}
	pr.seen[id] = false
	lost, empty := pr.kids(dict, onGone, depth+1)
	// With nothing left: an element that lost what it had, or one that only
	// named the page. One that was empty and named no page stays.
	if empty && (lost || onGone) && id != pr.fixed {
		if ref, ok := kid.(pdfRef); ok {
			pr.removed[ref.Num] = true
		}
		pr.seen[id] = true
		return true
	}
	if onGone {
		pr.dropPage(dict)
	}
	return false
}

// dropPage deletes the /Pg of a kid that stays when it names no object any
// more. A page replaced by its picture is still there.
func (pr *structPruner) dropPage(dict pdfDict) {
	if page, ok := dict["/Pg"].(pdfRef); ok && pr.d.objects[page.Num] == nil {
		delete(dict, "/Pg")
	}
}

// setEntry stores v as dict's entry, in the object the entry names when it
// names one.
func (d *Document) setEntry(dict pdfDict, key string, v pdfValue) {
	if ref, ok := dict[key].(pdfRef); ok {
		if obj, ok := d.objects[ref.Num]; ok {
			obj.Value = v
			return
		}
	}
	dict[key] = v
}

// filterTree takes out of a number or name tree, in place, the pairs keep
// refuses. pairs is the entry a leaf holds them in, /Nums or /Names. A node
// left with nothing goes from its parent, and the /Limits of the nodes that
// lost something are set to what they hold. It reports whether the node is
// left with nothing, and whether anything under it went.
//
// The tree is edited where it is, and not written anew as one array: PDF/A-1
// bounds the length of an array, which is what such a tree is split for.
func (d *Document) filterTree(node pdfDict, pairs string, keep func(key, value pdfValue) bool, seen map[string]bool, depth int) (empty, changed bool) {
	var first, last pdfValue
	count := 0
	if arr, ok := resolveRefToArray(d.objects, node[pairs]); ok {
		kept := make(pdfArray, 0, len(arr))
		for i := 0; i+1 < len(arr); i += 2 {
			if keep(arr[i], arr[i+1]) {
				kept = append(kept, arr[i], arr[i+1])
			} else {
				changed = true
			}
		}
		if changed {
			d.setEntry(node, pairs, kept)
		}
		if count = len(kept); count > 0 {
			first, last = kept[0], kept[count-2]
		}
	}
	if kids, ok := resolveRefToArray(d.objects, node["/Kids"]); ok {
		kept := make(pdfArray, 0, len(kids))
		for _, kid := range kids {
			sub, ok := resolveRefToDict(d.objects, kid)
			if id := dictIdentity(sub); ok && depth < treeDepth && !seen[id] {
				seen[id] = true
				subEmpty, subChanged := d.filterTree(sub, pairs, keep, seen, depth+1)
				changed = changed || subChanged
				if subEmpty {
					d.unlink(kid)
					continue
				}
				if limits, ok := resolveRefToArray(d.objects, sub["/Limits"]); ok && len(limits) == 2 {
					if first == nil {
						first = limits[0]
					}
					last = limits[1]
				}
			}
			kept = append(kept, kid)
		}
		if len(kept) < len(kids) {
			changed = true
			d.setEntry(node, "/Kids", kept)
		}
		count += len(kept)
	}
	if depth == 0 {
		if _, kids := node["/Kids"]; kids && count == 0 && changed {
			// The root holds the pairs itself when there are none.
			d.unlink(node["/Kids"])
			delete(node, "/Kids")
			node[pairs] = pdfArray{}
		}
	} else if changed && first != nil {
		node["/Limits"] = pdfArray{first, last}
	}
	return count == 0, changed
}

// noteGoneWidgets records the form widgets a deleted page listed, for
// dropGoneFields.
func (d *Document) noteGoneWidgets(page *pdfObject) {
	if _, form := d.catalog["/AcroForm"]; !form {
		return
	}
	dict, _ := page.Value.(pdfDict)
	annots, _ := resolveRefToArray(d.objects, dict["/Annots"])
	for _, a := range annots {
		ref, ok := a.(pdfRef)
		if !ok {
			continue
		}
		if w, ok := resolveRefToDict(d.objects, ref); ok && isFieldWidget(w) {
			if d.goneWidgets == nil {
				d.goneWidgets = map[int]bool{}
			}
			d.goneWidgets[ref.Num] = true
		}
	}
}

// dropGoneFields takes out of the interactive form the widgets that were on
// the pages deleted since it last ran, and the fields left with none by
// that: a field whose only widgets were there is not shown anywhere, and its
// value was saved with the file. A field that had no widget before stays.
//
// Whatever reads the form calls it first (Form, the signatures, a save), so
// it takes the lock: reading a document from several goroutines is allowed.
func (d *Document) dropGoneFields() {
	d.goneMu.Lock()
	defer d.goneMu.Unlock()
	gone := d.goneWidgets
	if len(gone) == 0 {
		return
	}
	d.goneWidgets = nil
	form, ok := resolveRefToDict(d.objects, d.catalog["/AcroForm"])
	if !ok {
		return
	}
	fields, ok := resolveRefToArray(d.objects, form["/Fields"])
	if !ok {
		return
	}
	// A widget a page that stays lists too is not gone.
	for _, p := range d.pages {
		dict, _ := p.Value.(pdfDict)
		annots, _ := resolveRefToArray(d.objects, dict["/Annots"])
		for _, a := range annots {
			if ref, ok := a.(pdfRef); ok {
				delete(gone, ref.Num)
			}
		}
	}
	if len(gone) == 0 {
		return
	}
	removed := map[int]bool{}
	d.setEntry(form, "/Fields", d.fieldsLeft(fields, gone, removed, map[string]bool{}, 0))
	// The calculation order names fields too.
	if order, ok := resolveRefToArray(d.objects, form["/CO"]); ok {
		d.setEntry(form, "/CO", spliceRefs(order, removed))
	}
}

// isFieldWidget reports whether an annotation is the widget of a form field.
func isFieldWidget(annot pdfDict) bool {
	if dictGetName(annot, "/Subtype") == "/Widget" {
		return true
	}
	_, field := annot["/FT"]
	return field
}

// fieldsLeft returns the fields of a /Fields or /Kids array without the
// widgets in gone and the fields left with no widget by their going, which it
// records in removed. Like walkField, it follows the /Kids of a field once.
func (d *Document) fieldsLeft(fields pdfArray, gone, removed map[int]bool, seen map[string]bool, depth int) pdfArray {
	kept := make(pdfArray, 0, len(fields))
	for _, item := range fields {
		ref, isRef := item.(pdfRef)
		if isRef && gone[ref.Num] {
			// A widget, or a field that is its own widget. It is unlinked
			// with the page that listed it.
			removed[ref.Num] = true
			continue
		}
		dict, _ := resolveRefToDict(d.objects, item)
		kids, _ := resolveRefToArray(d.objects, dict["/Kids"])
		if len(kids) > 0 && depth < treeDepth && !seen[dictIdentity(dict)] {
			seen[dictIdentity(dict)] = true
			left := d.fieldsLeft(kids, gone, removed, seen, depth+1)
			if len(left) == 0 {
				if isRef {
					removed[ref.Num] = true
				}
				d.unlink(item)
				continue
			}
			if len(left) < len(kids) {
				d.setEntry(dict, "/Kids", left)
			}
		}
		kept = append(kept, item)
	}
	return kept
}
