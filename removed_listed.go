// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"reflect"
	"slices"
)

// What a page drew may be listed in other resources than the page's own: a
// dictionary several pages share names for each of them what the others draw,
// and a form or a pattern often has the dictionary of its page. A call that
// takes content off a page gives the page resources of its own, without what
// it no longer draws. The other dictionaries went on listing that, so a form
// with redacted text, a redacted image or the replacement text of a property
// list stayed in the file, in use as far as anyone could tell and drawn by
// nothing.
//
// While such a call runs (recordRemovals), what leaves the resources of the
// content it rewrites is recorded (unlist). At its end dropListed looks at
// what of that is still in the document: when nothing draws it, it is taken
// out of every resources dictionary that lists it. Another page that does
// draw it keeps it.
//
// A page or an annotation deleted whole leaves the same behind. Of them only
// the dictionary is recorded, and dropUndrawn looks at what they leave before
// the next save.

// entryKey says what an entry of a resources dictionary holds: an object, by
// its number, or a dictionary written in place, by itself.
type entryKey struct {
	num  int
	dict uintptr
}

// keyOfEntry returns the key of an entry's value; false for a value that is
// neither. Whoever keeps the key of a dictionary keeps the dictionary too.
func keyOfEntry(v pdfValue) (entryKey, bool) {
	switch v := v.(type) {
	case pdfRef:
		return entryKey{num: v.Num}, v.Num != 0
	case pdfDict:
		return entryKey{dict: dictID(v)}, v != nil
	}
	return entryKey{}, false
}

func dictID(d pdfDict) uintptr { return reflect.ValueOf(d).Pointer() }

// listedIn are the entries of a resources dictionary whose values a content
// stream draws or takes text from by name. Of the fonts that is the Type3
// ones, whose glyphs are content (see holdsContent).
var listedIn = []string{"/XObject", "/Pattern", "/Properties", "/ExtGState", "/Shading", "/Font"}

// holdsContent reports whether an entry of listedIn may be dropped when
// nothing draws it. A font of another type is left where it is listed: the
// /DA of an annotation may name it too.
func holdsContent(objects map[int]*pdfObject, kind string, v pdfValue) bool {
	if kind != "/Font" {
		return true
	}
	font, _ := resolveRefToDict(objects, v)
	return dictGetName(font, "/Subtype") == "/Type3"
}

// unlist records values that content a call rewrites named in its resources
// and does not name now.
func (d *Document) unlist(values ...pdfValue) {
	if d == nil || d.unlisted == nil {
		return
	}
	for _, v := range values {
		if key, ok := keyOfEntry(v); ok {
			d.unlisted[key] = v
		}
	}
}

// unlistDrawn records what a content stream draws, for one that a call takes
// off the page whole: an annotation's appearance, the cell of a pattern.
// inherited are the resources it uses when it has none.
func (d *Document) unlistDrawn(st *pdfStream, inherited pdfDict) {
	if d == nil || d.unlisted == nil || st == nil {
		return
	}
	w := newDrawnWalk(d.objects)
	w.stream(st, inherited, 0)
	for _, v := range w.drawn {
		d.unlist(v)
	}
}

// dropListed takes what is in gone (see unlist) and nothing draws out of the
// resources that list it, and then out of the document. sweep is for a call
// that drops everything unused at its end; another one leaves alone what a
// form the caller holds (XForm) may still place.
func (d *Document) dropListed(gone map[entryKey]pdfValue, sweep bool) {
	// What only the page used has left the document already, or will at the
	// next save. Nearly always that is all.
	if len(gone) == 0 {
		return
	}
	inUse := d.reachableIDs(false)
	for key := range gone {
		if key.num != 0 && (!inUse[key.num] || d.objects[key.num] == nil) {
			delete(gone, key)
		}
	}
	var held map[int]*pdfStream
	var canvases []pdfDict
	if !sweep {
		held, canvases = d.heldForms()
	}
	d.forgetDrawn(gone, inUse, held, canvases)
	if len(gone) == 0 {
		return
	}
	d.takeListed(gone)
	if sweep {
		d.sweepUnused()
		return
	}
	for key, v := range gone {
		if held[key.num] == nil {
			d.unlink(v)
		}
	}
}

