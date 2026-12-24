// SPDX-License-Identifier: MIT

package asposepdf

import "image"

// Colour spaces whose samples are not device colours (ISO 32000-1 §8.6.5.4,
// §8.6.6.4): a Lab image, and a Separation or DeviceN image whose tints go
// through the tint transform into its alternate space. The image path read
// them as RGB (pdf-go-mvs0): a Separation image of one component as three, a
// DeviceN one by its alternate's count, a Lab alternate as RGB values.

// maxSpaceDepth bounds how far alternates are followed: a Separation's
// alternate may not be another special space (§8.6.6.4), but a file may
// say otherwise, and an alternate naming itself must not recurse.
const maxSpaceDepth = 4

// colourSpace is what converting colours needs of a colour space: its
// component count, the range a sample's 0 and its maximum stand for when no
// /Decode is given (Table 90), and the conversion of its native values to
// sRGB.
type colourSpace struct {
	n      int
	decode []float64
	toRGB  func(c []float64) (uint8, uint8, uint8)
}

// unitDecode is [0 1] for each of n components.
func unitDecode(n int) []float64 {
	d := make([]float64, 2*n)
	for i := 0; i < n; i++ {
		d[2*i+1] = 1
	}
	return d
}

// spaceOf resolves a colour space to a colourSpace; ok is false for one it
// does not know (Pattern, Indexed, a name that is no colour space).
func spaceOf(objects map[int]*pdfObject, csVal pdfValue, depth int) (colourSpace, bool) {
	if depth > maxSpaceDepth {
		return colourSpace{}, false
	}
	csVal = resolveRef(objects, csVal)
	name := ""
	var arr pdfArray
	switch v := csVal.(type) {
	case pdfName:
		name = string(v)
	case pdfArray:
		if len(v) == 0 {
			return colourSpace{}, false
		}
		arr = v
		name = operandName(v[0])
	}
	switch name {
	case "/DeviceGray", "/CalGray", "/G":
		return colourSpace{1, unitDecode(1), func(c []float64) (uint8, uint8, uint8) { return gray8(c[0]) }}, true
	case "/DeviceRGB", "/CalRGB", "/RGB":
		return colourSpace{3, unitDecode(3), func(c []float64) (uint8, uint8, uint8) {
			return clamp8(c[0]), clamp8(c[1]), clamp8(c[2])
		}}, true
	case "/DeviceCMYK", "/CMYK":
		return colourSpace{4, unitDecode(4), func(c []float64) (uint8, uint8, uint8) {
			return cmykToRGB8(c[0], c[1], c[2], c[3])
		}}, true
	case "/Lab":
		return labSpace(objects, arr), true
	case "/ICCBased":
		return iccSpace(objects, arr, depth)
	case "/Separation", "/DeviceN":
		return tintSpace(objects, arr, depth)
	}
	return colourSpace{}, false
}

