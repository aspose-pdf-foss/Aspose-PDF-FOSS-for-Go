// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"strings"
	"testing"
)

// What stands for an operator and is none, as veraPDF 1.30 says too unless
// noted.
func TestUndefinedOperator(t *testing.T) {
	for _, c := range []struct{ content, want string }{
		{"q 1 0 0 1 0 0 cm NaN 0 0 5 5 re f Q", "NaN"},
		{"BX foo EX", "foo"},
		{"BX 0 0 5 5 re f EX", ""},
		{"0 0 5 5 RE f", "RE"},
		{"0 0 5 5 re 1e-07 w f", "1e-07"},
		{"0 0 5 5 re 1.5e-07 w f", "1.5e-07"},
		{"0 0 5 5 re 1,5 w f", "1,5"},
		{"0 0 5 5 re +Inf w f", "+Inf"}, // veraPDF takes it for a number
		{"-Inf 0 m", "-Inf"},            // and this
		{"0 0 5 5 re 1w f", ""},         // a 1 and a w
		{"0 0 5 5re f", ""},
		{"+.5 -1 m 1-2 w", ""},
		{"true null 0 0 5 5 re f", ""},
		{"{ 1 } pop", "{"},
		{"0 0 m ) w", ")"},
		{"0 0 m > w", ">"},
		{"0 0 m >> w", ">>"},
		{"[(a) NaN (b)] TJ", ""}, // not where an operator stands
		{"/Span <</A NaN>> BDC EMC", ""},
		{"[1 2] 0 d foo", "foo"},
		{"/P <</A [1]>> DP foo", "foo"},
		{"(foo) Tj % foo\nET", ""},
		{"(a) Tj (foo", ""},
		{"BI /W 2 /H 1 /BPC 8 /CS /G ID ab EI f", ""},
		{"BI /W 2 /H 1 /BPC 8 /CS /G ID ab EI foo", "foo"}, // veraPDF passes over it
		{"", ""},
	} {
		if got := undefinedOperator([]byte(c.content)); got != c.want {
			t.Errorf("%q: %q, want %q", c.content, got, c.want)
		}
	}
	all := `b B b* B* BDC BMC BT BX c cm CS cs d d0 d1 Do DP EMC ET EX f F f* G g gs h i j J K k l m M MP n q Q
		re RG rg ri s S SC sc SCN scn sh T* Tc Td TD Tf Tj TJ TL Tm Tr Ts Tw Tz v w W W* y ' "`
	if got := undefinedOperator([]byte(all)); got != "" {
		t.Errorf("%q is reported, and PDF defines it", got)
	}
}

