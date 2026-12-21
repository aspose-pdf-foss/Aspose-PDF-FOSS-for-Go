// SPDX-License-Identifier: MIT

package asposepdf

import "testing"

// TestDropUnusedLater: what a call made once a page replaced is dropped
// before the save, when nothing uses it then; what is used again by then,
// what a live XForm handle places, and an object that took the number of
// one already gone stay (GitHub issue #38 point 9).
func TestDropUnusedLater(t *testing.T) {
	d := NewDocument(200, 200)
	form := func() int {
		return d.addObject(&pdfStream{Dict: pdfDict{"/Subtype": pdfName("/Form")}, Data: []byte("q Q"), Decoded: true})
	}
	gone, used, held, renumbered := form(), form(), form(), form()
	d.dropUnusedLater([]int{gone, used, held, renumbered, 9999})
	if d.objects[gone] == nil {
		t.Fatal("dropped at once: the call is to leave it to the save")
	}
	// Before the save: placed again, held by a handle, its number taken.
	pageOf(t, d, 1).pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/U": pdfRef{Num: used}}}
	d.trackForm(&XForm{doc: d, formID: held})
	d.objects[renumbered] = &pdfObject{Num: renumbered, Value: pdfDict{"/Other": true}}
	d.dropUnlinked()
	if d.objects[gone] != nil {
		t.Error("what nothing uses is still there")
	}
	for name, num := range map[string]int{"used again": used, "held": held, "renumbered": renumbered} {
		if d.objects[num] == nil {
			t.Errorf("the object %s is gone", name)
		}
	}
	if d.replaced != nil {
		t.Errorf("the record is kept: %v", d.replaced)
	}
}
