// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"strings"
	"testing"
)

// upright paints an image over the page of imagePage from 50, 50 to 250, 250.
var upright = [6]float64{200, 0, 0, 200, 50, 50}

// photo is a picture with slopes, a fine pattern and noise, of w by h.
func photo(x, y, c int) byte {
	v := 128 + 60*math.Sin(float64(x*(c+2))/9) + 40*math.Cos(float64(y)/7) + float64((x*7+y*13+c*5)%11)
	return byte(min(max(v, 0), 255))
}

func photoOf(w, h int, hidden func(x, y int) bool) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{photo(x, y, 0), photo(x, y, 1), photo(x, y, 2), 255}
			if hidden != nil && hidden(x, y) {
				c = color.NRGBA{255 - c.R, c.B, c.R, 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

func coded(t *testing.T, m image.Image, quality int) []byte {
	t.Helper()
	var b bytes.Buffer
	mustT(t, jpeg.Encode(&b, m, &jpeg.Options{Quality: quality}))
	return b.Bytes()
}

// planar is a JPEG of planes of a photo, each sampled at every hth and vth
// pixel, with the application segments head.
func planar(head string, w, h int, hidden func(x, y int) bool, steps ...[2]int) []byte {
	pic := &jpegPicture{w: w, h: h, head: []byte(head)}
	for i, s := range steps {
		p := jpegPlane{id: byte(i + 1), h: s[0], v: s[1], w: (w + s[0] - 1) / s[0], rows: (h + s[1] - 1) / s[1], chroma: i%2 == 1}
		p.stride = p.w
		for j := range p.quant {
			p.quant[j] = byte(2 + i + j/16)
		}
		for y := range p.rows {
			for x := range p.w {
				v := photo(x*s[0], y*s[1], i)
				if hidden != nil && hidden(x*s[0], y*s[1]) {
					v = 255 - v
				}
				p.pix = append(p.pix, v)
			}
		}
		pic.planes = append(pic.planes, p)
	}
	return pic.encode(nil)
}

const (
	adobeRGB  = "\xff\xee\x00\x0eAdobe\x00\x64\x00\x00\x00\x00\x00"
	adobeYCCK = "\xff\xee\x00\x0eAdobe\x00\x64\x00\x00\x00\x00\x02"

	// jpxGrayAlpha is a codestream of two components, 6 by 5, written by
	// Pillow.
	jpxGrayAlpha = "/0//UQAsAAAAAAAGAAAABQAAAAAAAAAAAAAABgAAAAUAAAAAAAAAAAACBwEBBwEB/1IADAAAAAEAAAQEAAH/XAAEQED/ZAAlAAFDcmVhdGVkIGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAABPAAH/k9+A8BIee26OL3PpCzxrYYmHIFftVMX4Xi8yuCqTjzxQf9+A6BIiVw4A0AJfzSr+1XoSh9GB3D8rAX34A4mAMuxH/9k="

	// grayProgressive is a grey picture of 24 by 16 written by Pillow.
	grayProgressive = "ffd8ffe000104a46494600010100000100010000ffdb0043000d090a0b0a080d0b0a0b0e0e0d0f13201513121213271c1e17202e2931302e292d2c333a4a3e" +
		"333646372c2d405741464c4e525352323e5a615a50604a51524fffc2000b080010001801011100ffc40017000100030000000000000000000000000005020406ffda0008" +
		"0101000000012db9535b33ffc400191001010100030000000000000000000000030200041322ffda000801010001050228c51b98dd2251bc91d553afffc4001e10000201" +
		"0305000000000000000000000001020003101112316181a1ffda0008010100063f02b69438a8de0b176d961a8dd713ffc4001c1000020301000300000000000000000000" +
		"00011121314161c1f1ffda0008010100013f21c8c8f154c3be8fd7c3213a3d52c949b749c711ffda00080101000000102bffc4001b100100020301010000000000000000" +
		"00000111210031517141ffda0008010100013f10e2ce2c81aaca5e46b50d36a638b18391b81781284ad07d531fc95cc89e9a28f2d976e7ffd9"
)

// A JPEG stays a JPEG, with its sampling and its tables, and is what it was
// but for the blocks the region reaches into. Nothing of what is under the
// region is in it: a file of a picture that differs there alone, in blocks of
// its own, is the same file.
func TestRedactedJPEGIsTheSameOutsideTheRegion(t *testing.T) {
	const w, h = 100, 75
	// In pixels: 32 to 64 across, 16 to 48 down, the edges of units of 16.
	onUnits := Rectangle{LLX: 50 + 64, LLY: 250 - 48*200/75.0, URX: 50 + 128, URY: 250 - 16*200/75.0}
	hidden := func(x, y int) bool { return x >= 32 && x < 64 && y >= 16 && y < 48 }
	gray := func(hidden func(x, y int) bool) image.Image {
		m := image.NewGray(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				v := photo(x, y, 0)
				if hidden != nil && hidden(x, y) {
					v = 255 - v
				}
				m.SetGray(x, y, color.Gray{Y: v})
			}
		}
		return m
	}
	for _, c := range []struct {
		name, space string
		file        func(hidden func(x, y int) bool) []byte
	}{
		{"gray", "/DeviceGray", func(f func(x, y int) bool) []byte { return coded(t, gray(f), 80) }},
		{"4:2:0", "/DeviceRGB", func(f func(x, y int) bool) []byte { return coded(t, photoOf(w, h, f), 75) }},
		{"4:2:0 of high quality", "/DeviceRGB", func(f func(x, y int) bool) []byte { return coded(t, photoOf(w, h, f), 100) }},
		{"4:2:0 of low quality", "/DeviceRGB", func(f func(x, y int) bool) []byte { return coded(t, photoOf(w, h, f), 5) }},
		{"4:4:4", "/DeviceRGB", func(f func(x, y int) bool) []byte {
			return planar("", w, h, f, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1})
		}},
		{"4:2:2", "/DeviceRGB", func(f func(x, y int) bool) []byte {
			return planar("", w, h, f, [2]int{1, 1}, [2]int{2, 1}, [2]int{2, 1})
		}},
		{"4:4:0", "/DeviceRGB", func(f func(x, y int) bool) []byte {
			return planar("", w, h, f, [2]int{1, 1}, [2]int{1, 2}, [2]int{1, 2})
		}},
		{"4:1:1", "/DeviceRGB", func(f func(x, y int) bool) []byte {
			return planar("", w, h, f, [2]int{1, 1}, [2]int{4, 1}, [2]int{4, 1})
		}},
		{"RGB", "/DeviceRGB", func(f func(x, y int) bool) []byte {
			return planar(adobeRGB, w, h, f, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1})
		}},
		{"CMYK", "/DeviceCMYK", func(f func(x, y int) bool) []byte {
			return planar(adobeRGB, w, h, f, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1})
		}},
		{"YCCK", "/DeviceCMYK", func(f func(x, y int) bool) []byte {
			return planar(adobeYCCK, w, h, f, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1})
		}},
		{"four components that nothing is said of", "/DeviceCMYK", func(f func(x, y int) bool) []byte {
			return planar("", w, h, f, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := func(data []byte, region Rectangle) ([]byte, *pdfStream) {
				saved, d := redactedFile(t, imagePage(t, &pdfStream{Dict: pdfDict{
					"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": w, "/Height": h,
					"/BitsPerComponent": 8, "/ColorSpace": pdfName(c.space), "/Filter": pdfName("/DCTDecode"),
				}, Data: data}, upright, region))
				return saved, onlyImage(t, d)
			}
			was := c.file(nil)
			saved, st := file(was, onUnits)
			if other, _ := file(c.file(hidden), onUnits); !bytes.Equal(saved, other) {
				t.Error("what is under the region shows in the file")
			}
			if f := dictGetName(st.Dict, "/Filter"); f != "/DCTDecode" {
				t.Fatalf("the filter is %s", f)
			}
			head, frame, tables, _ := jpegHeader(was)
			headIs, frameIs, tablesIs, _ := jpegHeader(st.Data)
			if len(frame) != len(frameIs) || !bytes.Equal(head, headIs) {
				t.Errorf("%d components after %q; want %d, %q", len(frameIs), headIs, len(frame), head)
			}
			for i := range min(len(frame), len(frameIs)) {
				if tables[frame[i].table] != tablesIs[frameIs[i].table] {
					t.Errorf("component %d is quantized another way", i)
				}
			}
			before, after := pixelsOfJPEG(t, was), pixelsOfJPEG(t, st.Data)
			// The last blocks are filled up past the edges another way.
			edge := func(x, y int) bool { return x >= 96 || y >= 64 }
			compareOutside(t, before, after, func(x, y int) bool { return hidden(x, y) || edge(x, y) }, 3)
			compareOutside(t, before, after, hidden, 20)
			if a, b := fmt.Sprintf("%T", before), fmt.Sprintf("%T", after); a != b {
				t.Errorf("decoded as %s, want %s", b, a)
			}
			if y, ok := before.(*image.YCbCr); ok && after.(*image.YCbCr).SubsampleRatio != y.SubsampleRatio {
				t.Errorf("sampled %v, want %v", after.(*image.YCbCr).SubsampleRatio, y.SubsampleRatio)
			}
			if n, most := len(st.Data), len(was)*5/4; n > most {
				t.Errorf("%d bytes, the image had %d", n, len(was))
			}

			// At the end of the picture nothing of what is covered fills up
			// the last blocks.
			corner := func(x, y int) bool { return x >= 64 && y >= 48 }
			end := Rectangle{LLX: 50 + 128, LLY: 0, URX: 300, URY: 250 - 48*200/75.0}
			one, _ := file(was, end)
			if other, _ := file(c.file(corner), end); !bytes.Equal(one, other) {
				t.Error("what is under a region at the end of the picture shows in the file")
			}

			// Not on the edges of blocks: what is covered is gone, and what is
			// next to it in a block stays like it was.
			region := Rectangle{LLX: 50 + 2*29, LLY: 250 - 53*200/75.0, URX: 50 + 2*69, URY: 250 - 21*200/75.0}
			in := func(x, y int) bool { return x >= 29 && x < 69 && y >= 21 && y < 53 }
			_, st = file(was, region)
			after = pixelsOfJPEG(t, st.Data)
			near := func(x, y int) bool { return x < 96 && y >= 16 && y < 64 }
			compareOutside(t, before, after, func(x, y int) bool { return near(x, y) || edge(x, y) }, 3)
			// A pixel whose colour is sampled with covered ones has a colour
			// of the samples beside it: the one it had was theirs too.
			step := map[string][2]int{"4:2:0": {2, 2}, "4:2:0 of high quality": {2, 2}, "4:2:0 of low quality": {2, 2},
				"4:2:2": {2, 1}, "4:4:0": {1, 2}, "4:1:1": {4, 1}}[c.name]
			step[0], step[1] = max(step[0], 1), max(step[1], 1)
			band := func(x, y int) bool {
				x0, y0 := x/step[0]*step[0], y/step[1]*step[1]
				return !in(x, y) && in(min(max(x0, 29), x0+step[0]-1), min(max(y0, 21), y0+step[1]-1))
			}
			sum, n := 0.0, 0
			for y := 16; y < 64; y++ {
				for x := 16; x < 80; x++ {
					if !in(x, y) && !band(x, y) {
						sum += distance(before.At(x, y), after.At(x, y))
						n++
					}
				}
			}
			// The colour of that band does not follow what is under the
			// region (GHSA-wgqr-r96r-69vj point 6: it did by 38 to 92). What
			// stays is the error of the blocks of the file, which mixed the
			// covered pixels in: at quality 5 it is all there is.
			_, other := file(c.file(in), region)
			otherPixels := pixelsOfJPEG(t, other.Data)
			follows, bandN := 0.0, 0
			for y := 16; y < 64; y++ {
				for x := 16; x < 80; x++ {
					if band(x, y) {
						follows += distance(after.At(x, y), otherPixels.At(x, y))
						bandN++
					}
				}
			}
			limit := 8.0
			if strings.HasPrefix(c.name, "4:2:0") && !strings.Contains(c.name, "high") {
				limit = 20
			}
			if bandN > 0 && !strings.Contains(c.name, "low") && follows/float64(bandN) > limit {
				t.Errorf("the pixels sampled with covered ones follow them by %.1f on average", follows/float64(bandN))
			}
			most := 2.0
			if strings.HasPrefix(c.name, "4:2:0") && !strings.Contains(c.name, "high") {
				most = 7.5 // coarse steps
			}
			if strings.Contains(c.name, "low") {
				most = 18
			}
			if mean := sum / float64(n); mean > most {
				t.Errorf("the pixels beside the region in its blocks are off by %.1f on average", mean)
			}
			// Units all of whose pixels are covered are of one value.
			if x, y := 32, 32; after.At(x, y) != after.At(x+31, y+15) {
				t.Errorf("a covered block has %v and %v", after.At(x, y), after.At(x+31, y+15))
			}
		})
	}
}