// takeListed takes what is in gone out of every resources dictionary.
func (d *Document) takeListed(gone map[entryKey]pdfValue) {
	takeEntries(d.objects, d.catalog, gone, 0)
	for _, obj := range d.objects {
		takeEntries(d.objects, obj.Value, gone, 0)
	}
}

// takenOut is the dictionary of a page or an annotation a call deleted, and
// the number the document's next object was to have at the time (see
// Document.unlinked).
type takenOut struct {
	dict  pdfDict
	limit int
}

// unlinkListed is unlink for an entry a call took out of the resources of a
// page and may take out of others: those that list it and do not draw it are
// no reason to keep it.
func (d *Document) unlinkListed(v pdfValue) {
	d.unlink(v)
	if key, ok := keyOfEntry(v); ok {
		if d.unlinkedEntries == nil {
			d.unlinkedEntries = map[entryKey]takenEntry{}
		}
		d.unlinkedEntries[key] = takenEntry{v, d.nextID}
	}
}

// dropUndrawn looks at the pages and annotations deleted since the last time,
// and at the entries of unlinkListed.
// What the resources of the pages listed and the appearances of the
// annotations drew, and nothing in the document draws, it takes out of the
// resources that list it still, and records as taken out (unlink), for the
// caller to drop. inUse are the objects the document uses; the result tells
// whether they are fewer now.
//
// One look before a save serves for all the calls before it: it may take
// reading the content of every page.
func (d *Document) dropUndrawn(inUse map[int]bool) bool {
	// Resources in place on a node of the page tree are one dictionary that
	// all its pages have.
	shared := map[uintptr]bool{}
	for _, p := range d.pages {
		dict, _ := p.Value.(pdfDict)
		if res, ok := dict["/Resources"].(pdfDict); ok {
			shared[dictID(res)] = true
		}
	}
	walk := func() *listedWalk {
		return &listedWalk{objects: d.objects, inUse: inUse, listed: map[entryKey]takenEntry{}, seen: map[int]bool{}}
	}
	// The last page first: an object numbered between two calls is something
	// the second page could list and the first one could not.
	w := walk()
	for _, p := range slices.Backward(d.unlinkedPages) {
		res := p.dict["/Resources"]
		own, _ := res.(pdfDict)
		w.value(res, p.limit, shared[dictID(own)], 0)
		w.value(p.dict["/Annots"], p.limit, false, 0)
	}
	for _, a := range d.unlinkedAnnots {
		aw := walk()
		drawn := d.drawnByAnnotation(a, aw)
		for key, e := range aw.listed {
			if _, ok := drawn[key]; ok {
				w.add(key, e)
			}
		}
	}
	for key, e := range d.unlinkedEntries {
		if inUse[key.num] {
			w.add(key, e)
		}
	}
	d.unlinkedPages, d.unlinkedAnnots, d.unlinkedEntries = nil, nil, nil
	if len(w.listed) == 0 {
		return false
	}
	gone := make(map[entryKey]pdfValue, len(w.listed))
	for key, e := range w.listed {
		gone[key] = e.value
	}
	// A form the caller holds is dropped with the page that drew it, shared
	// resources or not. Another one may still be placed, and draws what it did.
	held, canvases := d.heldForms()
	for num := range held {
		if _, ok := gone[entryKey{num: num}]; ok {
			delete(held, num)
		}
	}
	d.forgetDrawn(gone, inUse, held, canvases)
	if len(gone) == 0 {
		return false
	}
	d.takeListed(gone)
	for key, v := range gone {
		d.unlinkBelow(v, w.listed[key].limit, 0)
	}
	return true
}

