// SPDX-License-Identifier: MIT

package asposepdf

import "fmt"

// Flatten bakes the document's interactive form fields into static page
// content and removes the AcroForm, so the result renders identically but is
// no longer fillable. Equivalent to (*Document).Form().Flatten().
//
// Mirrors Aspose.PDF for .NET's Document.Flatten (which flattens form fields).
// Annotations are not affected here — flatten those via a page's
// AnnotationCollection.Flatten or an individual Annotation.Flatten.
func (d *Document) Flatten() error {
	defer d.holdDecoded().release()
	return d.Form().Flatten()
}

// Flatten bakes every form field's current appearance into its page's content
// stream and then removes all fields, their widgets, and the /AcroForm dict,
// producing a non-interactive document that renders the same. A field whose
// widget has no normal appearance for the state it is in (an unticked checkbox
// commonly has none), or is hidden, is removed without drawing.
//
// Mirrors Aspose.PDF for .NET's Form.Flatten. After Flatten the Form is empty;
// previously returned Field handles are dangling and must not be used.
func (f *Form) Flatten() error {
	if f.root == nil {
		return nil // no AcroForm — nothing to flatten
	}

	// Object IDs of every field dict and widget dict to remove afterwards.
	dictToID := buildDictToID(f.doc.objects)
	targetIDs := map[int]bool{}
	for _, node := range f.leaves {
		if id, ok := dictToID[dictIdentity(node.dict)]; ok {
			targetIDs[id] = true
		}
		for _, w := range node.widgets {
			if id, ok := dictToID[dictIdentity(w)]; ok {
				targetIDs[id] = true
			}
		}
	}

	// Bake widget appearances. Walking each page's /Annots gives the owning
	// page directly (no reliance on the widget's /P back-reference).
	for _, pageObj := range f.doc.pages {
		pageDict, ok := pageObj.Value.(pdfDict)
		if !ok {
			continue
		}
		annots, _ := resolveRefToArray(f.doc.objects, pageDict["/Annots"])
		for _, a := range annots {
			ref, ok := a.(pdfRef)
			if !ok || !targetIDs[ref.Num] {
				continue
			}
			wObj := f.doc.objects[ref.Num]
			if wObj == nil {
				continue
			}
			wDict, ok := wObj.Value.(pdfDict)
			if !ok {
				continue
			}
			if _, err := f.doc.bakeAppearanceOntoPage(pageObj, wDict); err != nil {
				return err
			}
		}
	}

	// Remove field + widget objects from /AcroForm/Fields and every /Annots,
	// then delete the objects and drop the AcroForm entirely.
	for _, pageObj := range f.doc.pages {
		pageDict, ok := pageObj.Value.(pdfDict)
		if !ok {
			continue
		}
		if arr, ok := resolveRefToArray(f.doc.objects, pageDict["/Annots"]); ok {
			f.doc.setEntry(pageDict, "/Annots", spliceRefs(arr, targetIDs))
		}
	}
	for id := range targetIDs {
		f.doc.dropAnnotation(id)
	}
	f.doc.unlink(f.doc.catalog["/AcroForm"])
	delete(f.doc.catalog, "/AcroForm")
	f.root = nil
	f.leaves = nil
	f.cache = nil
	f.fieldsList = nil
	return nil
}

// Flatten bakes this single field's appearance (each of its widgets) into the
// owning page content and removes the field, leaving every other field and the
// /AcroForm dict intact. Mirrors Aspose.PDF for .NET's Field.Flatten.
//
// After Flatten the field handle is dangling and must not be used.
func (b *fieldBase) Flatten() error {
	if b.node == nil || b.node.form == nil {
		return fmt.Errorf("flatten: field is not attached to a document")
	}
	d := b.node.form.doc

	dictToID := buildDictToID(d.objects)
	ids := map[int]bool{}
	if id, ok := dictToID[dictIdentity(b.node.dict)]; ok {
		ids[id] = true
	}
	for _, w := range b.node.widgets {
		if id, ok := dictToID[dictIdentity(w)]; ok {
			ids[id] = true
		}
	}

	// Bake each widget onto its owning page (found by walking /Annots).
	for _, pageObj := range d.pages {
		pageDict, ok := pageObj.Value.(pdfDict)
		if !ok {
			continue
		}
		annots, _ := resolveRefToArray(d.objects, pageDict["/Annots"])
		for _, a := range annots {
			ref, ok := a.(pdfRef)
			if !ok || !ids[ref.Num] {
				continue
			}
			wObj := d.objects[ref.Num]
			if wObj == nil {
				continue
			}
			wDict, ok := wObj.Value.(pdfDict)
			if !ok {
				continue
			}
			if _, err := d.bakeAppearanceOntoPage(pageObj, wDict); err != nil {
				return err
			}
		}
	}

	// Remove just this field from /AcroForm/Fields and from page /Annots.
	if root, ok := resolveRefToDict(d.objects, d.catalog["/AcroForm"]); ok {
		if arr, ok := resolveRefToArray(d.objects, root["/Fields"]); ok {
			d.setEntry(root, "/Fields", spliceRefs(arr, ids))
		}
	}
	for _, pageObj := range d.pages {
		pageDict, ok := pageObj.Value.(pdfDict)
		if !ok {
			continue
		}
		if arr, ok := resolveRefToArray(d.objects, pageDict["/Annots"]); ok {
			d.setEntry(pageDict, "/Annots", spliceRefs(arr, ids))
		}
	}
	for id := range ids {
		d.dropAnnotation(id)
	}
	b.node = nil
	return nil
}

