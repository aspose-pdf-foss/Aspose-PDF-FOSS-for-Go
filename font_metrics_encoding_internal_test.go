// SPDX-License-Identifier: MIT

package asposepdf

import (
	"math"
	"strings"
	"testing"
)

// The width tables against the bundled faces, whose metrics are those of the
// standard ones: E and F of Helvetica were 611 and 556.
func TestStandardWidthsAgreeWithTheBundledFaces(t *testing.T) {
	files := map[string]string{
		"/Helvetica": "Arimo-Regular", "/Helvetica-Bold": "Arimo-Bold", "/Helvetica-Oblique": "Arimo-Italic", "/Helvetica-BoldOblique": "Arimo-BoldItalic",
		"/Times-Roman": "Tinos-Regular", "/Times-Bold": "Tinos-Bold", "/Times-Italic": "Tinos-Italic", "/Times-BoldItalic": "Tinos-BoldItalic",
		"/Courier": "Cousine-Regular", "/Courier-Bold": "Cousine-Bold", "/Courier-Oblique": "Cousine-Italic", "/Courier-BoldOblique": "Cousine-BoldItalic",
	}
	for name, file := range files {
		f := loadStdFont(file + ".ttf")
		widths, _ := standard14Widths(name)
		n := 0
		for c, r := range winAnsiEncoding {
			gid := f.glyphID(r)
			if r == '�' || gid == 0 {
				continue
			}
			if strings.ContainsRune("ƒ¯±µ·÷", r) {
				continue // other shapes in the bundled faces; below
			}
			n++
			if w := math.Round(float64(f.glyphWidths[gid]) * 1000 / float64(f.unitsPerEm)); math.Abs(w-widths[c]) > 1 {
				t.Errorf("%s: %q is %v wide, the bundled face has %v", name, r, widths[c], w)
			}
		}
		if n < 200 {
			t.Errorf("%s: only %d characters compared", name, n)
		}
	}
	// Where Arial and Times New Roman have widths of their own: the AFM's.
	for name, want := range map[string][6]float64{
		"/Helvetica": {556, 333, 584, 556, 278, 584}, "/Helvetica-Bold": {556, 333, 584, 611, 278, 584},
		"/Times-Roman": {500, 333, 564, 500, 250, 564}, "/Times-Bold": {500, 333, 570, 556, 250, 570},
		"/Times-Italic": {500, 333, 675, 500, 250, 675}, "/Times-BoldItalic": {500, 333, 570, 576, 250, 570},
	} {
		widths, _ := standard14Widths(name)
		for i, c := range []int{0x83, 0xAF, 0xB1, 0xB5, 0xB7, 0xF7} {
			if widths[c] != want[i] {
				t.Errorf("%s: code %#x is %v wide, want %v", name, c, widths[c], want[i])
			}
		}
	}
}

// Widths from the AFM files of the two symbol fonts, which have no bundled
// face to compare with.
func TestSymbolFontWidths(t *testing.T) {
	for name, want := range map[string]map[int]float64{
		"/Symbol": {'a': 631, 'W': 768, 0xA5: 713, 0xB1: 549, 0xD5: 823, 0xE0: 494, 0xE1: 329, 0xE6: 384, 0xEF: 494, 0xF0: 0,
			0xF1: 329, 0xF2: 274, 0xF3: 686, 0xF5: 686, 0xF6: 384, 0xFB: 384, 0xFC: 494, 0xFE: 494},
		"/ZapfDingbats": {'3': 755, '4': 846, 'l': 791, 'n': 761, 0x80: 390, 0x86: 509, 0x8D: 334, 0xA1: 732, 0xA4: 910, 0xA8: 776, 0xAB: 626,
			0xAC: 788, 0xD3: 788, 0xD4: 894, 0xD5: 838, 0xD6: 1016, 0xD7: 458, 0xEF: 874, 0xF0: 0, 0xF1: 874, 0xFE: 918},
	} {
		got, _ := standard14Widths(name)
		for c, w := range want {
			if got[c] != w {
				t.Errorf("%s: code %#x is %v wide, want %v", name, c, got[c], w)
			}
		}
	}
}

