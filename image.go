// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"image"
	"io"
	"math"
	"os"
)

// ImageFormat describes the output format of an extracted image.
type ImageFormat int

const (
	ImageFormatPNG ImageFormat = iota
	ImageFormatJPEG
)

// ImageColorSpace describes the original color space of the image in the PDF.
type ImageColorSpace int

const (
	ColorSpaceDeviceRGB ImageColorSpace = iota
	ColorSpaceDeviceGray
	ColorSpaceDeviceCMYK
	ColorSpaceIndexed
	ColorSpaceICCBased
)

// Image holds an extracted image with its encoded data and metadata.
type Image struct {
	Data       []byte          // encoded image bytes (PNG or JPEG)
	Format     ImageFormat     // output format
	Width      int             // pixel width
	Height     int             // pixel height
	BPC        int             // bits per component (original)
	ColorSpace ImageColorSpace // original PDF color space
	X, Y       float64         // position on page (lower-left, in points)
	PageWidth  float64         // display width on page (in points)
	PageHeight float64         // display height on page (in points)
	Inline     bool            // true if from inline image (BI/ID/EI)

	// samplesOnly asks the decoders for the samples instead of PNG bytes:
	// set by the renderer, which would only decode the PNG again. The samples
	// are left in samples and Data stays empty.
	samplesOnly bool
	samples     image.Image
}

// ImageInfo holds metadata about an image found on a page without decoding pixel data.
// Call Extract() to perform the actual decoding and get the full Image.
type ImageInfo struct {
	Width      int             // pixel width
	Height     int             // pixel height
	BPC        int             // bits per component (original)
	ColorSpace ImageColorSpace // original PDF color space
	Format     ImageFormat     // output format (PNG or JPEG)
	X, Y       float64         // position on page (lower-left, in points)
	PageWidth  float64         // display width on page (in points)
	PageHeight float64         // display height on page (in points)
	Inline     bool            // true if from inline image (BI/ID/EI)
	Name       string          // XObject name (e.g. "/Im0"); empty for inline

	// private — for deferred extraction
	objects map[int]*pdfObject
	stream  *pdfStream
	formVal pdfValue
	dict    pdfDict // inline: normalized dict
	rawData []byte  // inline: raw image bytes
	ctm     [6]float64
	page    *Page // page this image belongs to (for Replace/Remove)
	inForm  bool  // drawn by a Form XObject, whose resources have its name
}

// Save writes the image data to a file.
func (img *Image) Save(path string) error {
	return os.WriteFile(path, img.Data, 0o644)
}

// WriteTo writes the image data to w.
func (img *Image) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write(img.Data)
	return int64(n), err
}

// ExtractImages returns images from all pages (one slice per page).
func (d *Document) ExtractImages() ([][]Image, error) {
	defer d.holdDecoded().release()
	pages := d.Pages()
	result := make([][]Image, len(pages))
	for i, p := range pages {
		images, err := p.ExtractImages()
		if err != nil {
			return nil, err
		}
		result[i] = images
	}
	return result, nil
}

// ExtractImages returns all images found on the page.
func (p *Page) ExtractImages() ([]Image, error) {
	defer p.holdDecoded().release()
	infos, err := p.ImageInfos()
	if err != nil {
		return nil, err
	}
	var images []Image
	for i := range infos {
		img, err := infos[i].Extract()
		if err != nil {
			continue // skip undecodable images, same as current behavior
		}
		images = append(images, *img)
	}
	return images, nil
}

// maxImagePixels caps an image, soft mask or stencil mask the library decodes:
// 2^28 pixels, as for a page canvas (maxRenderPixels). A bilevel image of
// 35,000 x 35,000 pixels Flate-compresses to a few kilobytes, and decoding it
// for drawing took 6 GB (pdf-go-yymo). A variable only so tests can lower it.
var maxImagePixels = 1 << 28

// imageTooLarge reports whether an image of w x h pixels is over
// maxImagePixels, each side checked first so the product cannot overflow.
func imageTooLarge(w, h int) bool {
	return w > maxImagePixels || h > maxImagePixels || int64(w)*int64(h) > int64(maxImagePixels)
}

// Extract decodes the image and returns the full Image with pixel data.
func (info *ImageInfo) Extract() (*Image, error) {
	defer info.page.holdDecoded().release()
	return info.extract(false)
}

// extractSamples decodes the image to samples: Image.samples holds them, unless
// the image is a JPEG passed through, whose bytes are in Data as Extract gives
// them.
func (info *ImageInfo) extractSamples() (*Image, error) {
	return info.extract(true)
}

func (info *ImageInfo) extract(samplesOnly bool) (*Image, error) {
	if imageTooLarge(info.Width, info.Height) {
		return nil, fmt.Errorf("image %dx%d is over the limit of %d pixels", info.Width, info.Height, maxImagePixels)
	}
	img := &Image{
		Width:       info.Width,
		Height:      info.Height,
		BPC:         info.BPC,
		ColorSpace:  info.ColorSpace,
		Format:      info.Format,
		X:           info.X,
		Y:           info.Y,
		PageWidth:   info.PageWidth,
		PageHeight:  info.PageHeight,
		Inline:      info.Inline,
		samplesOnly: samplesOnly,
	}

	if info.Inline {
		return extractInlineImageData(img, info.dict, info.rawData)
	}
	if samplesOnly || info.stream == nil {
		return extractXObjectImageData(img, info.objects, info.stream, info.formVal)
	}
	// One image placed many times was decoded and encoded for every placement:
	// in a call that reads content it is extracted once (call_work.go), and
	// each placement gets a copy with its own place on the page.
	type extracted struct {
		img *Image
		err error
	}
	got, ok := madeOnce(info.stream, "extracted", func() (extracted, int, int) {
		out, err := extractXObjectImageData(img, info.objects, info.stream, info.formVal)
		if err != nil {
			return extracted{err: err}, 0, 0
		}
		return extracted{img: out}, len(out.Data), max(len(out.Data), 4*out.Width*out.Height)
	})
	if !ok {
		return nil, errRepeatedWork
	}
	if got.err != nil {
		return nil, got.err
	}
	out := *got.img
	out.Data = append([]byte(nil), out.Data...)
	out.X, out.Y, out.PageWidth, out.PageHeight = info.X, info.Y, info.PageWidth, info.PageHeight
	return &out, nil
}

