// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
)

// grayPhoto is an image of w by h with a sample other than 0 everywhere.
func grayPhoto(w, h int, entries pdfDict) *pdfStream {
	dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": w, "/Height": h,
		"/BitsPerComponent": 8, "/ColorSpace": pdfName("/DeviceGray")}
	maps.Copy(dict, entries)
	pix := make([]byte, w*h)
	for i := range pix {
		pix[i] = byte(1 + i%200)
	}
	return &pdfStream{Dict: dict, Data: pix, Decoded: true}
}

// zeros counts the samples of an image that are 0.
func zeros(t *testing.T, st *pdfStream) int {
	t.Helper()
	pix, err := decodeStreamOnce(st)
	mustT(t, err)
	return bytes.Count(pix, []byte{0})
}

var leftHalf = Rectangle{LLX: 50, LLY: 0, URX: 150, URY: 300}

// The masks of an image show what it does: they lose the samples under the
// region too, each on its own grid, and the entries with other versions of
// the image or with data about it go.
func TestRedactionTakesWhatMasksAndOtherEntriesShow(t *testing.T) {
	d := NewDocument(300, 300)
	soft := grayPhoto(40, 40, pdfDict{"/Matte": pdfArray{0}})
	stencil := grayPhoto(16, 8, pdfDict{"/ImageMask": true, "/BitsPerComponent": 1, "/ColorSpace": nil})
	stencil.Data = bytes.Repeat([]byte{0xff}, 16)
	delete(stencil.Dict, "/ColorSpace")
	alt := grayPhoto(20, 20, nil)
	for i := range alt.Data {
		alt.Data[i] = 77
	}
	img := grayPhoto(20, 20, pdfDict{
		"/SMask": asObject(d, soft), "/Mask": asObject(d, stencil),
		"/Metadata":   asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/Metadata")}, Data: []byte(removedMark + "-xmp"), Decoded: true}),
		"/Alternates": pdfArray{pdfDict{"/Image": asObject(d, alt)}},
		"/PieceInfo":  pdfDict{"/App": pdfDict{"/Private": removedMark + "-piece"}},
		"/Intent":     pdfName("/Perceptual"), "/Interpolate": true, "/Name": pdfName("/Photo"),
		"/OC": asObject(d, pdfDict{"/Type": pdfName("/OCG"), "/Name": "a layer"}),
	})
	p := pageOf(t, d, 1)
	p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": asObject(d, img)}}
	mustT(t, replacePageContents(p, []byte("q "+drawnUnder(upright)+" /Im0 Do Q")))
	redactOver(t, p, leftHalf)
	file, back := redactedFile(t, d)

	if fileHolds(file, removedMark) {
		t.Error("the file has what was said of the image")
	}
	st := onlyImage(t, back) // the alternate would be another
	for _, k := range []string{"/Intent", "/Interpolate", "/Name", "/OC"} {
		if st.Dict[k] == nil {
			t.Errorf("%s is gone", k)
		}
	}
	if n := zeros(t, st); n != 200 {
		t.Errorf("%d samples of the image are gone, want 200", n)
	}
	mask, _ := resolveRef(back.objects, st.Dict["/SMask"]).(*pdfStream)
	if mask == nil || zeros(t, mask) != 800 || mask.Dict["/Matte"] == nil {
		t.Errorf("the soft mask: %v", mask)
	}
	sten, _ := resolveRef(back.objects, st.Dict["/Mask"]).(*pdfStream)
	if sten == nil {
		t.Fatal("no stencil")
	}
	if pix, err := decodeStreamOnce(sten); err != nil || !bytes.Equal(pix, bytes.Repeat([]byte{0, 0xff}, 8)) {
		t.Errorf("the stencil is %x, %v", pix, err)
	}
}