// Flatten bakes every annotation on the page into the page content and removes
// it. Widget annotations (form-field widgets) are skipped — flatten those via
// (*Document).Flatten or (*Form).Flatten so the /AcroForm is cleaned up too.
func (c *AnnotationCollection) Flatten() error {
	for _, a := range c.rebuild() {
		if a.AnnotationType() == AnnotationTypeWidget {
			continue
		}
		if err := a.Flatten(); err != nil {
			return err
		}
	}
	return nil
}

// Flatten bakes this annotation's normal appearance (/AP/N, honoring the /AS
// state) into its page's content stream at the annotation's /Rect, then
// removes the annotation. The annotation handle is dangling afterwards.
//
// An annotation with no normal appearance (e.g. a sticky-note Text annotation,
// which viewers render as an icon), or one that is hidden, is simply removed —
// nothing is drawn.
//
// Mirrors Aspose.PDF for .NET's Annotation.Flatten. For form-field widgets
// prefer (*Form).Flatten, which also clears the /AcroForm entry.
func (b *annotationBase) Flatten() error {
	if b.objID == 0 || b.attachedPage == nil {
		return fmt.Errorf("flatten: annotation is not attached to a page")
	}
	if _, err := b.doc.bakeAppearanceOntoPage(b.attachedPage, b.dict); err != nil {
		return err
	}
	removeAnnotFromPage(b.doc.objects, b.attachedPage, b.objID)
	b.doc.dropAnnotation(b.objID)
	b.objID = 0
	b.attachedPage = nil
	return nil
}

// bakeAppearanceOntoPage draws annotDict's normal appearance into pageObj's
// content stream at the annotation's /Rect, registering the appearance Form
// XObject in the page resources. It returns (false, nil) when there is no
// usable normal appearance or rectangle or the annotation is hidden (nothing
// baked) and (true, nil) on a successful draw. The annotation itself is not
// removed.
func (d *Document) bakeAppearanceOntoPage(pageObj *pdfObject, annotDict pdfDict) (bool, error) {
	if annotHidden(d.objects, annotDict) {
		return false, nil
	}
	apRef, ok := normalAppearanceRef(d.objects, annotDict)
	if !ok {
		return false, nil
	}
	apObj, ok := d.objects[apRef.Num]
	if !ok {
		return false, nil
	}
	apStream, ok := apObj.Value.(*pdfStream)
	if !ok {
		return false, nil
	}
	rect, ok := normRect(shFloats(d.objects, annotDict["/Rect"])) // not one of no size
	if !ok {
		return false, nil
	}

	page := d.pageForObject(pageObj)
	if page == nil {
		return false, fmt.Errorf("flatten: annotation page not found")
	}
	// Viewers draw an appearance that does not say it is a form; Do does not
	// draw an XObject without a /Subtype.
	if dictGetName(apStream.Dict, "/Subtype") == "" {
		apStream.Dict["/Subtype"] = pdfName("/Form")
	}

	matrix := appearanceMatrix(d.objects, apStream, rect)
	name := page.registerFormXObject(apRef)
	ops := fmt.Sprintf("\nq\n%s cm\n%s Do\nQ\n", matrix, name)
	if err := page.appendToContentStream([]byte(ops)); err != nil {
		return false, err
	}
	return true, nil
}