func pixelsOfJPEG(t *testing.T, data []byte) image.Image {
	t.Helper()
	if m, err := jpeg.Decode(bytes.NewReader(data)); err == nil {
		return m
	}
	// It has no segment that image/jpeg takes four components with.
	pic, err := readJPEG(data)
	mustT(t, err)
	return pic.raw
}

// The inks of a picture coded as luminance, colour and black.
func TestSamplesOfAYCCKPicture(t *testing.T) {
	data := planar(adobeYCCK, 24, 16, nil, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1})
	m, err := jpeg.Decode(bytes.NewReader(data))
	mustT(t, err)
	was := bytes.Clone(data)
	pic, err := readJPEG(data)
	mustT(t, err)
	if !bytes.Equal(data, was) {
		t.Error("reading the file changed it")
	}
	got, n := pic.samples()
	if n != 4 || !bytes.Equal(got, invertSamples(m.(*image.CMYK).Pix)) {
		t.Errorf("%d samples a pixel: %v", n, got[:16])
	}
}

func distance(a, b color.Color) float64 {
	r, g, bl, k := a.RGBA()
	r2, g2, b2, k2 := b.RGBA()
	if c, ok := a.(color.CMYK); ok {
		d := b.(color.CMYK)
		r, g, bl, k = uint32(c.C)<<8, uint32(c.M)<<8, uint32(c.Y)<<8, uint32(c.K)<<8
		r2, g2, b2, k2 = uint32(d.C)<<8, uint32(d.M)<<8, uint32(d.Y)<<8, uint32(d.K)<<8
	}
	m := 0.0
	for _, p := range [][2]uint32{{r, r2}, {g, g2}, {bl, b2}, {k, k2}} {
		m = max(m, math.Abs(float64(p[0]>>8)-float64(p[1]>>8)))
	}
	return m
}

