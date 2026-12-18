// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
)

const (
	// jpegPixelsPerByte is the most pixels a byte of a JPEG can hold: every
	// block of 8x8 samples has a DC coefficient of at least one bit. The
	// JPEGs of the test corpus hold up to 233.
	jpegPixelsPerByte = 512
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
// any image is: 400 KB of PNG says 20,000 by 20,000 pixels.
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
	m, _, err := image.Decode(bytes.NewReader(img.Data))
	return m, err
}