// A standard font with no /Widths has the width of the glyph each code draws,
// which its encoding decides. The numbers are the advances MuPDF gives.
func TestStandardFontWidthsFollowTheEncoding(t *testing.T) {
	enc := func(s string) pdfValue { return pdfName("/" + s) }
	codes := []int{0x09, 0x27, 0x60, 0x80, 0xA0, 0xAA, 0xAE, 0xE7}
	for _, tc := range []struct {
		font string
		enc  pdfValue
		want []float64
	}{
		{"Helvetica", nil, []float64{278, 222, 222, 278, 278, 333, 500, 278}},
		{"Helvetica", enc("StandardEncoding"), []float64{278, 222, 222, 278, 278, 333, 500, 278}},
		{"Helvetica", enc("WinAnsiEncoding"), []float64{278, 191, 333, 556, 278, 370, 737, 500}},
		{"Helvetica", enc("MacRomanEncoding"), []float64{278, 191, 333, 667, 556, 1000, 1000, 667}},
		{"ArialMT", nil, []float64{278, 222, 222, 278, 278, 333, 500, 278}},
		{"ABCDEF+TimesNewRomanPSMT", nil, []float64{250, 333, 333, 250, 250, 444, 556, 250}},
		{"Times-Roman", nil, []float64{250, 333, 333, 250, 250, 444, 556, 250}},
		{"Times-Roman", enc("MacRomanEncoding"), []float64{250, 180, 333, 722, 500, 980, 889, 722}},
		{"Courier", nil, []float64{600, 600, 600, 600, 600, 600, 600, 600}},
		// /Differences: Lslash is in no WinAnsi code, and the rest stays.
		{"Helvetica", pdfDict{"/BaseEncoding": enc("WinAnsiEncoding"), "/Differences": pdfArray{0x27, pdfName("/W"), 0xAA, pdfName("/lslash")}},
			[]float64{278, 944, 333, 556, 278, 222, 737, 500}},
		// A symbol font keeps the width of its own code whatever the dictionary
		// says in Latin, and a name of its own has that glyph's.
		{"Symbol", nil, []float64{250, 439, 500, 250, 750, 753, 987, 384}},
		{"Symbol", pdfDict{"/Differences": pdfArray{0x27, pdfName("/Omega")}}, []float64{250, 768, 500, 250, 750, 753, 987, 384}},
		{"ZapfDingbats", nil, []float64{278, 0, 815, 390, 278, 694, 788, 463}},
	} {
		dict := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/" + tc.font)}
		if tc.enc != nil {
			dict["/Encoding"] = tc.enc
		}
		fi := resolveFont(nil, dict)
		for i, c := range codes {
			if tc.font == "ZapfDingbats" && c == 0x27 {
				continue
			}
			if got := fi.widths[c]; got != tc.want[i] {
				t.Errorf("%s %v: code %#x is %v wide, want %v", tc.font, tc.enc, c, got, tc.want[i])
			}
		}
	}
	// Known by its /ToUnicode alone, it is still drawn in the built-in encoding.
	tu := &pdfStream{Dict: pdfDict{}, Data: []byte("1 beginbfchar <41> <0041> endbfchar"), Decoded: true}
	fi := resolveFont(nil, pdfDict{"/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica"), "/ToUnicode": tu})
	if !fi.known || fi.widths[0x27] != 222 || fi.widths[0xAA] != 333 {
		t.Errorf("with /ToUnicode: known %v, widths %v %v", fi.known, fi.widths[0x27], fi.widths[0xAA])
	}
	// An encoding nobody knows leaves the table as it is.
	fi = resolveFont(nil, pdfDict{"/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica"), "/Encoding": pdfName("/PDFDocEncoding"), "/ToUnicode": tu})
	if fi.widths[0x27] != 191 || fi.widths[0xE7] != 500 {
		t.Errorf("an unknown encoding: widths %v %v", fi.widths[0x27], fi.widths[0xE7])
	}
	// So does an embedded program of the name whose encoding cannot be read.
	fi = resolveFont(nil, pdfDict{"/Subtype": pdfName("/TrueType"), "/BaseFont": pdfName("/Arial"),
		"/FontDescriptor": pdfDict{"/FontFile2": &pdfStream{Dict: pdfDict{}, Decoded: true}}})
	if fi.known || fi.widths[0x27] != 191 {
		t.Errorf("an unreadable program: known %v, width %v", fi.known, fi.widths[0x27])
	}
}

// A character neither the table nor the bundled face has is .notdef, with the
// width of the standard font's and not of the bundled face's; one the symbol
// fonts have under another code has the width it has there.
func TestStandardWidthOfACharacterNoFaceHas(t *testing.T) {
	for _, tc := range []struct {
		font string
		r    rune
		want float64
	}{{"/Helvetica", '\u2603', 278}, {"/Times-Roman", '\u2603', 250}, {"/Courier", '\u2603', 600}, {"/ZapfDingbats", '\u2714', 846}} {
		std, _ := standard14Widths(tc.font)
		fi := fontInfo{name: tc.font, known: true, encoding: defaultEncodingForFont(tc.font)}
		fi.encoding['A'] = tc.r
		if got := standardGlyphWidths(std, &fi)['A']; got != tc.want {
			t.Errorf("%s: %q is %v wide, want %v", tc.font, tc.r, got, tc.want)
		}
	}
}

func TestMeasureTextHelveticaCapitals(t *testing.T) {
	w, err := MeasureText("EF", TextStyle{Font: FontHelvetica, Size: 1000})
	if err != nil || math.Abs(w-(667+611)) > 0.01 {
		t.Errorf("EF is %v wide, want 1278 (%v)", w, err)
	}
}