// compareOutside compares two images where skip does not say not to.
func compareOutside(t *testing.T, before, after image.Image, skip func(x, y int) bool, most float64) {
	t.Helper()
	if before.Bounds() != after.Bounds() {
		t.Fatalf("the image is %v, want %v", after.Bounds(), before.Bounds())
	}
	b := before.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if skip(x, y) {
				continue
			}
			if d := distance(before.At(x, y), after.At(x, y)); d > most {
				t.Fatalf("pixel %d, %d is %v, was %v", x, y, after.At(x, y), before.At(x, y))
			}
		}
	}
}

// What a JPEG has past the edges of its picture, to fill its last blocks, is
// not carried over: a picture cut to a smaller size by its header has the
// rest there.
func TestRedactedJPEGHasNothingPastItsEdges(t *testing.T) {
	const w, h = 32, 32
	file := func(past byte) []byte {
		pic := &jpegPicture{w: w, h: h, planes: []jpegPlane{{id: 1, h: 1, v: 1, w: w, rows: h, stride: w}}}
		for y := range h {
			for x := range w {
				v := photo(x, y, 0)
				if x >= 28 || y >= 28 {
					v = past
				}
				pic.planes[0].pix = append(pic.planes[0].pix, v)
			}
		}
		for i := range pic.planes[0].quant {
			pic.planes[0].quant[i] = 1
		}
		data := pic.encode(nil)
		at := bytes.Index(data, []byte{0xff, 0xc0})
		binary.BigEndian.PutUint16(data[at+5:], 28)
		binary.BigEndian.PutUint16(data[at+7:], 28)
		_, d := redactedFile(t, imagePage(t, &pdfStream{Dict: pdfDict{
			"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 28, "/Height": 28,
			"/BitsPerComponent": 8, "/ColorSpace": pdfName("/DeviceGray"), "/Filter": pdfName("/DCTDecode"),
		}, Data: data}, upright, Rectangle{LLX: 0, LLY: 200, URX: 120, URY: 300}))
		data = bytes.Clone(onlyImage(t, d).Data)
		at = bytes.Index(data, []byte{0xff, 0xc0})
		binary.BigEndian.PutUint16(data[at+5:], 32)
		binary.BigEndian.PutUint16(data[at+7:], 32)
		return data
	}
	a, b := pixelsOfJPEG(t, file(0)), pixelsOfJPEG(t, file(255))
	for i := range 32 {
		for _, at := range [][2]int{{i, 30}, {30, i}} {
			if x, y := a.At(at[0], at[1]).(color.Gray).Y, b.At(at[0], at[1]).(color.Gray).Y; x < 40 && y > 215 {
				t.Fatalf("the sample at %v, past the edge, is still %d and %d", at, x, y)
			}
		}
	}
}

