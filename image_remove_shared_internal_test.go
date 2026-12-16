// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// ImageInfo.Remove takes an image off one page. The resources that name it may
// be those of other pages, and of forms and appearances that have none of
// their own: what these draw stays as it was.

const (
	sharedImage = "the image of both pages"
	otherImage  = "the other image"
)

// waysToShare are the ways two pages can name an image in one dictionary.
var waysToShare = []struct {
	name  string
	share func(d *Document, one, two, res pdfDict)
}{
	{"one resources object", func(d *Document, one, two, res pdfDict) {
		ref := asObject(d, res)
		one["/Resources"], two["/Resources"] = ref, ref
	}},
	// As resources in place on a node of the page tree are read.
	{"one resources dictionary in place", func(d *Document, one, two, res pdfDict) {
		one["/Resources"], two["/Resources"] = res, res
	}},
	{"one /XObject object", func(d *Document, one, two, res pdfDict) {
		ref := asObject(d, res["/XObject"])
		one["/Resources"], two["/Resources"] = pdfDict{"/XObject": ref}, pdfDict{"/XObject": ref}
	}},
	{"dictionaries of their own", func(d *Document, one, two, res pdfDict) {
		xo := res["/XObject"].(pdfDict)
		own := pdfDict{}
		for k, v := range xo {
			own[k] = v
		}
		one["/Resources"], two["/Resources"] = pdfDict{"/XObject": xo}, pdfDict{"/XObject": own}
	}},
}

// imagesByHand returns a document of two pages whose shared resources name two
// images, /Im0 and /Im1. Page 1 draws both, page 2 what second draws.
func imagesByHand(t *testing.T, share func(d *Document, one, two, res pdfDict), second string) *Document {
	t.Helper()
	d := NewDocument(200, 200)
	mustT(t, d.AddBlankPage(200, 200))
	image := func(text string) pdfRef {
		st, _, err := createImageXObject(markedJPEG(text), ImageFormatJPEG)
		mustT(t, err)
		return asObject(d, st)
	}
	res := pdfDict{"/XObject": pdfDict{"/Im0": image(sharedImage), "/Im1": image(otherImage)}}
	one, two := pageOf(t, d, 1).pageDict(), pageOf(t, d, 2).pageDict()
	share(d, one, two, res)
	content := func(s string) pdfRef {
		return asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(s), Decoded: true})
	}
	one["/Contents"] = content("q 50 0 0 50 10 10 cm /Im0 Do Q q 50 0 0 50 100 100 cm /Im1 Do Q")
	two["/Contents"] = content(second)
	d.RemoveUnusedObjects() // the content the pages were made with
	return d
}

func imageNamed(t *testing.T, p *Page, name string) *ImageInfo {
	t.Helper()
	infos, err := p.ImageInfos()
	mustT(t, err)
	for i := range infos {
		if infos[i].Name == name {
			return &infos[i]
		}
	}
	t.Fatalf("page %d has no image %s", p.Number(), name)
	return nil
}

func TestRemovedImageStaysOnOtherPages(t *testing.T) {
	for _, way := range waysToShare {
		for _, read := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/read=%v", way.name, read), func(t *testing.T) {
				d := imagesByHand(t, way.share, "q 80 0 0 80 20 20 cm /Im0 Do Q")
				if read {
					d = reopened(t, saved(t, d))
				}
				want := pagePixels(t, d, 2)
				mustT(t, imageNamed(t, pageOf(t, d, 1), "/Im0").Remove())
				if !slices.Equal(want, pagePixels(t, d, 2)) {
					t.Error("page 2 is drawn otherwise than before")
				}
				file := saved(t, d)
				back := reopened(t, file)
				if !slices.Equal(want, pagePixels(t, back, 2)) {
					t.Error("page 2 of the saved file is drawn otherwise than before")
				}
				infos, err := pageOf(t, back, 1).ImageInfos()
				mustT(t, err)
				if len(infos) != 1 || infos[0].Name != "/Im1" {
					t.Errorf("page 1 has %d images, want /Im1 alone", len(infos))
				}
				if !fileHoldsWhole(file, sharedImage) || !fileHoldsWhole(file, otherImage) {
					t.Error("an image a page draws is not in the file")
				}
			})
		}
	}
}