// extractXObjectImageData decodes an XObject image stream into the provided Image.
func extractXObjectImageData(img *Image, objects map[int]*pdfObject, stream *pdfStream, formVal pdfValue) (*Image, error) {
	chain := filterChain(stream.Dict)
	filter := ""
	if len(chain) > 0 {
		filter = chain[len(chain)-1]
	}
	// unwrapped returns the stream bytes with every filter before the final
	// image codec applied, so a compressed wrapper chain like
	// [/FlateDecode /DCTDecode] yields the raw JPEG bytes.
	unwrapped := func(kind string) ([]byte, error) {
		data := stream.Data
		if stream.Decoded {
			data = getRawStreamData(objects, formVal)
			if data == nil {
				return nil, fmt.Errorf("cannot read raw %s data", kind)
			}
		}
		for _, f := range chain[:len(chain)-1] {
			out, err := applyFilter(f, data)
			if err != nil {
				return nil, err
			}
			data = out
		}
		return data, nil
	}

	if filter == "/DCTDecode" || filter == "/DCT" {
		jpegData, err := unwrapped("JPEG")
		if err != nil {
			return nil, err
		}

		soft := softMaskOf(objects, stream.Dict["/SMask"])
		maskVal, hasMask := stream.Dict["/Mask"]

		// CMYK JPEGs decode wrong through Go's CMYK→RGB (Adobe files store
		// inverted ink), and a soft mask needs an RGBA PNG anyway: decode to RGB
		// (decodeJPEGToPixels handles the Adobe inversion) and re-encode as PNG.
		// An explicit /Mask stencil (MRC scans: high-res bilevel text mask over a
		// low-res JPEG foreground) is composited at the mask's resolution; an
		// /SMask of a different resolution is reconciled by fitSoftMask.
		// Plain RGB/Gray JPEGs with no mask pass through untouched.
		// A wide-gamut ICC profile over DCT also forces the decode path: the
		// JPEG bytes alone would be shown as sRGB by every consumer.
		iccProf := (*iccProfile)(nil)
		if img.ColorSpace == ColorSpaceICCBased {
			iccProf = iccImageProfile(objects, stream.Dict)
		}
		// A Separation, DeviceN or Lab JPEG is its components as stored,
		// converted here (pdf-go-mvs0): passed through, a Separation was
		// shown as the grey of its tint, white where the ink is full.
		special := convertedSpace(objects, stream.Dict["/ColorSpace"])
		// So is one whose /Decode is not the identity (pdf-go-oyn7), its
		// profile then applied by the space, when it has the JPEG's
		// components; otherwise its /Decode is left, as before.
		decoded := false
		if special == nil {
			special = decodedSpace(objects, stream.Dict)
			decoded = special != nil
		}
		if img.ColorSpace == ColorSpaceDeviceCMYK || soft != nil || hasMask || iccProf != nil || special != nil {
			var pixels []byte
			var w, h int
			if special != nil {
				samples, n, sw, sh, err := jpegSamples(jpegData)
				if err != nil {
					return nil, err
				}
				switch {
				case n == special.n:
					pixels, w, h = special.convert(samples, sw*sh, special.withDecode(objects, stream.Dict["/Decode"])), sw, sh
					iccProf = nil
				case !decoded:
					return nil, fmt.Errorf("JPEG of %d components in a colour space of %d", n, special.n)
				}
			}
			if pixels == nil {
				var err error
				if pixels, w, h, err = decodeJPEGToPixels(jpegData); err != nil {
					return nil, err
				}
			}
			img.Width, img.Height = w, h // the dictionary may state another size
			if iccProf != nil && iccProf.nComp == 3 {
				pixels = iccProf.convertPixels(pixels, img.Width*img.Height)
			}
			var alphaMask []byte
			if soft != nil {
				pixels, alphaMask, img.Width, img.Height = soft.fitSoft(pixels, 3, img.Width, img.Height)
			}
			if hasMask {
				if stencil := stencilMaskOf(objects, maskVal); stencil != nil {
					pixels, alphaMask, img.Width, img.Height = stencil.fitStencil(pixels, 3, img.Width, img.Height)
				}
			}
			if err := img.setSamples(pixels, img.Width, img.Height, 8, 3, alphaMask); err != nil {
				return nil, err
			}
			img.Format = ImageFormatPNG
			return img, nil
		}

		img.Data = jpegData
		img.Format = ImageFormatJPEG
		return img, nil
	}

	if filter == "/JPXDecode" || filter == "/JPX" {
		jpxData, err := unwrapped("JPEG2000")
		if err != nil {
			return nil, err
		}
		pixels, comps, w, h, err := jpxDecodeStream(stream, jpxData)
		if err != nil {
			return nil, err
		}
		if w > 0 {
			img.Width = w
		}
		if h > 0 {
			img.Height = h
		}
		if special := convertedSpace(objects, stream.Dict["/ColorSpace"]); special != nil && comps == special.n {
			pixels = special.convert(pixels, img.Width*img.Height, special.withDecode(objects, stream.Dict["/Decode"]))
			comps = 3
		}
		var alphaMask []byte
		if soft := softMaskOf(objects, stream.Dict["/SMask"]); soft != nil {
			pixels, alphaMask, img.Width, img.Height = soft.fitSoft(pixels, comps, img.Width, img.Height)
		}
		// MRC scans put a high-res bilevel /Mask stencil over a low-res colour
		// foreground. Composite at the mask's resolution so text stays sharp.
		if maskVal, ok := stream.Dict["/Mask"]; ok {
			if stencil := stencilMaskOf(objects, maskVal); stencil != nil {
				pixels, alphaMask, img.Width, img.Height = stencil.fitStencil(pixels, comps, img.Width, img.Height)
			}
		}
		if err := img.setSamples(pixels, img.Width, img.Height, 8, comps, alphaMask); err != nil {
			return nil, err
		}
		img.Format = ImageFormatPNG
		img.BPC = 8
		switch comps {
		case 1:
			img.ColorSpace = ColorSpaceDeviceGray
		case 4:
			img.ColorSpace = ColorSpaceDeviceCMYK
		default:
			img.ColorSpace = ColorSpaceDeviceRGB
		}
		return img, nil
	}

	var rawPixels []byte
	// special is a Separation, DeviceN or Lab space, whose samples are
	// converted to RGB below. A JBIG2 image's black is a sample of 0 there,
	// as MuPDF and poppler take it: in a Separation, no ink.
	special := convertedSpace(objects, stream.Dict["/ColorSpace"])
	switch {
	case filter == "/JBIG2Decode" || filter == "/JBIG2":
		// JBIG2 gives 1-bit samples, 0 for black as jbig2Decode packs them,
		// which go on as any others: through /Decode, a palette, /Mask and
		// /SMask. They were drawn as grey here and the image returned, so an
		// Indexed palette and a /Mask were not looked at, and a JBIG2 image
		// whose shape a stencil /Mask gives was drawn as a solid bar
		// (pdf-go-9ted). One component but a palette is drawn as grey, as
		// before.
		decoded, err := jbig2DecodeImage(objects, stream, img.Width, img.Height)
		if err != nil {
			return nil, err
		}
		rawPixels = decoded
		img.BPC = 1
		if img.ColorSpace != ColorSpaceIndexed {
			img.ColorSpace = ColorSpaceDeviceGray
		}
	case stream.Decoded:
		rawPixels = stream.Data
	default:
		var err error
		rawPixels, err = decodeStreamOnce(stream)
		if err != nil {
			return nil, err
		}
	}

	bpc := img.BPC
	components := colorSpaceComponents(objects, stream.Dict, img.ColorSpace)
	if bpc == 0 {
		bpc = 8
	}
	if special != nil {
		components = special.n
	}

	// Masking via /Mask (ISO 32000-1 §8.9.6). Two forms:
	//   • an array of [min1 max1 …] sample ranges → colour-key masking
	//     (computed here, before palette expansion, on the raw samples), or
	//   • a reference to a 1-bit /ImageMask stencil stream → stencil masking
	//     (applied after the image is expanded to 8-bpc samples).
	var keyAlpha []byte
	hasStencilMask := false
	switch resolveRef(objects, stream.Dict["/Mask"]).(type) {
	case pdfArray:
		keyAlpha = colourKeyAlpha(rawPixels, img.Width, img.Height, bpc, components, resolveRef(objects, stream.Dict["/Mask"]).(pdfArray))
	case *pdfStream:
		hasStencilMask = true
	}

	// /Decode (ISO 32000-1 §8.9.5.2): a fully inverted ramp ([1 0] per
	// component — e.g. CCITT /BlackIs1 scans pairing the two flags) flips
	// every sample; bitwise NOT handles any packed bpc. Indexed is skipped
	// (there /Decode remaps palette indices); partial ramps are out of scope.
	if img.ColorSpace != ColorSpaceIndexed && special == nil && decodeFullyInverted(stream.Dict["/Decode"], components) {
		rawPixels = invertSamples(rawPixels)
	}

	// A Separation, DeviceN or Lab image goes through its tint transform
	// and alternate, /Decode and all, to RGB (pdf-go-mvs0): it was read as
	// RGB samples, a Separation of one component as three.
	if special != nil {
		samples := samplesTo8(rawPixels, img.Width, img.Height, bpc, special.n)
		if samples == nil {
			return nil, fmt.Errorf("image of %d bits per component", bpc)
		}
		rawPixels = special.convert(samples, img.Width*img.Height, special.withDecode(objects, stream.Dict["/Decode"]))
		components, bpc = 3, 8
	}

	if img.ColorSpace == ColorSpaceIndexed {
		palette, baseComponents := resolveIndexedPalette(objects, stream.Dict)
		// Indices below 8 bpc are bit-packed with byte-aligned rows — unpack
		// to one index per byte before the palette lookup; the expanded
		// output is always 8-bit base-space samples.
		indices := unpackIndices(rawPixels, img.Width, img.Height, bpc)
		if indices == nil {
			return nil, fmt.Errorf("indexed image: unsupported bpc %d", bpc)
		}
		rawPixels = expandIndexed(indices, palette, baseComponents)
		components = baseComponents
		bpc = 8
	}

	var alphaMask []byte
	// A mask's alpha is shared by the images under it: ownAlpha before a change.
	soft := softMaskOf(objects, stream.Dict["/SMask"])
	if soft != nil {
		if bpc == 8 {
			rawPixels, alphaMask, img.Width, img.Height = soft.fitSoft(rawPixels, components, img.Width, img.Height)
		} else {
			alphaMask = resampleAlpha(soft.alpha, soft.w, soft.h, img.Width, img.Height)
		}
	}
	if keyAlpha != nil {
		if alphaMask == nil {
			alphaMask = keyAlpha
		} else {
			alphaMask = soft.ownAlpha(alphaMask)
			for i := range alphaMask {
				if i < len(keyAlpha) && keyAlpha[i] == 0 {
					alphaMask[i] = 0
				}
			}
		}
	}
	// Stencil /Mask (a 1-bit /ImageMask stream): its "on" samples mark pixels
	// to suppress, so the table-cell artwork shows only through the mask and
	// underlying page content (text) is not covered (38329.pdf). decodeStencilMask
	// returns 255 where the image paints and 0 where it is masked out.
	if hasStencilMask {
		if stencil := stencilMaskOf(objects, stream.Dict["/Mask"]); stencil != nil {
			ms := resampleAlpha(stencil.alpha, stencil.w, stencil.h, img.Width, img.Height)
			if alphaMask == nil {
				alphaMask = ms
			} else {
				alphaMask = soft.ownAlpha(alphaMask)
				for i := range alphaMask {
					if i < len(ms) && ms[i] == 0 {
						alphaMask[i] = 0
					}
				}
			}
		}
	}

	// ICCBased samples run through the profile to sRGB when the profile is
	// parseable and not already sRGB-like (epic pdf-go-16u) — wide-gamut
	// sources (AdobeRGB) otherwise render oversaturated. bpc<8 ICC images
	// (rare) keep the pass-through.
	if img.ColorSpace == ColorSpaceICCBased && bpc == 8 {
		if prof := iccImageProfile(objects, stream.Dict); prof != nil && prof.nComp == components {
			rawPixels = prof.convertPixels(rawPixels, img.Width*img.Height)
			components = 3
		}
	}

	if err := img.setSamples(rawPixels, img.Width, img.Height, bpc, components, alphaMask); err != nil {
		return nil, err
	}
	img.Format = ImageFormatPNG
	return img, nil
}