// An image without a colour space has the one its JPEG 2000 file names: of
// four components three may be colour, and the fourth is not black then.
func TestRedactedJPEG2000HasTheColoursTheFileNames(t *testing.T) {
	box := func(kind string, body ...[]byte) []byte {
		b := bytes.Join(body, nil)
		return append(binary.BigEndian.AppendUint32(nil, uint32(len(b)+8)), append([]byte(kind), b...)...)
	}
	enum := func(n byte) []byte { return box("colr", []byte{1, 0, 0, 0, 0, 0, n}) }
	profile := func(space string) []byte {
		return box("colr", []byte{2, 0, 0}, make([]byte, 16), []byte(space), make([]byte, 108))
	}
	size := box("ihdr", make([]byte, 14))
	for _, c := range []struct {
		name  string
		boxes []byte
		space string
	}{
		{"nothing", nil, "/DeviceCMYK"},
		{"RGB", enum(16), "/DeviceRGB"},
		{"CMYK", enum(12), "/DeviceCMYK"},
		{"gray", enum(17), "/DeviceGray"},
		{"the first of two", append(enum(16), enum(12)...), "/DeviceRGB"},
		{"a profile for RGB", profile("RGB "), "/DeviceRGB"},
		{"a profile for CMYK", profile("CMYK"), "/DeviceCMYK"},
		{"a profile for gray", profile("GRAY"), "/DeviceGray"},
		{"luminance and colour", enum(18), ""},
		{"a table", append(enum(16), box("pclr", make([]byte, 8))...), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := bytes.Join([][]byte{box("jP  ", []byte("\r\n\x87\n")), box("ftyp", []byte("jp2 \x00\x00\x00\x00jp2 ")), box("jp2h", size, c.boxes), box("jp2c", jpxStream(t, jpxRGBA))}, nil)
			d := imagePage(t, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 6, "/Height": 5, "/Filter": pdfName("/JPXDecode")}, Data: file}, upright, leftHalf)
			if c.space == "" {
				if err := d.ApplyRedactions(); !errors.Is(err, errImageLayout) {
					t.Errorf("got %v", err)
				}
				return
			}
			_, d = redactedFile(t, d)
			st := onlyImage(t, d)
			if s := dictGetName(st.Dict, "/ColorSpace"); s != c.space {
				t.Errorf("the colour space is %s, want %s", s, c.space)
			}
			pix, err := decodeStreamOnce(st)
			mustT(t, err)
			comps := len(pix) / 30
			for i := range comps {
				if v, want := pix[5*comps+i], jpxSample(5, 0, i); v != want {
					t.Errorf("component %d is %d, want %d", i, v, want)
				}
			}
		})
	}
}