// Another page that only lists the image is no reason to keep it.
func TestRemovedImageNoPageDrawsIsNotSaved(t *testing.T) {
	saves := map[string]func(t *testing.T, d *Document) []byte{
		"Save":                func(t *testing.T, d *Document) []byte { return saved(t, d) },
		"RemoveUnusedObjects": func(t *testing.T, d *Document) []byte { d.RemoveUnusedObjects(); return saved(t, d) },
		"Extract": func(t *testing.T, d *Document) []byte {
			part, err := d.Extract(PageRange{1, 2})
			mustT(t, err)
			return saved(t, part)
		},
		"Append": func(t *testing.T, d *Document) []byte {
			all := NewDocument(200, 200)
			mustT(t, all.Append(d))
			mustT(t, all.DeletePage(1))
			return saved(t, all)
		},
	}
	for _, way := range waysToShare {
		for name, save := range saves {
			for _, read := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/read=%v", way.name, name, read), func(t *testing.T) {
					d := imagesByHand(t, way.share, "q 80 0 0 80 20 20 cm /Im1 Do Q")
					if read {
						d = reopened(t, saved(t, d))
					}
					want := pagePixels(t, d, 2)
					mustT(t, imageNamed(t, pageOf(t, d, 1), "/Im0").Remove())
					file := save(t, d)
					if fileHoldsWhole(file, sharedImage) {
						t.Error("the image is in the file, and no page draws it")
					}
					back := reopened(t, file)
					if !slices.Equal(want, pagePixels(t, back, 2)) {
						t.Error("page 2 is drawn otherwise than before")
					}
					if n := back.RemoveUnusedObjects(); n != 0 {
						t.Errorf("the file has %d objects nothing uses", n)
					}
				})
			}
		}
	}
}

// Taken off every page in turn, the image goes with the last of them.
func TestImageRemovedFromEveryPageIsNotSaved(t *testing.T) {
	for _, way := range waysToShare {
		t.Run(way.name, func(t *testing.T) {
			d := imagesByHand(t, way.share, "q 80 0 0 80 20 20 cm /Im0 Do Q")
			mustT(t, imageNamed(t, pageOf(t, d, 1), "/Im0").Remove())
			if !fileHoldsWhole(saved(t, d), sharedImage) {
				t.Fatal("the image page 2 draws is not in the file")
			}
			mustT(t, imageNamed(t, pageOf(t, d, 2), "/Im0").Remove())
			if fileHoldsWhole(saved(t, d), sharedImage) {
				t.Error("the image is in the file, and no page draws it")
			}
		})
	}
}

// A form and an annotation's appearance with no /Resources name the image in
// those of the page.
func TestRemovedImageStaysInWhatNamesItThroughThePage(t *testing.T) {
	cases := map[string]func(d *Document, page pdfDict, inner pdfRef){
		"a form": func(d *Document, page pdfDict, inner pdfRef) {
			page["/Resources"].(pdfDict)["/XObject"].(pdfDict)["/Fm0"] = inner
			page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true,
				Data: []byte("q 50 0 0 50 10 10 cm /Im0 Do Q /Fm0 Do")})
		},
		"an appearance": func(d *Document, page pdfDict, inner pdfRef) {
			page["/Annots"] = pdfArray{asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Stamp"),
				"/Rect": pdfArray{100, 10, 180, 90}, "/AP": pdfDict{"/N": inner}})}
		},
	}
	for name, put := range cases {
		for _, read := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/read=%v", name, read), func(t *testing.T) {
				d := imagesByHand(t, waysToShare[3].share, "")
				put(d, pageOf(t, d, 1).pageDict(), asObject(d, &pdfStream{Decoded: true,
					Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{100, 10, 180, 90}},
					Data: []byte("q 80 0 0 80 100 10 cm /Im0 Do Q")}))
				if read {
					d = reopened(t, saved(t, d))
				}
				count := func(d *Document, x, y int) bool { return paintedAt(t, d, 1, x, y) }
				if !count(d, 20, 20) || !count(d, 140, 50) {
					t.Fatal("the page does not draw the image in both places")
				}
				mustT(t, imageNamed(t, pageOf(t, d, 1), "/Im0").Remove())
				back := reopened(t, saved(t, d))
				if count(back, 20, 20) {
					t.Error("the page still draws the image")
				}
				if !count(back, 140, 50) {
					t.Error(name + " lost the image with the page")
				}
			})
		}
	}
}

