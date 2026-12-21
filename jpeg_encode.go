// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"math"
	"math/bits"
)

// A JPEG from a document that is changed in one place has to come out as it
// was everywhere else. image/jpeg writes its own quantization tables, samples
// the colours its own way and has no CMYK, so every pixel would change. What
// follows codes the planes of an image as they were coded: on the same grid
// of blocks, with the same sampling and the same tables. A block decoded and
// coded again that way comes out as it was, but for a rounding here and there.

// jpegPlane is one component: how many samples it has across and down in each
// unit (ISO/IEC 10918-1 A.2), its samples, and how it is quantized.
type jpegPlane struct {
	id      byte
	h, v    int
	pix     []byte
	stride  int
	w, rows int
	quant   [64]byte // in zigzag order
	chroma  bool     // coded with the Huffman tables for colour
	blank   byte     // what a block without a sample to show is filled with
}

// jpegPicture is an image as the planes of a JPEG file.
type jpegPicture struct {
	w, h   int
	head   []byte // the application segments
	planes []jpegPlane
	raw    image.Image
}

// jpegZigzag is where the coefficients of a block, in the order they are
// coded, stand in it.
var jpegZigzag = [64]int{
	0, 1, 8, 16, 9, 2, 3, 10,
	17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34,
	27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36,
	29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46,
	53, 60, 61, 54, 47, 55, 62, 63,
}

var errNotJPEG = errors.New("the JPEG has no frame header that can be read")

// readJPEG decodes a JPEG file into its planes, and keeps of its header what
// tells how its colours are coded.
func readJPEG(data []byte) (*jpegPicture, error) {
	head, frame, tables, adobe := jpegHeader(data)
	if frame == nil {
		return nil, errNotJPEG
	}
	if len(frame) == 4 {
		// image/jpeg wants it said that four components are four inks, and
		// told that they are coded as they are it gives them so, where it would
		// turn the first three into RGB, with a loss.
		if adobe == 0 {
			data = append([]byte{0xff, 0xd8, 0xff, 0xee, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, 0}, data[2:]...)
		} else {
			data = bytes.Clone(data)
			data[adobe] = 0
		}
	}
	img, err := decodeJPEG(data)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	pic := &jpegPicture{w: b.Dx(), h: b.Dy(), head: head, raw: img}
	plane := func(i, h, v int, pix []byte, stride int) {
		pic.planes = append(pic.planes, jpegPlane{
			id: frame[i].id, h: h, v: v, pix: pix, stride: stride,
			w: (pic.w + h - 1) / h, rows: (pic.h + v - 1) / v,
			quant: tables[frame[i].table],
		})
	}
	switch m := img.(type) {
	case *image.Gray:
		plane(0, 1, 1, m.Pix, m.Stride)
	case *image.YCbCr:
		if len(frame) != 3 {
			return nil, errNotJPEG
		}
		h, v := 1, 1
		switch m.SubsampleRatio {
		case image.YCbCrSubsampleRatio422:
			h = 2
		case image.YCbCrSubsampleRatio420:
			h, v = 2, 2
		case image.YCbCrSubsampleRatio440:
			v = 2
		case image.YCbCrSubsampleRatio411:
			h = 4
		case image.YCbCrSubsampleRatio410:
			h, v = 4, 2
		}
		plane(0, 1, 1, m.Y, m.YStride)
		plane(1, h, v, m.Cb, m.CStride)
		plane(2, h, v, m.Cr, m.CStride)
		for i := 1; i < 3; i++ {
			pic.planes[i].chroma, pic.planes[i].blank = true, 128
		}
	case *image.RGBA:
		if len(frame) != 3 {
			return nil, errNotJPEG
		}
		for i, pix := range splitSamples(m.Pix, 4)[:3] {
			plane(i, 1, 1, pix, m.Stride/4)
		}
	case *image.CMYK:
		if len(frame) != 4 {
			return nil, errNotJPEG
		}
		for i, pix := range splitSamples(invertSamples(m.Pix), 4) { // image/jpeg turns them over
			plane(i, 1, 1, pix, m.Stride/4)
			if adobeTransform(head) != 0 && (i == 1 || i == 2) {
				pic.planes[i].chroma, pic.planes[i].blank = true, 128
			}
		}
	default:
		return nil, errNotJPEG
	}
	return pic, nil
}