// What a raw image has past its last row, and in the bits that fill up a row,
// no reader shows, and it is not carried over.
func TestRedactedSamplesHaveNothingPastTheirEnds(t *testing.T) {
	data := append(bytes.Repeat([]byte{0xff, 0xff}, 8), removedMark...)
	file, d := redactedFile(t, imagePage(t, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 12, "/Height": 8,
		"/ColorSpace": pdfName("/DeviceGray"), "/BitsPerComponent": 1}, Data: data, Decoded: true}, upright, leftHalf))
	if fileHolds(file, removedMark) {
		t.Error("what follows the last row is in the file")
	}
	if pix, err := decodeStreamOnce(onlyImage(t, d)); err != nil || !bytes.Equal(pix, bytes.Repeat([]byte{0x03, 0xf0}, 8)) {
		t.Errorf("the samples are %x, %v", pix, err)
	}
}

// The tables of a JPEG file may have steps of 16 bits, and may be cut short.
func TestReadQuantTables(t *testing.T) {
	wide := []byte{0x11}
	for i := range 64 {
		wide = binary.BigEndian.AppendUint16(wide, uint16(i*8))
	}
	narrow := append([]byte{2}, bytes.Repeat([]byte{7}, 64)...)
	var tables [4][64]byte
	readQuantTables(append(wide, narrow...), &tables)
	if tables[1][0] != 1 || tables[1][5] != 40 || tables[1][40] != 255 || tables[2][63] != 7 || tables[0][0] != 0 {
		t.Errorf("the tables are %v", tables)
	}
	for _, short := range [][]byte{narrow[:64], wide[:128], {0x20}, append([]byte{0x23}, make([]byte, 200)...)} {
		was := tables
		readQuantTables(short, &tables)
		if tables != was {
			t.Errorf("%d bytes: read as a table", len(short))
		}
	}
}

// A JPEG has its own size and may say how it is coded in the parameters of
// the filter: the size is the file's, the parameters go along.
func TestRedactedJPEGKeepsItsSizeAndParameters(t *testing.T) {
	data := planar("", 40, 32, nil, [2]int{1, 1}, [2]int{1, 1}, [2]int{1, 1})
	_, d := redactedFile(t, imagePage(t, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 20, "/Height": 16,
		"/BitsPerComponent": 8, "/ColorSpace": pdfName("/DeviceRGB"), "/Filter": pdfArray{pdfName("/ASCIIHexDecode"), pdfName("/DCTDecode")},
		"/DecodeParms": pdfArray{nil, pdfDict{"/ColorTransform": 0}}, "/Mask": pdfArray{0, 0, 0, 0, 0, 0}}, Data: asciiHexPDF(data)}, upright, leftHalf))
	st := onlyImage(t, d)
	if w, h := toInt(st.Dict["/Width"]), toInt(st.Dict["/Height"]); w != 40 || h != 32 || toInt(st.Dict["/BitsPerComponent"]) != 8 {
		t.Errorf("the image is %d by %d", w, h)
	}
	// Three components coded as they are, which image/jpeg takes for luminance
	// and colour: one like that stays a JPEG even with a colour key.
	parms, _ := st.Dict["/DecodeParms"].(pdfDict)
	if f := dictGetName(st.Dict, "/Filter"); f != "/DCTDecode" || parms == nil || toInt(parms["/ColorTransform"]) != 0 {
		t.Fatalf("the filter is %s with %v", f, st.Dict["/DecodeParms"])
	}
	was, err := readJPEG(data)
	mustT(t, err)
	is, err := readJPEG(st.Data)
	mustT(t, err)
	for i, p := range is.planes {
		if a, b := p.pix[0], p.pix[35]; a > 2 && i == 0 || math.Abs(float64(b)-float64(was.planes[i].pix[35])) > 3 {
			t.Errorf("plane %d has %d and %d, had %d", i, a, b, was.planes[i].pix[35])
		}
	}
}