// drawnByAnnotation returns what the appearances of a deleted annotation draw,
// and has w collect what their resources list. An appearance the document
// still uses is left aside: a flattened annotation's is drawn by its page now.
func (d *Document) drawnByAnnotation(a takenOut, w *listedWalk) map[entryKey]pdfValue {
	page, _ := resolveRefToDict(d.objects, a.dict["/P"])
	inherited, _ := resolveRefToDict(d.objects, page["/Resources"])
	var gone []*pdfStream
	add := func(v pdfValue) {
		ref, _ := v.(pdfRef)
		if st, ok := resolveRef(d.objects, ref).(*pdfStream); ok && !w.inUse[ref.Num] {
			gone = append(gone, st)
			if st.Dict["/Resources"] == nil {
				w.value(page["/Resources"], a.limit, true, 0)
			}
			w.value(ref, a.limit, false, 0)
		}
	}
	ap, _ := resolveRefToDict(d.objects, a.dict["/AP"])
	for _, v := range ap {
		add(v)
		states, _ := resolveRefToDict(d.objects, v)
		for _, st := range states {
			add(st)
		}
	}
	if len(w.listed) == 0 {
		return nil
	}
	dw := newDrawnWalk(d.objects)
	for _, st := range gone {
		dw.stream(st, inherited, 0)
	}
	return dw.drawn
}

// listedWalk collects the entries of the resources of something taken out of
// the document that the document still has: a page's, those of its
// annotations' appearances, and those of the forms, patterns, fonts and
// graphics states listed there.
type listedWalk struct {
	objects map[int]*pdfObject
	inUse   map[int]bool
	listed  map[entryKey]takenEntry
	seen    map[int]bool
	// lists are the dictionaries of entries that are objects, gone through
	// once for a kind of entries, such as /Font: an entry may name its list
	// again. As with seen, the first visit has the highest limit.
	lists map[listVisit]bool
	// anyFont takes every font for one that may be left out when nothing
	// draws it: for an import, which takes no annotation whose /DA could name
	// one.
	anyFont bool
}

// listVisit is a dictionary of entries gone through for a kind of entries.
type listVisit struct {
	num  int
	kind string
}

// takenEntry is an entry of resources, with the limit of what listed it.
type takenEntry struct {
	value pdfValue
	limit int
}

func (w *listedWalk) add(key entryKey, e takenEntry) {
	e.limit = max(e.limit, w.listed[key].limit)
	w.listed[key] = e
}

// value goes through a value of what was taken out. used tells whether the
// document still has the value, being part of an object in use. It keeps a
// stack of its own, as valueWalk does: the depth starts again at every
// reference, and a chain of objects went one call deeper per object.
func (w *listedWalk) value(v pdfValue, limit int, used bool, depth int) {
	type item struct {
		v     pdfValue
		used  bool
		depth int
	}
	stack := []item{{v, used, depth}}
	push := func(v pdfValue, used bool, depth int) { stack = append(stack, item{v, used, depth}) }
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.depth > maxDirectDepth {
			continue
		}
		switch val := it.v.(type) {
		case pdfRef:
			obj := w.objects[val.Num]
			if obj == nil || val.Num >= limit || w.seen[val.Num] {
				continue
			}
			w.seen[val.Num] = true
			push(obj.Value, w.inUse[val.Num], 0)
		case pdfDict:
			w.dict(val, limit, it.used, it.depth, push)
		case pdfArray:
			for _, inner := range val {
				push(inner, it.used, it.depth+1)
			}
		case *pdfStream:
			push(val.Dict, it.used, it.depth+1)
		}
	}
}

// dict is value for a dictionary: it adds the entries of the lists in it and
// hands on what is to be gone through.
func (w *listedWalk) dict(val pdfDict, limit int, used bool, depth int, push func(pdfValue, bool, int)) {
	// A link leads to the pages that stay.
	if dictGetName(val, "/Type") == "/Page" {
		return
	}
	// The /Shading and /ExtGState of a shading pattern are not lists.
	pattern := val["/PatternType"] != nil
	for key, inner := range val {
		if key == "/Parent" {
			continue // of a form field, which leads to the other fields
		}
		if pattern || !slices.Contains(listedIn, key) {
			push(inner, used, depth+1)
			continue
		}
		entries, _ := resolveRefToDict(w.objects, inner)
		usedHere := used
		if ref, ok := inner.(pdfRef); ok {
			usedHere = w.inUse[ref.Num]
			visit := listVisit{ref.Num, key}
			if w.lists[visit] {
				continue
			}
			if w.lists == nil {
				w.lists = map[listVisit]bool{}
			}
			w.lists[visit] = true
		}
		for _, entry := range entries {
			id, ok := keyOfEntry(entry)
			if ok && id.num < limit && (id.num == 0 && usedHere || w.inUse[id.num]) && (w.anyFont && key == "/Font" || holdsContent(w.objects, key, entry)) {
				w.add(id, takenEntry{entry, limit})
			}
			push(entry, usedHere, depth+1)
		}
	}
}