// An image of one colour under a mask of many samples, as producers draw
// text and logos: the image stays, its mask is cut.
func TestRedactionOfAMaskFinerThanItsImage(t *testing.T) {
	d := NewDocument(300, 300)
	// A row of it begins with the predictor's number, 1: from the left.
	img := &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 1, "/Height": 1,
		"/BitsPerComponent": 8, "/ColorSpace": pdfName("/DeviceRGB"), "/Filter": pdfName("/FlateDecode"), "/DecodeParms": pdfDict{"/Predictor": 15, "/Colors": 3, "/Columns": 1},
		"/SMask": asObject(d, grayPhoto(40, 40, nil))}, Data: flateEncode([]byte("\x01\x10\x20\x30"))}
	p := pageOf(t, d, 1)
	p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": asObject(d, img)}}
	mustT(t, replacePageContents(p, []byte("q "+drawnUnder(upright)+" /Im0 Do Q")))
	redactOver(t, p, leftHalf)
	_, back := redactedFile(t, d)
	st := onlyImage(t, back)
	if pix, err := decodeStreamOnce(st); err != nil || string(pix) != "\x10\x20\x30" {
		t.Errorf("the image is %x, %v", pix, err)
	}
	if n := zeros(t, resolveRef(back.objects, st.Dict["/SMask"]).(*pdfStream)); n != 800 {
		t.Errorf("%d samples of the mask are gone, want 800", n)
	}
}

// The other way round: samples of the image are under the region, and none of
// its mask's is.
func TestRedactionOfAnImageFinerThanItsMask(t *testing.T) {
	d := NewDocument(300, 300)
	p := pageOf(t, d, 1)
	p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": asObject(d, grayPhoto(20, 20, pdfDict{"/SMask": asObject(d, grayPhoto(1, 1, nil))}))}}
	mustT(t, replacePageContents(p, []byte("q "+drawnUnder(upright)+" /Im0 Do Q")))
	redactOver(t, p, leftHalf)
	_, back := redactedFile(t, d)
	st := onlyImage(t, back)
	if mask, ok := resolveRef(back.objects, st.Dict["/SMask"]).(*pdfStream); !ok || zeros(t, st) != 200 || zeros(t, mask) != 0 {
		t.Errorf("%d samples gone, the mask is %v", zeros(t, st), st.Dict["/SMask"])
	}
}

// The alpha a JPEG 2000 file has in it (/SMaskInData) becomes a soft mask.
func TestRedactionKeepsTheAlphaInsideAJPEG2000File(t *testing.T) {
	_, back := redactedFile(t, imagePage(t, &pdfStream{Dict: pdfDict{
		"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 6, "/Height": 5, "/SMaskInData": 1, "/Filter": pdfName("/JPXDecode"),
	}, Data: jpxStream(t, jpxRGBA)}, upright, leftHalf))
	st := onlyImage(t, back)
	mask, _ := resolveRef(back.objects, st.Dict["/SMask"]).(*pdfStream)
	if mask == nil || st.Dict["/SMaskInData"] != nil || samplesPerPixel(back.objects, st.Dict["/ColorSpace"], nil) != 3 {
		t.Fatalf("the image is %v", st.Dict)
	}
	alpha, err := decodeStreamOnce(mask)
	mustT(t, err)
	pix, err := decodeStreamOnce(st)
	mustT(t, err)
	for y := range 5 {
		for x := range 6 {
			for c, v := range append(bytes.Clone(pix[(y*6+x)*3:(y*6+x)*3+3]), alpha[y*6+x]) {
				want := jpxSample(x, y, c)
				if x < 3 {
					want = 0
				}
				if v != want {
					t.Fatalf("component %d of %d, %d is %d, want %d", c, x, y, v, want)
				}
			}
		}
	}
}

