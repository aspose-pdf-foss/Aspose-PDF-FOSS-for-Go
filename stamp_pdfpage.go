// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"math"
)

// PdfPageStamp overlays (or underlays) a page from another PDF document as a
// stamp — the source page is imported once per target document as a Form
// XObject (the one Document.ImportPage gives, with what that copies of the
// source's resources) and drawn into the
// stamp's Rect, scaled to fit while preserving aspect ratio, positioned by
// HAlign/VAlign, and honoring Opacity (of the page as a whole), RotateAngle and
// Background. Mirrors
// Aspose.PDF for .NET's PdfPageStamp. Construct with NewPdfPageStamp.
type PdfPageStamp struct {
	stampBase
	srcDoc  *Document
	srcPage int
}

// NewPdfPageStamp creates a stamp that draws page srcPageNum (1-based) of srcDoc.
func NewPdfPageStamp(srcDoc *Document, srcPageNum int) (*PdfPageStamp, error) {
	if srcDoc == nil {
		return nil, fmt.Errorf("NewPdfPageStamp: nil source document")
	}
	if err := srcDoc.ApplyTextChanges(); err != nil {
		return nil, err
	}
	if srcPageNum < 1 || srcPageNum > srcDoc.PageCount() {
		return nil, fmt.Errorf("NewPdfPageStamp: source page %d out of range [1,%d]", srcPageNum, srcDoc.PageCount())
	}
	return &PdfPageStamp{srcDoc: srcDoc, srcPage: srcPageNum}, nil
}

func (s *PdfPageStamp) applyToPage(p *Page) error {
	rect, err := s.resolveRect(p)
	if err != nil {
		return err
	}
	if err := rect.validate(); err != nil {
		return err
	}
	// The source page as a Form XObject of the target document, imported on
	// the first page stamped and reused for the others; then registered on
	// this page and drawn.
	xobjID, box, err := p.doc.importPageOnce(s.srcDoc, s.srcPage)
	if err != nil {
		return err
	}
	if box.URX <= box.LLX || box.URY <= box.LLY {
		return fmt.Errorf("draw page stamp: source page has an empty box")
	}
	return p.drawFormStamp(xobjID, box, rect, &s.stampBase)
}

// groupOfForm returns the form num as a transparency group: itself when it is
// one, else a form that draws it and is. A graphics state in effect at a Do
// reaches each thing a plain form draws by itself, so that what overlaps in a
// translucent stamp showed through; a group is composited as a whole (ISO
// 32000-1 §11.6.6). The form itself is left as it is, for its other uses.
func (d *Document) groupOfForm(num int, box Rectangle) int {
	if st, ok := d.objects[num].Value.(*pdfStream); ok {
		if _, group := transparencyGroup(d.objects, st); group {
			return num
		}
	}
	if id, ok := d.formGroups[num]; ok && d.objects[id] != nil {
		return id
	}
	group := makeFormXObjectWithResources([]byte("/Fm0 Do"), box, pdfDict{"/XObject": pdfDict{"/Fm0": pdfRef{Num: num}}})
	group.Dict["/Group"] = pdfDict{"/Type": pdfName("/Group"), "/S": pdfName("/Transparency")}
	id := d.nextID
	d.nextID++
	d.objects[id] = &pdfObject{Num: id, Value: group}
	if d.formGroups == nil {
		d.formGroups = map[int]int{}
	}
	d.formGroups[num] = id
	return id
}

// checkStampBox rejects a box a stamp cannot be scaled from: empty or not
// finite. For a form read from a file that is its /BBox under its /Matrix,
// which a /Matrix of zeros makes a point (GitHub issue #38 point 1: the
// placement was written with +Inf and NaN).
func checkStampBox(context string, box Rectangle) error {
	bw, bh := box.URX-box.LLX, box.URY-box.LLY
	if !(bw > 0 && bh > 0) || nonFinite(bw) || nonFinite(bh) || nonFinite(box.LLX) || nonFinite(box.LLY) ||
		nonFinite(1/bw) || nonFinite(1/bh) { // too small to be scaled up to any size
		return fmt.Errorf("%s: the form's box under its /Matrix is %v x %v, not a size to scale from", context, bw, bh)
	}
	return nil
}

// drawFormStamp draws the Form XObject xobjID, whose box is box, as the stamp b
// into rect: scaled to fit preserving aspect, aligned, rotated about rect's
// centre, at the stamp's opacity as a whole, in front of or behind the existing
// page content.
func (p *Page) drawFormStamp(xobjID int, box, rect Rectangle, b *stampBase) error {
	if err := checkStampBox("draw stamp", box); err != nil {
		return err
	}
	bw, bh := box.URX-box.LLX, box.URY-box.LLY
	rw, rh := rect.URX-rect.LLX, rect.URY-rect.LLY
	scale := math.Min(rw/bw, rh/bh)
	sw, sh := bw*scale, bh*scale

	var x0, y0 float64
	switch b.HAlign {
	case HAlignCenter:
		x0 = rect.LLX + (rw-sw)/2
	case HAlignRight:
		x0 = rect.URX - sw
	default: // HAlignLeft
		x0 = rect.LLX
	}
	switch b.VAlign {
	case VAlignMiddle:
		y0 = rect.LLY + (rh-sh)/2
	case VAlignBottom:
		y0 = rect.LLY
	default: // VAlignTop
		y0 = rect.URY - sh
	}

	// Placement: form space → device (fit-scale then translate; box may not
	// start at the origin).
	place := [6]float64{scale, 0, 0, scale, x0 - scale*box.LLX, y0 - scale*box.LLY}

	// Rotation about the rect centre.
	final := place
	if b.RotateAngle != 0 {
		cx, cy := rect.LLX+rw/2, rect.LLY+rh/2
		th := b.RotateAngle * math.Pi / 180
		cos, sin := math.Cos(th), math.Sin(th)
		rot := matMul(matMul(
			translateMatrix(-cx, -cy),
			[6]float64{cos, sin, -sin, cos, 0, 0}),
			translateMatrix(cx, cy))
		final = matMul(place, rot) // place applied first, then rotate
	}
	// A box finite and not empty can still be so small or so large that
	// fitting it overflows.
	if err := checkFinite("draw stamp", "the placement of the form", final[:]...); err != nil {
		return err
	}

	gs := ""
	if opacity := b.opacity(); opacity < 1 {
		gsName, err := p.ensureExtGState(opacity)
		if err != nil {
			return err
		}
		gs = gsName + " gs\n"
		xobjID = p.doc.groupOfForm(xobjID, box)
	}
	name := p.registerFormXObject(pdfRef{Num: xobjID})

	ops := fmt.Sprintf("\nq\n%s%s %s %s %s %s %s cm\n%s Do\nQ\n",
		gs,
		formatFloat(final[0]), formatFloat(final[1]), formatFloat(final[2]),
		formatFloat(final[3]), formatFloat(final[4]), formatFloat(final[5]), name)

	if b.Background {
		return p.prependToContentStream([]byte(ops))
	}
	return p.appendToContentStream([]byte(ops))
}
