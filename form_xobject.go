// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"sort"
)

// XForm is a reusable Form XObject (ISO 32000-1 §8.10) — a self-contained
// content stream (with its own resources) that can be placed on any number of
// pages and positions with a single Do invocation. Draw into it once via its
// Canvas (the full *Page drawing API: AddText, Draw*, AddImage, AddTable, …),
// then place it with Page.AddForm. Ideal for page templates, shared
// headers/footers and watermarks. Mirrors the intent of Aspose.PDF for .NET's
// XForm.
type XForm struct {
	doc    *Document
	canvas *Page     // detached drawing surface (not part of doc.pages)
	bbox   Rectangle // form coordinate box, [0 0 width height]
	formID int       // object ID of the built /Form XObject; 0 until first placed
}

// CreateForm creates an empty Form XObject of the given size (points). Draw its
// content through Canvas(), then place it on pages with Page.AddForm.
func (d *Document) CreateForm(width, height float64) *XForm {
	canvasDict := pdfDict{
		"/Type":      pdfName("/Page"),
		"/MediaBox":  pdfArray{0.0, 0.0, width, height},
		"/Resources": pdfDict{},
	}
	return d.trackForm(&XForm{
		doc:    d,
		canvas: &Page{doc: d, obj: &pdfObject{Value: canvasDict}},
		bbox:   Rectangle{URX: width, URY: height},
	})
}

// trackForm records x as held by the caller: an edit never deletes a form a
// live handle can place again (ApplyTextChanges' cleanup of forms it cloned).
func (d *Document) trackForm(x *XForm) *XForm {
	d.formsMu.Lock()
	defer d.formsMu.Unlock()
	if d.liveForms == nil {
		d.liveForms = map[*XForm]struct{}{}
	}
	d.liveForms[x] = struct{}{}
	return x
}

// liveFormGraph returns the objects of every form a live handle names, with
// everything their resources reach (nested forms, images).
func (d *Document) liveFormGraph() map[int]bool {
	keep := map[int]bool{}
	d.formsMu.Lock()
	defer d.formsMu.Unlock()
	for x := range d.liveForms {
		if x.formID == 0 {
			continue
		}
		keep[x.formID] = true
		if o, ok := d.objects[x.formID]; ok {
			if s, ok := o.Value.(*pdfStream); ok {
				if res, ok := resolveRefToDict(d.objects, s.Dict["/Resources"]); ok {
					for _, id := range formGraphRefs(d.objects, res) {
						keep[id] = true
					}
				}
			}
		}
	}
	return keep
}

// heldForms returns the forms live handles name that are placed, by object
// number, and the canvases of all of them.
func (d *Document) heldForms() (placed map[int]*pdfStream, canvases []pdfDict) {
	placed = map[int]*pdfStream{}
	d.formsMu.Lock()
	defer d.formsMu.Unlock()
	for x := range d.liveForms {
		if o := d.objects[x.formID]; o != nil {
			if st, ok := o.Value.(*pdfStream); ok {
				placed[x.formID] = st
			}
		}
		if x.canvas != nil {
			canvases = append(canvases, x.canvas.pageDict())
		}
	}
	return placed, canvases
}

// Canvas returns the drawing surface for the form. Use the full *Page drawing
// API on it (AddText, DrawLine, AddImage, AddTable, …). Draw everything before
// the first Page.AddForm — the form's content is frozen when it is first placed.
func (x *XForm) Canvas() *Page { return x.canvas }

// Size returns the form's width and height in points.
// A form whose box does not start at the origin (a page imported with
// ImportPage whose CropBox does not) has the box's extent, not its corner
// (GitHub issue #29).
func (x *XForm) Size() (width, height float64) {
	return x.bbox.URX - x.bbox.LLX, x.bbox.URY - x.bbox.LLY
}