// A JPEG 2000 image coded without loss stays so, unless it gets so much larger
// that it cannot have been.
func TestJPEG2000CutShortIsNotStoredWithoutLoss(t *testing.T) {
	defer func(v int) { maxLosslessGrowth = v }(maxLosslessGrowth)
	// Four components are no JPEG of ours.
	maxLosslessGrowth = 0
	_, d := redactedFile(t, imagePage(t, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 6, "/Height": 5,
		"/ColorSpace": pdfName("/DeviceCMYK"), "/Filter": pdfName("/JPXDecode")}, Data: jpxStream(t, jpxRGBA)}, upright, leftHalf))
	if f := dictGetName(onlyImage(t, d).Dict, "/Filter"); f != "/FlateDecode" {
		t.Errorf("four components: the filter is %s", f)
	}
	for growth, want := range map[int]string{0: "/DCTDecode", 4: "/FlateDecode"} {
		maxLosslessGrowth = growth
		_, d := redactedFile(t, imagePage(t, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/Width": 20, "/Height": 14,
			"/ColorSpace": pdfName("/DeviceRGB"), "/Filter": pdfName("/JPXDecode")}, Data: jpxStream(t, jpxTiledRGB)}, upright, leftHalf))
		st := onlyImage(t, d)
		if f := dictGetName(st.Dict, "/Filter"); f != want {
			t.Errorf("growth to %d times: the filter is %s, want %s", growth, f, want)
		}
		if growth == 0 {
			pic, err := readJPEG(st.Data)
			mustT(t, err)
			if v := pic.raw.At(2, 2); distance(v, color.Gray{Y: 0}) > 2 {
				t.Errorf("a covered pixel is %v", v)
			}
		}
	}
}

