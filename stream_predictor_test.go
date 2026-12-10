// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// tiffSample reads sample k of a row of bpc-bit samples, most significant
// bit first.
func tiffSample(row []byte, k, bpc int) int {
	v := 0
	for b := k * bpc; b < (k+1)*bpc; b++ {
		v = v<<1 | int(row[b/8]>>uint(7-b%8))&1
	}
	return v
}

// tiffSetSample writes sample k of a row.
func tiffSetSample(row []byte, k, bpc, v int) {
	for i := 0; i < bpc; i++ {
		b := k*bpc + i
		bit := byte(v>>uint(bpc-1-i)) & 1
		row[b/8] = row[b/8]&^(0x80>>uint(b%8)) | bit<<uint(7-b%8)
	}
}

// tiffPicture makes rows of samples that differ from one another, the bits
// padding a row to a whole byte zero.
func tiffPicture(rows, columns, colors, bpc int) []byte {
	rowBytes := (columns*colors*bpc + 7) / 8
	out := make([]byte, rows*rowBytes)
	seed := uint32(columns*31 + colors*7 + bpc)
	for r := 0; r < rows; r++ {
		for k := 0; k < columns*colors; k++ {
			seed = seed*1664525 + 1013904223
			tiffSetSample(out[r*rowBytes:(r+1)*rowBytes], k, bpc, int(seed>>16)&(1<<uint(bpc)-1))
		}
	}
	return out
}

// tiffPredicted codes a picture with TIFF predictor 2, as a producer does:
// every sample but a row's first pixel becomes its difference from the same
// component of the pixel to its left.
func tiffPredicted(pixels []byte, columns, colors, bpc int) []byte {
	rowBytes := (columns*colors*bpc + 7) / 8
	out := bytes.Clone(pixels)
	for start := 0; start < len(pixels); start += rowBytes {
		src, dst := pixels[start:start+rowBytes], out[start:start+rowBytes]
		for k := columns*colors - 1; k >= colors; k-- {
			tiffSetSample(dst, k, bpc, (tiffSample(src, k, bpc)-tiffSample(src, k-colors, bpc))&(1<<uint(bpc)-1))
		}
	}
	return out
}

// TestTIFFPredictor checks that predictor 2 is undone for every sample size
// and number of components, the bits padding a row left as they are. It was
// not undone at all: an image coded with it came out as the differences
// between its pixels.
func TestTIFFPredictor(t *testing.T) {
	for _, c := range []struct{ columns, colors, bpc int }{
		{4, 1, 8}, {3, 3, 8}, {5, 4, 8}, {3, 1, 16}, {3, 3, 16},
		{5, 1, 4}, {3, 3, 4}, {7, 1, 2}, {3, 4, 2}, {13, 1, 1}, {5, 3, 1},
	} {
		t.Run(fmt.Sprintf("%dx%d of %d bits", c.columns, c.colors, c.bpc), func(t *testing.T) {
			pixels := tiffPicture(3, c.columns, c.colors, c.bpc)
			coded := tiffPredicted(pixels, c.columns, c.colors, c.bpc)
			if bytes.Equal(coded, pixels) {
				t.Fatal("the picture codes to itself: it tests nothing")
			}
			if got := applyTIFFPredictor(coded, c.columns, c.colors, c.bpc); !bytes.Equal(got, pixels) {
				t.Errorf("got  % x\nwant % x", got, pixels)
			}
			parms := pdfDict{"/Predictor": 2, "/Columns": c.columns, "/Colors": c.colors, "/BitsPerComponent": c.bpc}
			got, err := decodeStream(pdfDict{"/Filter": pdfName("/FlateDecode"), "/DecodeParms": parms}, flateOf(t, coded))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, pixels) {
				t.Errorf("through the filter chain:\ngot  % x\nwant % x", got, pixels)
			}
		})
	}
}

