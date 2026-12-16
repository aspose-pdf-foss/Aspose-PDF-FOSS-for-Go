// SPDX-License-Identifier: MIT

package asposepdf

// A JBIG2 stream says what to make in far fewer bytes than any other filter:
// a segment header sizes a bitmap, a grid or a list, a count of instances
// runs a loop, and the arithmetic decoder goes on giving bits past the end of
// its data. Sizes were bounded one bitmap at a time and counts not at all, so
// a stream of a hundred bytes took gigabytes, or minutes (pdf-go-b71w).
// A stream is decoded within a codecWork of the limits below (codec_work.go).

const (
	// jbig2WorkFloor is what any stream may take and jbig2WorkPerPixel what
	// each pixel of the image adds: a page takes its bitmap, the regions drawn
	// on it and the symbols placed in them, a few times its pixels together.
	// What the streams of the test corpus take is with TestJBIG2WorkLimit.
	jbig2WorkFloor    = 16 << 20
	jbig2WorkPerPixel = 32
	// jbig2WorkPerByte is what a byte of a globals stream, which has no size
	// of its own, adds to the floor.
	jbig2WorkPerByte = 4096
)

// jbig2WorkLimit is what decoding an image of width x height may take, and
// jbig2GlobalsLimit what the globals stream of size bytes may: neither more
// than a stream may decode to.
func jbig2WorkLimit(width, height int) int {
	if width <= 0 || height <= 0 || imageTooLarge(width, height) {
		return jbig2WorkFloor
	}
	if pixels := width * height; pixels < (maxDecodedStream-jbig2WorkFloor)/jbig2WorkPerPixel {
		return jbig2WorkFloor + jbig2WorkPerPixel*pixels
	}
	return max(maxDecodedStream, jbig2WorkFloor)
}

func jbig2GlobalsLimit(size int) int {
	if size < (maxDecodedStream-jbig2WorkFloor)/jbig2WorkPerByte {
		return jbig2WorkFloor + jbig2WorkPerByte*size
	}
	return max(maxDecodedStream, jbig2WorkFloor)
}

// bitmap is a bitmap of width x height, charged what it holds, and an empty
// one when a side is not positive, it is past the size of an image, or the
// work left does not cover it.
func (w *codecWork) bitmap(width, height int) jbig2Bitmap {
	if width <= 0 || height <= 0 || width > 1<<16 || height > 1<<16 || imageTooLarge(width, height) {
		return jbig2Bitmap{}
	}
	if !w.take(height * (jbig2RowCost + width)) {
		return jbig2Bitmap{}
	}
	b := make(jbig2Bitmap, height)
	pixels := make([]byte, width*height)
	for i := range b {
		b[i] = pixels[i*width : (i+1)*width : (i+1)*width]
	}
	return b
}

// jbig2RowCost is what a row of a bitmap, or a bitmap in a list, takes beside
// its pixels: a slice.
const jbig2RowCost = 24

// blit is jbig2Blit charged the pixels it draws.
func (w *codecWork) blit(dst, src jbig2Bitmap, x0, y0, op int) {
	_, _, cols, rows := jbig2Overlap(dst, src, x0, y0)
	if rows == 0 {
		return
	}
	if w.take(rows * (cols + 1)) {
		jbig2Blit(dst, src, x0, y0, op)
	}
}