// extractInlineImageData decodes an inline image into the provided Image.
func extractInlineImageData(img *Image, dict pdfDict, rawData []byte) (*Image, error) {
	filter := primaryFilter(dict)
	data := rawData

	if inlineIsJPEG(dict) {
		file, _, err := unwrapImageFile(&pdfStream{Dict: dict, Data: rawData}, filterChain(dict))
		if err != nil {
			return nil, err
		}
		img.Data = file
		img.Format = ImageFormatJPEG
		return img, nil
	}

	if filter != "" {
		// Decode through the shared stream pipeline so a filter chain AND any
		// /DecodeParms predictor are applied — not just the raw inflate.
		// applyFilter alone skipped the PNG predictor, so a FlateDecode inline
		// image with /DecodeParms <</Predictor 15 /Colors 3 …>> (33697-1.pdf's
		// dashed-leader tiles) decoded to garbage and rendered as a solid line.
		var err error
		data, err = decodeStream(dict, rawData)
		if err != nil {
			return nil, err
		}
	}

	components := componentsByCS(img.ColorSpace)
	bpc := img.BPC
	if bpc == 0 {
		bpc = 8
	}

	if img.ColorSpace != ColorSpaceIndexed && decodeFullyInverted(dict["/Decode"], components) {
		data = invertSamples(data)
	}

	if err := img.setSamples(data, img.Width, img.Height, bpc, components, nil); err != nil {
		return nil, err
	}
	img.Format = ImageFormatPNG
	return img, nil
}