// TestTIFFPredictorByHand pins the arithmetic on data worked out by hand:
// bytes add modulo 256, 16-bit samples as big-endian numbers with the carry
// between their bytes, one-bit samples within their bit.
func TestTIFFPredictorByHand(t *testing.T) {
	for _, c := range []struct {
		name                 string
		columns, colors, bpc int
		in, want             []byte
	}{
		{"bytes, two rows", 4, 1, 8, []byte{1, 1, 1, 1, 10, 246, 0, 5}, []byte{1, 2, 3, 4, 10, 0, 0, 5}},
		{"two components", 2, 2, 8, []byte{1, 100, 2, 3}, []byte{1, 100, 3, 103}},
		{"16 bits carry", 2, 1, 16, []byte{0x00, 0xff, 0x00, 0x01}, []byte{0x00, 0xff, 0x01, 0x00}},
		{"one bit", 8, 1, 1, []byte{0b10100000}, []byte{0b11000000}},
		{"padding kept", 3, 1, 1, []byte{0b11100000}, []byte{0b10100000}},
		{"four bits", 3, 1, 4, []byte{0x1f, 0x20}, []byte{0x10, 0x20}},
		{"last row cut short", 4, 1, 8, []byte{1, 1, 1, 1, 5, 5}, []byte{1, 2, 3, 4, 5, 10}},
	} {
		if got := applyTIFFPredictor(c.in, c.columns, c.colors, c.bpc); !bytes.Equal(got, c.want) {
			t.Errorf("%s: got % x, want % x", c.name, got, c.want)
		}
	}
}

// TestTIFFPredictorImageSurvivesSave checks an image coded with predictor 2
// through opening and saving: the writer stores a decoded stream without its
// /DecodeParms, so data left as differences was saved as the picture.
func TestTIFFPredictorImageSurvivesSave(t *testing.T) {
	const columns, colors, bpc = 6, 3, 8
	pixels := tiffPicture(4, columns, colors, bpc)
	coded := string(flateOf(t, tiffPredicted(pixels, columns, colors, bpc)))
	objs := pageWith("", "", "<< /XObject << /Im0 5 0 R >> >>", "q 100 0 0 100 0 0 cm /Im0 Do Q")
	objs = append(objs, "<< /Type /XObject /Subtype /Image /Width 6 /Height 4 /BitsPerComponent 8 /ColorSpace /DeviceRGB"+
		" /Filter /FlateDecode /DecodeParms << /Predictor 2 /Columns 6 /Colors 3 >> /Length 0 >> stream\n"+coded+"\nendstream")

	image := func(d *Document) []byte {
		t.Helper()
		for _, obj := range d.objects {
			if st, ok := obj.Value.(*pdfStream); ok && st.Dict["/Subtype"] == pdfName("/Image") {
				return decodedStreamData(st)
			}
		}
		t.Fatal("no image in the document")
		return nil
	}
	d, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	if got := image(d); !bytes.Equal(got, pixels) {
		t.Fatalf("opened:\ngot  % x\nwant % x", got, pixels)
	}
	var saved bytes.Buffer
	if _, err := d.WriteTo(&saved); err != nil {
		t.Fatal(err)
	}
	again, err := OpenStream(bytes.NewReader(saved.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got := image(again); !bytes.Equal(got, pixels) {
		t.Errorf("saved and opened again:\ngot  % x\nwant % x", got, pixels)
	}
}

// TestPNGPredictorLastRowCutShort checks that a stream whose last row is not
// whole is undone as far as it goes. It was refused, and the image, shading
// or font program it held was lost with it.
func TestPNGPredictorLastRowCutShort(t *testing.T) {
	whole := []byte{0, 1, 2, 3, 4, 2, 1, 1, 1, 1}
	for _, c := range []struct {
		name     string
		in, want []byte
	}{
		{"whole rows", whole, []byte{1, 2, 3, 4, 2, 3, 4, 5}},
		{"part of a row", append(bytes.Clone(whole), 1, 5, 5), []byte{1, 2, 3, 4, 2, 3, 4, 5, 5, 10}},
		{"part of a row on the row above", append(bytes.Clone(whole), 2, 5, 5), []byte{1, 2, 3, 4, 2, 3, 4, 5, 7, 8}},
		{"a byte alone after the rows", append(bytes.Clone(whole), 9), []byte{1, 2, 3, 4, 2, 3, 4, 5}},
		{"only a byte", []byte{9}, []byte{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := applyPNGPredictor(c.in, 4, 1)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, c.want) {
				t.Errorf("got % d, want % d", got, c.want)
			}
			parms := pdfDict{"/Predictor": 12, "/Columns": 4}
			got, err = decodeStream(pdfDict{"/Filter": pdfName("/FlateDecode"), "/DecodeParms": parms}, flateOf(t, c.in))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, c.want) {
				t.Errorf("through the filter chain: got % d, want % d", got, c.want)
			}
		})
	}
}

