// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"slices"
	"testing"
)

// jpegSeg is a segment of a JPEG file: marker, length, body.
func jpegSeg(marker byte, body string) []byte {
	out := binary.BigEndian.AppendUint16([]byte{0xff, marker}, uint16(len(body)+2))
	return append(out, body...)
}

func TestStripJPEG(t *testing.T) {
	const jfif = "JFIF\x00\x01\x02\x01\x00\x48\x00\x48\x00\x00"
	cat := func(parts ...any) []byte {
		var out []byte
		for _, p := range parts {
			switch p := p.(type) {
			case string:
				out = append(out, p...)
			case []byte:
				out = append(out, p...)
			}
		}
		return out
	}
	// Parts a decoder needs; what is in coded data may look like a marker.
	const soi, eoi = "\xff\xd8", "\xff\xd9"
	dqt, sof, dht, dri := jpegSeg(0xdb, "tables"), jpegSeg(0xc2, "frame"), jpegSeg(0xc4, "codes"), jpegSeg(0xdd, "\x00\x04")
	scan := cat(jpegSeg(0xda, "scan"), "ab\xff\x00\xe1cd\xff\xd0ef\xff\xd7gh")
	image := cat(dqt, sof, dht, scan, eoi)
	for _, c := range []struct {
		name       string
		data, want []byte
	}{
		{"nothing to take", cat(soi, jpegSeg(0xe0, jfif), image), cat(soi, jpegSeg(0xe0, jfif), image)},
		{"Exif", cat(soi, jpegSeg(0xe1, "Exif\x00\x00II*"), image), cat(soi, image)},
		{"XMP", cat(soi, jpegSeg(0xe1, "http://ns.adobe.com/xap/1.0/\x00<x/>"), image), cat(soi, image)},
		{"IPTC", cat(soi, jpegSeg(0xed, "Photoshop 3.0\x008BIM"), image), cat(soi, image)},
		{"a comment", cat(soi, dqt, jpegSeg(0xfe, "by hand"), sof, dht, scan, eoi), cat(soi, image)},
		{"other applications", cat(soi, jpegSeg(0xe3, "x"), jpegSeg(0xeb, "JP c2pa"), jpegSeg(0xef, "y"), image), cat(soi, image)},
		{"an empty segment", cat(soi, jpegSeg(0xe1, ""), jpegSeg(0xfe, ""), image), cat(soi, image)},
		{"a thumbnail in JFIF", cat(soi, jpegSeg(0xe0, jfif[:12]+"\x02\x01RGBRGB"), image), cat(soi, jpegSeg(0xe0, jfif), image)},
		{"a thumbnail after JFIF", cat(soi, jpegSeg(0xe0, jfif), jpegSeg(0xe0, "JFXX\x00\x10thumb-thumb"), image), cat(soi, jpegSeg(0xe0, jfif), image)},
		{"a short JFIF", cat(soi, jpegSeg(0xe0, jfif[:9]), image), cat(soi, image)},
		{"a profile and other pictures", cat(soi, jpegSeg(0xe2, "ICC_PROFILE\x00\x01\x01icc"), jpegSeg(0xe2, "MPF\x00II*"), image),
			cat(soi, jpegSeg(0xe2, "ICC_PROFILE\x00\x01\x01icc"), image)},
		{"how colors are coded", cat(soi, jpegSeg(0xee, "Adobe\x00\x64\x00\x00\x00\x00\x02more"), jpegSeg(0xee, "Adobe"), jpegSeg(0xee, "somebody else"), image),
			cat(soi, jpegSeg(0xee, "Adobe\x00\x64\x00\x00\x00\x00\x02"), image)},
		{"between scans", cat(soi, dqt, sof, dht, scan, jpegSeg(0xfe, "late"), jpegSeg(0xe1, "Exif"), dht, scan, dri, scan, eoi),
			cat(soi, dqt, sof, dht, scan, dht, scan, dri, scan, eoi)},
		{"after the end", cat(soi, image, "trailer", soi, image), cat(soi, image)},
		{"fill bytes", cat(soi, "\xff\xff", dqt, "\xff\xff\xff", jpegSeg(0xfe, "x"), sof, dht, scan, "\xff", eoi), cat(soi, image)},
		{"bytes between segments", cat(soi, dqt, "hidden\xff\x00", sof, dht, scan, eoi), cat(soi, image)},
		{"markers with no length", cat(soi, "\xff\x01\xff\xd3", image), cat(soi, image)},
		{"fill bytes in coded data", cat(soi, dqt, sof, dht, jpegSeg(0xda, "scan"), "ab\xff\xff\xd0cd\xff\xff\xff\xd1ef", jpegSeg(0xfe, "x"), scan, eoi),
			cat(soi, dqt, sof, dht, jpegSeg(0xda, "scan"), "ab\xff\xff\xd0cd\xff\xff\xff\xd1ef", scan, eoi)},
		{"damaged coded data", cat(soi, dqt, sof, dht, jpegSeg(0xda, "scan"), "ab\xff\xc4\x00\x01kl\xff\x01mn\xff\x01\x00\x02\xff\x00op\xff\xd8\x00\x02\xff\x00qr", eoi, "x"),
			cat(soi, dqt, sof, dht, jpegSeg(0xda, "scan"), "ab\xff\xc4\x00\x01kl\xff\x01mn\xff\x01\x00\x02\xff\x00op\xff\xd8\x00\x02\xff\x00qr", eoi)},
		// A decoder stops at a comment or an application segment and goes on
		// after it: emptied, it goes on from the same place.
		{"segments in coded data", cat(soi, dqt, sof, dht, jpegSeg(0xda, "scan"), "ab\xff\xe1\x00\x06cdefgh\xff\xd0ij\xff\xff\xfe\x00\x05\xff\xd9klmn\xff\xef\x00\x02op\xff\xe2\x00\x01qr", eoi),
			cat(soi, dqt, sof, dht, jpegSeg(0xda, "scan"), "ab\xff\xe1\x00\x02gh\xff\xd0ij\xff\xff\xfe\x00\x02lmn\xff\xef\x00\x02op\xff\xe2\x00\x01qr", eoi)},
		// Nothing after one that runs past the data is read.
		{"a segment in coded data past the end", cat(soi, dqt, sof, dht, jpegSeg(0xda, "scan"), "ab\xff\xfe\xff\xffcd\xff\xd0ef", eoi),
			cat(soi, dqt, sof, dht, jpegSeg(0xda, "scan"), "ab")},
		{"a segment last", cat(soi, dqt, sof, dht, scan, jpegSeg(0xfe, "x")), cat(soi, dqt, sof, dht, scan)},
		{"coded data that ends early", cat(soi, dqt, sof, dht, scan, "\xff\xfe\x00"), cat(soi, dqt, sof, dht, scan)},
		{"coded data that ends in a segment", cat(soi, dqt, sof, dht, scan, "\xff\xc4\x00"), cat(soi, dqt, sof, dht, scan, "\xff\xc4\x00")},
		{"no end", cat(soi, jpegSeg(0xfe, "x"), dqt, sof, dht, scan), cat(soi, dqt, sof, dht, scan)},
		{"an end cut in two", cat(soi, dqt, sof, dht, scan, "\xff"), cat(soi, dqt, sof, dht, scan)},
		{"a cut segment", cat(soi, dqt, "\xff\xc2\x00\x40fra"), cat(soi, dqt, "\xff\xc2\x00\x40fra")},
		{"a cut comment", cat(soi, dqt, "\xff\xfe\x00\x40fra"), cat(soi, dqt)},
		{"a length too small", cat(soi, dqt, "\xff\xc2\x00\x01", dht), cat(soi, dqt, "\xff\xc2\x00\x01", dht)},
		{"a cut length", cat(soi, dqt, "\xff\xc2\x00"), cat(soi, dqt, "\xff\xc2\x00")},
		{"no JPEG", []byte("GIF89a\xff\xfe\x00\x04xx"), []byte("GIF89a\xff\xfe\x00\x04xx")},
		{"another start", []byte("\xff\xd9\xff\xfe\x00\x04xx"), []byte("\xff\xd9\xff\xfe\x00\x04xx")},
		{"nothing", nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := bytes.Clone(c.data)
			// The images of the cases have no /ColorSpace: their profile
			// is read.
			if got := stripJPEG(c.data, true); !bytes.Equal(got, c.want) {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
			if !bytes.Equal(before, c.data) {
				t.Error("the data given was changed")
			}
		})
	}
}