// Only the placement the region cuts gets a copy. The image itself stays for
// the other placements, and leaves the file with the last of them.
func TestRedactionCutsTheImageForThatPlacementOnly(t *testing.T) {
	const there = " q 50 0 0 50 240 240 cm /Im0 Do Q"
	for _, c := range []struct {
		name, content, second string
		region                Rectangle
		gone                  []int // the samples gone of each image in the file
	}{
		{"one", "", "", leftHalf, []int{200}},
		{"another on the page", there, "", leftHalf, []int{0, 200}},
		{"another on the next page", "", there, leftHalf, []int{0, 200}},
		{"another that is redacted whole", there, "", Rectangle{LLX: 150, LLY: 0, URX: 300, URY: 300}, []int{200}},
		{"two at the same place", " q " + drawnUnder(upright) + " /Im0 Do Q", "", leftHalf, []int{200}},
		{"another at the place, turned over", " q -200 0 0 200 250 50 cm /Im0 Do Q", "", leftHalf, []int{200, 200}},
		{"two that are cut", " q 100 0 0 50 100 240 cm /Im0 Do Q", "", leftHalf, []int{200, 200}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := imagePage(t, grayPhoto(20, 20, nil), upright, c.region)
			p := pageOf(t, d, 1)
			if c.content != "" {
				data, err := p.contentStreams()
				mustT(t, err)
				mustT(t, replacePageContents(p, append(data, c.content...)))
			}
			mustT(t, d.AddBlankPage(300, 300))
			next := pageOf(t, d, 2)
			if c.second != "" {
				// The pages share their resources.
				next.pageDict()["/Resources"] = p.pageDict()["/Resources"]
				mustT(t, replacePageContents(next, []byte(c.second)))
			}
			_, back := redactedFile(t, d)
			got := map[int]int{}
			for _, st := range imagesIn(back) {
				got[zeros(t, st)]++
			}
			want := map[int]int{}
			for _, n := range c.gone {
				want[n]++
			}
			if !maps.Equal(got, want) {
				t.Errorf("images by the samples gone: %v, want %v", got, want)
			}
			if c.second != "" {
				imgs, err := pageOf(t, back, 2).ExtractImages()
				if err != nil || len(imgs) != 1 {
					t.Errorf("the next page has %d images, %v", len(imgs), err)
				}
			}
		})
	}
}

// The copy for one page does not serve another page whose region is another.
func TestRedactionCopiesAnImageForEachRegion(t *testing.T) {
	d := imagePage(t, grayPhoto(20, 20, nil), upright, leftHalf)
	mustT(t, d.AddBlankPage(300, 300))
	p := pageOf(t, d, 2)
	p.pageDict()["/Resources"] = maps.Clone(pageOf(t, d, 1).pageDict()["/Resources"].(pdfDict))
	mustT(t, replacePageContents(p, []byte("q "+drawnUnder(upright)+" /Im0 Do Q")))
	redactOver(t, p, Rectangle{LLX: 50, LLY: 0, URX: 100, URY: 300})
	_, back := redactedFile(t, d)
	got := map[int]int{}
	for _, st := range imagesIn(back) {
		got[zeros(t, st)]++
	}
	if want := map[int]int{200: 1, 100: 1}; !maps.Equal(got, want) {
		t.Errorf("images by the samples gone: %v, want %v", got, want)
	}
}

