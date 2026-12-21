// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"strings"
	"testing"
)

// jpegSized is a JPEG of 8x8 pixels whose header says w x h.
func jpegSized(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	d := b.Bytes()
	i := bytes.Index(d, []byte{0xff, 0xc0})
	d[i+5], d[i+6], d[i+7], d[i+8] = byte(h>>8), byte(h), byte(w>>8), byte(w)
	return d
}

// progressiveJPEG is a gray JPEG of side x side pixels in n scans of one
// coefficient each, which is 0 in every block: a code of one bit and the
// length of the run of such blocks.
func progressiveJPEG(side, n int) []byte {
	b := append([]byte{0xff, 0xd8, 0xff, 0xdb, 0, 67, 0}, bytes.Repeat([]byte{1}, 64)...)
	b = append(b, 0xff, 0xc2, 0, 11, 8, byte(side>>8), byte(side), byte(side>>8), byte(side), 1, 1, 0x11, 0)
	b = append(b, 0xff, 0xc4, 0, 20, 0x10, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xe0)
	var scan []byte
	var acc, bits uint32
	put := func(v, n uint32) {
		acc, bits = acc<<n|v, bits+n
		for ; bits >= 8; bits -= 8 {
			c := byte(acc >> (bits - 8))
			if scan = append(scan, c); c == 0xff {
				scan = append(scan, 0)
			}
		}
	}
	for left := side / 8 * (side / 8); left > 0; left -= 1<<15 - 1 {
		put(1<<14-1, 15)
	}
	put(0x7f, 7)
	for i := range n {
		b = append(b, 0xff, 0xda, 0, 8, 1, 1, 0, byte(1+i%63), byte(1+i%63), 0)
		b = append(b, scan...)
	}
	return append(b, 0xff, 0xd9)
}

func TestJPEGLimits(t *testing.T) {
	defer func(v int) { maxImagePixels = v }(maxImagePixels)
	padded := func(d []byte, n int) []byte { return append(bytes.Clone(d), make([]byte, n)...) }
	size := len(jpegSized(t, 8, 8))
	for _, c := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"as it is", jpegSized(t, 8, 8), true},
		{"a size its data cannot hold", jpegSized(t, 8000, 8000), false},
		{"over the limit of pixels", padded(jpegSized(t, 2048, 1024), 1<<20), false},
		{"64 scans", padded(progressiveJPEG(512, 64), 1<<10), true}, // 279 pixels a byte as it is
		{"4,000 scans of a small image", progressiveJPEG(512, 4000), true},
		{"4,100 scans of it", progressiveJPEG(512, 4100), false},
		{"not a JPEG", []byte("\xff\xd8 and no more"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			maxImagePixels = 1 << 20
			var err error
			n := allocatedDuring(func() { _, err = decodeJPEG(c.data) })
			if (err == nil) != c.ok {
				t.Errorf("error %v, want none: %v", err, c.ok)
			}
			if n > 4<<20 {
				t.Errorf("%d bytes were allocated", n)
			}
		})
	}
	if _, err := decodeJPEG(padded(jpegSized(t, 2048, 1024), 1<<20)); err == nil || !strings.Contains(err.Error(), "over the limit") {
		t.Errorf("two million pixels with a limit of one: %v", err)
	}
	maxImagePixels = 1 << 28
	// 64 scans may go through an image of any size.
	for scans, ok := range map[int]bool{64: true, 65: false} {
		if _, err := decodeJPEG(padded(progressiveJPEG(4160, scans), 1<<16)); (err == nil) != ok {
			t.Errorf("%d scans of 17 million pixels: %v", scans, err)
		}
	}
	// At 256 pixels a byte the decoder is tried, and finds the data missing
	// (GHSA-v53f-qf8p-f9r4 point 8: 512 let 280 KB be decoded into a gigabyte).
	for _, c := range []struct {
		pad  int
		want string
	}{{0, fmt.Sprintf("JPEG of 256x%d in %d bytes", size+1, size)}, {1, "invalid JPEG format: missing 0xff00 sequence"}} {
		if _, err := decodeJPEG(padded(jpegSized(t, 256, size+1), c.pad)); err == nil || err.Error() != c.want {
			t.Errorf("%d bytes more: %v, want %s", c.pad, err, c.want)
		}
	}
}

// Everything that decodes a JPEG of a document does it within the limits: to
// draw it, to composite it with a mask, to convert and to shrink it.
func TestJPEGLimitsInDocuments(t *testing.T) {
	const side = 8000
	data := jpegSized(t, side, side)
	page := func(dict string) []byte {
		objs := pageWith("", "", "<< /XObject << /I 5 0 R >> >>", "q 10 0 0 10 0 0 cm /I Do Q")
		return hardeningPDF(append(objs,
			streamObject("/Type /XObject /Subtype /Image /BitsPerComponent 8 /Width 80 /Height 80 /Filter /DCTDecode "+dict, data),
			streamObject(grayImage+" /Width 1 /Height 1", []byte{0x80}))...)
	}
	rgb, masked, cmyk := page("/ColorSpace /DeviceRGB"), page("/ColorSpace /DeviceRGB /SMask 6 0 R"), page("/ColorSpace /DeviceCMYK")
	for _, c := range []struct {
		name string
		file []byte
		run  func(*Document) error
	}{
		{"render", rgb, func(d *Document) error { _, err := d.Pages()[0].RenderImage(RenderOptions{DPI: 72}); return err }},
		{"grayscale", rgb, (*Document).ConvertToGrayscale},
		{"shrink", rgb, func(d *Document) error { _, err := d.OptimizeImages(OptimizeImageOptions{MaxDPI: 10}); return err }},
		{"extract under a mask", masked, func(d *Document) error { _, err := d.ExtractImages(); return err }},
		{"extract CMYK", cmyk, func(d *Document) error { _, err := d.ExtractImages(); return err }},
		{"CMYK to RGB", cmyk, (*Document).ConvertDeviceCMYKToRGB},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := openHardening(t, c.file)
			var err error // an image that cannot be decoded is left out, not an error
			if n := allocatedDuring(func() { err = c.run(d) }); n > 32<<20 || err != nil {
				t.Errorf("%d MiB were allocated, %v", n>>20, err)
			}
		})
	}
}
