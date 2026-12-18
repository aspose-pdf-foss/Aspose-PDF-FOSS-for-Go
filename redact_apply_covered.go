// SPDX-License-Identifier: MIT

package asposepdf

import (
	"maps"
	"slices"
	"sort"
)

// maxCoverRegions bounds the regions a rectangle is tested against together;
// with more overlapping it, only one region holding it whole counts.
const maxCoverRegions = 64

// removeCoveredAnnotations deletes the annotations of the page whose
// rectangle lies wholly under the redaction fill (pdf-go-yggw), as Acrobat
// does. Redacting into an annotation's appearance stream
// (redactAnnotationAppearances) takes what it draws, but its own data stayed
// in the file: the /Contents of a note or a free text, its /RC rich text, the
// author in /T, a link's URI. ExtractText did not show them; SearchText with
// SearchInAnnotations and any PDF tool did.
//
// With an annotation go its pop-up window and the replies to it, wherever
// they are, and those of the /Redact annotations being applied too. A widget
// is not deleted, since its field would be left without it; a field all of
// whose widgets are under the fill loses its value instead (clearFieldValue),
// which a viewer would otherwise draw again from /V, and a list or combo box
// its options. A signature field is left as it is.
//
// Left as they were: an annotation the fill covers in part (its appearance is
// redacted, its data stays), and one with an empty rectangle, which no fill
// covers.
func removeCoveredAnnotations(p *Page, regions []QuadPoint) {
	coll := p.Annotations()
	items := coll.All()
	going, widgets := coveredAnnotations(p.doc.objects, items, regions)
	clearCoveredFields(p.doc, widgets)
	// The element that stands for an annotation taken, or a field emptied,
	// holds text for it.
	m := p.doc.redacting
	// What the appearances of those taken draw may be listed elsewhere.
	unlistAppearances := func(annot pdfDict) {
		ap, _ := resolveRefToDict(p.doc.objects, annot["/AP"])
		for _, state := range ap {
			for _, st := range appearanceStreams(p.doc.objects, state) {
				p.doc.unlistDrawn(st, p.pageResources())
			}
		}
	}
	for _, w := range widgets {
		if m != nil {
			m.object(p.doc.objects, w.objID, w.dict, nil)
			m.touch(p.pageObj().Num)
		}
	}
	var taken []Annotation
	for _, a := range items {
		if _, redact := a.(*RedactAnnotation); !redact && going[a.annotationBaseRef().objID] {
			if base := a.annotationBaseRef(); m != nil {
				m.object(p.doc.objects, base.objID, base.dict, nil)
				m.touch(p.pageObj().Num)
			}
			unlistAppearances(a.annotationBaseRef().dict)
			taken = append(taken, a)
		}
	}
	coll.deleteAll(taken)
}

// coveredAnnotations tells which of a page's annotations applying the regions
// takes: going holds their object numbers, and those of the /Redact
// annotations themselves; widgets are the form widgets under the fill, which
// stay.
func coveredAnnotations(objects map[int]*pdfObject, items []Annotation, regions []QuadPoint) (going map[int]bool, widgets []*annotationBase) {
	going = map[int]bool{}
	for _, a := range items {
		base := a.annotationBaseRef()
		if _, redact := a.(*RedactAnnotation); redact {
			going[base.objID] = true
			continue
		}
		sub := dictGetName(base.dict, "/Subtype")
		if sub == "/Popup" {
			continue // goes with the annotation it belongs to
		}
		rect, ok := normRect(shFloats(objects, base.dict["/Rect"]))
		if !ok || !rectUnderRegions(rect, regions) {
			continue
		}
		if sub == "/Widget" {
			widgets = append(widgets, base)
			continue
		}
		going[base.objID] = true
	}

	// What goes with one that goes: a reply (/IRT) to it, and its popup,
	// which names it as /Parent or which it names as /Popup. Followed from
	// each that goes, once: a chain listed last first took a pass over the
	// page's annotations per link.
	popups := map[int]bool{}
	for _, a := range items {
		if base := a.annotationBaseRef(); dictGetName(base.dict, "/Subtype") == "/Popup" {
			popups[base.objID] = true
		}
	}
	with := map[int][]int{}
	for _, a := range items {
		base := a.annotationBaseRef()
		if r, ok := base.dict["/IRT"].(pdfRef); ok {
			with[r.Num] = append(with[r.Num], base.objID)
		}
		if r, ok := base.dict["/Parent"].(pdfRef); ok && popups[base.objID] {
			with[r.Num] = append(with[r.Num], base.objID)
		}
		if r, ok := base.dict["/Popup"].(pdfRef); ok && popups[r.Num] {
			with[base.objID] = append(with[base.objID], r.Num)
		}
	}
	queue := slices.Collect(maps.Keys(going))
	for len(queue) > 0 {
		n := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, next := range with[n] {
			if !going[next] {
				going[next] = true
				queue = append(queue, next)
			}
		}
	}
	return going, widgets
}

// promoteDirectAnnotations makes an object of every annotation the page's
// /Annots holds as a dictionary written in the array itself. The annotation
// collection lists objects only, so such an annotation was invisible to
// redaction: a /Redact was not applied, an appearance under a region was not
// redacted into, and nothing was deleted (pdf-go-mt6w). The document means the
// same afterwards.
func promoteDirectAnnotations(p *Page) {
	d := p.doc
	annots, ok := resolveRefToArray(d.objects, p.pageDict()["/Annots"])
	if !ok {
		return
	}
	for i, item := range annots {
		if dict, ok := item.(pdfDict); ok {
			annots[i] = pdfRef{Num: d.addObject(dict)} // the array is the page's own, changed in place
		}
	}
}