// labSpace is [/Lab dict]: L in [0, 100], a* and b* in /Range (default
// [-100 100 -100 100]), converted as MuPDF does, through D50 whatever the
// /WhitePoint, so the white point is white.
func labSpace(objects map[int]*pdfObject, arr pdfArray) colourSpace {
	rng := [4]float64{-100, 100, -100, 100}
	if len(arr) > 1 {
		if d, ok := resolveRefToDict(objects, arr[1]); ok {
			if r, ok := resolveRef(objects, d["/Range"]).(pdfArray); ok && len(r) == 4 {
				for i := range rng {
					if v, err := toFloat(resolveRef(objects, r[i])); err == nil {
						rng[i] = v
					}
				}
			}
		}
	}
	clampTo := func(v, lo, hi float64) float64 {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	return colourSpace{3, []float64{0, 100, rng[0], rng[1], rng[2], rng[3]}, func(c []float64) (uint8, uint8, uint8) {
		x, y, z := labToXYZ(clampTo(c[0], 0, 100), clampTo(c[1], rng[0], rng[1]), clampTo(c[2], rng[2], rng[3]))
		r, g, b := xyzToSRGB(x, y, z)
		return clamp8(r), clamp8(g), clamp8(b)
	}}
}

// iccSpace is [/ICCBased stream]: through the profile when it is not sRGB,
// else by its component count, as the renderer reads such a colour.
func iccSpace(objects map[int]*pdfObject, arr pdfArray, depth int) (colourSpace, bool) {
	if len(arr) < 2 {
		return colourSpace{}, false
	}
	s, ok := resolveRef(objects, arr[1]).(*pdfStream)
	if !ok {
		return colourSpace{}, false
	}
	n := dictGetInt(s.Dict, "/N")
	if n != 1 && n != 3 && n != 4 {
		if alt, ok := s.Dict["/Alternate"]; ok {
			return spaceOf(objects, alt, depth+1)
		}
		return colourSpace{}, false
	}
	if prof := iccProfileFromCS(objects, arr); prof != nil && prof.nComp == n {
		return colourSpace{n, unitDecode(n), func(c []float64) (uint8, uint8, uint8) {
			r, g, b := prof.toSRGB(c)
			return uint8(r*255 + 0.5), uint8(g*255 + 0.5), uint8(b*255 + 0.5)
		}}, true
	}
	return colourSpace{n, unitDecode(n), compsToRGB}, true
}

// tintSpace is [/Separation name alt fn] or [/DeviceN names alt fn …]: the
// tints go through fn into alt. An alternate it cannot read is read by the
// count of fn's outputs (compsToRGB), as before.
func tintSpace(objects map[int]*pdfObject, arr pdfArray, depth int) (colourSpace, bool) {
	if len(arr) < 4 {
		return colourSpace{}, false
	}
	n := 1
	if operandName(arr[0]) == "/DeviceN" {
		names, ok := resolveRef(objects, arr[1]).(pdfArray)
		if !ok || len(names) == 0 {
			return colourSpace{}, false
		}
		n = len(names)
	}
	fn := parseFunction(objects, arr[3])
	if fn == nil {
		return colourSpace{}, false
	}
	alt, altOK := spaceOf(objects, arr[2], depth+1)
	return colourSpace{n, unitDecode(n), func(c []float64) (uint8, uint8, uint8) {
		out := fn.eval(c)
		if altOK && len(out) >= alt.n {
			return alt.toRGB(out[:alt.n])
		}
		return compsToRGB(out)
	}}, true
}

// convertedSpace gives the colour space of an image whose samples the image
// path must convert to RGB itself: Lab, Separation, DeviceN. Nil for any
// other (device, Cal, ICCBased, Indexed), which it draws as it did.
func convertedSpace(objects map[int]*pdfObject, csVal pdfValue) *colourSpace {
	arr, ok := resolveRef(objects, csVal).(pdfArray)
	if !ok || len(arr) == 0 {
		return nil
	}
	switch operandName(arr[0]) {
	case "/Lab", "/Separation", "/DeviceN":
	default:
		return nil
	}
	cs, ok := spaceOf(objects, arr, 0)
	if !ok {
		return nil
	}
	return &cs
}

// decodedSpace gives the colour space of an image in a device, Cal or
// ICCBased space whose /Decode maps its samples onto other than [0 1]: a JPEG in such a space was passed on, or decoded,
// as its samples stand (pdf-go-oyn7), and a CMYK one stored Adobe's way
// with /Decode [1 0 1 0 1 0 1 0] was drawn as a negative. Nil for an image
// without such a /Decode, or in a space spaceOf does not know.
func decodedSpace(objects map[int]*pdfObject, dict pdfDict) *colourSpace {
	cs, ok := spaceOf(objects, dict["/ColorSpace"], 0)
	if !ok {
		return nil
	}
	d := cs.withDecode(objects, dict["/Decode"])
	for i, v := range d {
		if v != cs.decode[i] {
			return &cs
		}
	}
	return nil
}

// withDecode returns the space's decode array, or the image's /Decode when
// it has one entry pair per component.
func (cs *colourSpace) withDecode(objects map[int]*pdfObject, v pdfValue) []float64 {
	arr, ok := resolveRef(objects, v).(pdfArray)
	if !ok || len(arr) != 2*cs.n {
		return cs.decode
	}
	d := make([]float64, len(arr))
	for i, e := range arr {
		f, err := toFloat(resolveRef(objects, e))
		if err != nil {
			return cs.decode
		}
		d[i] = f
	}
	return d
}

// maxSampleMemo bounds the colours remembered while converting an image:
// past it each sample is converted on its own.
const maxSampleMemo = 1 << 16

// convert turns 8-bit samples (n per pixel, decode mapping 0 and 255) into
// 8-bit RGB. Images repeat colours, and a tint transform may be a
// PostScript program: each colour is converted once.
func (cs *colourSpace) convert(samples []byte, pixels int, decode []float64) []byte {
	n := cs.n
	out := make([]byte, 3*pixels)
	vals := make([]float64, n)
	conv := func(px []byte) (uint8, uint8, uint8) {
		for i := 0; i < n; i++ {
			lo, hi := decode[2*i], decode[2*i+1]
			vals[i] = lo + float64(px[i])/255*(hi-lo)
		}
		return cs.toRGB(vals)
	}
	var memo map[uint64][3]byte
	if n <= 8 {
		memo = make(map[uint64][3]byte, 256)
	}
	for p := 0; p < pixels && (p+1)*n <= len(samples); p++ {
		px := samples[p*n : (p+1)*n]
		var r, g, b uint8
		if memo == nil {
			r, g, b = conv(px)
		} else {
			var key uint64
			for _, s := range px {
				key = key<<8 | uint64(s)
			}
			if c, ok := memo[key]; ok {
				r, g, b = c[0], c[1], c[2]
			} else {
				r, g, b = conv(px)
				if len(memo) < maxSampleMemo {
					memo[key] = [3]byte{r, g, b}
				}
			}
		}
		out[3*p], out[3*p+1], out[3*p+2] = r, g, b
	}
	return out
}

// samplesTo8 unpacks samples of bpc bits (1, 2, 4, 8 or 16), n to a pixel,
// rows padded to a byte (§8.9.3), into one byte each scaled to 0-255: a
// 16-bit sample keeps its high byte. Nil for another bpc.
func samplesTo8(data []byte, w, h, bpc, n int) []byte {
	per := w * n
	switch bpc {
	case 8:
		if len(data) >= per*h {
			return data[:per*h]
		}
		out := make([]byte, per*h)
		copy(out, data)
		return out
	case 16:
		out := make([]byte, per*h)
		for i := range out {
			if 2*i < len(data) {
				out[i] = data[2*i]
			}
		}
		return out
	case 1, 2, 4:
	default:
		return nil
	}
	out := make([]byte, per*h)
	rowBytes := (per*bpc + 7) / 8
	maxV := (1 << uint(bpc)) - 1
	for y := 0; y < h; y++ {
		for x := 0; x < per; x++ {
			bitPos := x * bpc
			bi := y*rowBytes + bitPos/8
			if bi >= len(data) {
				return out
			}
			v := int(data[bi]>>uint(8-bpc-bitPos%8)) & maxV
			out[y*per+x] = byte(v * 255 / maxV)
		}
	}
	return out
}

// jpegSamples decodes a JPEG to its components as stored, which MuPDF and
// poppler take for the samples (a producer storing CMYK Adobe's way, ink
// inverted, gives /Decode [1 0 …]): one for grey, four for CMYK, else
// three, as RGB. Go's decoder undoes Adobe's inversion; it is done again
// here, as decodeJPEGToPixels does.
func jpegSamples(data []byte) (samples []byte, n, w, h int, err error) {
	img, err := decodeJPEG(data)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	switch m := img.(type) {
	case *image.Gray:
		samples = make([]byte, 0, w*h)
		for y := 0; y < h; y++ {
			off := m.PixOffset(b.Min.X, b.Min.Y+y)
			samples = append(samples, m.Pix[off:off+w]...)
		}
		return samples, 1, w, h, nil
	case *image.CMYK:
		inv := jpegHasAdobeMarker(data)
		samples = make([]byte, 0, 4*w*h)
		for y := 0; y < h; y++ {
			off := m.PixOffset(b.Min.X, b.Min.Y+y)
			for _, v := range m.Pix[off : off+4*w] {
				if inv {
					v = 255 - v
				}
				samples = append(samples, v)
			}
		}
		return samples, 4, w, h, nil
	}
	samples = make([]byte, 0, 3*w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			samples = append(samples, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return samples, 3, w, h, nil
}
