// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"maps"
	"slices"
	"testing"
)

// The image that replaces another one is drawn as its file has it: nothing
// the dictionary said of the old samples applies to it, or stays in the file.
func TestReplaceLeavesNothingOfTheOldImage(t *testing.T) {
	samples := func(mark string, n int) []byte {
		return append([]byte(removedMark+mark), bytes.Repeat([]byte("."), n)...)[:n]
	}
	stencil := func(d *Document, mark string) pdfRef {
		return asObject(d, &pdfStream{Decoded: true, Data: samples(mark, 32), Dict: pdfDict{"/Type": pdfName("/XObject"),
			"/Subtype": pdfName("/Image"), "/ImageMask": true, "/Width": 8, "/Height": 32, "/BitsPerComponent": 1}})
	}
	marked := func(d *Document, mark string) pdfRef { return asObject(d, pdfDict{"/Mark": removedMark + mark}) }
	old := map[string]func(d *Document) pdfDict{
		"nothing special": func(*Document) pdfDict { return nil },
		"decoding":        func(*Document) pdfDict { return pdfDict{"/Decode": pdfArray{1, 0, 1, 0, 1, 0}} },
		"a colour key":    func(*Document) pdfDict { return pdfDict{"/Mask": pdfArray{0, 60, 0, 60, 0, 60}} },
		"a stencil mask":  func(d *Document) pdfDict { return pdfDict{"/Mask": stencil(d, "-mask")} },
		"a stencil": func(*Document) pdfDict {
			return pdfDict{"/ImageMask": true, "/BitsPerComponent": 1, "/ColorSpace": nil}
		},
		"a soft mask": func(d *Document) pdfDict {
			return pdfDict{"/SMask": asObject(d, &pdfStream{Decoded: true, Data: samples("-soft", 36), Dict: pdfDict{"/Type": pdfName("/XObject"),
				"/Subtype": pdfName("/Image"), "/ColorSpace": pdfName("/DeviceGray"), "/Width": 6, "/Height": 6, "/BitsPerComponent": 8}})}
		},
		"a mask in the data": func(*Document) pdfDict { return pdfDict{"/SMaskInData": 1} },
		"what it was": func(d *Document) pdfDict {
			return pdfDict{"/Metadata": marked(d, "-metadata"), "/Alternates": pdfArray{pdfDict{"/Image": stencil(d, "-alternate")}}, "/OPI": pdfDict{"/2.0": marked(d, "-opi")},
				"/AF": pdfArray{marked(d, "-af")}, "/PieceInfo": marked(d, "-piece"), "/Measure": marked(d, "-measure"), "/PtData": marked(d, "-points"),
				"/ID": removedMark + "-id", "/LastModified": removedMark + "-date", "/Vendor": marked(d, "-vendor"),
				"/DecodeParms": marked(d, "-parms"), "/F": marked(d, "-file"), "/FFilter": pdfName("/DCTDecode"), "/DL": 7}
		},
	}
	pic := image.NewRGBA(image.Rect(0, 0, 16, 16))
	see := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := range 256 {
		c := color.NRGBA{R: uint8(i / 4), G: uint8(i), A: 255}
		pic.Set(i%16, i/16, c)
		c.A = uint8(i)
		see.Set(i%16, i/16, c)
	}
	files := map[string][]byte{}
	for name, write := range map[string]func(b *bytes.Buffer) error{
		"PNG": func(b *bytes.Buffer) error { return png.Encode(b, pic) }, "PNG with alpha": func(b *bytes.Buffer) error { return png.Encode(b, see) },
		"JPEG": func(b *bytes.Buffer) error { return jpeg.Encode(b, pic, nil) },
	} {
		var b bytes.Buffer
		mustT(t, write(&b))
		files[name] = b.Bytes()
	}
	for name, entries := range old {
		for format, file := range files {
			t.Run(name+"/"+format, func(t *testing.T) {
				builtAndOpened(t, func(t *testing.T) *Document {
					d := NewDocument(100, 100)
					dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 4, "/Height": 4, "/ColorSpace": pdfName("/DeviceRGB"),
						"/BitsPerComponent": 8, "/Name": pdfName("/Im0"), "/Interpolate": false, "/Intent": pdfName("/Perceptual"), "/StructParent": 3,
						"/OC": asObject(d, pdfDict{"/Type": pdfName("/OCG"), "/Name": keptMark + "-layer"})}
					maps.Copy(dict, entries(d))
					if dict["/ColorSpace"] == nil {
						delete(dict, "/ColorSpace")
					}
					page := pageOf(t, d, 1).pageDict()
					page["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im0": asObject(d, &pdfStream{Dict: dict, Decoded: true, Data: bytes.Repeat([]byte{200}, 48)})}}
					page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte("q 80 0 0 80 10 10 cm /Im0 Do Q")})
					d.RemoveUnusedObjects() // the content the page had
					return d
				}, func(t *testing.T, d *Document) {
					d.RemoveUnusedObjects() // a save packs the samples anew, without the old parameters
					fresh := NewDocument(100, 100)
					mustT(t, pageOf(t, fresh, 1).AddImageFromStream(bytes.NewReader(file), Rectangle{10, 10, 90, 90}))
					infos, err := pageOf(t, d, 1).ImageInfos()
					mustT(t, err)
					mustT(t, infos[0].ReplaceFromStream(bytes.NewReader(file)))
					if !slices.Equal(pagePixels(t, d, 1), pagePixels(t, fresh, 1)) {
						t.Error("the image is not drawn as one added")
					}
					out := saved(t, d)
					checkSavedFile(t, d, out)
					if fileHolds(out, removedMark) {
						t.Error("something of the old image is in the file")
					}
					checkMarks(t, out, nil, []string{"-layer"})
					back := reopened(t, out)
					names, _ := resolveRefToDict(back.objects, pageOf(t, back, 1).pageResources()["/XObject"])
					got := slices.Sorted(maps.Keys(resolveRef(back.objects, names["/Im0"]).(*pdfStream).Dict))
					want := []string{"/BitsPerComponent", "/ColorSpace", "/Filter", "/Height", "/Intent", "/Interpolate", "/Length", "/Name", "/OC", "/StructParent", "/Subtype", "/Type", "/Width"}
					if format == "PNG with alpha" {
						want = append(want, "/SMask")
						slices.Sort(want)
					}
					if !slices.Equal(got, want) {
						t.Errorf("the image has the entries %v, want %v", got, want)
					}
				})
			})
		}
	}
}