// normalAppearanceRef resolves an annotation's normal appearance to the
// indirect reference of a single Form XObject. /AP/N may be a stream or, for
// button widgets, a dictionary keyed by appearance state, in place or an
// object — in which case the /AS entry selects the active state. A state with
// no appearance shows nothing: an unticked checkbox commonly has only that of
// its ticked state. As appearanceStream, which the renderer draws by.
func normalAppearanceRef(objects map[int]*pdfObject, annotDict pdfDict) (pdfRef, bool) {
	ap, ok := resolveRefToDict(objects, annotDict["/AP"])
	if !ok {
		return pdfRef{}, false
	}
	switch n := resolveRef(objects, ap["/N"]).(type) {
	case *pdfStream:
		ref, ok := ap["/N"].(pdfRef)
		return ref, ok
	case pdfDict:
		if state := dictGetName(annotDict, "/AS"); state != "" {
			ref, ok := n[state].(pdfRef)
			return ref, ok
		}
		// No /AS: any state, preferring a non-/Off appearance.
		var off pdfRef
		var haveOff bool
		for k, v := range n {
			ref, ok := v.(pdfRef)
			if !ok {
				continue
			}
			if k == "/Off" {
				off, haveOff = ref, true
				continue
			}
			return ref, true
		}
		if haveOff {
			return off, true
		}
	}
	return pdfRef{}, false
}

// appearanceMatrix returns the "a b c d e f" of the cm that places an
// appearance in rect, as the renderer places it. One with no usable /BBox is
// put at the corner of rect in its own size.
func appearanceMatrix(objects map[int]*pdfObject, ap *pdfStream, rect [4]float64) string {
	m, ok := annotAppearanceMatrix(objects, ap, rect)
	if !ok {
		m = translateMatrix(rect[0], rect[1])
	}
	return fmt.Sprintf("%s 0 0 %s %s %s",
		formatFloat(m[0]), formatFloat(m[3]), formatFloat(m[4]), formatFloat(m[5]))
}

// registerFormXObject adds the appearance Form XObject to the page's
// /Resources/XObject under a fresh /Fm* name and returns that name.
func (p *Page) registerFormXObject(ref pdfRef) string {
	pageDict := p.pageDict()
	resources := p.pageResources()
	if resources == nil {
		resources = pdfDict{}
		pageDict["/Resources"] = resources
	}
	xobjDict, _ := resolveRef(p.doc.objects, resources["/XObject"]).(pdfDict)
	if xobjDict == nil {
		xobjDict = pdfDict{}
		resources["/XObject"] = xobjDict
	}
	// A form already registered here keeps its name, and the search for a
	// free one resumes where it stopped: both were O(n) per placement
	// (GitHub issue #26 point 7).
	if name, ok := p.formNames[ref.Num]; ok {
		if r, ok := xobjDict[name].(pdfRef); ok && r.Num == ref.Num {
			return name
		}
	}
	for i := p.fmNext; ; i++ {
		name := fmt.Sprintf("/Fm%d", i)
		if _, exists := xobjDict[name]; !exists {
			xobjDict[name] = ref
			p.fmNext = i + 1
			if p.formNames == nil {
				p.formNames = map[int]string{}
			}
			p.formNames[ref.Num] = name
			return name
		}
	}
}

// pageForObject returns a *Page view for the given page object, or nil if the
// object is not one of the document's pages.
func (d *Document) pageForObject(obj *pdfObject) *Page {
	for i, p := range d.pages {
		if p == obj || p.Num == obj.Num {
			return &Page{doc: d, index: i}
		}
	}
	return nil
}

// buildDictToID maps each dict's identity to its object ID. pdfDict is a map
// (reference type); its identity is stable for the lifetime of the document.
func buildDictToID(objects map[int]*pdfObject) map[string]int {
	m := make(map[string]int, len(objects))
	for id, obj := range objects {
		if d, ok := obj.Value.(pdfDict); ok {
			m[dictIdentity(d)] = id
		}
	}
	return m
}

func dictIdentity(d pdfDict) string { return fmt.Sprintf("%p", d) }

// spliceRefs returns arr with every indirect reference whose object number is
// in remove dropped.
func spliceRefs(arr pdfArray, remove map[int]bool) pdfArray {
	out := make(pdfArray, 0, len(arr))
	for _, item := range arr {
		if ref, ok := item.(pdfRef); ok && remove[ref.Num] {
			continue
		}
		out = append(out, item)
	}
	return out
}