// forgetDrawn deletes from gone what something in the document draws: the
// content of a page, an appearance of an annotation, a template of a page, a
// canvas, or a form of held. It stops as soon as nothing is left.
func (d *Document) forgetDrawn(gone map[entryKey]pdfValue, inUse map[int]bool, held map[int]*pdfStream, canvases []pdfDict) {
	w := newDrawnWalk(d.objects)
	left := func() bool {
		for key := range gone {
			if _, drawn := w.drawn[key]; drawn {
				delete(gone, key)
			}
		}
		return len(gone) > 0
	}
	// From the last page: in a loop over the pages of a document, the ones
	// still to come are those that draw what the page at hand lost.
	for _, page := range slices.Backward(d.pages) {
		if !left() {
			return
		}
		dict, _ := page.Value.(pdfDict)
		w.page(dict)
	}
	// A held form that is in gone itself leaves the resources that list it, but
	// placed again it must draw all it did.
	for _, st := range held {
		w.stream(st, nil, 0)
	}
	for _, canvas := range canvases {
		w.page(canvas)
	}
	if left() {
		w.elsewhere(d.catalog, inUse)
		left()
	}
}

// takeEntries deletes from every resources dictionary in v the entries that
// hold something of gone.
func takeEntries(objects map[int]*pdfObject, v pdfValue, gone map[entryKey]pdfValue, depth int) {
	if depth > unlinkDepth {
		return
	}
	switch val := v.(type) {
	case pdfDict:
		for _, kind := range listedIn {
			if val[kind] == nil {
				continue
			}
			entries, _ := resolveRefToDict(objects, val[kind])
			for name, entry := range entries {
				if key, ok := keyOfEntry(entry); ok {
					if _, taken := gone[key]; taken {
						delete(entries, name)
					}
				}
			}
		}
		for _, inner := range val {
			takeEntries(objects, inner, gone, depth+1)
		}
	case pdfArray:
		for _, inner := range val {
			takeEntries(objects, inner, gone, depth+1)
		}
	case *pdfStream:
		takeEntries(objects, val.Dict, gone, depth+1)
	}
}

// drawnWalk collects what content draws, or takes a property list from, by
// name: through the forms, the patterns it paints with, the glyphs of Type3
// fonts and the soft masks. Where it cannot tell, it takes all the resources
// list for drawn.
type drawnWalk struct {
	objects map[int]*pdfObject
	// painted is for what redaction left of content: it takes what was painted
	// with a pattern and leaves the operator that selected the pattern. With it
	// a pattern is drawn once something is painted with it. Without it the one
	// selected is enough, for a reader may stop at a name it does not find.
	painted bool
	drawn   map[entryKey]pdfValue
	seen    map[drawnIn]bool
	// borrowed holds the content of the forms without resources of their own,
	// read once: each is read again with the resources of every caller.
	borrowed map[*pdfStream]readContent
	// work is what is left of maxFormWorkOps for reading borrowed content
	// with the resources of its callers, a name at a time. Past it a caller
	// counts as drawing all its resources list (GHSA-v53f-qf8p-f9r4).
	work int
	// taken holds the resources dictionaries, and the lists in them, that
	// everything has taken, and reached the objects it has gone through.
	taken   map[uintptr]bool
	reached map[int]bool
	// fonts holds the Type3 fonts whose glyphs were read, with the resources
	// they were read with: a Tf in each of many forms went through them all.
	fonts map[[2]uintptr]bool
}