// annotationsForRedaction lists the page's annotations as applying its
// redactions will find them, without changing the document: the collection's,
// then those written as dictionaries in /Annots, which applying promotes
// first. These take numbers below zero, which nothing can refer to.
func annotationsForRedaction(p *Page) []Annotation {
	items := p.Annotations().All()
	annots, ok := resolveRefToArray(p.doc.objects, p.pageDict()["/Annots"])
	if !ok {
		return items
	}
	next := -1
	for _, item := range annots {
		dict, ok := item.(pdfDict)
		if !ok {
			continue
		}
		items = append(items, parseAnnotation(annotationBase{dict: dict, doc: p.doc, page: p, attachedPage: p.pageObj(), objID: next}))
		next--
	}
	return items
}

// rectUnderRegions reports whether the regions together cover the rectangle
// {minX, minY, maxX, maxY}: one of them holds it, or the cells their edges
// cut it into each lie in one.
func rectUnderRegions(r [4]float64, regions []QuadPoint) bool {
	return shapeUnderRegions(r, regions, nil)
}

// shapeUnderRegions is the same for a shape inside the rectangle: the cells
// it does not reach do not matter. With nil it is the rectangle.
func shapeUnderRegions(r [4]float64, regions []QuadPoint, reaches func(cell [4]float64) bool) bool {
	var over [][4]float64
	for _, q := range regions {
		x0, y0, x1, y1 := boundsOfQuad(q)
		if x1 <= r[0] || x0 >= r[2] || y1 <= r[1] || y0 >= r[3] {
			continue
		}
		if x0 <= r[0] && x1 >= r[2] && y0 <= r[1] && y1 >= r[3] {
			return true
		}
		over = append(over, [4]float64{x0, y0, x1, y1})
	}
	if len(over) < 2 || len(over) > maxCoverRegions {
		return false
	}
	xs, ys := []float64{r[0], r[2]}, []float64{r[1], r[3]}
	for _, o := range over {
		for _, x := range []float64{o[0], o[2]} {
			if x > r[0] && x < r[2] {
				xs = append(xs, x)
			}
		}
		for _, y := range []float64{o[1], o[3]} {
			if y > r[1] && y < r[3] {
				ys = append(ys, y)
			}
		}
	}
	sort.Float64s(xs)
	sort.Float64s(ys)
	for i := 0; i+1 < len(xs); i++ {
		if xs[i] == xs[i+1] {
			continue
		}
		x := (xs[i] + xs[i+1]) / 2
		for j := 0; j+1 < len(ys); j++ {
			if ys[j] == ys[j+1] || reaches != nil && !reaches([4]float64{xs[i], ys[j], xs[i+1], ys[j+1]}) {
				continue
			}
			y, in := (ys[j]+ys[j+1])/2, false
			for _, o := range over {
				if x > o[0] && x < o[2] && y > o[1] && y < o[3] {
					in = true
					break
				}
			}
			if !in {
				return false
			}
		}
	}
	return true
}

// clearCoveredFields empties the fields all of whose widgets are among
// widgets, the ones under the fill.
func clearCoveredFields(d *Document, widgets []*annotationBase) {
	if len(widgets) == 0 {
		return
	}
	under := map[string]bool{}
	for _, w := range widgets {
		under[dictIdentity(w.dict)] = true
	}
	for _, n := range d.Form().leaves {
		if len(n.widgets) == 0 || n.ft == "/Sig" {
			continue
		}
		all := true
		for _, w := range n.widgets {
			if !under[dictIdentity(w)] {
				all = false
				break
			}
		}
		if all {
			clearFieldValue(d.objects, n)
		}
	}
}

// clearFieldValue takes a field's value, default value and rich text, the
// options of a list or combo box (its widget shows them), the state of a check
// box or radio button, and the captions of its widgets.
func clearFieldValue(objects map[int]*pdfObject, n *fieldNode) {
	for _, k := range []string{"/V", "/DV", "/RV", "/I", "/Opt"} {
		if k == "/Opt" && n.ft != "/Ch" {
			continue // of a check box or radio group: export values, which it does not show
		}
		delete(n.dict, k)
	}
	// An entry on an ancestor is shared with the fields beside this one; it is
	// overridden here, not removed.
	for _, k := range []string{"/V", "/DV", "/Opt"} {
		if inheritedFieldEntry(objects, n.dict, k) == nil {
			continue
		}
		switch {
		case k == "/Opt" && n.ft == "/Ch":
			n.dict[k] = pdfArray{}
		case k == "/Opt":
		case n.ft == "/Btn":
			n.dict[k] = pdfName("/Off")
		default:
			n.dict[k] = ""
		}
	}
	for _, w := range n.widgets {
		if _, ok := w["/AS"]; ok && n.ft == "/Btn" {
			w["/AS"] = pdfName("/Off")
		}
		if mk, ok := resolveRefToDict(objects, w["/MK"]); ok {
			kept := make(pdfDict, len(mk))
			for k, v := range mk {
				if k != "/CA" && k != "/RC" && k != "/AC" {
					kept[k] = v
				}
			}
			w["/MK"] = kept
		}
	}
}

// inheritedFieldEntry returns the entry a field takes from its ancestors.
func inheritedFieldEntry(objects map[int]*pdfObject, field pdfDict, key string) pdfValue {
	for depth := 0; depth < maxDirectDepth; depth++ {
		parent, ok := resolveRefToDict(objects, field["/Parent"])
		if !ok {
			return nil
		}
		if v, ok := parent[key]; ok {
			return v
		}
		field = parent
	}
	return nil
}