// TestPredictorRowSizeOverflow: /Columns, /Colors and /BitsPerComponent were
// each within their range while their product, the bits of a row, was not
// within that of an int on a 32-bit build: 2^24 columns of 16 colours of 8
// bits are 2^31 bits, a negative row size there and a panic when the file
// was opened, and 2^33 bits a row of no size, which the TIFF predictor
// never got past. A row past 2^31 bits is refused on every build.
func TestPredictorRowSizeOverflow(t *testing.T) {
	data := flateOf(t, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8})
	for _, predictor := range []int{2, 12} {
		for _, c := range []struct {
			colors, bpc int
			refused     bool
		}{{16, 8, true}, {32, 16, true}, {31, 4, false}} {
			t.Run(fmt.Sprintf("predictor %d, %d colours of %d bits", predictor, c.colors, c.bpc), func(t *testing.T) {
				parms := pdfDict{"/Predictor": predictor, "/Columns": 1 << 24, "/Colors": c.colors, "/BitsPerComponent": c.bpc}
				withinDeadline(t, hardeningDeadline, func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("panic: %v", r)
						}
					}()
					_, err := decodeStream(pdfDict{"/Filter": pdfName("/FlateDecode"), "/DecodeParms": parms}, data)
					if refused := err != nil && strings.Contains(err.Error(), "out of range"); refused != c.refused {
						t.Errorf("err = %v, refused %v, want %v", err, refused, c.refused)
					}
				})
			})
		}
	}
}

