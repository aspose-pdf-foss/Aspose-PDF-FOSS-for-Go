// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"slices"
)

// An image that a redaction cuts is drawn under a clip that leaves the region
// out, but what the region hides has to leave the file too. The placement gets
// a copy of the image with the samples under the regions overwritten, in the
// image and in its masks; the other placements keep the image as it is.
//
// A sample goes when the regions cover all of it. One that shows in part
// outside them shows its whole value there.

// sampleEdge is how much of a sample, at each side, may lie outside the
// regions with the sample still taken for covered.
const sampleEdge = 0.1

// maxLosslessGrowth is how many times larger than its JPEG 2000 file an image
// may get for being stored without loss. Past that the file had a loss too.
var maxLosslessGrowth = 4

// maxSampleRedactWork bounds what finding the covered samples may take in one
// call: the rows of samples looked at times the regions.
var maxSampleRedactWork = 1 << 30

var (
	errSampleRedactWork = errors.New("too many rows of samples and regions")
	errImageNoSize      = errors.New("it has no size")
	errImageTooLarge    = errors.New("it is over the limit of pixels")
	errImageLayout      = errors.New("its samples are laid out in an unknown way")
)

// imageRedactor makes the copies of images. One serves a whole call, so that
// an image at the same place of many pages is copied once.
type imageRedactor struct {
	copies map[string]int // the number of a copy, 0 when none was needed
	work   int
	// dry has the images decoded and nothing made, to tell whether they can
	// be redacted.
	dry bool
}

func newImageRedactor() *imageRedactor { return &imageRedactor{copies: map[string]int{}} }

// imageEntries are the entries a copy takes from the image. The rest goes:
// other versions of the picture (/Alternates, /OPI) and what is said of it
// (/Metadata, /PieceInfo) can show what is gone from the samples.
var imageEntries = []string{
	"/Type", "/Subtype", "/Name", "/Width", "/Height", "/ColorSpace", "/BitsPerComponent", "/Decode",
	"/ImageMask", "/Mask", "/SMask", "/Matte", "/Intent", "/Interpolate", "/OC", "/StructParent",
}

// xobject returns the number of a copy of an image XObject without the
// samples the regions cover where it is painted under ctm, 0 when they cover
// none. mask says that the image is the mask of another.
func (r *imageRedactor) xobject(doc *Document, st *pdfStream, cover *sampleCover, mask bool) (int, error) {
	key := fmt.Sprint(mask, fmt.Sprintf("%p", st), cover.ctm, cover.boxes)
	if id, ok := r.copies[key]; ok {
		return id, nil
	}
	out, err := r.samples(doc, st, cover, nil)
	if err == nil {
		err = r.spend(cover)
	}
	if err == nil && !mask {
		out, err = r.masks(doc, st, cover, out)
	} else if out != nil { // a mask has none of its own that is applied
		delete(out.Dict, "/SMask")
		delete(out.Dict, "/Mask")
	}
	if err != nil {
		return 0, err
	}
	id := 0
	if out != nil {
		id = doc.addObject(out)
	}
	r.copies[key] = id
	return id, nil
}

// spend charges what cover has taken to the call.
func (r *imageRedactor) spend(cover *sampleCover) error {
	r.work += cover.tests
	cover.tests = 0
	if r.work > maxSampleRedactWork {
		return errSampleRedactWork
	}
	return nil
}

// masks replaces in the copy out of an image, nil when it needed none, the
// masks that lose samples.
func (r *imageRedactor) masks(doc *Document, st *pdfStream, cover *sampleCover, out *pdfStream) (*pdfStream, error) {
	for _, key := range []string{"/SMask", "/Mask"} {
		mask, ok := resolveRef(doc.objects, st.Dict[key]).(*pdfStream)
		if !ok {
			continue
		}
		id, err := r.xobject(doc, mask, cover, true)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key[1:], err)
		}
		if id == 0 {
			continue
		}
		if out == nil { // only the mask has samples fine enough to be covered
			out = &pdfStream{Dict: imageCopyDict(st.Dict), Data: st.Data, Decoded: st.Decoded}
			for _, k := range []string{"/Filter", "/DecodeParms", "/SMaskInData"} {
				if v, has := st.Dict[k]; has {
					out.Dict[k] = v
				}
			}
		}
		out.Dict[key] = pdfRef{Num: id}
	}
	return out, nil
}