// inlineIsJPEG reports whether an inline image is a JPEG file: its last
// filter is DCTDecode, after none or others that pack the file, as ASCII
// (/AHx, /A85) or Flate does. Only the first filter was looked at, and such
// an image was read as samples and not drawn (pdf-go-n4wo).
func inlineIsJPEG(dict pdfDict) bool {
	chain := filterChain(dict)
	if len(chain) == 0 {
		return false
	}
	last := chain[len(chain)-1]
	return last == "/DCTDecode" || last == "/DCT"
}

// decodeFullyInverted reports whether a /Decode array inverts every component
// over the full sample range ([1 0] per component). Only this common form is
// honored; partial ramps would need per-sample interpolation.
func decodeFullyInverted(v pdfValue, components int) bool {
	arr, ok := v.(pdfArray)
	if !ok || len(arr) < 2*components {
		return false
	}
	for i := 0; i < components; i++ {
		if operandFloat(arr[2*i]) != 1 || operandFloat(arr[2*i+1]) != 0 {
			return false
		}
	}
	return true
}

// invertSamples returns a bitwise-NOT copy: for packed samples of any bpc this
// maps every sample v to maxV−v (row padding bits are never read back).
func invertSamples(data []byte) []byte {
	out := make([]byte, len(data))
	for i, b := range data {
		out[i] = ^b
	}
	return out
}

// decodeStencilMask decodes an explicit /Mask stencil (an /ImageMask stream,
// possibly JBIG2-coded) into a per-pixel alpha map (255 = paint, 0 = masked
// out), honoring /Decode. Returns the mask's own pixel dimensions. ISO 32000-1
// §8.9.6.3: a sample value of 1 masks the point out (default /Decode [0 1]).
func decodeStencilMask(objects map[int]*pdfObject, maskVal pdfValue) (alpha []byte, w, h int, ok bool) {
	stream, isStream := resolveRef(objects, maskVal).(*pdfStream)
	if !isStream {
		return nil, 0, 0, false
	}
	if b, _ := stream.Dict["/ImageMask"].(bool); !b {
		return nil, 0, 0, false
	}
	w = int(operandFloat(resolveRef(objects, stream.Dict["/Width"])))
	h = int(operandFloat(resolveRef(objects, stream.Dict["/Height"])))
	if w <= 0 || h <= 0 || imageTooLarge(w, h) {
		return nil, 0, 0, false
	}

	var bits []byte
	switch primaryFilter(stream.Dict) {
	case "/JBIG2Decode", "/JBIG2":
		var err error
		bits, err = jbig2DecodeImage(objects, stream, w, h)
		if err != nil {
			return nil, 0, 0, false
		}
	default:
		if stream.Decoded {
			bits = stream.Data
		} else {
			var err error
			bits, err = decodeStreamOnce(stream)
			if err != nil {
				return nil, 0, 0, false
			}
		}
	}

	// Default /Decode [0 1]: sample 0 = paint. JBIG2 packs foreground as 0, so
	// text paints. /Decode [1 0] inverts which sample value paints.
	paintWhenZero := true
	if dec, okk := stream.Dict["/Decode"].(pdfArray); okk && len(dec) >= 2 {
		if operandFloat(dec[0]) == 1 {
			paintWhenZero = false
		}
	}

	rowBytes := (w + 7) / 8
	alpha = make([]byte, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			bi := y*rowBytes + x/8
			var sample int
			if bi < len(bits) {
				sample = int(bits[bi]>>(7-uint(x%8))) & 1
			}
			paint := (sample == 0) == paintWhenZero
			if paint {
				alpha[y*w+x] = 255
			}
		}
	}
	return alpha, w, h, true
}

// applyStencilMask composites a colour image (rgb, comps channels, iw×iw) with a
// stencil alpha map (mw×mh) at the mask's resolution, nearest-neighbour sampling
// the colour. MRC scans pair a low-res colour foreground with a high-res mask;
// emitting at mask resolution keeps text edges sharp.
//
// Samples that fall short of iw x ih stay 0, as they do without a mask.
func applyStencilMask(rgb []byte, comps, iw, ih int, alpha []byte, mw, mh int) (outRGB, outAlpha []byte, ow, oh int) {
	if iw == mw && ih == mh {
		return rgb, alpha, iw, ih
	}
	ow, oh = mw, mh
	outRGB = make([]byte, ow*oh*comps)
	for y := 0; y < oh; y++ {
		sy := y * ih / oh
		for x := 0; x < ow; x++ {
			sx := x * iw / ow
			if from := (sy*iw + sx) * comps; from+comps <= len(rgb) {
				copy(outRGB[(y*ow+x)*comps:], rgb[from:from+comps])
			}
		}
	}
	return outRGB, alpha, ow, oh
}

// filterChain returns every filter name in order (a single name or an array).
func filterChain(d pdfDict) []string {
	filterVal, ok := d["/Filter"]
	if !ok {
		return nil
	}
	switch v := filterVal.(type) {
	case pdfName:
		return []string{string(v)}
	case pdfArray:
		var chain []string
		for _, el := range v {
			if n, ok := el.(pdfName); ok {
				chain = append(chain, string(n))
			}
		}
		return chain
	}
	return nil
}

// primaryFilter returns the first filter name, or "" if none.
func primaryFilter(d pdfDict) string {
	filterVal, ok := d["/Filter"]
	if !ok {
		return ""
	}
	if n, ok := filterVal.(pdfName); ok {
		return string(n)
	}
	if arr, ok := filterVal.(pdfArray); ok && len(arr) > 0 {
		if n, ok := arr[0].(pdfName); ok {
			return string(n)
		}
	}
	return ""
}