// TestPNGPredictorPixelStep checks the distance to the sample on the left for
// pixels that do not fill whole bytes: three colours of four bits are twelve
// bits, two bytes back, which rounding down made one.
func TestPNGPredictorPixelStep(t *testing.T) {
	for _, c := range []struct {
		name        string
		colors, bpc int
		in, want    []byte
	}{
		{"three colours of four bits, Sub", 3, 4, []byte{1, 0x12, 0x34, 0x56}, []byte{0x12, 0x34, 0x68}},
		{"three colours of four bits, Paeth", 3, 4, []byte{4, 0x12, 0x34, 0x56}, []byte{0x12, 0x34, 0x68}},
		{"three colours of four bits, Average", 3, 4, []byte{3, 0x12, 0x34, 0x56}, []byte{0x12, 0x34, 0x5f}},
		{"one colour of four bits", 1, 4, []byte{1, 0x12, 0x34, 0x56}, []byte{0x12, 0x46, 0x9c}},
		{"three colours of sixteen bits", 3, 16, []byte{1, 1, 2, 3, 4, 5, 6, 10, 10, 10, 10, 10, 10}, []byte{1, 2, 3, 4, 5, 6, 11, 12, 13, 14, 15, 16}},
	} {
		columns := len(c.want) * 8 / (c.colors * c.bpc)
		parms := pdfDict{"/Predictor": 15, "/Columns": columns, "/Colors": c.colors, "/BitsPerComponent": c.bpc}
		got, err := reversePredictor(parms, c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !bytes.Equal(got, c.want) {
			t.Errorf("%s: got % x, want % x", c.name, got, c.want)
		}
	}
}

// TestDecodeParmsValuesByReference checks streams whose decode parameters are
// themselves indirect references (/Columns 6 0 R). They were decoded when
// read with the defaults in place of the values, and that passed for the
// stream's data.
func TestDecodeParmsValuesByReference(t *testing.T) {
	rows := []byte{0, 1, 2, 3, 4, 2, 1, 1, 1, 1} // PNG predictor, four columns
	want := []byte{1, 2, 3, 4, 2, 3, 4, 5}
	z := string(flateOf(t, rows))
	stream := func(dict string) string {
		return "<< " + dict + " /Length 0 >> stream\n" + z + "\nendstream"
	}
	fax := string(packBits(faxRuns(3, 2, 3) + faxRuns(1, 6, 1)))

	for _, c := range []struct {
		name string
		objs []string // from object 5 on
		want map[int][]byte
	}{
		{"a value", []string{
			stream("/Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 6 0 R >>"), "4",
		}, map[int][]byte{5: want}},
		{"a value in an array of parameters", []string{
			stream("/Filter [/FlateDecode] /DecodeParms [<< /Predictor 6 0 R /Columns 7 0 R >>]"), "12", "4",
		}, map[int][]byte{5: want}},
		{"a value in parameters that are a reference", []string{
			stream("/Filter /FlateDecode /DecodeParms 7 0 R"), "4", "<< /Predictor 12 /Columns 6 0 R >>",
			stream("/Filter /FlateDecode /DecodeParms 7 0 R"),
		}, map[int][]byte{5: want, 8: want}},
		{"a reference to nothing is the default", []string{
			stream("/Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 4 /Colors 99 0 R >>"),
		}, map[int][]byte{5: want}},
		{"fax columns and rows", []string{
			"<< /Filter /CCITTFaxDecode /DecodeParms << /K 6 0 R /Columns 7 0 R /Rows 8 0 R /BlackIs1 9 0 R /EndOfBlock false >> /Length 0 >> stream\n" + fax + "\nendstream",
			"0", "8", "2", "true",
		}, map[int][]byte{5: {0x18, 0x7e}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := append(pageWith("", "", "<< >>", ""), c.objs...)
			d, err := openCrafted(t, hardeningPDF(objs...))
			if err != nil {
				t.Fatal(err)
			}
			for num, data := range c.want {
				st := d.objects[num].Value.(*pdfStream)
				if !st.Decoded {
					t.Errorf("stream %d was left encoded", num)
				}
				if got := decodedStreamData(st); !bytes.Equal(got, data) {
					t.Errorf("stream %d: got % x, want % x", num, got, data)
				}
			}
		})
	}

	t.Run("shared parameters keep their reference", func(t *testing.T) {
		objs := append(pageWith("", "", "<< >>", ""),
			stream("/Filter /FlateDecode /DecodeParms 7 0 R"), "4", "<< /Predictor 12 /Columns 6 0 R >>")
		d, err := openCrafted(t, hardeningPDF(objs...))
		if err != nil {
			t.Fatal(err)
		}
		if _, isRef := d.objects[7].Value.(pdfDict)["/Columns"].(pdfRef); !isRef {
			t.Error("the parameters object several streams may name was changed in place")
		}
	})

	t.Run("a value that is no number stays a reference", func(t *testing.T) {
		objs := append(pageWith("", "", "<< >>", ""),
			stream("/Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 3 0 R >>"))
		d, err := openCrafted(t, hardeningPDF(objs...))
		if err != nil {
			t.Fatal(err)
		}
		st := d.objects[5].Value.(*pdfStream)
		if st.Decoded {
			t.Error("decoded with a page for /Columns")
		}
		if _, isRef := st.Dict["/DecodeParms"].(pdfDict)["/Columns"].(pdfRef); !isRef {
			t.Error("a dictionary was taken in for /Columns")
		}
	})
}

// TestHasIndirectParms pins what keeps a stream encoded until its parameters
// are resolved.
func TestHasIndirectParms(t *testing.T) {
	ref := pdfRef{Num: 9}
	for _, c := range []struct {
		name string
		v    pdfValue
		want bool
	}{
		{"none", nil, false},
		{"direct", pdfDict{"/Columns": 4}, false},
		{"the dictionary", ref, true},
		{"one of an array", pdfArray{pdfNull{}, ref}, true},
		{"a value", pdfDict{"/Predictor": 12, "/Columns": ref}, true},
		{"a value in an array", pdfArray{pdfNull{}, pdfDict{"/Columns": ref}}, true},
		{"the JBIG2 globals", pdfDict{"/JBIG2Globals": ref}, false},
		{"an array of direct ones", pdfArray{pdfDict{"/K": -1}, pdfNull{}}, false},
	} {
		if got := hasIndirectParms(c.v); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