// inline returns the operands of an inline image without the samples the
// regions cover, or the ones it has when they cover none. resources are those
// it may name its colour space in.
func (r *imageRedactor) inline(doc *Document, op contentOp, cover *sampleCover, resources pdfDict) ([]pdfValue, error) {
	dict, ok := at(op, 0).(pdfDict)
	data, isData := at(op, 1).(string)
	if !ok || !isData {
		return op.Operands, nil // nothing can draw it
	}
	out, err := r.samples(doc, &pdfStream{Dict: dict, Data: []byte(data)}, cover, resources)
	if err == nil {
		err = r.spend(cover)
	}
	if err != nil || out == nil {
		return op.Operands, err
	}
	// In hex, as binary data could hold what reads as an EI.
	out.Dict["/Filter"] = pdfArray{pdfName("/ASCIIHexDecode"), out.Dict["/Filter"]}
	if parms := out.Dict["/DecodeParms"]; parms != nil {
		out.Dict["/DecodeParms"] = pdfArray{nil, parms}
	}
	return []pdfValue{out.Dict, string(asciiHexPDF(out.Data))}, nil
}

func imageCopyDict(dict pdfDict) pdfDict {
	out := pdfDict{}
	for _, k := range imageEntries {
		if v, ok := dict[k]; ok {
			out[k] = v
		}
	}
	return out
}