// resolveColorSpace determines the ImageColorSpace from a stream dict.
func resolveColorSpace(objects map[int]*pdfObject, d pdfDict) ImageColorSpace {
	csVal, ok := d["/ColorSpace"]
	if !ok {
		return ColorSpaceDeviceRGB
	}
	csVal = resolveRef(objects, csVal)

	switch v := csVal.(type) {
	case pdfName:
		return colorSpaceFromName(string(v))
	case pdfArray:
		if len(v) > 0 {
			if n, ok := v[0].(pdfName); ok {
				name := string(n)
				if name == "/ICCBased" {
					return ColorSpaceICCBased
				}
				if name == "/Indexed" {
					return ColorSpaceIndexed
				}
				return colorSpaceFromName(name)
			}
		}
	}
	return ColorSpaceDeviceRGB
}

func colorSpaceFromName(name string) ImageColorSpace {
	switch name {
	case "/DeviceRGB":
		return ColorSpaceDeviceRGB
	case "/DeviceGray", "/CalGray":
		// CalGray has one component (pdf-go-mvs0: read as RGB, its 1-bit
		// scans were noise). It is drawn as DeviceGray, its Gamma aside
		// (pdf-go-x2ew).
		return ColorSpaceDeviceGray
	case "/DeviceCMYK":
		return ColorSpaceDeviceCMYK
	default:
		return ColorSpaceDeviceRGB
	}
}

// getRawStreamData re-reads raw (un-decoded) stream bytes for an object.
func getRawStreamData(objects map[int]*pdfObject, val pdfValue) []byte {
	ref, ok := val.(pdfRef)
	if !ok {
		return nil
	}
	obj, ok := objects[ref.Num]
	if !ok {
		return nil
	}
	stream, ok := obj.Value.(*pdfStream)
	if !ok {
		return nil
	}
	if !stream.Decoded {
		return stream.Data
	}
	return nil
}

// colorSpaceComponents returns the number of color components for the image's color space.
func colorSpaceComponents(objects map[int]*pdfObject, d pdfDict, cs ImageColorSpace) int {
	switch cs {
	case ColorSpaceDeviceGray:
		return 1
	case ColorSpaceDeviceRGB:
		return 3
	case ColorSpaceDeviceCMYK:
		return 4
	case ColorSpaceICCBased:
		return iccBasedComponents(objects, d)
	case ColorSpaceIndexed:
		return 1
	default:
		return 3
	}
}

// iccBasedComponents reads /N from the ICCBased color space stream.
func iccBasedComponents(objects map[int]*pdfObject, d pdfDict) int {
	csVal, ok := d["/ColorSpace"]
	if !ok {
		return 3
	}
	csVal = resolveRef(objects, csVal)
	arr, ok := csVal.(pdfArray)
	if !ok || len(arr) < 2 {
		return 3
	}
	iccStream := resolveRef(objects, arr[1])
	if s, ok := iccStream.(*pdfStream); ok {
		n := dictGetInt(s.Dict, "/N")
		if n > 0 {
			return n
		}
	}
	return 3
}

// decodeSoftMaskData decodes an /SMask image XObject into 8-bit alpha samples
// at the mask's own resolution. Beyond plain Flate-coded 8-bpc masks it
// handles JBIG2-coded bilevel masks (common in MRC scans, where the text mask
// arrives as a high-res JBIG2 /SMask), JPEG and JPEG 2000 masks
// (softMaskFromFile), sub-8-bpc sample expansion with byte-aligned rows, and
// /Decode [1 0] inversion.
func decodeSoftMaskData(objects map[int]*pdfObject, smaskVal pdfValue) (alpha []byte, w, h int, ok bool) {
	stream, isStream := resolveRef(objects, smaskVal).(*pdfStream)
	if !isStream {
		return nil, 0, 0, false
	}
	if alpha, w, h, isFile := softMaskFromFile(stream); isFile {
		return alpha, w, h, alpha != nil
	}
	w = int(operandFloat(resolveRef(objects, stream.Dict["/Width"])))
	h = int(operandFloat(resolveRef(objects, stream.Dict["/Height"])))
	if w <= 0 || h <= 0 || imageTooLarge(w, h) {
		return nil, 0, 0, false
	}
	bpc := dictGetInt(stream.Dict, "/BitsPerComponent")
	if bpc == 0 {
		bpc = 8
	}

	var data []byte
	switch primaryFilter(stream.Dict) {
	case "/JBIG2Decode", "/JBIG2":
		dec, err := jbig2DecodeImage(objects, stream, w, h)
		if err != nil {
			return nil, 0, 0, false
		}
		data, bpc = dec, 1
	default:
		if stream.Decoded {
			data = stream.Data
		} else {
			var err error
			data, err = decodeStreamOnce(stream)
			if err != nil {
				return nil, 0, 0, false
			}
		}
	}

	alpha = expandGraySamples(data, w, h, bpc)
	if alpha == nil {
		return nil, 0, 0, false
	}
	return invertForDecode(stream.Dict, alpha), w, h, true
}

// invertForDecode inverts the alpha ramp, in place, for /Decode [1 0].
func invertForDecode(d pdfDict, alpha []byte) []byte {
	if dec, ok := d["/Decode"].(pdfArray); ok && len(dec) >= 2 && operandFloat(dec[0]) > operandFloat(dec[1]) {
		for i := range alpha {
			alpha[i] = 255 - alpha[i]
		}
	}
	return alpha
}

// softMaskFromFile decodes a soft mask whose last filter is /DCTDecode or
// /JPXDecode, as the images are decoded (pdf-go-uwfp: such a mask was
// refused, and the image drawn opaque): the filters before it undone, the
// size the file's own, the first component of each pixel taken (a mask is
// DeviceGray), /Decode [1 0] applied to a JPEG (ISO 32000-1 §8.9.5: it is
// ignored for /JPXDecode). isFile is false for any other mask; alpha is nil
// when the file cannot be decoded.
func softMaskFromFile(stream *pdfStream) (alpha []byte, w, h int, isFile bool) {
	chain := filterChain(stream.Dict)
	if len(chain) == 0 {
		return nil, 0, 0, false
	}
	var jpx bool
	switch chain[len(chain)-1] {
	case "/DCTDecode", "/DCT":
	case "/JPXDecode", "/JPX":
		jpx = true
	default:
		return nil, 0, 0, false
	}
	if stream.Decoded {
		return nil, 0, 0, true // the file's bytes are gone
	}
	file, _, err := unwrapImageFile(stream, chain)
	if err != nil {
		return nil, 0, 0, true
	}
	var pixels []byte
	comps := 3
	if jpx {
		pixels, comps, w, h, err = jpxDecodeStream(stream, file)
	} else {
		pixels, w, h, err = decodeJPEGToPixels(file)
	}
	if err != nil || comps < 1 || w <= 0 || h <= 0 || imageTooLarge(w, h) || len(pixels) < w*h*comps {
		return nil, 0, 0, true
	}
	alpha = make([]byte, w*h)
	for i := range alpha {
		alpha[i] = pixels[i*comps]
	}
	if !jpx {
		invertForDecode(stream.Dict, alpha)
	}
	return alpha, w, h, true
}