// readContent is a content stream decoded and parsed, or why it could not be.
type readContent struct {
	acts     []drawnAct
	empty    bool
	unread   bool // not decoded: what the resources list counts as drawn
	unparsed bool
}

// drawnAct is a thing content takes from its resources, by name: what read
// does depends on the resources only through these, so content read with
// the resources of many callers is gone through once.
type drawnAct struct {
	act  byte
	kind string // the list the name is in
	name pdfName
}

const (
	actUse     = iota // an entry used as it is: a shading, a property list
	actForm           // an XObject drawn
	actFont           // a font selected
	actState          // a graphics state set
	actPattern        // a pattern painted with
)

// drawnIn is a content stream with the resources it was read with: a form
// without any has those of what draws it.
type drawnIn struct {
	st  *pdfStream
	res uintptr
}

func newDrawnWalk(objects map[int]*pdfObject) *drawnWalk {
	return &drawnWalk{objects: objects, drawn: map[entryKey]pdfValue{}, seen: map[drawnIn]bool{}, work: maxFormWorkOps}
}

func (w *drawnWalk) use(v pdfValue) {
	if key, ok := keyOfEntry(v); ok {
		w.drawn[key] = v
	}
}

// page reads the content of a page and the appearances of its annotations.
func (w *drawnWalk) page(dict pdfDict) {
	res, _ := resolveRefToDict(w.objects, dict["/Resources"])
	if res != nil {
		parts := pdfArray{dict["/Contents"]}
		if list, ok := resolveRefToArray(w.objects, dict["/Contents"]); ok {
			parts = list
		}
		var data []byte
		known := true
		for _, v := range parts {
			if st, ok := resolveRef(w.objects, v).(*pdfStream); ok && known {
				part, err := decodeStreamOnce(st)
				known = err == nil && len(data)+len(part) < maxDecodedStream
				data = append(append(data, part...), '\n')
			}
		}
		if known {
			w.content(data, res, 0)
		} else {
			w.everything(res)
		}
	}
	annots, _ := resolveRefToArray(w.objects, dict["/Annots"])
	for _, v := range annots {
		annot, _ := resolveRefToDict(w.objects, v)
		ap, _ := resolveRefToDict(w.objects, annot["/AP"])
		for _, state := range ap {
			for _, st := range appearanceStreams(w.objects, state) {
				w.stream(st, res, 0)
			}
		}
	}
}

// elsewhere reads what is drawn without a page of the document naming it:
// the pages no page tree lists, and the forms something refers to directly and
// not from resources: an appearance, the icon of a button. inUse are the objects to look at.
func (w *drawnWalk) elsewhere(catalog pdfDict, inUse map[int]bool) {
	// Dictionaries of resources that are objects: what they list is not
	// drawn for that.
	lists := map[int]bool{}
	var scan func(v pdfValue, see func(key string, v pdfValue), depth int)
	scan = func(v pdfValue, see func(key string, v pdfValue), depth int) {
		if depth > unlinkDepth {
			return
		}
		switch val := v.(type) {
		case pdfDict:
			for key, inner := range val {
				see(key, inner)
				if !slices.Contains(listedIn, key) {
					scan(inner, see, depth+1)
				}
			}
		case pdfArray:
			for _, inner := range val {
				see("", inner)
				scan(inner, see, depth+1)
			}
		case *pdfStream:
			scan(val.Dict, see, depth+1)
		}
	}
	noteLists := func(key string, v pdfValue) {
		if ref, ok := v.(pdfRef); ok && slices.Contains(listedIn, key) {
			lists[ref.Num] = true
		}
	}
	readForms := func(key string, v pdfValue) {
		switch key {
		case "/G", "/Obj", "/Stm":
			// The group of a soft mask is drawn when its graphics state is
			// used, and the structure tree draws nothing.
			return
		}
		if _, ok := v.(pdfRef); !ok {
			return
		}
		if st, ok := resolveRef(w.objects, v).(*pdfStream); ok && dictGetName(st.Dict, "/Subtype") == "/Form" {
			w.stream(st, nil, 0)
		}
	}
	for num, obj := range w.objects {
		if inUse[num] {
			scan(obj.Value, noteLists, 0)
		}
	}
	scan(catalog, readForms, 0)
	for num, obj := range w.objects {
		if !inUse[num] || lists[num] {
			continue
		}
		if dict, ok := obj.Value.(pdfDict); ok && dict["/Contents"] != nil {
			w.page(dict)
		}
		scan(obj.Value, readForms, 0)
	}
}

