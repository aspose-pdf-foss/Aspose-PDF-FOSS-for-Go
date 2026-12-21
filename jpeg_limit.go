// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
)

const (
	// jpegPixelsPerByte is the most pixels a byte of a JPEG may hold. In a
	// baseline JPEG every block of 8x8 samples takes two bits at least, its
	// DC coefficient and the end of the block; a progressive one may code
	// those apart and take one, but none of the 77,154 JPEGs of the test
	// corpus hold more than 244 (GHSA-v53f-qf8p-f9r4: 512 let 280 KB be
	// decoded into a gigabyte).
	jpegPixelsPerByte = 256
	// jpegFreeScans is the number of scans a JPEG of any size may have, and
	// jpegScannedPixels what all its scans may go through when it has more.
	// A progressive JPEG usually has 10, and none of the corpus has over 14.
	jpegFreeScans     = 64
	jpegScannedPixels = 1 << 30
)

// decodeJPEG is jpeg.Decode for data that comes from a document. The decoder
// allocates by the size in the header alone, a gigabyte for 600 bytes, and
// goes through all blocks of the image in every scan, of which a progressive
// JPEG may have any number, in 35 bytes each.
func decodeJPEG(data []byte) (image.Image, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if imageTooLarge(cfg.Width, cfg.Height) {
		return nil, fmt.Errorf("JPEG of %dx%d is over the limit of %d pixels", cfg.Width, cfg.Height, maxImagePixels)
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if pixels > jpegPixelsPerByte*int64(len(data)) {
		return nil, fmt.Errorf("JPEG of %dx%d in %d bytes", cfg.Width, cfg.Height, len(data))
	}
	// In coded data 0xFF is followed by 0, so this counts markers.
	if scans := bytes.Count(data, []byte{0xff, 0xda}); scans > jpegFreeScans && int64(scans)*pixels > jpegScannedPixels {
		return nil, fmt.Errorf("JPEG of %dx%d in %d scans", cfg.Width, cfg.Height, scans)
	}
	return jpeg.Decode(bytes.NewReader(data))
}

// decodeExtracted decodes the Data of an extracted image: a PNG made here, or
// a JPEG as it is in the document. The data of a /DCTDecode stream may be a
// PNG or a GIF too, which image.Decode reads, and those are held to the size
// any image is, 400 KB of PNG says 20,000 by 20,000 pixels, and to
// maxDecodedStream in the bytes decoding takes (decodedBytes): a 16-bit RGBA
// PNG of 938 KB within the pixel limit took 1.4 GB (GHSA-v53f-qf8p-f9r4).
func decodeExtracted(img *Image) (image.Image, error) {
	if bytes.HasPrefix(img.Data, []byte{0xff, 0xd8}) {
		return decodeJPEG(img.Data)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
	if err != nil {
		return nil, err
	}
	if imageTooLarge(cfg.Width, cfg.Height) {
		return nil, fmt.Errorf("%s of %dx%d is over the limit of %d pixels", format, cfg.Width, cfg.Height, maxImagePixels)
	}
	if n := decodedBytes(cfg); n > int64(maxDecodedStream) {
		return nil, fmt.Errorf("%s of %dx%d would take %d bytes to decode", format, cfg.Width, cfg.Height, n)
	}
	m, _, err := image.Decode(bytes.NewReader(img.Data))
	return m, err
}

// decodedBytes is what decoding a PNG or GIF of cfg, within maxImagePixels,
// takes: its pixels in the model the decoder makes them in, and again as
// NRGBA, which drawing and extraction turn them into, unless that is the
// model. A 16-bit RGBA PNG takes 12 bytes a pixel.
func decodedBytes(cfg image.Config) int64 {
	each := int64(8) // a model not known here: as much as any
	switch cfg.ColorModel {
	case color.GrayModel:
		each = 1
	case color.Gray16Model:
		each = 2
	case color.RGBAModel:
		each = 4
	case color.NRGBAModel:
		each = 0
	default:
		if _, ok := cfg.ColorModel.(color.Palette); ok {
			each = 1
		}
	}
	return int64(cfg.Width) * int64(cfg.Height) * (each + 4)
}