// The profile of an image that has a /ColorSpace is read by no one.
func TestStripJPEGTakesAProfileNobodyReads(t *testing.T) {
	image := slices.Concat(jpegSeg(0xdb, "tables"), jpegSeg(0xc0, "frame"), jpegSeg(0xda, "scan"), []byte("ab\xff\xd9"))
	data := slices.Concat([]byte("\xff\xd8"), jpegSeg(0xe2, "ICC_PROFILE\x00\x01\x01icc"), image)
	if got, want := stripJPEG(data, false), slices.Concat([]byte("\xff\xd8"), image); !bytes.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// jpxBox is a box of a JPEG 2000 file. long writes its length in 64 bits.
func jpxBox(kind string, long bool, parts ...[]byte) []byte {
	body := slices.Concat(parts...)
	if !long {
		return slices.Concat(binary.BigEndian.AppendUint32(nil, uint32(len(body)+8)), []byte(kind), body)
	}
	return slices.Concat([]byte{0, 0, 0, 1}, []byte(kind), binary.BigEndian.AppendUint64(nil, uint64(len(body)+16)), body)
}

func TestStripJPX(t *testing.T) {
	code := jpxStream(t, jpxTiledRGB)
	px, _, _, _, err := jpxDecode(code)
	mustT(t, err)
	comment := func(text string) []byte { return jpegSeg(0x64, "\x00\x01"+text) } // built as a JPEG's segments are
	const secret = "by somebody"
	blank := string(make([]byte, len(secret)))
	// A codestream with a comment in its header and one in that of a part.
	commented := func(text string) []byte {
		first := bytes.Index(code, []byte{0xff, 0x90, 0, 10})
		part := bytes.Clone(code[first:])
		binary.BigEndian.PutUint32(part[6:], binary.BigEndian.Uint32(part[6:])+uint32(len(comment(text))))
		return slices.Concat(code[:first], comment(text), part[:12], comment(text), part[12:])
	}
	last := bytes.LastIndex(code, []byte{0xff, 0x90, 0, 10})
	openEnd := jpxPut(code, last+6, 0)
	tail := []byte(secret)
	head := slices.Concat(jpxBox("jP  ", false, []byte("\r\n\x87\n")), jpxBox("ftyp", false, []byte("jp2 \x00\x00\x00\x00jp2 ")))
	ihdr, colr := jpxBox("ihdr", false, []byte("size")), jpxBox("colr", false, []byte("\x01\x00\x00\x00\x00\x00\x10"))
	open := slices.Concat([]byte{0, 0, 0, 0}, []byte("jp2c"), code) // up to the end of the file
	for _, c := range []struct {
		name       string
		data, want []byte
	}{
		{"a codestream", code, code},
		{"comments", commented(secret), commented(blank)},
		{"an empty comment", commented(""), commented("")},
		{"after the end", slices.Concat(code, tail), code},
		{"after the end of a part of no length", slices.Concat(openEnd, tail), openEnd},
		{"boxes", slices.Concat(head, jpxBox("xml ", false, tail), jpxBox("jp2h", false, ihdr, colr), jpxBox("uuid", false, tail), jpxBox("jp2c", false, code), jpxBox("uinf", false, tail)),
			slices.Concat(head, jpxBox("jp2h", false, ihdr, colr), jpxBox("jp2c", false, code))},
		{"boxes in a box", slices.Concat(head, jpxBox("jp2h", false, ihdr, jpxBox("uuid", false, tail), colr), jpxBox("jpch", false, jpxBox("lbl ", false, tail)), jpxBox("jp2c", false, code)),
			slices.Concat(head, jpxBox("jp2h", false, ihdr, colr), jpxBox("jpch", false), jpxBox("jp2c", false, code))},
		{"boxes of 64 bits", slices.Concat(head, jpxBox("uuid", true, tail), jpxBox("jp2h", true, ihdr, colr), jpxBox("jp2c", true, code)),
			slices.Concat(head, jpxBox("jp2h", false, ihdr, colr), jpxBox("jp2c", false, code))},
		{"a codestream up to the end of the file", slices.Concat(head, open, tail), slices.Concat(head, jpxBox("jp2c", false, code))},
		{"comments in a box", slices.Concat(head, jpxBox("jp2c", false, commented(secret))), slices.Concat(head, jpxBox("jp2c", false, commented(blank)))},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := bytes.Clone(c.data)
			got := stripJPX(c.data)
			if !bytes.Equal(got, c.want) {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
			if !bytes.Equal(before, c.data) {
				t.Error("the data given was changed")
			}
			if again, _, _, _, err := jpxDecode(got); err != nil || !bytes.Equal(again, px) {
				t.Errorf("another image: %v", err)
			}
		})
	}
	for name, data := range map[string][]byte{
		"no image": slices.Concat(head, jpxBox("uuid", false, tail)), "no JPEG 2000": []byte("nothing of the kind"), "nothing": nil,
	} {
		if got := stripJPX(data); !bytes.Equal(got, data) {
			t.Errorf("%s: %q became %q", name, data, got)
		}
	}
	// A tile part said to be longer than the file.
	if got, want := stripJPX(slices.Concat(jpxPut(code, last+6, 1<<30), tail)), jpxPut(code, last+6, 1<<30); !bytes.Equal(got, want) {
		t.Errorf("a part too long: got %q\nwant %q", got, want)
	}
	// One that ends anywhere does no harm, nor one with lengths that cannot be.
	for _, whole := range [][]byte{commented(secret), slices.Concat(head, jpxBox("jp2h", true, ihdr, colr), jpxBox("jp2c", false, commented(secret)))} {
		for n := range whole {
			stripJPX(whole[:n])
		}
	}
	for name, data := range map[string][]byte{
		"a tile part of no size":      []byte("\xff\x4f\xff\x90\x00\x04ab"),
		"a tile part with no data":    []byte("\xff\x4f\xff\x90\x00\x0a\x00\x00\x00\x00\x00\x0c\x00\x01\xff\x93ab"),
		"a comment of no kind":        []byte("\xff\x4f\xff\x64\x00\x02\xff\xd9"),
		"a length cut in a box":       slices.Concat(jpxBox("jp2h", false, []byte("\x00\x00\x00\x01colr")), jpxBox("jp2c", false, code)),
		"a length below its header":   []byte("\x00\x00\x00\x04jp2c\xff\x4f"),
		"a long length below its own": []byte("\x00\x00\x00\x01jp2c\x00\x00\x00\x00\x00\x00\x00\x09\xff\x4f"),
	} {
		t.Run(name, func(t *testing.T) { stripJPX(data) })
	}
}