// splitSamples takes interleaved samples of n components apart.
func splitSamples(pix []byte, n int) [][]byte {
	out := make([][]byte, n)
	for c := range out {
		p := make([]byte, len(pix)/n)
		for i := range p {
			p[i] = pix[i*n+c]
		}
		out[c] = p
	}
	return out
}

// jpegComponent is a component as the frame header names it.
type jpegComponent struct {
	id    byte
	table byte
}

// jpegHeader reads the segments of a JPEG up to its first scan: the ones that
// stay (jpegSegment), the components, the quantization tables, and where
// Adobe's segment tells how the components are coded. frame is nil and adobe
// 0 when there is none.
func jpegHeader(data []byte) (head []byte, frame []jpegComponent, tables [4][64]byte, adobe int) {
	for i := range tables {
		for j := range tables[i] {
			tables[i][j] = 1
		}
	}
	for p := 2; p+4 <= len(data); {
		if data[p] != 0xff || data[p+1] == 0xff || data[p+1] == 0 {
			p++
			continue
		}
		marker := data[p+1]
		if marker == 0x01 || marker >= 0xd0 && marker <= 0xd8 {
			p += 2
			continue
		}
		end := p + 2 + int(binary.BigEndian.Uint16(data[p+2:]))
		if marker == 0xda || marker == 0xd9 || end < p+4 || end > len(data) {
			return
		}
		body := data[p+4 : end]
		switch {
		case isJPEGExtra(marker):
			kept := jpegSegment(marker, data[p:end], true)
			head = append(head, kept...)
			if marker == 0xee && kept != nil {
				adobe = p + 15
			}
		case marker == 0xdb:
			readQuantTables(body, &tables)
		case marker >= 0xc0 && marker <= 0xc2 && len(body) >= 6:
			frame = frame[:0]
			for c := body[6:]; len(c) >= 3 && len(frame) < int(body[5]); c = c[3:] {
				frame = append(frame, jpegComponent{id: c[0], table: c[2] & 3})
			}
		}
		p = end
	}
	return
}

// readQuantTables reads a DQT segment. A step over 255 is written as 255: the
// frame written here has steps of 8 bits only.
func readQuantTables(body []byte, tables *[4][64]byte) {
	for len(body) > 0 {
		size := 1 + int(body[0]>>4)
		table := &tables[body[0]&3]
		body = body[1:]
		if size > 2 || len(body) < 64*size {
			return
		}
		for i := range table {
			step := int(body[i*size])
			if size == 2 {
				step = int(binary.BigEndian.Uint16(body[i*2:]))
			}
			table[i] = byte(min(max(step, 1), 255))
		}
		body = body[64*size:]
	}
}

// adobeTransform returns what Adobe's segment says of how the components are
// coded, 0 for as they are, and 0 too when there is none.
func adobeTransform(head []byte) (transform byte) {
	for p := 0; p+4 <= len(head); p += 2 + int(binary.BigEndian.Uint16(head[p+2:])) {
		if head[p+1] == 0xee {
			transform = head[p+15]
		}
	}
	return transform
}