// samples returns a copy of an image without the samples covered, nil when
// none is. Its masks are the ones the image has.
func (r *imageRedactor) samples(doc *Document, st *pdfStream, cover *sampleCover, resources pdfDict) (*pdfStream, error) {
	objects := doc.objects
	w, h := toInt(resolveRef(objects, st.Dict["/Width"])), toInt(resolveRef(objects, st.Dict["/Height"]))
	codec, file, parms, err := imageFile(st)
	if err != nil {
		return nil, err
	}
	if codec == "/DCTDecode" {
		// The file's own size: the dictionary may state another.
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(file))
		if err != nil {
			return nil, err
		}
		w, h = cfg.Width, cfg.Height
	}
	if codec != "/JPXDecode" {
		if any, err := r.anyCovered(cover, w, h); err != nil || !any {
			return nil, err
		}
	}
	if !mayRepeat(st, "redacted", w*h) {
		return nil, errRepeatedWork
	}
	out := &pdfStream{Dict: imageCopyDict(st.Dict)}
	comps := samplesPerPixel(objects, st.Dict["/ColorSpace"], resources)
	_, colourKey := resolveRefToArray(objects, st.Dict["/Mask"])
	indexed := indexedSpace(objects, st.Dict["/ColorSpace"], resources)

	var pix []byte
	bpc := 8
	switch codec {
	case "/DCTDecode":
		pic, err := readJPEG(file)
		if err != nil || r.dry {
			return nil, err
		}
		out.Dict["/Width"], out.Dict["/Height"] = w, h
		out.Dict["/BitsPerComponent"] = 8
		// A pixel's samples as the file has them, not luminance and colour.
		transform, stated := parms["/ColorTransform"]
		asCoded := stated && toInt(resolveRef(objects, transform)) == 0
		if !(colourKey || indexed) || asCoded {
			out.Data, out.Dict["/Filter"] = pic.encode(cover.pixels(w, h)), pdfName("/DCTDecode")
			if parms != nil {
				out.Dict["/DecodeParms"] = parms
			}
			return out, nil
		}
		// Values that stand for something by themselves stay to the last bit.
		pix, comps = pic.samples()
	case "/JPXDecode":
		var got int
		if pix, got, w, h, err = jpxDecodeStream(st, file); err != nil {
			return nil, err
		}
		if any, err := r.anyCovered(cover, w, h); err != nil || !any {
			return nil, err
		}
		if comps == 0 {
			// The file says it then; one that does not is taken by its number
			// of components.
			if comps, err = jpxColours(file); err != nil {
				return nil, err
			}
			if comps == 0 {
				comps = got
				if got == 2 || got == 4 && toInt(resolveRef(objects, st.Dict["/SMaskInData"])) != 0 {
					comps = got - 1
				}
			}
			space, ok := map[int]pdfName{1: "/DeviceGray", 3: "/DeviceRGB", 4: "/DeviceCMYK"}[comps]
			if !ok {
				return nil, errImageLayout
			}
			out.Dict["/ColorSpace"] = space
		}
		if got < comps {
			return nil, errImageLayout
		}
		if r.dry {
			return nil, nil
		}
		out.Dict["/Width"], out.Dict["/Height"], out.Dict["/BitsPerComponent"] = w, h, 8
		delete(out.Dict, "/Decode") // of no effect on this codec
		if got > comps {
			planes := splitSamples(pix, got)
			if toInt(resolveRef(objects, st.Dict["/SMaskInData"])) != 0 {
				alpha := planes[comps]
				cover.blank(alpha, w, h, 8)
				out.Dict["/SMask"] = pdfRef{Num: doc.addObject(&pdfStream{Dict: pdfDict{
					"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Image"), "/ColorSpace": pdfName("/DeviceGray"),
					"/Width": w, "/Height": h, "/BitsPerComponent": 8, "/Filter": pdfName("/FlateDecode"),
				}, Data: flateEncode(alpha)})}
			}
			pix = joinSamples(planes[:comps])
		}
		if (comps == 1 || comps == 3) && !colourKey && !indexed {
			if jpxLossless(file) {
				// A file can be cut short where the loss is small, and then
				// its samples are not what some picture was to the last bit.
				data := flateEncode(cover.blank(pix, w, h, comps*8))
				if len(data) <= maxLosslessGrowth*len(file) {
					out.Data, out.Dict["/Filter"] = data, pdfName("/FlateDecode")
					return out, nil
				}
			}
			out.Data, out.Dict["/Filter"] = newJPEG(pix, w, h, comps).encode(cover.pixels(w, h)), pdfName("/DCTDecode")
			return out, nil
		}
	case "/JBIG2Decode":
		if pix, err = jbig2DecodeImage(objects, &pdfStream{Dict: st.Dict, Data: file, lazy: st.lazy}, w, h); err != nil {
			return nil, err
		}
		comps, bpc = 1, 1
	default:
		if pix, err = decodeStreamOnce(st); err != nil {
			return nil, err
		}
		bpc = toInt(resolveRef(objects, st.Dict["/BitsPerComponent"]))
		switch {
		case isTrue(resolveRef(objects, st.Dict["/ImageMask"])) || codec == "/CCITTFaxDecode":
			comps, bpc = 1, 1
		case bpc == 0:
			bpc = 8
		}
		pix = bytes.Clone(pix) // it is kept for the next reader
	}
	if comps == 0 || bpc != 1 && bpc != 2 && bpc != 4 && bpc != 8 && bpc != 16 {
		return nil, errImageLayout
	}
	if r.dry {
		return nil, nil
	}
	pix = cover.blank(pix, w, h, comps*bpc)
	out.Dict["/BitsPerComponent"] = bpc
	out.Data, out.Dict["/Filter"] = flateEncode(pix), pdfName("/FlateDecode")
	return out, nil
}

// imageCheck finds images that cannot be redacted, for ValidateRedactions.
type imageCheck struct {
	doc    *Document
	images *imageRedactor
	err    error // the first one's
}

// operator looks at an operator that draws an image, st for one that is an
// object and nil for one drawn inline.
func (c *imageCheck) operator(op contentOp, st *pdfStream, ctm [6]float64, regions []QuadPoint, resources pdfDict) {
	if c == nil || c.err != nil || classifyDoBbox(ctm, regions).kind != clipDo {
		return
	}
	if _, ok := invertMatrix(ctm); !ok {
		return // it has no area, and is not drawn after a redaction
	}
	cover, name := newSampleCover(ctm, regions), "drawn inline"
	var err error
	if st == nil {
		_, err = c.images.inline(c.doc, op, cover, resources)
	} else {
		name = doName(op)
		_, err = c.images.xobject(c.doc, st, cover, false)
	}
	if err != nil {
		c.err = imageNotRedacted(name, err)
	}
}

// fail records the first thing found that is not an image.
func (c *imageCheck) fail(err error) {
	if c.err == nil {
		c.err = err
	}
}