// An image that is the mask of another at the place where it is drawn itself
// has a mask of its own, which is cut as well. As a mask it has none.
func TestRedactionOfAnImageThatIsAlsoAMask(t *testing.T) {
	d := NewDocument(300, 300)
	inner := asObject(d, grayPhoto(30, 30, nil))
	both := asObject(d, grayPhoto(20, 20, pdfDict{"/SMask": inner}))
	p := pageOf(t, d, 1)
	p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": asObject(d, grayPhoto(10, 10, pdfDict{"/SMask": both})), "/Im1": both}}
	mustT(t, replacePageContents(p, []byte("q "+drawnUnder(upright)+" /Im0 Do /Im1 Do Q")))
	redactOver(t, p, leftHalf)
	_, back := redactedFile(t, d)
	got := map[int]int{} // the samples gone of the mask by the width of the image
	for _, st := range imagesIn(back) {
		mask := resolveRef(back.objects, st.Dict["/SMask"]).(*pdfStream)
		got[toInt(st.Dict["/Width"])] = zeros(t, mask)
		if toInt(st.Dict["/Width"]) == 10 && mask.Dict["/SMask"] != nil {
			t.Error("the mask has a mask")
		}
	}
	if want := map[int]int{10: 200, 20: 450}; !maps.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// The same image at the same place of many pages, as a letterhead, is copied
// once for all of them.
func TestRedactionCopiesALetterheadOnce(t *testing.T) {
	d := imagePage(t, grayPhoto(20, 20, nil), upright, leftHalf)
	first := pageOf(t, d, 1)
	for n := 2; n <= 5; n++ {
		mustT(t, d.AddBlankPage(300, 300))
		p := pageOf(t, d, n)
		p.pageDict()["/Resources"] = maps.Clone(first.pageDict()["/Resources"].(pdfDict))
		mustT(t, replacePageContents(p, []byte("q "+drawnUnder(upright)+" /Im0 Do Q")))
		redactOver(t, p, leftHalf)
	}
	_, back := redactedFile(t, d)
	if n := zeros(t, onlyImage(t, back)); n != 200 {
		t.Errorf("%d samples are gone, want 200", n)
	}
	for n := 1; n <= 5; n++ {
		if imgs, err := pageOf(t, back, n).ExtractImages(); err != nil || len(imgs) != 1 {
			t.Errorf("page %d has %d images, %v", n, len(imgs), err)
		}
	}
}

// Images a form or an annotation draws are cut where they are on the page.
func TestRedactionCutsImagesInFormsAndAppearances(t *testing.T) {
	form := func(d *Document) pdfRef {
		img := asObject(d, grayPhoto(20, 20, nil))
		inner := asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 1, 1},
			"/Resources": pdfDict{"/XObject": pdfDict{"/Im0": img}}}, Data: []byte("/Im0 Do"), Decoded: true})
		return asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 200},
			"/Resources": pdfDict{"/XObject": pdfDict{"/Fm1": inner}}}, Data: []byte("q 200 0 0 200 0 0 cm /Fm1 Do Q"), Decoded: true})
	}
	for name, place := range map[string]func(d *Document, p *Page){
		"a form": func(d *Document, p *Page) {
			p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Fm0": form(d)}}
			mustT(t, replacePageContents(p, []byte("q 1 0 0 1 50 50 cm /Fm0 Do Q")))
		},
		"an appearance": func(d *Document, p *Page) {
			a := NewStampAnnotation(p, Rectangle{LLX: 50, LLY: 50, URX: 250, URY: 250}, StampNameDraft)
			mustT(t, p.Annotations().Add(a))
			a.annotationBaseRef().dict["/AP"] = pdfDict{"/N": form(d)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := NewDocument(300, 300)
			p := pageOf(t, d, 1)
			place(d, p)
			redactOver(t, p, leftHalf)
			_, back := redactedFile(t, d)
			st := onlyImage(t, back)
			if n := zeros(t, st); n != 200 {
				t.Errorf("%d samples are gone, want 200", n)
			}
			pix, _ := decodeStreamOnce(st)
			if pix[0] != 0 || pix[19] == 0 {
				t.Errorf("the first row is %v: the wrong half is gone", pix[:20])
			}
		})
	}
}