// encode writes the picture as a baseline JPEG. Of the samples covered says
// are to go nothing is in it: a block that has none else is filled with one
// value, and in a block that has both they get the mean of the others, which
// costs those the least. covered is nil, or gives the covered pixels of a row.
func (pic *jpegPicture) encode(covered func(y int) []bool) []byte {
	hMax, vMax := 1, 1
	for _, p := range pic.planes {
		hMax, vMax = max(hMax, p.h), max(vMax, p.v)
	}
	out := append([]byte{0xff, 0xd8}, pic.head...)
	for i, p := range pic.planes {
		out = append(out, 0xff, 0xdb, 0, 67, byte(i))
		out = append(out, p.quant[:]...)
	}
	out = append(out, 0xff, 0xc0, 0, byte(8+3*len(pic.planes)), 8,
		byte(pic.h>>8), byte(pic.h), byte(pic.w>>8), byte(pic.w), byte(len(pic.planes)))
	for i, p := range pic.planes {
		// A plane sampled at every hth pixel has hMax/h samples in a unit.
		out = append(out, p.id, byte(hMax/p.h<<4|vMax/p.v), byte(i))
	}
	for i, spec := range jpegHuffman {
		out = append(out, 0xff, 0xc4, 0, byte(19+len(spec.values)), byte(i/2|i%2<<4))
		out = append(out, spec.count[:]...)
		out = append(out, spec.values...)
	}
	out = append(out, 0xff, 0xda, 0, byte(6+2*len(pic.planes)), byte(len(pic.planes)))
	for _, p := range pic.planes {
		tables := byte(0)
		if p.chroma {
			tables = 0x11
		}
		out = append(out, p.id, tables)
	}
	out = append(out, 0, 63, 0)

	w := &jpegBits{out: out}
	last := make([]int, len(pic.planes))
	rows := make([][]bool, 8*vMax)
	for uy := 0; uy*8*vMax < pic.h; uy++ {
		for i := range rows {
			rows[i] = nil
			if covered != nil {
				rows[i] = covered(min(uy*8*vMax+i, pic.h-1))
			}
		}
		for ux := 0; ux*8*hMax < pic.w; ux++ {
			for i := range pic.planes {
				p := &pic.planes[i]
				for by := range vMax / p.v {
					for bx := range hMax / p.h {
						x, y := (ux*(hMax/p.h)+bx)*8, (uy*(vMax/p.v)+by)*8
						last[i] = w.block(p.block(x, y, pic.w, rows, by*8*p.v), &p.quant, last[i], p.chroma)
					}
				}
			}
		}
	}
	w.flush()
	return append(w.out, 0xff, 0xd9)
}

// block returns the samples of the block at x, y of the plane, less the
// covered ones. rows has the covered pixels of the rows of the image, the
// first of the block's at index first. Past its edges the plane goes on as it
// ends, not with what the file had there.
func (p *jpegPlane) block(x, y, width int, rows [][]bool, first int) *[64]float64 {
	var b [64]float64
	var gone [64]bool
	sum, shown := 0.0, 0
	rowsOf := func(j int) [][]bool { return rows[first+j*p.v : first+(j+1)*p.v] }
	for j := range 8 {
		line := p.pix[min(y+j, p.rows-1)*p.stride:]
		for i := range 8 {
			sx := min(x+i, p.w-1)
			some, all := p.coverage(sx, width, rowsOf(j))
			sample, ok := line[sx], !some
			if some && !all {
				sample, ok = p.beside(sx, y, j, width, rowsOf)
			}
			if !ok {
				gone[j*8+i] = true
				continue
			}
			v := float64(sample) - 128
			b[j*8+i] = v
			sum += v
			shown++
		}
	}
	if shown == 64 {
		return &b
	}
	fill := float64(p.blank) - 128
	if shown > 0 {
		fill = sum / float64(shown)
	}
	for i := range b {
		if gone[i] {
			b[i] = fill
		}
	}
	return &b
}

// coverage reports whether some and whether all of the pixels a sample
// stands for are covered.
func (p *jpegPlane) coverage(sx, width int, rows [][]bool) (some, all bool) {
	all = true
	for _, row := range rows {
		for x := sx * p.h; x < min((sx+1)*p.h, width); x++ {
			covered := row != nil && row[x]
			some, all = some || covered, all && covered
		}
	}
	return some, all
}

