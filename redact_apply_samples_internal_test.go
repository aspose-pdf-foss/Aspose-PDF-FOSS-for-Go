// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// imagePage is a page of 300 x 300 that draws an image under ctm, and
// redactions over the regions.
func imagePage(t *testing.T, img *pdfStream, ctm [6]float64, regions ...Rectangle) *Document {
	t.Helper()
	d := NewDocument(300, 300)
	p := pageOf(t, d, 1)
	if space, ok := img.Dict["/ColorSpace"].(pdfArray); ok && operandName(space[0]) == "/ICCBased" {
		img.Dict["/ColorSpace"] = pdfArray{space[0], asObject(d, space[1])}
	}
	p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": pdfRef{Num: d.addObject(img)}}}
	mustT(t, replacePageContents(p, []byte("q "+drawnUnder(ctm)+" /Im0 Do Q")))
	redactOver(t, p, regions...)
	return d
}

func drawnUnder(m [6]float64) string {
	return fmt.Sprintf("%f %f %f %f %f %f cm", m[0], m[1], m[2], m[3], m[4], m[5])
}

func redactOver(t *testing.T, p *Page, regions ...Rectangle) {
	t.Helper()
	for _, r := range regions {
		mustT(t, p.Annotations().Add(NewRedactAnnotation(p, r)))
	}
}

// redactedFile applies the redactions and returns the file saved, and the
// document read from it.
func redactedFile(t *testing.T, d *Document) ([]byte, *Document) {
	t.Helper()
	objects := len(d.objects)
	mustT(t, d.ValidateRedactions())
	if len(d.objects) != objects {
		t.Error("ValidateRedactions made objects")
	}
	mustT(t, d.ApplyRedactions())
	var b bytes.Buffer
	_, err := d.WriteTo(&b)
	mustT(t, err)
	back, err := OpenStream(bytes.NewReader(b.Bytes()))
	mustT(t, err)
	return b.Bytes(), back
}

// imagesIn returns the image objects of a document that are no masks of
// others.
func imagesIn(d *Document) []*pdfStream {
	masks := map[*pdfStream]bool{}
	var all, out []*pdfStream
	for _, obj := range d.objects {
		if st, ok := obj.Value.(*pdfStream); ok && dictGetName(st.Dict, "/Subtype") == "/Image" {
			all = append(all, st)
			for _, key := range []string{"/SMask", "/Mask"} {
				if m, ok := resolveRef(d.objects, st.Dict[key]).(*pdfStream); ok {
					masks[m] = true
				}
			}
		}
	}
	for _, st := range all {
		if !masks[st] {
			out = append(out, st)
		}
	}
	return out
}

func onlyImage(t *testing.T, d *Document) *pdfStream {
	t.Helper()
	imgs := imagesIn(d)
	if len(imgs) != 1 {
		t.Fatalf("%d images in the file, want 1", len(imgs))
	}
	return imgs[0]
}

// sampleState says by looking at points of a sample on the page whether the
// regions cover all of it (true, true), leave a good part of it to see (false,
// true), or something between, which a test leaves open.
func sampleState(ctm [6]float64, regions []Rectangle, w, h, x, y int) (covered, sure bool) {
	in := func(u, v float64) bool {
		px, py := matApplyPoint(ctm, (float64(x)+u)/float64(w), 1-(float64(y)+v)/float64(h))
		for _, r := range regions {
			if px >= r.LLX && px <= r.URX && py >= r.LLY && py <= r.URY {
				return true
			}
		}
		return false
	}
	all, inner := true, true
	for i := 0; i <= 16; i++ {
		for j := 0; j <= 16; j++ {
			u, v := float64(i)/16, float64(j)/16
			if !in(u, v) {
				all = false
				if u > 0.15 && u < 0.85 && v > 0.15 && v < 0.85 {
					inner = false
				}
			}
		}
	}
	return all, all || !inner
}

func bitsAt(row []byte, from, n int) (v int) {
	for i := from; i < from+n; i++ {
		v = v<<1 | int(row[i/8]>>(7-i%8)&1)
	}
	return v
}

var samplePlacements = []struct {
	name string
	ctm  [6]float64
}{
	{"upright", [6]float64{200, 0, 0, 150, 50, 60}},
	{"upside down and mirrored", [6]float64{-200, 0, 0, -150, 250, 210}},
	{"a quarter turned", [6]float64{0, 150, -200, 0, 250, 60}},
	{"a quarter turned back", [6]float64{0, -150, 200, 0, 50, 210}},
	{"turned", [6]float64{170, 98, -70, 121, 90, 40}},
	{"skewed", [6]float64{200, 40, 60, 150, 20, 50}},
	{"skewed and mirrored", [6]float64{-200, -40, 60, 150, 220, 90}},
	{"skewed along its rows", [6]float64{200, 0, 90, 150, 10, 60}},
	{"skewed along its columns", [6]float64{200, 90, 0, 150, 50, 20}},
}