// expandGraySamples expands packed grayscale samples (1/2/4/8 bpc, rows padded
// to byte boundaries) into one byte per pixel scaled to 0–255. The result is
// always a buffer of its own: data is often a stream's decoded bytes, and a
// caller inverting the samples for /Decode [1 0] used to invert the document's
// mask with them (pdf-go-2a12).
func expandGraySamples(data []byte, w, h, bpc int) []byte {
	if bpc == 8 {
		if len(data) < w*h {
			return nil
		}
		return append([]byte(nil), data[:w*h]...)
	}
	if bpc != 1 && bpc != 2 && bpc != 4 {
		return nil
	}
	out := make([]byte, w*h)
	rowBytes := (w*bpc + 7) / 8
	maxV := (1 << uint(bpc)) - 1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			bitPos := x * bpc
			bi := y*rowBytes + bitPos/8
			if bi >= len(data) {
				return out
			}
			shift := uint(8 - bpc - bitPos%8)
			v := int(data[bi]>>shift) & maxV
			out[y*w+x] = byte(v * 255 / maxV)
		}
	}
	return out
}

// colourKeyAlpha builds a per-pixel alpha map for colour-key masking
// (ISO 32000-1 §8.9.6.4, /Mask as an array): a pixel whose original component
// samples all lie within [min_i, max_i] is masked out (alpha 0). Samples are
// the raw pre-conversion values — palette indices for Indexed images — packed
// at bpc bits per component with byte-aligned rows.
func colourKeyAlpha(samples []byte, w, h, bpc, comps int, ranges pdfArray) []byte {
	if len(ranges) < 2*comps || comps <= 0 {
		return nil
	}
	mins := make([]int, comps)
	maxs := make([]int, comps)
	for c := 0; c < comps; c++ {
		mins[c] = int(operandFloat(ranges[2*c]))
		maxs[c] = int(operandFloat(ranges[2*c+1]))
	}
	rowBits := w * comps * bpc
	rowBytes := (rowBits + 7) / 8
	maxV := (1 << uint(bpc)) - 1
	alpha := make([]byte, w*h)
	for i := range alpha {
		alpha[i] = 255
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			masked := true
			for c := 0; c < comps; c++ {
				bitPos := (x*comps + c) * bpc
				bi := y*rowBytes + bitPos/8
				if bi >= len(samples) {
					return alpha
				}
				var v int
				if bpc == 8 {
					v = int(samples[bi])
				} else if bpc == 16 {
					if bi+1 >= len(samples) {
						return alpha
					}
					v = int(samples[bi])<<8 | int(samples[bi+1])
				} else {
					shift := uint(8 - bpc - bitPos%8)
					v = int(samples[bi]>>shift) & maxV
				}
				if v < mins[c] || v > maxs[c] {
					masked = false
					break
				}
			}
			if masked {
				alpha[y*w+x] = 0
			}
		}
	}
	return alpha
}

// resampleAlpha nearest-neighbour resamples an alpha map to the given size.
func resampleAlpha(alpha []byte, mw, mh, tw, th int) []byte {
	if mw == tw && mh == th {
		return alpha
	}
	out := make([]byte, tw*th)
	for y := 0; y < th; y++ {
		sy := y * mh / th
		for x := 0; x < tw; x++ {
			out[y*tw+x] = alpha[sy*mw+x*mw/tw]
		}
	}
	return out
}

// fitSoftMask reconciles a colour image with an /SMask of a different
// resolution. A higher-resolution mask (MRC scans: bilevel text alpha over a
// low-res colour wash) upscales the colour to the mask's grid so text stays
// sharp; a lower-resolution mask is resampled up to the image's grid.
func fitSoftMask(pixels []byte, comps, iw, ih int, alpha []byte, mw, mh int) (outPix, outAlpha []byte, ow, oh int) {
	if mw == iw && mh == ih {
		return pixels, alpha, iw, ih
	}
	if mw >= iw && mh >= ih {
		return applyStencilMask(pixels, comps, iw, ih, alpha, mw, mh)
	}
	return pixels, resampleAlpha(alpha, mw, mh, iw, ih), iw, ih
}

// maskAlpha is a soft mask or a stencil mask decoded to one alpha byte per
// pixel. The alpha is shared by every image under the mask and must not be
// changed.
type maskAlpha struct {
	alpha []byte
	w, h  int
	from  *pdfStream
}

// softMaskOf decodes the /SMask of an image, nil when there is none or it
// cannot be read, and stencilMaskOf its /Mask stencil. A mask is decoded once
// in a call that reads content, however many images lie under it
// (call_work.go): it was decoded and expanded again for every one of them.
func softMaskOf(objects map[int]*pdfObject, v pdfValue) *maskAlpha {
	return maskOf(objects, v, "softmask", decodeSoftMaskData)
}

func stencilMaskOf(objects map[int]*pdfObject, v pdfValue) *maskAlpha {
	return maskOf(objects, v, "stencil", decodeStencilMask)
}

func maskOf(objects map[int]*pdfObject, v pdfValue, kind string,
	decode func(map[int]*pdfObject, pdfValue) ([]byte, int, int, bool)) *maskAlpha {
	stream, ok := resolveRef(objects, v).(*pdfStream)
	if !ok {
		return nil
	}
	m, _ := madeOnce(stream, kind, func() (*maskAlpha, int, int) {
		alpha, w, h, ok := decode(objects, stream)
		if !ok {
			return nil, 0, 0
		}
		return &maskAlpha{alpha: alpha, w: w, h: h, from: stream}, len(alpha), len(alpha)
	})
	return m
}

