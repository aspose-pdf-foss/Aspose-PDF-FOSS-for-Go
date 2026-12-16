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
// stream draws or takes text from by name.
var listedIn = []string{"/XObject", "/Pattern", "/Properties"}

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
	takeEntries(d.objects, d.catalog, gone, 0)
	for _, obj := range d.objects {
		takeEntries(d.objects, obj.Value, gone, 0)
	}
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
}

// drawnIn is a content stream with the resources it was read with: a form
// without any has those of what draws it.
type drawnIn struct {
	st  *pdfStream
	res uintptr
}

func newDrawnWalk(objects map[int]*pdfObject) *drawnWalk {
	return &drawnWalk{objects: objects, drawn: map[entryKey]pdfValue{}, seen: map[drawnIn]bool{}}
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
	if own, ok := resolveRefToDict(w.objects, st.Dict["/Resources"]); ok {
		res = own
	}
	at := drawnIn{st, dictID(res)}
	if w.seen[at] {
		return
	}
	w.seen[at] = true
	data, err := decodeStreamOnce(st)
	if err != nil {
		w.everything(res)
		return
	}
	w.content(data, res, depth+1)
}

// everything takes all that resources list, and what that reaches, for drawn.
func (w *drawnWalk) everything(res pdfDict) {
	reached := map[int]*pdfObject{}
	collectValueDepsDoc(w.objects, res, reached, map[int]bool{})
	for num := range reached {
		w.use(pdfRef{Num: num})
	}
	for _, kind := range listedIn {
		entries, _ := resolveRefToDict(w.objects, res[kind])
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
	if err != nil || depth > maxFormRedactDepth {
		w.everything(res)
		return
	}
	entry := func(kind string, operand pdfValue) pdfValue {
		name, ok := operand.(pdfName)
		if !ok {
			return nil
		}
		entries, _ := resolveRefToDict(w.objects, res[kind])
		return entries[string(name)]
	}
	// The patterns selected as the fill and the stroke colour. A form starts
	// with the colours in effect where it is drawn, and its Do counts as
	// painting, so it needs not be told them.
	type colours struct{ fill, stroke pdfValue }
	var now colours
	var saved []colours
	pattern := func(v pdfValue) {
		w.use(v)
		if cell, ok := resolveRef(w.objects, v).(*pdfStream); ok {
			w.stream(cell, res, depth)
		}
	}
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
			now.fill = entry("/Pattern", last)
			if !w.painted {
				pattern(now.fill)
			}
		case "SCN":
			now.stroke = entry("/Pattern", last)
			if !w.painted {
				pattern(now.stroke)
			}
		case "sc", "cs", "g", "rg", "k":
			now.fill = nil
		case "SC", "CS", "G", "RG", "K":
			now.stroke = nil
		case "BDC", "DP":
			w.use(entry("/Properties", last))
		case "Tf":
			if len(op.Operands) > 1 {
				w.font(entry("/Font", op.Operands[0]), res, depth)
			}
		case "gs":
			w.state(entry("/ExtGState", last), res, depth)
		case "Do":
			v := entry("/XObject", last)
			w.use(v)
			if st, ok := resolveRef(w.objects, v).(*pdfStream); ok && dictGetName(st.Dict, "/Subtype") == "/Form" {
				w.stream(st, res, depth)
			}
		}
		if w.painted && patternPaintOps[op.Operator] {
			pattern(now.fill)
			pattern(now.stroke)
		}
	}
}

// font reads the glyphs of a Type3 font, each a content stream that names
// things in the font's resources, or in those of the page.
func (w *drawnWalk) font(v pdfValue, res pdfDict, depth int) {
	font, _ := resolveRefToDict(w.objects, v)
	if dictGetName(font, "/Subtype") != "/Type3" {
		return
	}
	if own, ok := resolveRefToDict(w.objects, font["/Resources"]); ok {
		res = own
	}
	glyphs, _ := resolveRefToDict(w.objects, font["/CharProcs"])
	for _, glyph := range glyphs {
		if st, ok := resolveRef(w.objects, glyph).(*pdfStream); ok {
			w.stream(st, res, depth)
		}
	}
}

// state reads what a graphics state brings in: the group of a soft mask, and
// a font.
func (w *drawnWalk) state(v pdfValue, res pdfDict, depth int) {
	state, _ := resolveRefToDict(w.objects, v)
	mask, _ := resolveRefToDict(w.objects, state["/SMask"])
	if group, ok := resolveRef(w.objects, mask["/G"]).(*pdfStream); ok {
		w.stream(group, res, depth)
	}
	if font, ok := resolveRefToArray(w.objects, state["/Font"]); ok && len(font) > 0 {
		w.font(font[0], res, depth)
	}
}