// Inline images, whatever they are written in.
func TestRedactionCutsInlineImages(t *testing.T) {
	raw := grayPhoto(20, 20, nil).Data
	for _, c := range []struct {
		name, head string
		data       []byte
		comps      int
	}{
		{"as they are", "/W 20 /H 20 /BPC 8 /CS /G", raw, 1},
		{"in hex", "/W 20 /H 20 /BPC 8 /CS /G /F /AHx", asciiHexPDF(raw), 1},
		{"in a colour space of the resources", "/W 10 /H 20 /BPC 8 /CS /Two /F [/AHx /Fl]", asciiHexPDF(flateEncode(raw)), 2},
		{"a stencil", "/W 20 /H 20 /IM true /F /AHx", asciiHexPDF(bytes.Repeat([]byte{0xff, 0xff, 0xf0}, 20)), 1},
		{"a JPEG with parameters", "/W 32 /H 32 /BPC 8 /CS /RGB /F [/AHx /DCT] /DP [null <</ColorTransform 1>>]", asciiHexPDF(coded(t, photoOf(32, 32, nil), 90)), 3},
		{"a JPEG", "/W 32 /H 32 /BPC 8 /CS /RGB /F [/AHx /DCT]", asciiHexPDF(coded(t, photoOf(32, 32, nil), 90)), 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := NewDocument(300, 300)
			p := pageOf(t, d, 1)
			p.pageDict()["/Resources"] = pdfDict{"/ColorSpace": pdfDict{"/Two": pdfArray{pdfName("/DeviceN"),
				pdfArray{pdfName("/Gold"), pdfName("/Black")}, pdfName("/DeviceGray"), pdfDict{"/FunctionType": 2, "/Domain": pdfArray{0, 1, 0, 1}, "/N": 1}}}}
			content := "q " + drawnUnder(upright) + "\nBI " + c.head + "\nID " + string(c.data) + "\nEI Q 1 0 0 rg 260 260 5 5 re f"
			mustT(t, replacePageContents(p, []byte(content)))
			redactOver(t, p, leftHalf)
			_, back := redactedFile(t, d)
			data, err := pageOf(t, back, 1).contentStreams()
			mustT(t, err)
			ops, err := parseContentStream(data)
			mustT(t, err)
			var found contentOp
			fills := 0
			for _, op := range ops {
				switch op.Operator {
				case "BI":
					found = op
				case "f":
					fills++
				}
			}
			if found.Operator == "" || fills == 0 {
				t.Fatalf("the content is %.300s", data)
			}
			dict := found.Operands[0].(pdfDict)
			st := &pdfStream{Dict: dict, Data: []byte(found.Operands[1].(string))}
			if parms, ok := dict["/DecodeParms"].(pdfArray); strings.Contains(c.head, "/DP") && (!ok || len(parms) != 2) {
				t.Errorf("the parameters of the filters are %v", dict["/DecodeParms"])
			}
			w, h := toInt(dict["/Width"]), toInt(dict["/Height"])
			pix := samplesOfStream(t, st, w, h)
			if len(pix) != w*h*c.comps {
				t.Fatalf("%d samples, want %d", len(pix), w*h*c.comps)
			}
			for y := range h {
				row := pix[y*w*c.comps : (y+1)*w*c.comps]
				for i, v := range row[:len(row)/2] {
					if jpeg := strings.HasPrefix(c.name, "a JPEG"); v > 1 && !jpeg || jpeg && v != row[0] || c.name == "a stencil" && v != 0 {
						t.Fatalf("row %d, sample %d under the region is %d", y, i, v)
					}
				}
				if bytes.Count(row[len(row)/2:], []byte{0}) > 2 {
					t.Fatalf("row %d is gone outside the region: %v", y, row)
				}
			}
		})
	}
}

// An element of the structure that refers to the image refers to the copy
// after, and the copy has the key of the parent tree.
func TestRedactedImageStaysInTheStructure(t *testing.T) {
	d := NewDocument(300, 300)
	p := pageOf(t, d, 1)
	root := asObject(d, pdfDict{})
	page := pdfRef{Num: p.pageObj().Num}
	img := asObject(d, grayPhoto(20, 20, pdfDict{"/StructParent": 4}))
	figure := asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Figure"), "/P": root, "/Pg": page,
		"/Alt": removedMark, "/T": keptMark, "/K": pdfDict{"/Type": pdfName("/OBJR"), "/Obj": img, "/Pg": page}})
	d.objects[root.Num].Value = pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": figure,
		"/ParentTree": asObject(d, pdfDict{"/Nums": pdfArray{4, figure}})}
	d.catalog = pdfDict{"/StructTreeRoot": root, "/MarkInfo": pdfDict{"/Marked": true}}
	p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": img}}
	mustT(t, replacePageContents(p, []byte("q "+drawnUnder(upright)+" /Im0 Do Q")))
	redactOver(t, p, leftHalf)
	file, back := redactedFile(t, d)
	if fileHolds(file, removedMark) {
		t.Error("the alternate text of the figure is still there")
	}
	st := onlyImage(t, back)
	tree, _ := resolveRefToDict(back.objects, back.catalog["/StructTreeRoot"])
	fig, _ := resolveRefToDict(back.objects, tree["/K"])
	if arr, ok := resolveRefToArray(back.objects, tree["/K"]); ok && len(arr) > 0 {
		fig, _ = resolveRefToDict(back.objects, arr[0])
	}
	objr, _ := resolveRefToDict(back.objects, fig["/K"])
	if resolveRef(back.objects, objr["/Obj"]) != pdfValue(st) {
		t.Errorf("the element refers to %v", objr["/Obj"])
	}
	parents, _ := resolveRefToDict(back.objects, tree["/ParentTree"])
	if nums, _ := resolveRefToArray(back.objects, parents["/Nums"]); len(nums) != 2 || toInt(st.Dict["/StructParent"]) != 4 {
		t.Errorf("the parent tree has %v, the image %v", nums, st.Dict["/StructParent"])
	}
}