// fitSoft is fitSoftMask, and fitStencil applyStencilMask, for a mask that
// several images may share. Bringing an image to the grid of a larger mask
// makes mask-sized samples for every image, whatever the size of the image:
// 32 one-pixel images under one 60 MiB mask took ExtractImages 36 s. The first
// image of a call is brought to the mask's grid as before; later ones are
// charged to the call's allowance for repeated work, and once that is spent
// the mask is taken at the image's size instead.
func (m *maskAlpha) fitSoft(pixels []byte, comps, iw, ih int) (outPix, outAlpha []byte, ow, oh int) {
	if m.w >= iw && m.h >= ih && !m.mayGrow(iw, ih) {
		return pixels, resampleAlpha(m.alpha, m.w, m.h, iw, ih), iw, ih
	}
	return fitSoftMask(pixels, comps, iw, ih, m.alpha, m.w, m.h)
}

func (m *maskAlpha) fitStencil(pixels []byte, comps, iw, ih int) (outPix, outAlpha []byte, ow, oh int) {
	if !m.mayGrow(iw, ih) {
		return pixels, resampleAlpha(m.alpha, m.w, m.h, iw, ih), iw, ih
	}
	return applyStencilMask(pixels, comps, iw, ih, m.alpha, m.w, m.h)
}

// mayGrow reports whether an image of iw x ih may be brought to the mask's
// grid: always when that makes no more samples than the image has.
func (m *maskAlpha) mayGrow(iw, ih int) bool {
	if int64(m.w)*int64(m.h) <= int64(iw)*int64(ih) {
		return true
	}
	return mayRepeat(m.from, "grow", 4*m.w*m.h) // as samples to draw
}

// ownAlpha returns alpha as a slice the caller may change: a copy when it is
// the mask's own.
func (m *maskAlpha) ownAlpha(alpha []byte) []byte {
	if m != nil && len(alpha) > 0 && len(m.alpha) > 0 && &alpha[0] == &m.alpha[0] {
		return append([]byte(nil), alpha...)
	}
	return alpha
}

// resolveIndexedPalette extracts the palette bytes and base component count
// from an Indexed color space array: [/Indexed base hival lookup].
func resolveIndexedPalette(objects map[int]*pdfObject, d pdfDict) ([]byte, int) {
	csVal, ok := d["/ColorSpace"]
	if !ok {
		return nil, 3
	}
	csVal = resolveRef(objects, csVal)
	arr, ok := csVal.(pdfArray)
	if !ok || len(arr) < 4 {
		return nil, 3
	}

	// Base color space (arr[1]). A Separation, DeviceN or Lab base has its
	// table converted to RGB (pdf-go-mvs0: read as RGB entries), and a
	// CalGray one, as an array, has one component.
	baseComponents := 3
	special := convertedSpace(objects, arr[1])
	switch v := resolveRef(objects, arr[1]).(type) {
	case pdfName:
		baseComponents = componentsByCS(colorSpaceFromName(string(v)))
	case pdfArray:
		switch {
		case special != nil:
			baseComponents = special.n
		case len(v) > 1 && operandName(v[0]) == "/ICCBased":
			if s, ok := resolveRef(objects, v[1]).(*pdfStream); ok {
				baseComponents = dictGetInt(s.Dict, "/N")
				if baseComponents == 0 {
					baseComponents = 3
				}
			}
		case len(v) > 0:
			baseComponents = componentsByCS(colorSpaceFromName(operandName(v[0])))
		}
	}

	// Lookup table (arr[3]) — string or stream.
	var palette []byte
	switch v := resolveRef(objects, arr[3]).(type) {
	case string:
		palette = []byte(v)
	case *pdfStream:
		if v.Decoded {
			palette = v.Data
		} else {
			decoded, err := decodeStreamOnce(v)
			if err == nil {
				palette = decoded
			}
		}
	}
	if special != nil {
		return special.convert(palette, len(palette)/special.n, special.decode), 3
	}

	return palette, baseComponents
}

func componentsByCS(cs ImageColorSpace) int {
	switch cs {
	case ColorSpaceDeviceGray:
		return 1
	case ColorSpaceDeviceCMYK:
		return 4
	default:
		return 3
	}
}

// resolveColorSpaceInline resolves color space from an inline image dict.
func resolveColorSpaceInline(dict pdfDict) ImageColorSpace {
	csVal, ok := dict["/ColorSpace"]
	if !ok {
		return ColorSpaceDeviceGray
	}
	if n, ok := csVal.(pdfName); ok {
		return colorSpaceFromName(string(n))
	}
	return ColorSpaceDeviceRGB
}

// imgFormGuard protects the image walkers against malformed self- or
// mutually-referencing Form XObjects (the text extractor carries the same
// guard) — unbounded recursion overflows the goroutine stack, which is
// unrecoverable in Go.
type imgFormGuard struct {
	depth  int
	active map[int]bool
	work   *formWorkBudget
}

const maxImgFormDepth = 32

// collectImageInfos walks content stream ops, tracking CTM, and collects image metadata
// without decoding pixel data.
func collectImageInfos(objects map[int]*pdfObject, ops []contentOp, resources pdfDict) []ImageInfo {
	return collectImageInfosGuarded(objects, ops, resources, &imgFormGuard{work: newFormWorkBudget()})
}

func collectImageInfosGuarded(objects map[int]*pdfObject, ops []contentOp, resources pdfDict, g *imgFormGuard) []ImageInfo {
	var infos []ImageInfo
	ctm := identityMatrix()
	var ctmStack [][6]float64

	for _, op := range ops {
		switch op.Operator {
		case "cm":
			if len(op.Operands) >= 6 {
				var m [6]float64
				for i := 0; i < 6; i++ {
					m[i] = operandFloat(op.Operands[i])
				}
				ctm = matMul(m, ctm)
			}
		case "q":
			ctmStack = append(ctmStack, ctm)
		case "Q":
			if len(ctmStack) > 0 {
				ctm = ctmStack[len(ctmStack)-1]
				ctmStack = ctmStack[:len(ctmStack)-1]
			}
		case "Do":
			if len(op.Operands) >= 1 {
				name := operandName(op.Operands[0])
				if info, ok := xobjectImageInfo(objects, resources, name, ctm); ok {
					infos = append(infos, info)
				} else {
					formInfos := formXObjectImageInfos(objects, resources, name, ctm, g)
					infos = append(infos, formInfos...)
				}
			}
		case "BI":
			if len(op.Operands) >= 2 {
				if info, ok := inlineImageInfo(op.Operands[0], op.Operands[1], ctm); ok {
					infos = append(infos, info)
				}
			}
		}
	}
	return infos
}