// The other ways an image is coded: the ones of one bit come out without
// loss, and so does a JPEG 2000 image coded without it.
func TestRedactionOverwritesTheSamplesOfEveryCodec(t *testing.T) {
	dots := jbig2Picture(
		"#.#.##.#", ".##.#..#", "##..#.#.", "#...####", ".#.#.#.#", "#.##.#..", ".#...###", "##.##..#")
	progressive, err := hex.DecodeString(grayProgressive)
	mustT(t, err)
	jbig := jbig2Stream(jbig2Page8, jbig2SegmentOf(1, 38, nil, jbig2Generic(8, 8, 0, 0, jbig2Coded(dots))))
	for _, c := range []struct {
		name    string
		entries pdfDict
		data    []byte
		comps   int
		bpc     int
		filter  string
	}{
		{"CCITT", pdfDict{"/Width": 16, "/Height": 12, "/ColorSpace": pdfName("/DeviceGray"), "/Decode": pdfArray{1, 0},
			"/Filter": pdfName("/CCITTFaxDecode"), "/DecodeParms": pdfDict{"/K": -1, "/Columns": 16, "/Rows": 12}}, faxDense(16, 12), 1, 1, "/FlateDecode"},
		{"a CCITT stencil in a filter", pdfDict{"/Width": 16, "/Height": 12, "/ImageMask": true,
			"/Filter": pdfArray{pdfName("/ASCIIHexDecode"), pdfName("/CCITTFaxDecode")}, "/DecodeParms": pdfArray{nil, pdfDict{"/K": -1, "/Columns": 16, "/Rows": 12}}},
			asciiHexPDF(faxDense(16, 12)), 1, 1, "/FlateDecode"},
		{"JBIG2", pdfDict{"/Width": 8, "/Height": 8, "/ColorSpace": pdfName("/DeviceGray"), "/BitsPerComponent": 1, "/Filter": pdfName("/JBIG2Decode")}, jbig, 1, 1, "/FlateDecode"},
		{"JBIG2 in a filter", pdfDict{"/Width": 8, "/Height": 8, "/ImageMask": true, "/BitsPerComponent": 1,
			"/Filter": pdfArray{pdfName("/FlateDecode"), pdfName("/JBIG2Decode")}}, flateEncode(jbig), 1, 1, "/FlateDecode"},
		{"JPEG 2000 without loss", pdfDict{"/Width": 20, "/Height": 14, "/ColorSpace": pdfName("/DeviceRGB"), "/Filter": pdfName("/JPXDecode"), "/Decode": pdfArray{1, 0, 1, 0, 1, 0}},
			jpxStream(t, jpxTiledRGB), 3, 8, "/FlateDecode"},
		{"JPEG 2000 that has its own colour space", pdfDict{"/Width": 20, "/Height": 14, "/Filter": pdfName("/JPXDecode")}, jpxStream(t, jpxTiledRGB), 3, 8, "/FlateDecode"},
		{"JPEG 2000 with one component too many", pdfDict{"/Width": 6, "/Height": 5, "/ColorSpace": pdfName("/DeviceRGB"), "/Filter": pdfName("/JPXDecode")}, jpxStream(t, jpxRGBA), 3, 8, "/FlateDecode"},
		{"JPEG 2000 with loss", pdfDict{"/Width": 17, "/Height": 11, "/ColorSpace": pdfName("/DeviceGray"), "/Filter": pdfName("/JPXDecode")}, jpxStream(t, jpxOddGrayLossy), 1, 8, "/DCTDecode"},
		{"JPEG 2000 with loss and a colour key", pdfDict{"/Width": 17, "/Height": 11, "/ColorSpace": pdfName("/DeviceGray"), "/Mask": pdfArray{0, 0}, "/Filter": pdfName("/JPXDecode")}, jpxStream(t, jpxOddGrayLossy), 1, 8, "/FlateDecode"},
		{"samples whose size is not said", pdfDict{"/Width": 10, "/Height": 10, "/ColorSpace": pdfName("/DeviceGray"), "/Filter": pdfName("/FlateDecode")}, flateEncode(grayPhoto(10, 10, nil).Data), 1, 8, "/FlateDecode"},
		{"a progressive JPEG whose sample size is not said", pdfDict{"/Width": 24, "/Height": 16, "/ColorSpace": pdfName("/DeviceGray"), "/Filter": pdfName("/DCTDecode")}, progressive, 1, 8, "/DCTDecode"},
		{"JPEG 2000 with loss, of numbers of colours", pdfDict{"/Width": 17, "/Height": 11, "/ColorSpace": pdfArray{pdfName("/Indexed"), pdfName("/DeviceGray"), 255, string(make([]byte, 256))}, "/Filter": pdfName("/JPXDecode")},
			jpxStream(t, jpxOddGrayLossy), 1, 8, "/FlateDecode"},
		{"a JPEG of numbers of colours", pdfDict{"/Width": 20, "/Height": 20, "/ColorSpace": pdfArray{pdfName("/Indexed"), pdfName("/DeviceGray"), 255, string(make([]byte, 256))}, "/Filter": pdfName("/DCTDecode")},
			planar("", 20, 20, nil, [2]int{1, 1}), 1, 8, "/FlateDecode"},
		{"a JPEG with a colour key", pdfDict{"/Width": 20, "/Height": 20, "/ColorSpace": pdfName("/DeviceRGB"), "/Mask": pdfArray{0, 0, 0, 0, 0, 0}, "/Filter": pdfName("/DCTDecode")},
			coded(t, photoOf(20, 20, nil), 90), 3, 8, "/FlateDecode"},
		{"a JPEG with a colour key and parameters", pdfDict{"/Width": 20, "/Height": 20, "/ColorSpace": pdfName("/DeviceRGB"), "/Mask": pdfArray{0, 0, 0, 0, 0, 0}, "/Filter": pdfName("/DCTDecode"),
			"/DecodeParms": pdfDict{"/ColorTransform": 1}}, coded(t, photoOf(20, 20, nil), 90), 3, 8, "/FlateDecode"},
		{"JPEG 2000 of grey and alpha", pdfDict{"/Width": 6, "/Height": 5, "/Filter": pdfName("/JPXDecode")}, jpxStream(t, jpxGrayAlpha), 1, 8, "/FlateDecode"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dict := pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image")}
			for k, v := range c.entries {
				dict[k] = v
			}
			w, h := toInt(dict["/Width"]), toInt(dict["/Height"])
			was := samplesOfStream(t, &pdfStream{Dict: dict, Data: c.data}, w, h)
			region := Rectangle{LLX: 90, LLY: 80, URX: 170, URY: 190}
			_, d := redactedFile(t, imagePage(t, &pdfStream{Dict: dict, Data: c.data}, upright, region))
			st := onlyImage(t, d)
			if f := dictGetName(st.Dict, "/Filter"); f != c.filter {
				t.Fatalf("the filter is %s, want %s", f, c.filter)
			}
			if n := toInt(st.Dict["/BitsPerComponent"]); n != c.bpc || toInt(st.Dict["/Width"]) != w || toInt(st.Dict["/Height"]) != h {
				t.Errorf("%d bits, %v by %v", n, st.Dict["/Width"], st.Dict["/Height"])
			}
			_, hasDecode := st.Dict["/Decode"]
			if _, had := c.entries["/Decode"]; hasDecode != (had && c.bpc == 1) {
				t.Errorf("/Decode is there: %v", hasDecode)
			}
			if st.Dict["/DecodeParms"] != nil {
				t.Errorf("/DecodeParms are %v", st.Dict["/DecodeParms"])
			}
			if n := samplesPerPixel(d.objects, st.Dict["/ColorSpace"], nil); n != c.comps && !isTrue(st.Dict["/ImageMask"]) {
				t.Errorf("a colour space of %d components, want %d", n, c.comps)
			}
			got := samplesOfStream(t, st, w, h)
			per := len(was) / (w * h) // a byte a sample
			covered := 0
			for y := range h {
				for x := range w {
					gone, sure := sampleState(upright, []Rectangle{region}, w, h, x, y)
					for s := range c.comps {
						v, want := int(got[(y*w+x)*c.comps+s]), int(was[(y*w+x)*per+s])
						slack := 0
						if c.filter == "/DCTDecode" {
							slack = 24 // blocks with both kinds of samples
						}
						if gone {
							covered++
							if slack == 0 && v != 0 {
								t.Fatalf("sample %d of %d, %d is %d under the region", s, x, y, v)
							}
						} else if sure && (v-want > slack || want-v > slack) {
							t.Fatalf("sample %d of %d, %d is %d, was %d", s, x, y, v, want)
						}
					}
				}
			}
			if covered == 0 {
				t.Fatal("nothing is covered: no test")
			}
		})
	}
}