// beside returns, for a sample at sx of row j of the block at y that stands
// for covered pixels and free ones, a sample next to it that stands for free
// pixels alone: the sample is their mean, and keeps some of the colour of the
// covered ones (GHSA-wgqr-r96r-69vj point 6). False when there is none in its
// row or the rows of the block; the sample is then filled as a covered one.
func (p *jpegPlane) beside(sx, y, j, width int, rowsOf func(j int) [][]bool) (byte, bool) {
	for _, n := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
		nx, nj := sx+n[0], j+n[1]
		if nx < 0 || nx >= p.w || nj < 0 || nj >= 8 || y+nj >= p.rows {
			continue
		}
		if some, _ := p.coverage(nx, width, rowsOf(nj)); !some {
			return p.pix[(y+nj)*p.stride+nx], true
		}
	}
	return 0, false
}

// jpegCosines has the cosine transform of eight samples, a row a frequency.
var jpegCosines = func() (c [8][8]float64) {
	for u := range 8 {
		scale := 0.5
		if u == 0 {
			scale = math.Sqrt(0.125)
		}
		for x := range 8 {
			c[u][x] = scale * math.Cos(float64(2*x+1)*float64(u)*math.Pi/16)
		}
	}
	return
}()

// jpegTransform is the cosine transform of a block (ISO/IEC 10918-1 A.3.3).
func jpegTransform(b *[64]float64) *[64]float64 {
	var rows, out [64]float64
	transformLines(b, &rows)
	transformLines(&rows, &out)
	return &out
}

// transformLines transforms the lines of a block and turns it on its
// diagonal, so that a second time does the columns and turns it back.
func transformLines(in, out *[64]float64) {
	for y := range 8 {
		l := in[y*8 : y*8+8]
		var sum, diff [4]float64
		for i := range 4 {
			sum[i], diff[i] = l[i]+l[7-i], l[i]-l[7-i]
		}
		for u := range 8 {
			half := &sum
			if u%2 == 1 {
				half = &diff
			}
			c := &jpegCosines[u]
			out[u*8+y] = c[0]*half[0] + c[1]*half[1] + c[2]*half[2] + c[3]*half[3]
		}
	}
}

// jpegBits writes the coded data of a scan.
type jpegBits struct {
	out  []byte
	acc  uint64
	held int
}

func (w *jpegBits) put(v uint32, n int) {
	w.acc = w.acc<<uint(n) | uint64(v)
	w.held += n
	for w.held >= 8 {
		b := byte(w.acc >> uint(w.held-8))
		w.held -= 8
		w.out = append(w.out, b)
		if b == 0xff {
			w.out = append(w.out, 0)
		}
	}
}

// flush ends the data, the last byte filled up with ones.
func (w *jpegBits) flush() {
	if w.held > 0 {
		w.put(0xff>>uint(w.held), 8-w.held)
	}
}

// value writes a coefficient after the zeros before it: the code for the two,
// and its bits.
func (w *jpegBits) value(table *[256]jpegCode, zeros, v int) {
	a, b := v, v
	if v < 0 {
		a, b = -v, v-1
	}
	n := bits.Len(uint(a))
	code := table[zeros<<4|n]
	w.put(code.bits, code.n)
	w.put(uint32(b)&(1<<uint(n)-1), n)
}

// block codes a block and returns its first coefficient, the next block's
// being coded as the difference.
func (w *jpegBits) block(b *[64]float64, quant *[64]byte, last int, chroma bool) int {
	freq := jpegTransform(b)
	dc, ac := &jpegCodes[0], &jpegCodes[1]
	if chroma {
		dc, ac = &jpegCodes[2], &jpegCodes[3]
	}
	first := int(math.Round(freq[0] / float64(quant[0])))
	w.value(dc, 0, first-last)
	zeros := 0
	for i := 1; i < 64; i++ {
		// A baseline file has ten bits for it.
		v := min(max(int(math.Round(freq[jpegZigzag[i]]/float64(quant[i]))), -1023), 1023)
		if v == 0 {
			zeros++
			continue
		}
		for ; zeros > 15; zeros -= 16 {
			w.put(ac[0xf0].bits, ac[0xf0].n)
		}
		w.value(ac, zeros, v)
		zeros = 0
	}
	if zeros > 0 {
		w.put(ac[0].bits, ac[0].n)
	}
	return first
}

// jpegCode is the Huffman code of a value.
type jpegCode struct {
	bits uint32
	n    int
}

