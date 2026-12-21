// SPDX-License-Identifier: MIT

package asposepdf

import "fmt"

// FormStamp overlays (or underlays) a Form XObject of the document itself,
// such as a seal or a watermark of several parts drawn once on the canvas of
// CreateForm. It is drawn as a PdfPageStamp draws its page: scaled to fit Rect
// keeping its aspect ratio, positioned by HAlign/VAlign, turned by RotateAngle
// about the centre of Rect, and with Opacity applied to the form as a whole,
// so that its parts do not show through each other. However many pages it is
// stamped on, the form is in the file once. Construct with NewFormStamp.
//
// Page.AddForm places a form upright and opaque, stretched to a rectangle.
type FormStamp struct {
	stampBase
	form *XForm
}

// NewFormStamp creates a stamp that draws form: one made with CreateForm, or
// obtained from ImportForm, ImportPage or Page.Forms of the document it is to
// be stamped on. A form is fitted by its box under its /Matrix, which a form
// read from a file may have; it returns an error when that box is empty or
// not finite.
//
// Example:
//
//	seal := doc.CreateForm(220, 90)
//	// … draw on seal.Canvas() …
//	st, err := asposepdf.NewFormStamp(seal)
//	st.HAlign, st.VAlign = asposepdf.HAlignCenter, asposepdf.VAlignMiddle
//	st.RotateAngle, st.Opacity = 45, 0.3
//	err = doc.AddStamp(st)
func NewFormStamp(form *XForm) (*FormStamp, error) {
	if form == nil {
		return nil, fmt.Errorf("NewFormStamp: nil form")
	}
	if err := form.checkBox("NewFormStamp"); err != nil {
		return nil, err
	}
	if err := checkStampBox("NewFormStamp", form.placedBox()); err != nil {
		return nil, err
	}
	return &FormStamp{stampBase: stampBase{Opacity: 1}, form: form}, nil
}

func (s *FormStamp) applyToPage(p *Page) error {
	if s.form == nil {
		return fmt.Errorf("add stamp: a FormStamp without a form (use NewFormStamp)")
	}
	if s.form.doc != p.doc {
		return fmt.Errorf("add stamp: form belongs to a different document (use Document.ImportForm first)")
	}
	rect, err := s.resolveRect(p)
	if err != nil {
		return err
	}
	if err := rect.validate(); err != nil {
		return err
	}
	id, err := s.form.ensureBuilt()
	if err != nil {
		return err
	}
	// Building the form ends drawing on its canvas, which p may be.
	if err := p.checkCanvasNotFrozen(); err != nil {
		return err
	}
	return p.drawFormStamp(id, s.form.placedBox(), rect, &s.stampBase)
}