// stream reads a content stream that is an object: a form, the cell of a
// pattern, a glyph, an appearance.
func (w *drawnWalk) stream(st *pdfStream, inherited pdfDict, depth int) {
	res := inherited
	own, hasOwn := resolveRefToDict(w.objects, st.Dict["/Resources"])
	if hasOwn {
		res = own
	}
	at := drawnIn{st, dictID(res)}
	if w.seen[at] {
		return
	}
	w.seen[at] = true
	if hasOwn {
		data, err := decodeStreamOnce(st)
		if err != nil {
			w.everything(res)
			return
		}
		w.content(data, res, depth+1)
		return
	}
	c, ok := w.borrowed[st]
	if !ok {
		c = w.readStream(st)
		if w.borrowed == nil {
			w.borrowed = map[*pdfStream]readContent{}
		}
		w.borrowed[st] = c
	}
	// Read once for every caller with other resources: the names it takes
	// are looked up again, and charged, with the read itself: a glyph that
	// takes nothing is read for each.
	if w.work -= 1 + len(c.acts); w.work < 0 {
		w.everything(res)
		return
	}
	w.read(c, res, depth+1)
}

// readStream decodes and parses a content stream.
func (w *drawnWalk) readStream(st *pdfStream) readContent {
	data, err := decodeStreamOnce(st)
	if err != nil {
		return readContent{unread: true}
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return readContent{empty: true}
	}
	ops, err := parseContentStream(data)
	return readContent{acts: w.acts(ops), unparsed: err != nil}
}

// everything takes all that resources list, and what that reaches, for drawn:
// each dictionary once, and each object once.
func (w *drawnWalk) everything(res pdfDict) {
	if w.taken == nil {
		w.taken, w.reached = map[uintptr]bool{}, map[int]bool{}
	}
	if w.taken[dictID(res)] {
		return
	}
	w.taken[dictID(res)] = true
	reached := map[int]*pdfObject{}
	collectValueDepsDoc(w.objects, res, reached, w.reached)
	for num := range reached {
		w.use(pdfRef{Num: num})
	}
	for _, kind := range listedIn {
		entries, _ := resolveRefToDict(w.objects, res[kind])
		if entries == nil || w.taken[dictID(entries)] {
			continue
		}
		w.taken[dictID(entries)] = true
		for _, v := range entries {
			w.use(v)
		}
	}
}

func (w *drawnWalk) content(data []byte, res pdfDict, depth int) {
	if len(res) == 0 || len(bytes.TrimSpace(data)) == 0 {
		return
	}
	ops, err := parseContentStream(data)
	w.read(readContent{acts: w.acts(ops), unparsed: err != nil}, res, depth)
}