// An image that is cut and loses no sample, since all it has shows outside
// the region too, stays the one the structure refers to. Its element loses
// the text all the same: it told of what is gone from the page.
func TestCutImageThatLosesNoSampleInTheStructure(t *testing.T) {
	d := imagePage(t, grayPhoto(1, 1, nil), upright, leftHalf)
	p := pageOf(t, d, 1)
	xobjects := p.pageDict()["/Resources"].(pdfDict)["/XObject"].(pdfDict)
	root, page := asObject(d, pdfDict{}), pdfRef{Num: p.pageObj().Num}
	figure := asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Figure"), "/P": root, "/Pg": page,
		"/Alt": removedMark, "/K": pdfDict{"/Type": pdfName("/OBJR"), "/Obj": xobjects["/Im0"], "/Pg": page}})
	d.objects[root.Num].Value = pdfDict{"/Type": pdfName("/StructTreeRoot"), "/K": figure}
	d.catalog = pdfDict{"/StructTreeRoot": root, "/MarkInfo": pdfDict{"/Marked": true}}
	file, back := redactedFile(t, d)
	if fileHolds(file, removedMark) {
		t.Error("the alternate text of the figure is still there")
	}
	if z := zeros(t, onlyImage(t, back)); z != 0 {
		t.Error("the sample is gone")
	}
}

// An XObject of another kind, as PostScript, or of none is no image.
func TestRedactionLeavesOtherXObjectsAlone(t *testing.T) {
	for _, kind := range []pdfValue{pdfName("/PS"), nil} {
		st := &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject")}, Data: []byte("{}"), Decoded: true}
		if kind != nil {
			st.Dict["/Subtype"] = kind
		}
		d := imagePage(t, st, upright, leftHalf)
		mustT(t, d.ValidateRedactions())
		mustT(t, d.ApplyRedactions())
	}
}