// ensureBuilt materialises the /Form XObject object in x.doc (once) from the
// canvas content, returning its object number. A form obtained from Page.Forms
// already has its object, so it is returned unchanged.
func (x *XForm) ensureBuilt() (int, error) {
	if x.formID != 0 {
		if _, ok := x.doc.objects[x.formID]; !ok {
			return 0, errHandleObjectGone("form")
		}
		return x.formID, nil
	}
	stream, err := x.build()
	if err != nil {
		return 0, err
	}
	x.formID = x.doc.nextID
	x.doc.nextID++
	x.doc.objects[x.formID] = &pdfObject{Num: x.formID, Value: stream}
	return x.formID, nil
}

// Forms returns the Form XObjects referenced by the page's resources — the
// reusable content groups already present (e.g. parsed from a loaded PDF or
// placed earlier). Each can be re-placed on any page of the same document with
// AddForm, or imported into another document with Document.ImportForm.
func (p *Page) Forms() []*XForm {
	resources := p.pageResources()
	if resources == nil {
		return nil
	}
	xobj, ok := resolveRefToDict(p.doc.objects, resources["/XObject"])
	if !ok {
		return nil
	}
	names := make([]string, 0, len(xobj))
	for k := range xobj {
		names = append(names, k)
	}
	sort.Strings(names)

	var out []*XForm
	seen := map[int]bool{}
	for _, name := range names {
		ref, ok := xobj[name].(pdfRef)
		if !ok || seen[ref.Num] {
			continue
		}
		obj, ok := p.doc.objects[ref.Num]
		if !ok {
			continue
		}
		st, ok := obj.Value.(*pdfStream)
		if !ok || dictGetName(st.Dict, "/Subtype") != "/Form" {
			continue
		}
		seen[ref.Num] = true
		out = append(out, p.doc.trackForm(&XForm{doc: p.doc, formID: ref.Num, bbox: bboxFromForm(p.doc, st)}))
	}
	return out
}

// ImportForm copies a Form XObject (and the resources it draws with: fonts,
// images, nested forms, …) from another document into this one, returning a new
// XForm ready to place with Page.AddForm. What its resources list and its
// content does not draw is not copied, fonts it does not select included;
// where content cannot be read (it does not decode or parse, or nests too
// deep, or is a form without resources read with more callers' than
// maxFormWorkOps allows), everything its resources list is. A form already belonging to this
// document is returned unchanged.
func (d *Document) ImportForm(form *XForm) (*XForm, error) {
	if form == nil {
		return nil, fmt.Errorf("ImportForm: nil form")
	}
	if form.doc == d {
		return form, nil
	}
	if err := form.doc.ApplyTextChanges(); err != nil {
		return nil, err
	}
	srcID, err := form.ensureBuilt()
	if err != nil {
		return nil, err
	}
	defer form.doc.holdDecoded().release()
	w := newDrawnWalk(form.doc.objects)
	if st, ok := resolveRef(form.doc.objects, pdfRef{Num: srcID}).(*pdfStream); ok {
		w.stream(st, nil, 0)
	}
	view := form.doc.importView(w, pdfRef{Num: srcID})
	remapped := d.importGraph(view.objects, pdfRef{Num: srcID}, map[int]int{})
	d.version = max(d.version, form.doc.version)
	ref, ok := remapped.(pdfRef)
	if !ok {
		return nil, fmt.Errorf("ImportForm: failed to import the form object")
	}
	return d.trackForm(&XForm{doc: d, formID: ref.Num, bbox: form.bbox}), nil
}

// bboxFromForm reads a Form XObject's /BBox as a Rectangle (zero if missing).
func bboxFromForm(d *Document, st *pdfStream) Rectangle {
	if bb := shFloats(d.objects, st.Dict["/BBox"]); len(bb) >= 4 {
		return Rectangle{LLX: bb[0], LLY: bb[1], URX: bb[2], URY: bb[3]}
	}
	return Rectangle{}
}

