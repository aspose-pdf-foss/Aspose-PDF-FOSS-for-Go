// SPDX-License-Identifier: MIT

package asposepdf

import (
	"strings"
	"testing"
)

// An import of a page or a form takes the fonts its content selects and not
// the ones its resources list for other content: a subset font of another page
// is the characters of its text, and its /ToUnicode says which (GHSA-wgqr-r96r-69vj
// point 4).

// fontsListedForOthers is a document whose first page draws with Helvetica and
// lists, beside it, the embedded font the second page draws with, and a form on
// the first page that does the same. The embedded font carries a marker.
func fontsListedForOthers(t *testing.T) (*Document, *XForm) {
	t.Helper()
	d := NewDocument(300, 400)
	mustT(t, d.AddBlankPage(300, 400))
	first, second := pageOf(t, d, 1), pageOf(t, d, 2)
	font, err := d.LoadFont("testdata/DejaVuSans.ttf")
	mustT(t, err)
	mustT(t, second.AddTextAt("secret", TextStyle{Font: font, Size: 12}, 50, 300))
	mustT(t, first.AddTextAt("shown", TextStyle{Font: FontHelvetica, Size: 12}, 50, 300))
	form := d.CreateForm(100, 50)
	mustT(t, form.Canvas().AddTextAt("formtext", TextStyle{Font: FontHelvetica, Size: 12}, 5, 20))
	mustT(t, first.AddForm(form, Rectangle{LLX: 50, LLY: 100, URX: 150, URY: 150}))
	var embedded pdfValue
	for _, v := range second.pageResources()["/Font"].(pdfDict) {
		embedded = v
	}
	ref, ok := embedded.(pdfRef)
	if !ok {
		t.Fatal("the embedded font is not an object")
	}
	d.objects[ref.Num].Value.(pdfDict)["/Marker"] = removedMark + "-otherfont"
	first.pageResources()["/Font"].(pdfDict)["/Other"] = ref
	formObj := d.objects[form.formID]
	formRes, _ := resolveRefToDict(d.objects, formObj.Value.(*pdfStream).Dict["/Resources"])
	fonts, _ := resolveRefToDict(d.objects, formRes["/Font"])
	fonts["/Other"] = ref
	return d, form
}

func TestImportLeavesTheFontsOfOthers(t *testing.T) {
	calls := map[string]func(t *testing.T, target, src *Document, form *XForm){
		"ImportPage": func(t *testing.T, target, src *Document, _ *XForm) {
			f, err := target.ImportPage(src, 1)
			mustT(t, err)
			mustT(t, pageOf(t, target, 1).AddForm(f, Rectangle{URX: 300, URY: 400}))
		},
		"PdfPageStamp": func(t *testing.T, target, src *Document, _ *XForm) {
			stamp, err := NewPdfPageStamp(src, 1)
			mustT(t, err)
			mustT(t, pageOf(t, target, 1).AddStamp(stamp))
		},
		"ImportForm": func(t *testing.T, target, _ *Document, form *XForm) {
			f, err := target.ImportForm(form)
			mustT(t, err)
			mustT(t, pageOf(t, target, 1).AddForm(f, Rectangle{LLX: 50, LLY: 100, URX: 150, URY: 150}))
		},
	}
	for name, call := range calls {
		for _, read := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "/built", true: "/read"}[read], func(t *testing.T) {
				src, form := fontsListedForOthers(t)
				if read {
					src = reopened(t, saved(t, src))
					forms := pageOf(t, src, 1).Forms()
					if len(forms) != 1 {
						t.Fatalf("%d forms on the page read back", len(forms))
					}
					form = forms[0]
				}
				if !fileHolds(saved(t, src), removedMark+"-otherfont") {
					t.Fatal("the source does not hold the font: the case tests nothing")
				}
				target := NewDocument(300, 400)
				call(t, target, src, form)
				file := saved(t, target)
				if fileHolds(file, removedMark+"-otherfont") {
					t.Error("the font only the other page draws is in the file")
				}
				text, err := pageOf(t, reopened(t, file), 1).ExtractText()
				mustT(t, err)
				if !strings.Contains(text, "formtext") || name != "ImportForm" && !strings.Contains(text, "shown") {
					t.Errorf("text %q", text)
				}
			})
		}
	}
}

// Deleting a page leaves the fonts the resources it shares list: no content
// selects them, but the /DA of an annotation may name one.
func TestDeletingAPageKeepsTheFontsListed(t *testing.T) {
	d := NewDocument(300, 400)
	mustT(t, d.AddBlankPage(300, 400))
	font := asObject(d, pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Courier"), "/Marker": keptMark + "-dafont"})
	res := asObject(d, pdfDict{"/Font": pdfDict{"/Cour": font}})
	for _, p := range d.pages {
		p.Value.(pdfDict)["/Resources"] = res
	}
	d.pages[1].Value.(pdfDict)["/Annots"] = pdfArray{asObject(d, pdfDict{
		"/Type": pdfName("/Annot"), "/Subtype": pdfName("/FreeText"), "/Rect": pdfArray{50, 50, 200, 80},
		"/Contents": "note", "/DA": "/Cour 12 Tf 0 g",
	})}
	mustT(t, d.DeletePage(1))
	if !fileHolds(saved(t, d), keptMark+"-dafont") {
		t.Error("the font the /DA names is gone")
	}
}