// An image that cannot be read cannot lose what is under the region: that is
// an error, which the check before finds too, and not a redaction that leaves
// it. A region over the whole image takes it out all the same, and one that
// covers none of its samples leaves it.
func TestRedactionRefusesAnImageItCannotRead(t *testing.T) {
	bad := map[string]*pdfStream{
		"broken Flate":          grayPhoto(20, 20, pdfDict{"/Filter": pdfName("/FlateDecode")}),
		"broken JPEG":           grayPhoto(20, 20, pdfDict{"/Filter": pdfName("/DCTDecode")}),
		"broken JPEG 2000":      grayPhoto(20, 20, pdfDict{"/Filter": pdfName("/JPXDecode")}),
		"fewer components":      {Dict: pdfDict{"/Subtype": pdfName("/Image"), "/Width": 17, "/Height": 11, "/ColorSpace": pdfName("/DeviceRGB"), "/Filter": pdfName("/JPXDecode")}, Data: jpxStream(t, jpxOddGray)},
		"an unknown filter":     grayPhoto(20, 20, pdfDict{"/Filter": pdfName("/Crypt2")}),
		"an unknown space":      grayPhoto(20, 20, pdfDict{"/ColorSpace": pdfName("/Nothing")}),
		"three bits":            grayPhoto(20, 20, pdfDict{"/BitsPerComponent": 3}),
		"no size":               grayPhoto(0, 20, nil),
		"a size past the limit": grayPhoto(1, 1, pdfDict{"/Width": 1 << 20, "/Height": 1 << 20}),
	}
	for _, st := range bad {
		if st.Dict["/Filter"] != nil {
			st.Decoded = false
		}
	}
	whole := Rectangle{LLX: 40, LLY: 40, URX: 260, URY: 260}
	for name, st := range bad {
		t.Run(name, func(t *testing.T) {
			copyOf := func() *pdfStream { return &pdfStream{Dict: maps.Clone(st.Dict), Data: st.Data, Decoded: st.Decoded} }
			places := map[string]func(r Rectangle) *Document{
				"page": func(r Rectangle) *Document { return imagePage(t, copyOf(), upright, r) },
				"mask": func(r Rectangle) *Document {
					d := imagePage(t, grayPhoto(20, 20, nil), upright, r)
					onlyImage(t, d).Dict["/SMask"] = asObject(d, copyOf())
					return d
				},
				"appearance": func(r Rectangle) *Document {
					d := NewDocument(300, 300)
					p := pageOf(t, d, 1)
					a := NewStampAnnotation(p, Rectangle{LLX: 50, LLY: 50, URX: 250, URY: 250}, StampNameDraft)
					mustT(t, p.Annotations().Add(a))
					// Named in the resources of the page.
					p.pageDict()["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": asObject(d, copyOf())}}
					a.annotationBaseRef().dict["/AP"] = pdfDict{"/N": asObject(d, &pdfStream{
						Dict: pdfDict{"/BBox": pdfArray{0, 0, 1, 1}}, Data: []byte("/Im0 Do"), Decoded: true})}
					redactOver(t, p, r)
					return d
				},
			}
			for place, make := range places {
				d := make(leftHalf)
				objects := len(d.objects)
				err := d.ValidateRedactions()
				if err == nil || !strings.Contains(err.Error(), "under a redaction") {
					t.Errorf("%s: the check says %v", place, err)
				}
				if len(d.objects) != objects {
					t.Errorf("%s: the check changed the document", place)
				}
				if err := d.ApplyRedactions(); err == nil || !strings.Contains(err.Error(), "under a redaction") {
					t.Errorf("%s: %v", place, err)
				}
				d = make(whole)
				mustT(t, d.ValidateRedactions())
				mustT(t, d.ApplyRedactions())
				if n := len(imagesIn(d)); n != 0 {
					t.Errorf("%s: %d images are left under a region over them", place, n)
				}
			}
		})
	}
	inline := NewDocument(300, 300)
	p := pageOf(t, inline, 1)
	mustT(t, replacePageContents(p, []byte("q "+drawnUnder(upright)+" BI /W 20 /H 20 /BPC 8 /CS /G /F /Fl ID nothing EI Q")))
	redactOver(t, p, leftHalf)
	if err := inline.ValidateRedactions(); err == nil || !strings.Contains(err.Error(), "drawn inline") {
		t.Errorf("an inline image: the check says %v", err)
	}
	if err := inline.ApplyRedactions(); err == nil || !strings.Contains(err.Error(), "drawn inline") {
		t.Errorf("an inline image: %v", err)
	}
}

// An image with a few large samples, as a background of one colour is, shows
// all it has outside the region: it stays, and so does what is drawn.
func TestRedactionKeepsSamplesThatShowOutsideTheRegion(t *testing.T) {
	for _, n := range []int{1, 2} {
		d := imagePage(t, grayPhoto(n, n, nil), upright, Rectangle{LLX: 62, LLY: 62, URX: 149, URY: 238})
		onlyImage(t, d).Dict["/PieceInfo"] = pdfDict{}
		_, back := redactedFile(t, d)
		st := onlyImage(t, back)
		if z := zeros(t, st); z != 0 {
			t.Errorf("%d samples of %d are gone", z, n*n)
		}
		if st.Dict["/PieceInfo"] == nil {
			t.Error("the image is a copy, which it did not need")
		}
	}
	// Covered but for a hair: gone.
	_, back := redactedFile(t, imagePage(t, grayPhoto(2, 2, nil), upright, Rectangle{LLX: 51, LLY: 40, URX: 149, URY: 260}))
	if z := zeros(t, onlyImage(t, back)); z != 2 {
		t.Errorf("%d samples of 4 are gone, want 2", z)
	}
}

