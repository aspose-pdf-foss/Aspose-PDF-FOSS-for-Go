// SPDX-License-Identifier: MIT

package asposepdf

import "testing"

// Taking the structure out takes its elements, with /Type or without, those
// the tree reaches and those whose parents lead to its root, and leaves a
// dictionary of another producer that has a structure type in /S and a
// dictionary in /P (GitHub issue #38 point 6).
func TestDroppingTheStructureLeavesWhatTheTreeDoesNotReach(t *testing.T) {
	d := NewDocument(200, 200)
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	root := pdfDict{"/Type": pdfName("/StructTreeRoot")}
	rootRef := asObject(d, root)
	nested := pdfDict{"/S": pdfName("/Span"), "/Alt": "nested"} // without /P, which only /K finds
	nestedRef := asObject(d, nested)
	untyped := pdfDict{"/S": pdfName("/P"), "/P": rootRef, "/K": pdfArray{nestedRef}}
	untypedRef := asObject(d, untyped)
	typed := asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Div"), "/P": rootRef})
	kids := asObject(d, pdfArray{untypedRef, typed}) // an array held as an object
	root["/K"] = kids
	d.catalog["/StructTreeRoot"] = rootRef
	// Named from outside the tree too, so that only knowing it for an
	// element takes it out.
	d.catalog["/Holder"] = pdfArray{nestedRef, untypedRef}
	d.catalog["/MarkInfo"] = pdfDict{"/Marked": true}
	// Another producer's dictionaries, of the shape an element without /Type has.
	private := asObject(d, pdfDict{"/S": pdfName("/Custom"), "/P": pdfDict{"/Owner": "app"}, "/Data": "kept"})
	d.catalog["/AppData"] = private
	pagePrivate := asObject(d, pdfDict{"/S": pdfName("/Note"), "/P": private})
	d.pages[0].Value.(pdfDict)["/AppNote"] = pagePrivate

	_, err := d.Sanitize(HiddenDataSanitizationOptions{ConvertPagesToImages: true})
	mustT(t, err)
	for name, ref := range map[string]pdfRef{"the element without /Type": untypedRef, "the nested element": nestedRef, "the element with /Type": typed} {
		if d.objects[ref.Num] != nil {
			t.Errorf("%s is still in the document", name)
		}
	}
	for name, ref := range map[string]pdfRef{"the dictionary of the catalog": private, "the dictionary of the page": pagePrivate} {
		if d.objects[ref.Num] == nil {
			t.Errorf("%s was taken out", name)
		}
	}
	if got, _ := resolveRefToDict(d.objects, d.catalog["/AppData"]); got["/Data"] != "kept" {
		t.Errorf("/AppData is %v", d.catalog["/AppData"])
	}
}
