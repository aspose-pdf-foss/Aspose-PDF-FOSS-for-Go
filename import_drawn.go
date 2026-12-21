// SPDX-License-Identifier: MIT

package asposepdf

import (
	"maps"
	"math"
	"slices"
)

// A page taken into another document as a form takes its resources along, and
// a dictionary it shares with other pages lists what those draw as well. What
// the page does not draw is left out of the copy.

// importView is the part of a document that an import may see: the objects
// its roots reach, with the resources cut down to what is drawn.
type importView struct {
	source  map[int]*pdfObject // the objects of the document
	roots   []pdfValue
	objects map[int]*pdfObject
	gone    map[entryKey]pdfValue
	lists   map[int]bool // dictionaries of entries, such as an /XObject, that are objects
	// once are the dictionaries cut down for this import alone: another page
	// of the same document draws other things.
	once []int
	// cutLists holds what entries made of a dictionary of entries that is an
	// object, and cutting the ones being worked on: an entry may name its
	// list again. What entries makes of a list depends on gone alone.
	cutLists map[int]cutList
	cutting  map[int]bool
}

// cutList is a dictionary of entries without those that are gone, and whether
// that is another one.
type cutList struct {
	left    pdfDict
	differs bool
}

// importView looks at what roots reach. w has read all the content that is
// taken.
func (d *Document) importView(w *drawnWalk, roots ...pdfValue) *importView {
	reached := map[int]*pdfObject{}
	visited := map[int]bool{}
	inUse := map[int]bool{}
	for _, root := range roots {
		collectValueDepsDoc(d.objects, root, reached, visited)
	}
	for num := range reached {
		inUse[num] = true
	}
	lw := &listedWalk{objects: d.objects, inUse: inUse, listed: map[entryKey]takenEntry{}, seen: map[int]bool{}, anyFont: true}
	for _, root := range roots {
		lw.value(root, math.MaxInt, true, 0)
	}
	view := &importView{source: d.objects, roots: roots, objects: reached, gone: map[entryKey]pdfValue{}, lists: map[int]bool{}}
	for key, e := range lw.listed {
		if _, drawn := w.drawn[key]; !drawn {
			view.gone[key] = e.value
		}
	}
	if len(view.gone) == 0 {
		return view
	}
	// Where an entry goes from an object that lists, what names the object
	// lists other things too.
	cut := map[int]pdfValue{}
	for num, obj := range reached {
		if v, changed := view.without(d.objects, obj.Value, 0); changed {
			cut[num] = v
		}
	}
	for _, root := range roots {
		view.root(root)
	}
	for num := range view.lists {
		cut[num], _ = view.entries(d.objects, d.objects[num].Value.(pdfDict), 0)
	}
	read := map[*pdfStream]bool{}
	for at := range w.seen {
		read[at.st] = true
	}
	for num, v := range cut {
		st, _ := d.objects[num].Value.(*pdfStream)
		if _, drawn := w.drawn[entryKey{num: num}]; !drawn && !read[st] {
			view.once = append(view.once, num)
		}
		reached[num] = &pdfObject{Num: num, Value: v}
	}
	return view
}

// entries returns a dictionary of entries without those that are gone, and
// whether that is another one.
func (view *importView) entries(objects map[int]*pdfObject, entries pdfDict, depth int) (pdfDict, bool) {
	out, changed := entries, false
	for name, v := range entries {
		key, _ := keyOfEntry(v)
		_, gone := view.gone[key]
		now, differs := v, gone
		if !gone {
			now, differs = view.without(objects, v, depth+1)
		}
		if !differs {
			continue
		}
		if !changed {
			out, changed = maps.Clone(entries), true
		}
		out[name] = now
		if gone {
			delete(out, name)
		}
	}
	return out, changed
}