// anyCovered reports whether the regions cover a sample of an image of w by h.
func (r *imageRedactor) anyCovered(cover *sampleCover, w, h int) (bool, error) {
	if w <= 0 || h <= 0 {
		return false, errImageNoSize
	}
	if imageTooLarge(w, h) {
		return false, errImageTooLarge
	}
	for y := range h {
		if len(cover.row(w, h, y)) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// imageFile tells how the samples of an image are coded, with the names of
// the codecs written in full, and for the ones that are formats of their own
// gives the data without the filters around it, and the codec's parameters.
func imageFile(st *pdfStream) (codec string, file []byte, parms pdfDict, err error) {
	filters := filterChain(st.Dict)
	if len(filters) == 0 {
		return "", nil, nil, nil
	}
	last := len(filters) - 1
	switch filters[last] {
	case "/DCTDecode", "/DCT":
		codec = "/DCTDecode"
	case "/JBIG2Decode", "/JBIG2":
		codec = "/JBIG2Decode"
	case "/JPXDecode", "/JPX":
		codec = "/JPXDecode"
	case "/CCITTFaxDecode", "/CCF":
		return "/CCITTFaxDecode", nil, nil, nil
	default:
		return "", nil, nil, nil
	}
	if st.Decoded {
		return "", nil, nil, fmt.Errorf("its %s data is not there", codec[1:])
	}
	file, parms, err = unwrapImageFile(st.Dict, st.Data, filters)
	return codec, file, parms, err
}

// samplesPerPixel returns how many samples a pixel in the colour space has, 0
// when that cannot be told.
func samplesPerPixel(objects map[int]*pdfObject, space pdfValue, resources pdfDict) int {
	space = resolveRef(objects, space)
	if name, ok := space.(pdfName); ok {
		switch name {
		case "/DeviceGray", "/CalGray", "/G":
			return 1
		case "/DeviceRGB", "/CalRGB", "/RGB":
			return 3
		case "/DeviceCMYK", "/CMYK":
			return 4
		}
		named, _ := resolveRefToDict(objects, resources["/ColorSpace"])
		space = resolveRef(objects, named[string(name)])
	}
	arr, ok := space.(pdfArray)
	if !ok || len(arr) == 0 {
		return 0
	}
	family, _ := resolveRef(objects, arr[0]).(pdfName)
	switch family {
	case "/Indexed", "/I", "/Separation":
		return 1
	case "/Lab":
		return 3
	case "/ICCBased":
		if len(arr) > 1 {
			if profile, ok := resolveRef(objects, arr[1]).(*pdfStream); ok {
				// An ICC profile has 1, 3 or 4 components (ISO 32000-1
				// §8.6.5.5); any other /N gives no layout to go by.
				if n := toInt(resolveRef(objects, profile.Dict["/N"])); n == 1 || n == 3 || n == 4 {
					return n
				}
			}
		}
		return 0
	case "/DeviceN":
		if len(arr) > 1 {
			names, _ := resolveRefToArray(objects, arr[1])
			return len(names)
		}
		return 0
	}
	return samplesPerPixel(objects, family, nil) // [/DeviceRGB], [/CalRGB <<…>>]
}

// indexedSpace reports whether samples in the colour space are numbers of
// colours in a table.
func indexedSpace(objects map[int]*pdfObject, space pdfValue, resources pdfDict) bool {
	space = resolveRef(objects, space)
	if name, ok := space.(pdfName); ok {
		named, _ := resolveRefToDict(objects, resources["/ColorSpace"])
		space = resolveRef(objects, named[string(name)])
	}
	arr, _ := space.(pdfArray)
	if len(arr) == 0 {
		return false
	}
	family := operandName(resolveRef(objects, arr[0]))
	return family == "/Indexed" || family == "/I"
}

// joinSamples puts planes of samples together, a pixel after the other.
func joinSamples(planes [][]byte) []byte {
	if len(planes) == 1 {
		return planes[0]
	}
	n := len(planes)
	out := make([]byte, n*len(planes[0]))
	for c, p := range planes {
		for i, v := range p {
			out[i*n+c] = v
		}
	}
	return out
}

// samples returns the samples a reader of the file gets, a pixel after the
// other, and how many a pixel has.
func (pic *jpegPicture) samples() ([]byte, int) {
	n := len(pic.planes)
	out := make([]byte, 0, pic.w*pic.h*n)
	inks := n == 4 && adobeTransform(pic.head) != 0 // coded as RGB is, turned over
	for y := range pic.h {
		for x := range pic.w {
			if m, ok := pic.raw.(*image.YCbCr); ok {
				c := m.YCbCrAt(x, y)
				r, g, b := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
				out = append(out, r, g, b)
				continue
			}
			for _, p := range pic.planes {
				out = append(out, p.pix[y*p.stride+x])
			}
			if inks {
				p := out[len(out)-4:]
				r, g, b := color.YCbCrToRGB(p[0], p[1], p[2])
				p[0], p[1], p[2] = 255-r, 255-g, 255-b
			}
		}
	}
	return out, n
}

// jpegSteps has the quantization table of ISO/IEC 10918-1 K.1 for luminance,
// in zigzag order.
var jpegSteps = [64]byte{
	16, 11, 12, 14, 12, 10, 16, 14, 13, 14, 18, 17, 16, 19, 24, 40,
	26, 24, 22, 22, 24, 49, 35, 37, 29, 40, 58, 51, 61, 60, 57, 51,
	56, 55, 64, 72, 92, 78, 64, 68, 87, 69, 55, 56, 80, 109, 81, 87,
	95, 98, 103, 104, 103, 62, 77, 113, 121, 112, 100, 120, 92, 101, 103, 99,
}

// newJPEG makes a JPEG of grey or RGB samples, for an image that was coded
// with loss in a way that is not written here. Its steps are a tenth of the
// ones of the standard, which is what encoders call a quality of 95.
func newJPEG(pix []byte, w, h, comps int) *jpegPicture {
	// A JFIF header says that three components are luminance and colour.
	pic := &jpegPicture{w: w, h: h, head: []byte("\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")}
	if comps == 3 {
		pix = bytes.Clone(pix)
		for i := 0; i+2 < len(pix); i += 3 {
			pix[i], pix[i+1], pix[i+2] = color.RGBToYCbCr(pix[i], pix[i+1], pix[i+2])
		}
	}
	for i, p := range splitSamples(pix, comps) {
		plane := jpegPlane{id: byte(i + 1), h: 1, v: 1, pix: p, stride: w, w: w, rows: h}
		for j, s := range jpegSteps {
			plane.quant[j] = (s + 5) / 10
		}
		if i > 0 {
			plane.chroma, plane.blank = true, 128
		}
		pic.planes = append(pic.planes, plane)
	}
	return pic
}

// jpxColours returns how many components of a JPEG 2000 file are its colour,
// as its header says: grey, RGB or CMYK. 0 is for a file that does not say,
// and an error for one whose samples are no colours of those.
func jpxColours(file []byte) (int, error) {
	comps := 0
	for p := 0; p+8 <= len(file); {
		size := int(min(binary.BigEndian.Uint32(file[p:]), math.MaxInt32))
		kind := string(file[p+4 : p+8])
		if kind == "jp2c" || kind == "jp2h" {
			if kind == "jp2c" {
				break
			}
			p += 8 // its boxes
			continue
		}
		if size < 8 || size > len(file)-p {
			break
		}
		body := file[p+8 : p+size]
		p += size
		switch {
		case kind == "pclr":
			return 0, errImageLayout // numbers of colours in a table
		case kind != "colr" || comps != 0 || len(body) < 3:
		case body[0] == 1 && len(body) >= 7:
			switch binary.BigEndian.Uint32(body[3:]) {
			case 12:
				comps = 4
			case 16:
				comps = 3
			case 17:
				comps = 1
			default:
				return 0, errImageLayout // luminance and colour, Lab
			}
		case body[0] == 2 && len(body) >= 23: // a profile
			comps = map[string]int{"GRAY": 1, "RGB ": 3, "CMYK": 4}[string(body[19:23])]
		}
	}
	return comps, nil
}

// jpxLossless reports whether a JPEG 2000 file is coded with the transform
// that can be undone to the last bit.
func jpxLossless(file []byte) bool {
	data := jpxParseBoxes(file)
	for p := 2; p+4 <= len(data) && data[p] == 0xff && data[p+1] != 0x90; p += 2 + ru16(data, p+2) {
		if data[p+1] == 0x52 { // COD: the transform is its tenth byte
			return p+13 < len(data) && data[p+13] == 1
		}
	}
	return false
}

// sampleCover tells which samples of an image painted under ctm the regions
// cover.
type sampleCover struct {
	ctm   [6]float64
	boxes []QuadPoint // the regions, as far as they reach over the image
	tests int         // what finding the covered samples has taken
}

func newSampleCover(ctm [6]float64, regions []QuadPoint) *sampleCover {
	c := &sampleCover{ctm: ctm}
	around := classifyDoBbox(ctm, nil).bbox
	for _, q := range regions {
		x0, y0, x1, y1 := boundsOfQuad(q)
		b := intersectRects(around, Rectangle{LLX: x0, LLY: y0, URX: x1, URY: y1})
		if b.LLX < b.URX && b.LLY < b.URY {
			c.boxes = append(c.boxes, rectAsQuadPoint(b))
		}
	}
	return c
}

// sampleSpan is a run of samples of a row, from the first to before the
// second.
type sampleSpan [2]int

// keep cuts the span down to where slope*i + base is not below zero.
func (s *sampleSpan) keep(slope, base float64) {
	switch {
	case slope > 0:
		s[0] = max(s[0], int(math.Ceil(math.Min(-base/slope, float64(s[1])))))
	case slope < 0:
		s[1] = min(s[1], int(math.Floor(math.Max(base/-slope, float64(s[0]-1))))+1)
	case base < 0:
		s[1] = s[0]
	}
}

// row returns the covered samples of row y, in order, of an image of w by h.
func (c *sampleCover) row(w, h, y int) []sampleSpan {
	// A step along the row and one down the rows, and the corner the row
	// starts from: the first row is at the top of the unit square.
	ux, uy := c.ctm[0]/float64(w), c.ctm[1]/float64(w)
	vx, vy := -c.ctm[2]/float64(h), -c.ctm[3]/float64(h)
	ox, oy := c.ctm[4]+c.ctm[2]+float64(y)*vx, c.ctm[5]+c.ctm[3]+float64(y)*vy
	// The box of a sample from its corner, less its edges.
	x0, x1 := math.Min(0, ux)+math.Min(0, vx), math.Max(0, ux)+math.Max(0, vx)
	y0, y1 := math.Min(0, uy)+math.Min(0, vy), math.Max(0, uy)+math.Max(0, vy)
	ex, ey := (x1-x0)*sampleEdge, (y1-y0)*sampleEdge
	x0, x1, y0, y1 = ox+x0+ex, ox+x1-ex, oy+y0+ey, oy+y1-ey

	c.tests += len(c.boxes)
	if c.tests > maxSampleRedactWork {
		return nil // refused in the end (imageRedactor.spend)
	}
	var spans, reached []sampleSpan
	for _, q := range c.boxes {
		bx0, by0, bx1, by1 := boundsOfQuad(q)
		in, over := sampleSpan{0, w}, sampleSpan{0, w}
		in.keep(ux, x0-bx0)
		in.keep(-ux, bx1-x1)
		in.keep(uy, y0-by0)
		in.keep(-uy, by1-y1)
		if in[0] < in[1] {
			spans = append(spans, in)
		}
		over.keep(ux, x1-bx0)
		over.keep(-ux, bx1-x0)
		over.keep(uy, y1-by0)
		over.keep(-uy, by1-y0)
		if over[0] < over[1] {
			reached = append(reached, over)
		}
	}
	spans = joinSpans(spans)
	if len(reached) < 2 {
		return spans
	}
	// A sample no region covers by itself may lie under several together. One
	// that is turned or skewed does not fill its box: a cell is past it when
	// it lies all on one side of two of its edges.
	reaches := func(sx, sy float64) func([4]float64) bool { return nil }
	if uy != 0 && vy != 0 || ux != 0 && vx != 0 {
		const size = 1 - 2*sampleEdge
		reaches = func(sx, sy float64) func([4]float64) bool {
			sx, sy = sx+(ux+vx)*sampleEdge, sy+(uy+vy)*sampleEdge
			return func(cell [4]float64) bool {
				return !apart(cell, sx, sy, ux, uy, size*(ux*vy-uy*vx)) && !apart(cell, sx, sy, vx, vy, size*(vx*uy-vy*ux))
			}
		}
	}
	var more []sampleSpan
	next := 0
	for _, s := range sharedSpans(reached) {
		for i := s[0]; i < s[1]; i++ {
			for next < len(spans) && spans[next][1] <= i {
				next++
			}
			if next < len(spans) && spans[next][0] <= i {
				i = spans[next][1] - 1
				continue
			}
			if c.tests += len(c.boxes); c.tests > maxSampleRedactWork {
				return nil
			}
			dx, dy := float64(i)*ux, float64(i)*uy
			if shapeUnderRegions([4]float64{x0 + dx, y0 + dy, x1 + dx, y1 + dy}, c.boxes, reaches(ox+dx, oy+dy)) {
				more = append(more, sampleSpan{i, i + 1})
			}
		}
	}
	if more == nil {
		return spans
	}
	return joinSpans(append(spans, more...))
}

// apart reports whether a rectangle lies on one side of a strip: the one
// along (dx, dy) from the point x, y, whose other edge is across away.
func apart(r [4]float64, x, y, dx, dy, across float64) bool {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, p := range [4][2]float64{{r[0], r[1]}, {r[2], r[1]}, {r[0], r[3]}, {r[2], r[3]}} {
		d := dx*(p[1]-y) - dy*(p[0]-x)
		lo, hi = math.Min(lo, d), math.Max(hi, d)
	}
	return hi <= math.Min(0, across) || lo >= math.Max(0, across)
}

// joinSpans sorts spans and puts the ones that meet together.
func joinSpans(spans []sampleSpan) []sampleSpan {
	if len(spans) < 2 {
		return spans
	}
	slices.SortFunc(spans, func(a, b sampleSpan) int { return a[0] - b[0] })
	out := spans[:1]
	for _, s := range spans[1:] {
		if last := &out[len(out)-1]; s[0] <= last[1] {
			last[1] = max(last[1], s[1])
		} else {
			out = append(out, s)
		}
	}
	return out
}

// sharedSpans returns what lies in two or more of the spans.
func sharedSpans(spans []sampleSpan) []sampleSpan {
	slices.SortFunc(spans, func(a, b sampleSpan) int { return a[0] - b[0] })
	var out []sampleSpan
	end := spans[0][1] // of the spans so far
	for _, s := range spans[1:] {
		if s[0] < end {
			out = append(out, sampleSpan{s[0], min(s[1], end)})
		}
		end = max(end, s[1])
	}
	return joinSpans(out)
}

// blank sets the covered samples of an image to zero, whose rows have w times
// bits bits and end at a byte. What follows the last sample of a row, and the
// last row, goes as well: a reader of the file does not show it.
func (c *sampleCover) blank(pix []byte, w, h, bits int) []byte {
	rowBytes := (w*bits + 7) / 8
	pix = pix[:min(len(pix), rowBytes*h)]
	for y := range h {
		row := pix[min(y*rowBytes, len(pix)):min((y+1)*rowBytes, len(pix))]
		clearBits(row, w*bits, rowBytes*8)
		for _, s := range c.row(w, h, y) {
			clearBits(row, s[0]*bits, s[1]*bits)
		}
	}
	return pix
}

// clearBits sets the bits from the first to before the second to zero.
func clearBits(row []byte, from, to int) {
	to = min(to, len(row)*8)
	for ; from < to && from%8 != 0; from++ {
		row[from/8] &^= 0x80 >> (from % 8)
	}
	if from >= to {
		return
	}
	clear(row[from/8 : to/8])
	if rest := to % 8; rest != 0 {
		row[to/8] &= 0xff >> rest
	}
}

// pixels returns what gives the covered pixels of a row of an image of w by
// h, nil for a row without any.
func (c *sampleCover) pixels(w, h int) func(y int) []bool {
	return func(y int) []bool {
		spans := c.row(w, h, y)
		if len(spans) == 0 {
			return nil
		}
		row := make([]bool, w)
		for _, s := range spans {
			for x := s[0]; x < s[1]; x++ {
				row[x] = true
			}
		}
		return row
	}
}