// acts gives the distinct things ops take from their resources, in the order
// first met.
func (w *drawnWalk) acts(ops []contentOp) []drawnAct {
	var acts []drawnAct
	met := map[drawnAct]bool{}
	add := func(act byte, kind string, operand pdfValue) {
		name, ok := operand.(pdfName)
		if !ok {
			return
		}
		if a := (drawnAct{act, kind, name}); !met[a] {
			met[a] = true
			acts = append(acts, a)
		}
	}
	// The patterns selected as the fill and the stroke colour. A form starts
	// with the colours in effect where it is drawn, and its Do counts as
	// painting, so it needs not be told them.
	type colours struct{ fill, stroke pdfValue }
	var now colours
	var saved []colours
	for _, op := range ops {
		var last pdfValue
		if n := len(op.Operands); n > 0 {
			last = op.Operands[n-1]
		}
		switch op.Operator {
		case "q":
			saved = append(saved, now)
		case "Q":
			if n := len(saved); n > 0 {
				now, saved = saved[n-1], saved[:n-1]
			}
		case "scn":
			now.fill = last
			if !w.painted {
				add(actPattern, "/Pattern", last)
			}
		case "SCN":
			now.stroke = last
			if !w.painted {
				add(actPattern, "/Pattern", last)
			}
		case "sc", "cs", "g", "rg", "k":
			now.fill = nil
		case "SC", "CS", "G", "RG", "K":
			now.stroke = nil
		case "sh":
			add(actUse, "/Shading", last)
		case "BDC", "DP":
			add(actUse, "/Properties", last)
		case "Tf":
			if len(op.Operands) > 1 {
				add(actFont, "/Font", op.Operands[0])
			}
		case "gs":
			add(actState, "/ExtGState", last)
		case "Do":
			add(actForm, "/XObject", last)
		}
		if w.painted && patternPaintOps[op.Operator] {
			add(actPattern, "/Pattern", now.fill)
			add(actPattern, "/Pattern", now.stroke)
		}
	}
	return acts
}

// read goes through content read with res.
func (w *drawnWalk) read(c readContent, res pdfDict, depth int) {
	if c.unread {
		w.everything(res)
		return
	}
	if len(res) == 0 || c.empty {
		return
	}
	if c.unparsed || depth > maxFormRedactDepth {
		w.everything(res)
		return
	}
	for _, a := range c.acts {
		entries, _ := resolveRefToDict(w.objects, res[a.kind])
		v := entries[string(a.name)]
		switch a.act {
		case actUse:
			w.use(v)
		case actForm:
			w.use(v)
			if st, ok := resolveRef(w.objects, v).(*pdfStream); ok && dictGetName(st.Dict, "/Subtype") == "/Form" {
				w.stream(st, res, depth)
			}
		case actFont:
			w.font(v, res, depth)
		case actState:
			w.state(v, res, depth)
		case actPattern:
			w.use(v)
			switch p := resolveRef(w.objects, v).(type) {
			case *pdfStream:
				w.stream(p, res, depth)
			case pdfDict:
				w.state(p["/ExtGState"], res, depth)
			}
		}
	}
}

// font notes a font selected, and reads the glyphs of a Type3 font, each a
// content stream that names things in the font's resources, or in those of
// the page. A font of another type is drawn too where something lists it as
// other than a font.
func (w *drawnWalk) font(v pdfValue, res pdfDict, depth int) {
	w.use(v)
	font, _ := resolveRefToDict(w.objects, v)
	if dictGetName(font, "/Subtype") != "/Type3" {
		return
	}
	if own, ok := resolveRefToDict(w.objects, font["/Resources"]); ok {
		res = own
	}
	at := [2]uintptr{dictID(font), dictID(res)}
	if w.fonts[at] {
		return
	}
	if w.fonts == nil {
		w.fonts = map[[2]uintptr]bool{}
	}
	w.fonts[at] = true
	glyphs, _ := resolveRefToDict(w.objects, font["/CharProcs"])
	// Each glyph is charged: glyphs may all be one stream, which is read
	// once with each resources and seen at once after that.
	for _, glyph := range glyphs {
		if w.work--; w.work < 0 {
			w.everything(res)
			return
		}
		if st, ok := resolveRef(w.objects, glyph).(*pdfStream); ok {
			w.stream(st, res, depth)
		}
	}
}

// state reads what a graphics state brings in: the group of a soft mask, and
// a font.
func (w *drawnWalk) state(v pdfValue, res pdfDict, depth int) {
	w.use(v)
	state, _ := resolveRefToDict(w.objects, v)
	mask, _ := resolveRefToDict(w.objects, state["/SMask"])
	if group, ok := resolveRef(w.objects, mask["/G"]).(*pdfStream); ok {
		w.stream(group, res, depth)
	}
	if font, ok := resolveRefToArray(w.objects, state["/Font"]); ok && len(font) > 0 {
		w.font(font[0], res, depth)
	}
}