// xobjectImageInfo collects metadata for an XObject image without decoding pixels.
func xobjectImageInfo(objects map[int]*pdfObject, resources pdfDict, name string, ctm [6]float64) (ImageInfo, bool) {
	if name == "" || resources == nil {
		return ImageInfo{}, false
	}
	xobjVal, ok := resources["/XObject"]
	if !ok {
		return ImageInfo{}, false
	}
	xobjDict, ok := resolveRefToDict(objects, xobjVal)
	if !ok {
		return ImageInfo{}, false
	}
	formVal, ok := xobjDict[name]
	if !ok {
		return ImageInfo{}, false
	}
	resolved := resolveRef(objects, formVal)
	stream, ok := resolved.(*pdfStream)
	if !ok {
		return ImageInfo{}, false
	}
	if dictGetName(stream.Dict, "/Subtype") != "/Image" {
		return ImageInfo{}, false
	}

	width := dictGetInt(stream.Dict, "/Width")
	height := dictGetInt(stream.Dict, "/Height")
	bpc := dictGetInt(stream.Dict, "/BitsPerComponent")
	if width <= 0 || height <= 0 {
		return ImageInfo{}, false
	}

	cs := resolveColorSpace(objects, stream.Dict)
	filter := primaryFilter(stream.Dict)

	// Determine output format.
	format := ImageFormatPNG
	if filter == "/DCTDecode" {
		format = ImageFormatJPEG
		// JPEG with soft mask must be re-encoded as PNG.
		if _, hasSMask := stream.Dict["/SMask"]; hasSMask {
			format = ImageFormatPNG
		}
	}

	return ImageInfo{
		Width:      width,
		Height:     height,
		BPC:        bpc,
		ColorSpace: cs,
		Format:     format,
		X:          ctm[4],
		Y:          ctm[5],
		PageWidth:  math.Sqrt(ctm[0]*ctm[0] + ctm[1]*ctm[1]),
		PageHeight: math.Sqrt(ctm[2]*ctm[2] + ctm[3]*ctm[3]),
		Name:       name,
		objects:    objects,
		stream:     stream,
		formVal:    formVal,
		ctm:        ctm,
	}, true
}

// inlineImageInfo collects metadata for an inline image without decoding pixels.
func inlineImageInfo(dictVal, dataVal pdfValue, ctm [6]float64) (ImageInfo, bool) {
	dict, ok := dictVal.(pdfDict)
	if !ok {
		return ImageInfo{}, false
	}
	rawData, ok := dataVal.(string)
	if !ok {
		return ImageInfo{}, false
	}

	width := dictGetInt(dict, "/Width")
	height := dictGetInt(dict, "/Height")
	bpc := dictGetInt(dict, "/BitsPerComponent")
	if width <= 0 || height <= 0 {
		return ImageInfo{}, false
	}
	if bpc == 0 {
		bpc = 8
	}

	cs := resolveColorSpaceInline(dict)

	format := ImageFormatPNG
	if inlineIsJPEG(dict) {
		format = ImageFormatJPEG
	}

	return ImageInfo{
		Width:      width,
		Height:     height,
		BPC:        bpc,
		ColorSpace: cs,
		Format:     format,
		X:          ctm[4],
		Y:          ctm[5],
		PageWidth:  math.Sqrt(ctm[0]*ctm[0] + ctm[1]*ctm[1]),
		PageHeight: math.Sqrt(ctm[2]*ctm[2] + ctm[3]*ctm[3]),
		Inline:     true,
		dict:       dict,
		rawData:    []byte(rawData),
		ctm:        ctm,
	}, true
}

// formXObjectImageInfos collects image metadata from a Form XObject's content stream.
func formXObjectImageInfos(objects map[int]*pdfObject, resources pdfDict, name string, ctm [6]float64, g *imgFormGuard) []ImageInfo {
	if name == "" || resources == nil {
		return nil
	}
	if g.depth >= maxImgFormDepth {
		return nil
	}
	xobjVal, ok := resources["/XObject"]
	if !ok {
		return nil
	}
	xobjDict, ok := resolveRefToDict(objects, xobjVal)
	if !ok {
		return nil
	}
	formVal, ok := xobjDict[name]
	if !ok {
		return nil
	}
	if ref, isRef := formVal.(pdfRef); isRef {
		if g.active == nil {
			g.active = map[int]bool{}
		}
		if g.active[ref.Num] {
			return nil // self- or mutually-referencing form
		}
		g.active[ref.Num] = true
		defer delete(g.active, ref.Num)
	}
	resolved := resolveRef(objects, formVal)
	stream, ok := resolved.(*pdfStream)
	if !ok {
		return nil
	}
	if dictGetName(stream.Dict, "/Subtype") != "/Form" {
		return nil
	}

	if g.work.exhausted() {
		return nil
	}
	ops, err := g.work.formOps(stream, true)
	if err != nil || !g.work.spend(len(ops)) {
		return nil
	}

	formCTM := ctm
	if matVal, ok := stream.Dict["/Matrix"]; ok {
		if arr, ok := matVal.(pdfArray); ok && len(arr) == 6 {
			var fm [6]float64
			for i := 0; i < 6; i++ {
				fm[i] = operandFloat(arr[i])
			}
			formCTM = matMul(fm, ctm)
		}
	}

	formResources := resources
	if resVal, ok := stream.Dict["/Resources"]; ok {
		if rd, ok := resolveRefToDict(objects, resVal); ok {
			formResources = rd
		}
	}

	g.depth++
	infos := collectImageInfosGuarded(objects, ops, formResources, g)
	g.depth--
	for i := range infos {
		infos[i].inForm = true
		infos[i].X += formCTM[4]
		infos[i].Y += formCTM[5]
	}
	return infos
}

// ImageInfos returns metadata for all images found on the page without decoding pixel data.
func (p *Page) ImageInfos() ([]ImageInfo, error) {
	defer p.holdDecoded().release()
	data, err := p.contentStreams()
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, nil
	}

	ops, err := parseContentStream(data)
	if err != nil {
		return nil, err
	}

	resources := p.pageResources()
	infos := collectImageInfos(p.doc.objects, ops, resources)
	for i := range infos {
		infos[i].page = p
	}
	return infos, nil
}

// ImageInfos returns image metadata for all pages (one slice per page) without decoding pixel data.
func (d *Document) ImageInfos() ([][]ImageInfo, error) {
	defer d.holdDecoded().release()
	pages := d.Pages()
	result := make([][]ImageInfo, len(pages))
	for i, p := range pages {
		infos, err := p.ImageInfos()
		if err != nil {
			return nil, err
		}
		result[i] = infos
	}
	return result, nil
}