// paintedAt reports whether the page has something other than white at a
// point.
func paintedAt(t *testing.T, d *Document, page, x, y int) bool {
	t.Helper()
	img, err := pageOf(t, d, page).RenderImage(RenderOptions{DPI: 72})
	mustT(t, err)
	r, g, b, _ := img.At(x, img.Bounds().Dy()-1-y).RGBA()
	return r < 0xf000 || g < 0xf000 || b < 0xf000
}

// An image a form draws is refused, with nothing changed: its name is one of
// the form's resources, and the page may have another image of that name.
func TestRemovingAnImageOfAFormIsAnError(t *testing.T) {
	d := imagesByHand(t, waysToShare[0].share, "/Fm0 Do q 80 0 0 80 20 20 cm /Im1 Do Q")
	p := pageOf(t, d, 2)
	xo := p.pageResources()["/XObject"].(pdfDict)
	// The form's /Im1 is the page's /Im0.
	xo["/Fm0"] = asObject(d, &pdfStream{Decoded: true, Data: []byte("q 50 0 0 50 140 140 cm /Im1 Do Q"),
		Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 200},
			"/Resources": pdfDict{"/XObject": pdfDict{"/Im1": xo["/Im0"]}}}})
	infos, err := p.ImageInfos()
	mustT(t, err)
	if len(infos) != 2 {
		t.Fatalf("page 2 has %d images, want 2", len(infos))
	}
	before := saved(t, d)
	if err := infos[0].Remove(); err == nil {
		t.Error("no error for an image inside a form")
	}
	if !slices.Equal(before, saved(t, d)) {
		t.Error("the document changed")
	}
	mustT(t, infos[1].Remove())
	infos, err = p.ImageInfos()
	mustT(t, err)
	if len(infos) != 1 {
		t.Errorf("page 2 has %d images, want the form's", len(infos))
	}
}

// Also when the page has no image of that name, or lists the same one.
func TestRemovingAnImageOnlyAFormHasIsAnError(t *testing.T) {
	for _, listed := range []bool{false, true} {
		d := imagesByHand(t, waysToShare[0].share, "/Fm0 Do")
		p := pageOf(t, d, 2)
		xo := p.pageResources()["/XObject"].(pdfDict)
		xo["/Fm0"] = asObject(d, &pdfStream{Decoded: true, Data: []byte("q 50 0 0 50 140 140 cm /Im7 Do Q"),
			Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form"), "/BBox": pdfArray{0, 0, 200, 200},
				"/Resources": pdfDict{"/XObject": pdfDict{"/Im7": xo["/Im0"]}}}})
		if listed {
			xo["/Im7"] = xo["/Im0"]
		}
		if err := imageNamed(t, p, "/Im7").Remove(); err == nil {
			t.Errorf("listed=%v: no error for an image inside a form", listed)
		}
	}
}

// The dictionaries a page had to itself are not left in the file beside the
// ones it gets.
func TestRemovedImageLeavesNoResourcesBehind(t *testing.T) {
	ways := map[string]func(d *Document, page pdfDict){
		"an object": func(d *Document, page pdfDict) { page["/Resources"] = asObject(d, page["/Resources"]) },
		"objects in it": func(d *Document, page pdfDict) {
			res := page["/Resources"].(pdfDict)
			res["/XObject"], res["/Font"] = asObject(d, res["/XObject"]), asObject(d, pdfDict{})
		},
	}
	for name, hold := range ways {
		t.Run(name, func(t *testing.T) {
			d := imagesByHand(t, waysToShare[3].share, "")
			hold(d, pageOf(t, d, 1).pageDict())
			mustT(t, imageNamed(t, pageOf(t, d, 1), "/Im0").Remove())
			file := saved(t, d)
			if d.tookOut() || d.unlinkedEntries != nil {
				t.Error("what was removed is still on record after a save")
			}
			if n := reopened(t, file).RemoveUnusedObjects(); n != 0 {
				t.Errorf("the file has %d objects nothing uses", n)
			}
		})
	}
}