// jpegCodes has the codes of jpegHuffman by value.
var jpegCodes = func() (codes [4][256]jpegCode) {
	for i, spec := range jpegHuffman {
		code, k := uint32(0), 0
		for n, count := range spec.count {
			for range count {
				codes[i][spec.values[k]] = jpegCode{bits: code, n: n + 1}
				code++
				k++
			}
			code <<= 1
		}
	}
	return
}()

// jpegHuffman has the Huffman tables of ISO/IEC 10918-1 K.3: for luminance
// the first coefficient and the others, then the same for colour. count has
// how many codes there are of each length.
var jpegHuffman = [4]struct {
	count  [16]byte
	values []byte
}{
	// Luminance DC.
	{
		[16]byte{0, 1, 5, 1, 1, 1, 1, 1, 1, 0, 0, 0, 0, 0, 0, 0},
		[]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11},
	},
	// Luminance AC.
	{
		[16]byte{0, 2, 1, 3, 3, 2, 4, 3, 5, 5, 4, 4, 0, 0, 1, 125},
		[]byte{
			0x01, 0x02, 0x03, 0x00, 0x04, 0x11, 0x05, 0x12,
			0x21, 0x31, 0x41, 0x06, 0x13, 0x51, 0x61, 0x07,
			0x22, 0x71, 0x14, 0x32, 0x81, 0x91, 0xa1, 0x08,
			0x23, 0x42, 0xb1, 0xc1, 0x15, 0x52, 0xd1, 0xf0,
			0x24, 0x33, 0x62, 0x72, 0x82, 0x09, 0x0a, 0x16,
			0x17, 0x18, 0x19, 0x1a, 0x25, 0x26, 0x27, 0x28,
			0x29, 0x2a, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39,
			0x3a, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49,
			0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59,
			0x5a, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69,
			0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79,
			0x7a, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89,
			0x8a, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98,
			0x99, 0x9a, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7,
			0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4, 0xb5, 0xb6,
			0xb7, 0xb8, 0xb9, 0xba, 0xc2, 0xc3, 0xc4, 0xc5,
			0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2, 0xd3, 0xd4,
			0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xe1, 0xe2,
			0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9, 0xea,
			0xf1, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8,
			0xf9, 0xfa,
		},
	},
	// Chrominance DC.
	{
		[16]byte{0, 3, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0, 0, 0, 0, 0},
		[]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11},
	},
	// Chrominance AC.
	{
		[16]byte{0, 2, 1, 2, 4, 4, 3, 4, 7, 5, 4, 4, 0, 1, 2, 119},
		[]byte{
			0x00, 0x01, 0x02, 0x03, 0x11, 0x04, 0x05, 0x21,
			0x31, 0x06, 0x12, 0x41, 0x51, 0x07, 0x61, 0x71,
			0x13, 0x22, 0x32, 0x81, 0x08, 0x14, 0x42, 0x91,
			0xa1, 0xb1, 0xc1, 0x09, 0x23, 0x33, 0x52, 0xf0,
			0x15, 0x62, 0x72, 0xd1, 0x0a, 0x16, 0x24, 0x34,
			0xe1, 0x25, 0xf1, 0x17, 0x18, 0x19, 0x1a, 0x26,
			0x27, 0x28, 0x29, 0x2a, 0x35, 0x36, 0x37, 0x38,
			0x39, 0x3a, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48,
			0x49, 0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58,
			0x59, 0x5a, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68,
			0x69, 0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78,
			0x79, 0x7a, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87,
			0x88, 0x89, 0x8a, 0x92, 0x93, 0x94, 0x95, 0x96,
			0x97, 0x98, 0x99, 0x9a, 0xa2, 0xa3, 0xa4, 0xa5,
			0xa6, 0xa7, 0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4,
			0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xc2, 0xc3,
			0xc4, 0xc5, 0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2,
			0xd3, 0xd4, 0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda,
			0xe2, 0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9,
			0xea, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8,
			0xf9, 0xfa,
		},
	},
}