// An image drawn over and over at places of their own is decoded for each, as
// far as a call may.
func TestRedactingOneImageManyTimesIsBounded(t *testing.T) {
	const side = 12000
	stencil := &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": side, "/Height": side,
		"/ImageMask": true, "/BitsPerComponent": 1, "/Filter": pdfName("/FlateDecode")}, Data: flateEncode(make([]byte, side/8*side))}
	for times, ok := range map[int]bool{2: true, 2 + callAllowance(1<<20)/(side*side): false} {
		d := imagePage(t, stencil, upright)
		content := ""
		for i := range times {
			content += fmt.Sprintf(" q 200 0 0 200 50 %d cm /Im0 Do Q", i)
		}
		mustT(t, replacePageContents(pageOf(t, d, 1), []byte(content)))
		redactOver(t, pageOf(t, d, 1), leftHalf)
		back, _ := savedAndReopened(t, d)
		if err := back.ApplyRedactions(); (err == nil) != ok || err != nil && !errors.Is(err, errRepeatedWork) {
			t.Errorf("drawn %d times: %v", times, err)
		}
	}
}

// What finding the covered samples takes is bounded for a call.
func TestRedactingSamplesIsBounded(t *testing.T) {
	defer func(v int) { maxSampleRedactWork = v }(maxSampleRedactWork)
	d := imagePage(t, grayPhoto(20, 20, nil), upright, leftHalf)
	objects := len(d.objects)
	mustT(t, d.ValidateRedactions())
	if len(d.objects) != objects {
		t.Error("the check made objects")
	}
	maxSampleRedactWork = 20 // a row to see that some are covered, and the 20
	if err := d.ApplyRedactions(); !errors.Is(err, errSampleRedactWork) {
		t.Errorf("the redaction: %v", err)
	}
	maxSampleRedactWork = 21
	d = imagePage(t, grayPhoto(20, 20, nil), upright, leftHalf)
	mustT(t, d.ApplyRedactions())
	// Each image is charged once.
	maxSampleRedactWork = 42
	d = imagePage(t, grayPhoto(20, 20, nil), upright, leftHalf)
	onlyImage(t, d).Dict["/SMask"] = asObject(d, grayPhoto(20, 20, nil))
	mustT(t, d.ApplyRedactions())
	maxSampleRedactWork = 0
	d = imagePage(t, grayPhoto(20, 20, nil), upright, leftHalf)
	if err := d.ValidateRedactions(); !errors.Is(err, errSampleRedactWork) {
		t.Errorf("the check: %v", err)
	}
}

// Outside the region the page looks as it did, and under it there is nothing,
// for images in every position.
func TestRedactedImageLooksTheSameOutsideTheRegion(t *testing.T) {
	region := Rectangle{LLX: 101, LLY: 92, URX: 181, URY: 171}
	for _, at := range samplePlacements {
		t.Run(at.name, func(t *testing.T) {
			before := imagePage(t, grayPhoto(90, 70, nil), at.ctm)
			after := imagePage(t, grayPhoto(90, 70, nil), at.ctm, region)
			mustT(t, after.ApplyRedactions())
			a, err := pageOf(t, before, 1).RenderImage(RenderOptions{DPI: 72})
			mustT(t, err)
			b, err := pageOf(t, after, 1).RenderImage(RenderOptions{DPI: 72})
			mustT(t, err)
			for y := range 300 {
				for x := range 300 {
					px, py := float64(x)+0.5, 300-float64(y)-0.5
					if px > region.LLX-1.5 && px < region.URX+1.5 && py > region.LLY-1.5 && py < region.URY+1.5 {
						continue
					}
					if fmt.Sprint(a.At(x, y)) != fmt.Sprint(b.At(x, y)) {
						t.Fatalf("pixel %d, %d is %v, was %v", x, y, b.At(x, y), a.At(x, y))
					}
				}
			}
		})
	}
}