// The name may stand for another image by the time of the call.
func TestRemovingAnImageWhoseNameIsAnothersIsAnError(t *testing.T) {
	d := imagesByHand(t, waysToShare[0].share, "")
	p := pageOf(t, d, 1)
	info := imageNamed(t, p, "/Im0")
	xo := p.pageResources()["/XObject"].(pdfDict)
	xo["/Im0"] = xo["/Im1"]
	before := saved(t, d)
	if err := info.Remove(); err == nil {
		t.Error("no error, and the image listed is not on the page")
	}
	if !slices.Equal(before, saved(t, d)) {
		t.Error("the document changed")
	}
}

// An image drawn twice is listed twice, and goes with the first call.
func TestRemovingAnImageDrawnTwice(t *testing.T) {
	d := imagesByHand(t, waysToShare[0].share, "q 80 0 0 80 20 20 cm /Im0 Do Q q 20 0 0 20 150 150 cm /Im0 Do Q")
	infos, err := pageOf(t, d, 2).ImageInfos()
	mustT(t, err)
	if len(infos) != 2 {
		t.Fatalf("page 2 has %d images, want 2", len(infos))
	}
	mustT(t, infos[0].Remove())
	mustT(t, infos[1].Remove())
	infos, err = pageOf(t, d, 2).ImageInfos()
	mustT(t, err)
	if len(infos) != 0 {
		t.Errorf("page 2 has %d images left", len(infos))
	}
}

func TestFailedRemoveLeavesThePageAsItWas(t *testing.T) {
	d := imagesByHand(t, waysToShare[0].share, "")
	p := pageOf(t, d, 1)
	info := imageNamed(t, p, "/Im0")
	p.pageDict()["/Contents"] = 1 // neither a stream nor an array of them
	res, names := p.pageDict()["/Resources"], len(p.pageResources()["/XObject"].(pdfDict))
	if err := info.Remove(); err == nil {
		t.Fatal("no error for content that cannot be read")
	}
	if !reflect.DeepEqual(res, p.pageDict()["/Resources"]) || len(p.pageResources()["/XObject"].(pdfDict)) != names {
		t.Error("the resources changed")
	}
}

// A canvas is in no page tree: the images still on it are not dropped by a
// save before it is placed.
func TestRemovedImageOfACanvasLeavesTheOthers(t *testing.T) {
	d := NewDocument(200, 200)
	form := d.CreateForm(200, 200)
	c := form.Canvas()
	for i, s := range []string{sharedImage, otherImage} {
		x := float64(10 + 90*i)
		mustT(t, c.AddImageFromStream(bytes.NewReader(markedJPEG(s)), Rectangle{LLX: x, LLY: 10, URX: x + 50, URY: 60}))
	}
	infos, err := c.ImageInfos()
	mustT(t, err)
	mustT(t, infos[0].Remove())
	if fileHoldsWhole(saved(t, d), sharedImage) {
		t.Error("the removed image is in the file")
	}
	mustT(t, pageOf(t, d, 1).AddForm(form, Rectangle{URX: 200, URY: 200}))
	file := saved(t, d)
	if fileHoldsWhole(file, sharedImage) || !fileHoldsWhole(file, otherImage) {
		t.Error("the file does not hold the other image alone")
	}
	if back := reopened(t, file); paintedAt(t, back, 1, 30, 30) || !paintedAt(t, back, 1, 120, 30) {
		t.Error("the form does not draw the other image alone")
	}
}