// PDF/A allows no operator PDF does not define in what is drawn, wherever it
// is drawn from; content nothing draws does not count (GitHub issue #37 point 2).
func TestPDFAUndefinedOperator(t *testing.T) {
	const bad = "q NaN 0 0 5 5 re f Q"
	stream := func(dict pdfDict, content string) *pdfStream {
		return &pdfStream{Dict: dict, Data: []byte(content), Decoded: true}
	}
	form := func(own bool) *pdfStream {
		f := stream(pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 9, 9}}, bad)
		if own {
			f.Dict["/Resources"] = pdfDict{}
		}
		return f
	}
	cell := func() *pdfStream {
		return stream(pdfDict{"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1,
			"/BBox": pdfArray{0, 0, 9, 9}, "/XStep": 9, "/YStep": 9, "/Resources": pdfDict{}}, bad)
	}
	resource := func(kind string, v pdfValue) func(d *Document, page pdfDict) {
		return func(d *Document, page pdfDict) {
			entry := v
			if st, ok := v.(*pdfStream); ok {
				entry = asObject(d, st)
			}
			page["/Resources"] = pdfDict{kind: pdfDict{"/X": entry}}
		}
	}
	const square = "0 0 5 5 re f"
	for _, c := range []struct {
		name, content string
		set           func(d *Document, page pdfDict)
		want          bool
	}{
		{"nothing", square, nil, false},
		{"page", bad, nil, true},
		{"form", "/X Do", resource("/XObject", form(true)), true},
		{"form without resources", "/X Do", resource("/XObject", form(false)), true},
		{"form not drawn", square, resource("/XObject", form(true)), false},
		{"pattern", "/Pattern cs /X scn " + square, resource("/Pattern", cell()), true},
		{"pattern not used", square, resource("/Pattern", cell()), false},
		{"glyph", "BT /X 1 Tf (a) Tj ET", func(d *Document, page pdfDict) {
			resource("/Font", pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type3"), "/FontBBox": pdfArray{0, 0, 9, 9},
				"/FontMatrix": pdfArray{1, 0, 0, 1, 0, 0}, "/FirstChar": 97, "/LastChar": 97, "/Widths": pdfArray{9},
				"/Encoding":  pdfDict{"/Type": pdfName("/Encoding"), "/Differences": pdfArray{97, pdfName("/a")}},
				"/CharProcs": pdfDict{"/a": asObject(d, stream(pdfDict{}, "9 0 d0 "+bad))}})(d, page)
		}, true},
		{"soft mask", "/X gs " + square, func(d *Document, page pdfDict) {
			group := form(true)
			group.Dict["/Group"] = pdfDict{"/S": pdfName("/Transparency"), "/CS": pdfName("/DeviceRGB")}
			resource("/ExtGState", pdfDict{"/SMask": pdfDict{"/S": pdfName("/Luminosity"), "/G": asObject(d, group)}})(d, page)
		}, true},
		{"appearance", square, func(d *Document, page pdfDict) {
			page["/Annots"] = pdfArray{asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Stamp"), "/F": 4,
				"/Rect": pdfArray{0, 0, 9, 9}, "/AP": pdfDict{"/N": asObject(d, form(true))}})}
		}, true},
		{"private data", square, func(d *Document, page pdfDict) {
			page["/PieceInfo"] = pdfDict{"/A": pdfDict{"/Private": asObject(d, form(true))}}
		}, false},
		{"damaged content of one stream", "", func(d *Document, page pdfDict) {
			page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{"/Filter": pdfName("/FlateDecode")}, Data: []byte("foo")})
		}, false},
		{"damaged content", "", func(d *Document, page pdfDict) {
			page["/Contents"] = pdfArray{
				asObject(d, &pdfStream{Dict: pdfDict{"/Filter": pdfName("/FlateDecode")}, Data: []byte("foo")}),
				asObject(d, stream(pdfDict{}, square))}
		}, false},
		{"after damaged content", "", func(d *Document, page pdfDict) {
			page["/Contents"] = pdfArray{
				asObject(d, &pdfStream{Dict: pdfDict{"/Filter": pdfName("/FlateDecode")}, Data: []byte("foo")}),
				asObject(d, stream(pdfDict{}, bad))}
		}, true},
		{"damaged form", "/X Do", func(d *Document, page pdfDict) {
			f := form(true)
			f.Dict["/Filter"], f.Decoded = pdfName("/FlateDecode"), false
			resource("/XObject", f)(d, page)
		}, false},
		{"image over two streams", "", func(d *Document, page pdfDict) {
			page["/Contents"] = pdfArray{
				asObject(d, stream(pdfDict{}, "BI /W 5 /H 1 /BPC 8 /CS /G ID a")),
				asObject(d, stream(pdfDict{}, "foo EI"))}
		}, false},
	} {
		for _, format := range []PDFAFormat{PDFA1B, PDFA2B, PDFA3B, PDFA4} {
			t.Run(fmt.Sprintf("%s, %s", c.name, format), func(t *testing.T) {
				d := NewDocument(200, 200)
				if _, err := d.ConvertToPDFA(format); err != nil {
					t.Fatal(err)
				}
				page := d.pages[0].Value.(pdfDict)
				page["/Contents"] = asObject(d, stream(pdfDict{}, c.content))
				if c.set != nil {
					c.set(d, page)
				}
				d = reopened(t, saved(t, d))
				if got := pdfaHasRule(d.ValidatePDFA(format), "UNDEFINED_OPERATOR"); got != c.want {
					t.Errorf("reported %v, want %v", got, c.want)
				}
			})
		}
	}
}

// The report names the page and the word, and does not repeat a long one whole.
func TestPDFAUndefinedOperatorMessage(t *testing.T) {
	d := NewDocument(200, 200)
	mustT(t, d.AddBlankPage(200, 200))
	d.pages[1].Value.(pdfDict)["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(strings.Repeat("foo", 1000)), Decoded: true})
	var got []string
	for _, issue := range d.ValidatePDFA(PDFA2B).Issues {
		if issue.Rule == "UNDEFINED_OPERATOR" {
			got = append(got, issue.Message)
		}
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], `page 2 draws with "foofoo`) || len(got[0]) > 200 {
		t.Errorf("%q", got)
	}
}
