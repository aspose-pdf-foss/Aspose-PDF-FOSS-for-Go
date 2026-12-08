// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"image"
)

// maxCachedImagePixels bounds the samples one render keeps decoded: 2^26 pixels,
// 256 MiB as NRGBA. An image past what is left is kept by the call instead
// (call_work.go), which a second such image may push out; it was decoded at
// every draw. A variable only so tests can lower it.
var maxCachedImagePixels = 1 << 26

// imageCache keeps the Image XObjects a render has decoded, by stream, so an image
// drawn many times — in every cell of a tiling pattern, by a form placed on each
// row — is decoded once. Decoding went through extraction (decode, then encode as
// PNG, then decode again; samples now skips the PNG), and a pattern of 280 tiles took 17 s to render one page.
// One cache serves a page's render and its sub-renderers, like formWork.
type imageCache struct {
	images  map[*pdfStream]*image.NRGBA // nil: could not be decoded
	pixels  int
	decodes int // images decoded, for tests
}

func newImageCache() *imageCache {
	return &imageCache{images: map[*pdfStream]*image.NRGBA{}}
}

// decodedImage returns the named Image XObject's samples, decoding it on first use.
func (rd *renderer) decodedImage(name string, stream *pdfStream) *image.NRGBA {
	if rd.images == nil {
		rd.images = newImageCache()
	}
	if m, done := rd.images.images[stream]; done {
		return m
	}
	// The call keeps the samples too: the pages of one call that draw an image
	// decode it once, and so does a page drawing one the render has no room for.
	m, ok := madeOnce(stream, "samples", func() (*image.NRGBA, int, int) {
		rd.images.decodes++
		m := rd.decodeImageXObject(name)
		if m == nil {
			return nil, 0, 0
		}
		return m, len(m.Pix), len(m.Pix)
	})
	if !ok { // dropped by the call and not to be decoded again
		m = nil
	}
	if m == nil {
		rd.images.images[stream] = nil
		return nil
	}
	if n := m.Bounds().Dx() * m.Bounds().Dy(); rd.images.pixels+n <= maxCachedImagePixels {
		rd.images.images[stream] = m
		rd.images.pixels += n
	}
	return m
}

func (rd *renderer) decodeImageXObject(name string) *image.NRGBA {
	info, ok := xobjectImageInfo(rd.page.doc.objects, rd.res, name, identityMatrix())
	if !ok {
		return nil
	}
	return info.samples()
}

// samples decodes an image for drawing: to samples directly, where extraction
// would encode them as PNG for the renderer to decode again; a JPEG passed
// through is decoded once.
func (info *ImageInfo) samples() *image.NRGBA {
	img, err := info.extractSamples()
	if err != nil {
		return nil
	}
	m := img.samples
	if m == nil {
		if m, _, err = image.Decode(bytes.NewReader(img.Data)); err != nil {
			return nil
		}
	}
	return toNRGBA(m)
}