// A sample that leans does not fill its box: two regions that leave a corner
// of the box free cover it when it does not reach into the corner, whichever
// way it leans.
func TestRegionsTogetherCoverALeaningSample(t *testing.T) {
	for _, c := range []struct {
		name    string
		ctm     [6]float64
		a, b    Rectangle
		covered bool
	}{
		{"along the row, above", [6]float64{100, 0, 100, 100, 0, 0}, Rectangle{LLX: 40, URX: 200, URY: 100}, Rectangle{URX: 200, URY: 50}, true},
		{"along the row, below", [6]float64{100, 0, 100, 100, 0, 0}, Rectangle{URX: 160, URY: 100}, Rectangle{LLY: 50, URX: 200, URY: 100}, true},
		{"along the row, the other way", [6]float64{100, 0, -100, 100, 100, 0}, Rectangle{URX: 160, URY: 100}, Rectangle{URX: 200, URY: 50}, true},
		{"along the column, below", [6]float64{100, 100, 0, 100, 0, 0}, Rectangle{URX: 50, URY: 200}, Rectangle{LLY: 40, URX: 100, URY: 200}, true},
		{"along the column, above", [6]float64{100, 100, 0, 100, 0, 0}, Rectangle{LLX: 50, URX: 100, URY: 200}, Rectangle{URX: 100, URY: 160}, true},
		{"a corner it reaches into", [6]float64{100, 0, 100, 100, 0, 0}, Rectangle{LLX: 120, URX: 200, URY: 100}, Rectangle{URX: 200, URY: 50}, false},
	} {
		cover := newSampleCover(c.ctm, []QuadPoint{rectAsQuadPoint(c.a), rectAsQuadPoint(c.b)})
		if got := len(cover.row(1, 1, 0)) == 1; got != c.covered {
			t.Errorf("%s: covered is %v", c.name, got)
		}
	}
}

var sampleRegions = []struct {
	name  string
	rects []Rectangle
}{
	{"one", []Rectangle{{LLX: 101, LLY: 92, URX: 181, URY: 171}}},
	{"past an edge", []Rectangle{{LLX: 120, LLY: -50, URX: 500, URY: 130}}},
	{"two that meet in a sample", []Rectangle{{LLX: 91, LLY: 92, URX: 141.3, URY: 151}, {LLX: 141.3, LLY: 92, URX: 201, URY: 151}}},
	{"four that meet in a sample", []Rectangle{
		{LLX: 91, LLY: 92, URX: 141, URY: 131}, {LLX: 141, LLY: 92, URX: 201, URY: 131},
		{LLX: 91, LLY: 131, URX: 141, URY: 171}, {LLX: 141, LLY: 131, URX: 201, URY: 171}}},
	{"two that cross", []Rectangle{{LLX: 80, LLY: 120, URX: 220, URY: 150}, {LLX: 130, LLY: 80, URX: 160, URY: 200}}},
}

