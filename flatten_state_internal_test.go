// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"testing"
)

// Flattening draws what a viewer shows of a widget: the appearance of the
// state it is in, and nothing when that state has none or the widget is
// hidden. The page is the same picture before and after.
func TestFlattenDrawsWhatTheWidgetShows(t *testing.T) {
	const red, blue = "1 0 0 rg 0 0 50 50 re f\n", "0 0 1 rg 0 0 50 50 re f\n"
	for _, tc := range []struct {
		name  string
		state string
		flags int
		of    []string // the states that have an appearance
		draws bool
	}{
		{"off without an appearance", "/Off", 4, []string{"/On"}, false},
		{"off with one", "/Off", 4, []string{"/On", "/Off"}, true},
		{"on", "/On", 4, []string{"/On", "/Off"}, true},
		{"a state it does not have", "/Other", 4, []string{"/On", "/Off"}, false},
		{"hidden", "/On", 4 | 2, []string{"/On"}, false},
		{"not viewed", "/On", 4 | 32, []string{"/On"}, false},
	} {
		// The states may be a dictionary in place or an object.
		for _, indirect := range []bool{false, true} {
			build := func() *Document {
				d := NewDocument(200, 200)
				states := pdfDict{}
				for _, s := range tc.of {
					look := red
					if s == "/Off" {
						look = blue
					}
					form := plainForm(pdfDict{}, look)
					form.Dict["/BBox"] = pdfArray{0, 0, 50, 50}
					states[s] = asObject(d, form)
				}
				ap := pdfDict{"/N": states}
				if indirect {
					ap["/N"] = asObject(d, states)
				}
				widget := asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"), "/FT": pdfName("/Btn"),
					"/T": "box", "/F": tc.flags, "/Rect": pdfArray{10, 10, 60, 60}, "/AS": pdfName(tc.state), "/AP": ap})
				d.pages[0].Value.(pdfDict)["/Annots"] = pdfArray{widget}
				if d.catalog == nil {
					d.catalog = pdfDict{}
				}
				d.catalog["/AcroForm"] = pdfDict{"/Fields": pdfArray{widget}}
				return d
			}
			var blank, before bytes.Buffer
			mustT(t, pageOf(t, NewDocument(200, 200), 1).RenderPNG(&blank, RenderOptions{DPI: 72}))
			mustT(t, pageOf(t, build(), 1).RenderPNG(&before, RenderOptions{DPI: 72}))
			if drawn := !bytes.Equal(blank.Bytes(), before.Bytes()); drawn != tc.draws {
				t.Fatalf("%s: the widget is shown = %v, want %v", tc.name, drawn, tc.draws)
			}
			for call, flatten := range map[string]func(d *Document) error{
				"Document":   func(d *Document) error { return d.Flatten() },
				"Field":      func(d *Document) error { return d.Form().Fields()[0].Flatten() },
				"Annotation": func(d *Document) error { return pageOf(t, d, 1).Annotations().All()[0].Flatten() },
			} {
				d := build()
				mustT(t, flatten(d))
				var after bytes.Buffer
				mustT(t, pageOf(t, d, 1).RenderPNG(&after, RenderOptions{DPI: 72}))
				if !bytes.Equal(before.Bytes(), after.Bytes()) {
					t.Errorf("%s, states an object %v: %s.Flatten changed what the page shows", tc.name, indirect, call)
				}
				if n := len(pageOf(t, d, 1).Annotations().All()); n != 0 {
					t.Errorf("%s: %s.Flatten left %d annotations", tc.name, call, n)
				}
			}
		}
	}
}
