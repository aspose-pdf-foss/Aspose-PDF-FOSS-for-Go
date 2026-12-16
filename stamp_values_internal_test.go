// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"strings"
	"testing"
)

func pngOf(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	mustT(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 4))))
	return b.Bytes()
}

// A stamp with a number that is not finite is refused by name, before
// anything is put into the document (GitHub issue #37 point 2).
func TestStampValuesMustBeFinite(t *testing.T) {
	stamps := map[string]func(d *Document) (Stamp, *stampBase){
		"text": func(*Document) (Stamp, *stampBase) {
			s := NewTextStamp("x", TextStyle{Size: 12})
			return s, &s.stampBase
		},
		"number": func(*Document) (Stamp, *stampBase) {
			s := NewPageNumberStamp("{0}", TextStyle{Size: 12})
			return s, &s.stampBase
		},
		"image": func(*Document) (Stamp, *stampBase) {
			s, err := NewImageStampFromStream(bytes.NewReader(pngOf(t)))
			mustT(t, err)
			return s, &s.stampBase
		},
		"page": func(*Document) (Stamp, *stampBase) {
			s, err := NewPdfPageStamp(NewDocument(100, 100), 1)
			mustT(t, err)
			return s, &s.stampBase
		},
		"form": func(d *Document) (Stamp, *stampBase) {
			s, err := NewFormStamp(d.CreateForm(100, 100))
			mustT(t, err)
			return s, &s.stampBase
		},
	}
	set := map[string]func(b *stampBase, v float64){
		"RotateAngle":      func(b *stampBase, v float64) { b.RotateAngle = v },
		"Opacity":          func(b *stampBase, v float64) { b.Opacity = v },
		"Rect coordinates": func(b *stampBase, v float64) { b.Rect = Rectangle{LLX: 10, LLY: 10, URX: v, URY: 90} },
	}
	for kind, make := range stamps {
		for field, put := range set {
			for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
				d := NewDocument(200, 200)
				mustT(t, d.AddBlankPage(200, 200))
				s, base := make(d)
				put(base, v)
				n := len(d.objects)
				for how, err := range map[string]error{"Page": pageOf(t, d, 1).AddStamp(s), "Document": d.AddStamp(s)} {
					if err == nil || !strings.HasPrefix(err.Error(), "add stamp: "+field+" must be finite") {
						t.Errorf("%s stamp, %s %v, %s.AddStamp: error %v", kind, field, v, how, err)
					}
				}
				if len(d.objects) != n || len(d.pages[0].Value.(pdfDict)) != len(d.pages[1].Value.(pdfDict)) {
					t.Errorf("%s stamp, %s %v: the document was changed", kind, field, v)
				}
				put(base, 45)
				base.Opacity = 0.5
				base.Rect = Rectangle{}
				mustT(t, d.AddStamp(s))
				if bytes.Contains(saved(t, d), []byte("NaN")) {
					t.Errorf("%s stamp: NaN in the file", kind)
				}
			}
		}
	}
}
