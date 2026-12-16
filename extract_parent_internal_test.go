// SPDX-License-Identifier: MIT

package asposepdf

import "testing"

// The number of the page-tree node of a file is free once the file is read,
// and the next object made may take it, which every page still names as its
// /Parent. That does not make it part of the pages.
func TestExtractDoesNotTakeWhatHasItsParentsNumber(t *testing.T) {
	built := NewDocument(200, 200)
	mustT(t, built.AddBlankPage(200, 200))
	mustT(t, pageOf(t, built, 2).AddText(keptMark+"-two", TextStyle{Size: 12}, Rectangle{LLX: 10, LLY: 100, URX: 190, URY: 120}))
	takers := map[string]func(d *Document) (*Document, error){
		"Extract": func(d *Document) (*Document, error) { return d.Extract(PageRange{From: 2, To: 2}) },
		"Split": func(d *Document) (*Document, error) {
			parts, err := d.Split()
			if err != nil {
				return nil, err
			}
			return parts[1], nil
		},
	}
	for name, take := range takers {
		t.Run(name, func(t *testing.T) {
			d := reopened(t, saved(t, built))
			two := pageOf(t, d, 2).pageDict()
			parent, ok := two["/Parent"].(pdfRef)
			if !ok {
				t.Fatalf("/Parent is %v", two["/Parent"])
			}
			d.nextID = parent.Num // as in a file whose page tree has the highest number
			ref := asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("% " + removedMark + "-one"), Decoded: true})
			if ref != parent {
				t.Fatalf("the new object is %v, the parent %v", ref, parent)
			}
			pageOf(t, d, 1).pageDict()["/Contents"] = ref
			out, err := take(d)
			mustT(t, err)
			checkMarks(t, saved(t, out), []string{"-one"}, []string{"-two"})
		})
	}
}