// What an image file says of itself goes with RemoveMetadata however the file
// is held, and the picture stays as it was.
func TestSanitizeRemovesWhatAnImageFileSays(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	for i := range 64 {
		img.SetGray(i%8, i/8, color.Gray{Y: uint8(i * 4)})
	}
	var plain bytes.Buffer
	mustT(t, jpeg.Encode(&plain, img, nil))
	withExif := func(name string) []byte {
		return slices.Concat(plain.Bytes()[:2], jpegSeg(0xe1, "Exif\x00\x00"+removedMark+name), plain.Bytes()[2:])
	}
	packed := func(data []byte) []byte {
		var b bytes.Buffer
		w := zlib.NewWriter(&b)
		_, err := w.Write(data)
		mustT(t, err)
		mustT(t, w.Close())
		return b.Bytes()
	}
	jpx := slices.Concat(jpxBox("jP  ", false, []byte("\r\n\x87\n")), jpxBox("uuid", false, []byte(removedMark+"-jpx")), jpxBox("jp2c", false, jpxStream(t, jpxOddGray)))
	build := func(t *testing.T) *Document {
		d := NewDocument(200, 200)
		images := pdfDict{}
		add := func(name string, w, h int, data []byte, filter, parms pdfValue) {
			dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": w, "/Height": h,
				"/ColorSpace": pdfName("/DeviceGray"), "/BitsPerComponent": 8, "/Filter": filter}
			if parms != nil {
				dict["/DecodeParms"] = parms
			}
			images[name] = asObject(d, &pdfStream{Dict: dict, Data: data})
		}
		transform := pdfDict{"/ColorTransform": 0}
		add("/Plain", 8, 8, withExif("-plain"), pdfName("/DCTDecode"), transform)
		add("/One", 8, 8, withExif("-one"), pdfArray{pdfName("/DCTDecode")}, pdfArray{transform})
		add("/Packed", 8, 8, packed(withExif("-packed")), pdfArray{pdfName("/FlateDecode"), pdfName("/DCTDecode")}, pdfArray{pdfNull{}, transform})
		add("/Short", 8, 8, withExif("-short"), pdfName("/DCT"), nil)
		add("/Bare", 8, 8, packed(withExif("-bare")), pdfArray{pdfName("/FlateDecode"), pdfName("/DCTDecode")}, pdfArray{pdfDict{"/Predictor": 1}, pdfNull{}})
		add("/Clean", 8, 8, packed(plain.Bytes()), pdfArray{pdfName("/FlateDecode"), pdfName("/DCTDecode")}, nil)
		add("/Jpx", 17, 11, jpx, pdfName("/JPXDecode"), nil)
		profile := slices.Concat(plain.Bytes()[:2], jpegSeg(0xe2, "ICC_PROFILE\x00\x01\x01"+removedMark+"-profile"), plain.Bytes()[2:])
		add("/Profile", 8, 8, profile, pdfName("/DCTDecode"), nil)
		page := pageOf(t, d, 1).pageDict()
		page["/Resources"] = pdfDict{"/XObject": images}
		page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Decoded: true, Data: []byte("q 50 0 0 50 10 10 cm /Plain Do Q q 50 0 0 50 70 10 cm /One Do Q " +
			"q 50 0 0 50 130 10 cm /Packed Do Q q 50 0 0 50 10 70 cm /Jpx Do Q q 50 0 0 50 70 70 cm /Clean Do Q " +
			"q 50 0 0 50 130 70 cm /Short Do Q q 50 0 0 50 10 130 cm /Bare Do Q q 50 0 0 50 70 130 cm /Profile Do Q")})
		return d
	}
	builtAndOpened(t, build, func(t *testing.T, d *Document) {
		want := pagePixels(t, d, 1)
		for _, opts := range []HiddenDataSanitizationOptions{{RemoveAttachments: true}, {RemoveMetadata: true}} {
			_, err := d.Sanitize(opts)
			mustT(t, err)
			if !slices.Equal(want, pagePixels(t, d, 1)) {
				t.Error("the page is drawn otherwise than before")
			}
			if !opts.RemoveMetadata && !fileHolds(saved(t, d), removedMark+"-plain") {
				t.Error("another option changed an image")
			}
		}
		file := saved(t, d)
		checkMarks(t, file, []string{"-plain", "-one", "-packed", "-jpx", "-short", "-bare", "-profile"}, nil)
		checkSavedFile(t, d, file)
		back := reopened(t, file)
		if !slices.Equal(want, pagePixels(t, back, 1)) {
			t.Error("the page of the saved file is drawn otherwise than before")
		}
		names, _ := resolveRefToDict(back.objects, pageOf(t, back, 1).pageResources()["/XObject"])
		for name, filters := range map[string]int{"/Plain": 1, "/One": 1, "/Packed": 2, "/Bare": 2, "/Clean": 2} {
			st := resolveRef(back.objects, names[name]).(*pdfStream)
			if name == "/Bare" && st.Dict["/DecodeParms"] != nil {
				t.Errorf("the parameters of a filter that is gone stay: %v", st.Dict["/DecodeParms"])
			}
			if got := filterChain(st.Dict); len(got) != filters || got[len(got)-1] != "/DCTDecode" {
				t.Errorf("%s has the filters %v", name, got)
			}
			if parms := toParamsList(st.Dict["/DecodeParms"], filters)[filters-1]; name != "/Clean" && name != "/Bare" && parms["/ColorTransform"] != 0 {
				t.Errorf("%s has the parameters %v", name, st.Dict["/DecodeParms"])
			}
		}
	})
}