// build harvests the canvas content + resources into a /Form XObject
// stream, then frees the canvas's own content-stream objects (pdf-go-nvpo
// / GitHub issue #17 point 1) — their bytes are already copied into the
// returned stream, so keeping them around would only duplicate content in
// the saved file (or, for anything drawn on the canvas after this point,
// leak content that never reaches any page).
func (x *XForm) build() (*pdfStream, error) {
	content, err := x.canvas.canvasContent()
	if err != nil {
		return nil, err
	}
	resources := x.canvas.pageResources()
	if resources == nil {
		resources = pdfDict{}
	}
	stream := makeFormXObjectWithResources(content, x.bbox, resources)
	freezeDetachedCanvas(x.canvas)
	return stream, nil
}

// placedBox returns the box a built form fills where it is drawn: its /BBox
// under its /Matrix, which a form read from a file may have.
func (x *XForm) placedBox() Rectangle {
	if obj := x.doc.objects[x.formID]; obj != nil {
		if st, ok := obj.Value.(*pdfStream); ok {
			if llx, lly, urx, ury, ok := formPlacementBbox(x.doc.objects, st, identityMatrix()); ok {
				return Rectangle{LLX: llx, LLY: lly, URX: urx, URY: ury}
			}
		}
	}
	return x.bbox
}

// checkBox rejects a form whose box has no size to scale from.
func (x *XForm) checkBox(context string) error {
	if bw, bh := x.Size(); !(bw > 0 && bh > 0) || nonFinite(bw) || nonFinite(bh) {
		return fmt.Errorf("%s: form size must be positive and finite, got %v x %v", context, bw, bh)
	}
	return nil
}

// AddForm places the form on the page so its box maps onto rect, preserving
// the form's own scale per axis. The form is built (frozen) on the first call
// and reused for every subsequent placement — one /Form XObject, many Do
// invocations across pages and positions. A zero-size rect is rejected.
// NewFormStamp places one rotated, translucent or behind the page's content.
func (p *Page) AddForm(form *XForm, rect Rectangle) error {
	if form == nil {
		return fmt.Errorf("AddForm: nil form")
	}
	// Checked here, not only in appendToContentStream below:
	// registerFormXObject registers a resource into p's own /Resources
	// before p ever reaches its own appendToContentStream call (GitHub
	// issue #20 point 2, shadowhunter1470-svg) — relevant when p itself
	// is a detached canvas (nesting one form's placement inside another).
	if err := p.checkCanvasNotFrozen(); err != nil {
		return err
	}
	if form.doc != p.doc {
		return fmt.Errorf("AddForm: form belongs to a different document (use Document.ImportForm first)")
	}
	if err := checkFinite("AddForm", "rect coordinates", rect.LLX, rect.LLY, rect.URX, rect.URY); err != nil {
		return err
	}
	if rect.URX <= rect.LLX || rect.URY <= rect.LLY {
		return fmt.Errorf("AddForm: rect must be non-empty")
	}
	if err := form.checkBox("AddForm"); err != nil {
		return err
	}

	id, err := form.ensureBuilt()
	if err != nil {
		return err
	}
	name := p.registerFormXObject(pdfRef{Num: id})

	// Map the form bbox onto rect (scale per axis, then translate).
	bw, bh := form.bbox.URX-form.bbox.LLX, form.bbox.URY-form.bbox.LLY
	sx, sy := (rect.URX-rect.LLX)/bw, (rect.URY-rect.LLY)/bh
	tx := rect.LLX - sx*form.bbox.LLX
	ty := rect.LLY - sy*form.bbox.LLY
	ops := fmt.Sprintf("q\n%s 0 0 %s %s %s cm\n%s Do\nQ\n",
		formNum(sx), formNum(sy), formNum(tx), formNum(ty), name)
	return p.appendToContentStream([]byte(ops))
}

// formNum formats a coordinate compactly (no exponent, trimmed) for the cm
// operator.
func formNum(v float64) string {
	return realString(v)
}
