// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"slices"
	"testing"
)

// An inline JPEG packed by another filter before DCTDecode, ASCIIHex or
// Flate, is drawn and extracted as the same picture as one written as it is.
// Only the first filter was looked at: the file was read as samples, and
// nothing was drawn (pdf-go-n4wo).
func TestInlineJPEGBehindAnotherFilter(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	for i := range 64 {
		img.SetGray(i%8, i/8, color.Gray{Y: uint8(i * 4)})
	}
	var file, packed bytes.Buffer
	mustT(t, jpeg.Encode(&file, img, nil))
	w := zlib.NewWriter(&packed)
	_, err := w.Write(file.Bytes())
	mustT(t, err)
	mustT(t, w.Close())
	draw := func(filter, data string) *Document {
		d := NewDocument(30, 30)
		pageOf(t, d, 1).pageDict()["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true,
			Data: []byte("q 24 0 0 24 3 3 cm BI /W 8 /H 8 /CS /G /BPC 8 /F " + filter + " ID " + data + "\nEI Q")})
		return d
	}
	blank := pagePixels(t, draw("/DCT", ""), 1)
	plain := draw("/DCT", file.String())
	want := pagePixels(t, plain, 1)
	if slices.Equal(want, blank) {
		t.Fatal("the JPEG written as it is is not drawn: the case tests nothing")
	}
	for name, d := range map[string]*Document{
		"ASCIIHex":    draw("[/AHx /DCT]", hex.EncodeToString(file.Bytes())+">"),
		"full names":  draw("[/ASCIIHexDecode /DCTDecode]", hex.EncodeToString(file.Bytes())+">"),
		"Flate":       draw("[/Fl /DCT]", packed.String()),
		"Flate first": draw("[/FlateDecode /DCTDecode] /DP [null null]", packed.String()),
	} {
		if !slices.Equal(want, pagePixels(t, d, 1)) {
			t.Errorf("%s: the picture is drawn otherwise than the JPEG written as it is", name)
		}
		infos, err := pageOf(t, d, 1).ImageInfos()
		mustT(t, err)
		if len(infos) != 1 || infos[0].Format != ImageFormatJPEG {
			t.Fatalf("%s: %d images (%+v), want 1, a JPEG", name, len(infos), infos)
		}
		got, err := infos[0].Extract()
		mustT(t, err)
		if got.Format != ImageFormatJPEG || !bytes.Equal(got.Data, file.Bytes()) {
			t.Errorf("%s: extracted as format %v, %d bytes; want the JPEG file, %d bytes", name, got.Format, len(got.Data), file.Len())
		}
	}
	// Samples written as they are, with no filter, are not a file.
	infos, err := pageOf(t, draw("[]", string(img.Pix)), 1).ImageInfos()
	mustT(t, err)
	if len(infos) != 1 || infos[0].Format != ImageFormatPNG {
		t.Errorf("samples with no filter: %+v, want one image read as samples", infos)
	}
}