// The samples under the regions are zero in the file, and the others are as
// they were, whatever the samples are and however the image lies. A file of
// an image that differs under the regions alone is the same file.
func TestRedactionOverwritesTheSamplesItCovers(t *testing.T) {
	palette := strings.Repeat("\x10\x20\x30\x40\x50\x60\x70\x80\x90", 86)[:768]
	icc := func(n int) pdfValue {
		return pdfArray{pdfName("/ICCBased"), &pdfStream{Dict: pdfDict{"/N": n}, Data: []byte("a profile"), Decoded: true}}
	}
	formats := []struct {
		name       string
		comps, bpc int
		entries    pdfDict
	}{
		{"gray", 1, 8, pdfDict{"/ColorSpace": pdfName("/DeviceGray")}},
		{"gray of 1 bit", 1, 1, pdfDict{"/ColorSpace": pdfName("/DeviceGray"), "/Decode": pdfArray{1, 0}}},
		{"gray of 2 bits", 1, 2, pdfDict{"/ColorSpace": pdfArray{pdfName("/CalGray"), pdfDict{"/WhitePoint": pdfArray{1, 1, 1}}}}},
		{"gray of 4 bits", 1, 4, pdfDict{"/ColorSpace": pdfName("/DeviceGray")}},
		{"gray of 16 bits", 1, 16, pdfDict{"/ColorSpace": pdfName("/DeviceGray")}},
		{"RGB", 3, 8, pdfDict{"/ColorSpace": pdfName("/DeviceRGB"), "/Interpolate": true}},
		{"RGB of 1 bit", 3, 1, pdfDict{"/ColorSpace": pdfArray{pdfName("/DeviceRGB")}}},
		{"RGB of 4 bits", 3, 4, pdfDict{"/ColorSpace": pdfArray{pdfName("/Lab"), pdfDict{"/WhitePoint": pdfArray{1, 1, 1}}}}},
		{"CMYK", 4, 8, pdfDict{"/ColorSpace": pdfName("/DeviceCMYK")}},
		{"CMYK of 16 bits", 4, 16, pdfDict{"/ColorSpace": icc(4)}},
		{"a profile of 3", 3, 8, pdfDict{"/ColorSpace": icc(3)}},
		{"indexed", 1, 8, pdfDict{"/ColorSpace": pdfArray{pdfName("/Indexed"), pdfName("/DeviceRGB"), 255, palette}}},
		{"indexed of 4 bits", 1, 4, pdfDict{"/ColorSpace": pdfArray{pdfName("/Indexed"), pdfName("/DeviceRGB"), 15, palette[:48]}}},
		{"a spot colour", 1, 8, pdfDict{"/ColorSpace": pdfArray{pdfName("/Separation"), pdfName("/Gold"), pdfName("/DeviceGray"), pdfDict{}}}},
		{"two inks", 2, 8, pdfDict{"/ColorSpace": pdfArray{pdfName("/DeviceN"), pdfArray{pdfName("/Gold"), pdfName("/Black")}, pdfName("/DeviceGray"), pdfDict{}}}},
		{"a stencil", 1, 1, pdfDict{"/ImageMask": true}},
		{"a colour key", 3, 8, pdfDict{"/ColorSpace": pdfName("/DeviceRGB"), "/Mask": pdfArray{0, 9, 0, 9, 0, 9}}},
	}
	const w, h = 23, 17
	for _, f := range formats {
		for _, at := range samplePlacements {
			for _, over := range sampleRegions {
				t.Run(f.name+"/"+at.name+"/"+over.name, func(t *testing.T) {
					bits := f.comps * f.bpc
					rowBytes := (w*bits + 7) / 8
					rnd := rand.New(rand.NewSource(1))
					pix := make([]byte, rowBytes*h)
					rnd.Read(pix)
					other := bytes.Clone(pix)
					covered, kept := 0, 0
					for y := range h {
						for x := range w {
							gone, sure := sampleState(at.ctm, over.rects, w, h, x, y)
							switch {
							case gone:
								covered++
								for b := x * bits; b < (x+1)*bits; b++ {
									other[y*rowBytes+b/8] ^= 0x80 >> (b % 8)
								}
							case sure:
								kept++
							}
						}
					}
					if covered < 5 || kept < 50 {
						t.Fatalf("%d samples covered and %d not: no test", covered, kept)
					}
					file := func(pix []byte) ([]byte, *Document) {
						dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": w, "/Height": h, "/BitsPerComponent": f.bpc, "/Filter": pdfName("/FlateDecode")}
						for k, v := range f.entries {
							dict[k] = v
						}
						return redactedFile(t, imagePage(t, &pdfStream{Dict: dict, Data: flateEncode(pix)}, at.ctm, over.rects...))
					}
					saved, d := file(pix)
					if again, _ := file(other); !bytes.Equal(saved, again) {
						t.Error("what is under the regions shows in the file")
					}
					st := onlyImage(t, d)
					got, err := decodeStreamOnce(st)
					mustT(t, err)
					if len(got) != len(pix) {
						t.Fatalf("%d bytes of samples, want %d", len(got), len(pix))
					}
					for k, v := range f.entries {
						if fmt.Sprintf("%T", resolveRef(d.objects, st.Dict[k])) != fmt.Sprintf("%T", v) {
							t.Errorf("%s is %v, want %v", k, st.Dict[k], v)
						}
					}
					for y := range h {
						for x := range w {
							gone, sure := sampleState(at.ctm, over.rects, w, h, x, y)
							for c := range f.comps {
								bit := (x*f.comps + c) * f.bpc
								v, was := bitsAt(got[y*rowBytes:], bit, f.bpc), bitsAt(pix[y*rowBytes:], bit, f.bpc)
								if gone && v != 0 || !gone && sure && v != was {
									t.Fatalf("sample %d of %d, %d is %d, covered %v, was %d", c, x, y, v, gone, was)
								}
							}
						}
					}
				})
			}
		}
	}
}