// without returns v without the entries that are gone in the resources in it,
// and whether that is another value. A dictionary of entries that is an object
// is noted in lists, for the caller to cut down, and what names it counts as
// changed. v itself stays as it is.
func (view *importView) without(objects map[int]*pdfObject, v pdfValue, depth int) (pdfValue, bool) {
	if depth > maxDirectDepth {
		return v, false
	}
	switch val := v.(type) {
	case pdfDict:
		out, changed := val, false
		for key, inner := range val {
			var now pdfValue
			var differs bool
			if entries, ok := resolveRefToDict(objects, inner); ok && slices.Contains(listedIn, key) {
				var left pdfDict
				ref, isRef := inner.(pdfRef)
				switch done, ok := view.cutLists[ref.Num]; {
				case !isRef:
					left, differs = view.entries(objects, entries, depth+1)
				case ok:
					left, differs = done.left, done.differs
				case view.cutting[ref.Num]:
					// The list names itself: the reference stays, and the
					// list is cut where its own cut ends.
					continue
				default:
					if view.cutLists == nil {
						view.cutLists, view.cutting = map[int]cutList{}, map[int]bool{}
					}
					view.cutting[ref.Num] = true
					left, differs = view.entries(objects, entries, depth+1)
					delete(view.cutting, ref.Num)
					view.cutLists[ref.Num] = cutList{left, differs}
				}
				now = left
				if ref, ok := inner.(pdfRef); ok && differs {
					view.lists[ref.Num] = true
					now = ref
				}
			} else {
				now, differs = view.without(objects, inner, depth+1)
			}
			if !differs {
				continue
			}
			if !changed {
				out, changed = maps.Clone(val), true
			}
			out[key] = now
		}
		return out, changed
	case pdfArray:
		out, changed := val, false
		for i, inner := range val {
			now, differs := view.without(objects, inner, depth+1)
			if !differs {
				continue
			}
			if !changed {
				out, changed = slices.Clone(val), true
			}
			out[i] = now
		}
		return out, changed
	case *pdfStream:
		if dict, differs := view.without(objects, val.Dict, depth+1); differs {
			return &pdfStream{Dict: dict.(pdfDict), Data: val.Data, Decoded: val.Decoded, lazy: val.lazy}, true
		}
	}
	return v, false
}

// root is without for one of the roots of the view.
func (view *importView) root(v pdfValue) pdfValue {
	v, _ = view.without(view.source, v, 0)
	return v
}

// importPagesView is the view for an import of pages of d: what one of them
// draws is in it.
func (d *Document) importPagesView(pages ...*Page) *importView {
	w := newDrawnWalk(d.objects)
	var roots []pdfValue
	for _, p := range pages {
		dict := p.pageDict()
		res, _ := resolveRefToDict(d.objects, dict["/Resources"])
		content, _ := p.contentStreams() // the import of a page it cannot read fails
		w.content(content, res, 0)
		roots = append(roots, dict["/Resources"], dict["/Group"])
	}
	return d.importView(w, roots...)
}

// importOnce runs an import into d with the map idMap, which the next imports
// from the same document go on with. What was cut down for this one alone is
// not in the map for them.
func (view *importView) importOnce(d *Document, idMap map[int]int, run func()) {
	view.forgetShrunk(d, idMap)
	if len(view.once) == 0 {
		run()
		return
	}
	// A dictionary of which an earlier import took all serves this one too:
	// what it lists is in d already.
	copied := func(num int) bool { return d.objects[idMap[num]] != nil }
	once := slices.DeleteFunc(view.once, copied)
	// What an earlier import copied has all it draws. Without this, what only
	// that leads to would be copied again, and nothing would name the copy.
	for num := range view.objects {
		if copied(num) {
			delete(view.objects, num)
		}
	}
	run()
	for _, num := range once {
		delete(idMap, num)
	}
}

// forgetShrunk deletes from idMap the resources that d has from an earlier
// import and that list less there now than this import needs: a redaction in d
// took out what nothing drew any more. They are copied again.
func (view *importView) forgetShrunk(d *Document, idMap map[int]int) {
	copyOf := func(num int) pdfDict {
		dict, _ := resolveRefToDict(d.objects, pdfRef{Num: idMap[num]})
		return dict
	}
	lacks := func(have, want pdfDict) bool {
		for name := range want {
			if _, ok := have[name]; !ok {
				return true
			}
		}
		return false
	}
	var shrunk []int
	look := func(num int, v pdfValue) {
		dict, _ := v.(pdfDict)
		have := copyOf(num)
		for _, kind := range listedIn {
			want, ok := resolveRefToDict(view.objects, dict[kind])
			if !ok {
				continue
			}
			var entries pdfDict
			ref, isRef := dict[kind].(pdfRef)
			if isRef {
				entries = copyOf(ref.Num)
			} else {
				entries, _ = have[kind].(pdfDict)
			}
			if lacks(entries, want) {
				shrunk = append(shrunk, num, ref.Num)
			}
		}
	}
	for _, root := range view.roots {
		look(0, root)
	}
	for num, obj := range view.objects {
		look(num, obj.Value)
	}
	for _, num := range shrunk {
		delete(idMap, num)
	}
}