// samplesOfStream decodes an image to a byte a sample.
func samplesOfStream(t *testing.T, st *pdfStream, w, h int) []byte {
	t.Helper()
	filters := filterChain(st.Dict)
	data := st.Data
	for _, f := range filters[:len(filters)-1] {
		var err error
		data, err = applyFilter(f, data)
		mustT(t, err)
	}
	switch filters[len(filters)-1] {
	case "/JPXDecode":
		pix, _, _, _, err := jpxDecode(data)
		mustT(t, err)
		return pix
	case "/DCTDecode":
		m, err := jpeg.Decode(bytes.NewReader(data))
		mustT(t, err)
		if g, ok := m.(*image.Gray); ok {
			var out []byte
			for y := range h {
				out = append(out, g.Pix[y*g.Stride:y*g.Stride+w]...)
			}
			return out
		}
		pix, _, _, err := decodeJPEGToPixels(data)
		mustT(t, err)
		return pix
	case "/JBIG2Decode":
		pix, err := jbig2Decode(data, nil, w, h)
		mustT(t, err)
		return unpackIndices(pix, w, h, 1)
	}
	pix, err := decodeStreamOnce(st)
	mustT(t, err)
	if bpc := toInt(st.Dict["/BitsPerComponent"]); bpc == 8 || bpc == 0 && filters[len(filters)-1] == "/FlateDecode" {
		return pix
	}
	return unpackIndices(pix, w, h, 1)
}

// A sample of a plane sampled at every second pixel stands for four: when
// some of them are covered, the sample is their colour too, and takes the
// value of a sample beside it that stands for free pixels alone, or is filled
// as a covered one when there is none (GHSA-wgqr-r96r-69vj point 6).
func TestRedactedJPEGDropsASampleThatStandsForACoveredPixel(t *testing.T) {
	p := jpegPlane{h: 2, v: 2, w: 8, rows: 8, stride: 8, pix: make([]byte, 64)}
	p.pix[0], p.pix[1], p.pix[8], p.pix[9] = 200, 10, 50, 255
	for _, c := range []struct {
		name    string
		covered [][2]int
		want    map[int]float64 // sample: value less 128
	}{
		{"none", nil, map[int]float64{0: 72, 1: -118, 8: -78}},
		{"one of the first", [][2]int{{1, 0}}, map[int]float64{0: -118, 1: -118}},
		{"the last of the first", [][2]int{{1, 1}}, map[int]float64{0: -118}},
		{"one of the second", [][2]int{{2, 1}}, map[int]float64{0: 72, 1: 72}},
		{"of both", [][2]int{{1, 0}, {2, 0}}, map[int]float64{0: -78, 1: -128}},
		{"all of the first", [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}}, map[int]float64{0: (-118 - 78 + 127 - 60*128.0) / 63, 1: -118}},
	} {
		rows := make([][]bool, 16)
		for _, px := range c.covered {
			if rows[px[1]] == nil {
				rows[px[1]] = make([]bool, 16)
			}
			rows[px[1]][px[0]] = true
		}
		b := p.block(0, 0, 16, rows, 0)
		for i, want := range c.want {
			if b[i] != want {
				t.Errorf("%s covered: sample %d is %g, want %g", c.name, i, b[i], want)
			}
		}
	}
}
