// SPDX-License-Identifier: MIT

package asposepdf

// A JBIG2 stream says what to make in far fewer bytes than any other filter:
// a segment header sizes a bitmap, a grid or a list, a count of instances
// runs a loop, and the arithmetic decoder goes on giving bits past the end of
// its data. Sizes were bounded one bitmap at a time and counts not at all, so
// a stream of a hundred bytes took gigabytes, or minutes (pdf-go-b71w).
//
// jbig2Work is what decoding one stream may still take, in bytes made and
// steps run, a step being about what a pixel takes: every bitmap is charged
// its size before it is made, and every loop a header or the coded data sizes
// is charged as it runs. Once it is spent nothing more is made and the stream
// is not decoded. A nil *jbig2Work has no limit.
type jbig2Work struct {
	left int
	over bool
	// from is the document whose running calls the work was taken from, and
	// short tells that they had less left than the stream may take.
	from  *lazyDecodes
	short bool
}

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
	// jbig2WorkShare is the part of the work charged to the call's allowance
	// for decoding (lazy_decode.go): a bitmap holds a byte a pixel where the
	// image decoded holds a bit.
	jbig2WorkShare = 8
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

// jbig2WorkFor is the work the stream may take, up to limit: within a call
// that reads content no more than the call may still decode, which settle
// gives back what is left of.
func jbig2WorkFor(s *pdfStream, limit int) *jbig2Work {
	wk := &jbig2Work{left: limit}
	if s == nil || s.lazy == nil {
		return wk
	}
	l := s.lazy
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls == 0 {
		return wk
	}
	wk.from = l
	if share := limit / jbig2WorkShare; share > l.left {
		share = max(l.left, 0)
		wk.left, wk.short = share*jbig2WorkShare, true
	}
	l.left -= wk.left / jbig2WorkShare
	return wk
}

// settle ends the work a stream was given: what it did not take goes back to
// the calls it was taken from, and a stream left undecoded for the limit is
// recorded as one the calls did not read.
func (w *jbig2Work) settle(s *pdfStream) {
	if w == nil || w.from == nil {
		return
	}
	l := w.from
	l.mu.Lock()
	if l.calls > 0 {
		l.left += max(w.left, 0) / jbig2WorkShare
		if w.over {
			l.refuse(s)
		}
	}
	l.mu.Unlock()
	w.from = nil
}

// err is why the work ended a decode: the limit of a stream, or the call's
// allowance when that is what it ran out of.
func (w *jbig2Work) err() error {
	if w != nil && w.short {
		return errLazyBudget
	}
	return errDecodedTooLarge
}

// take charges n and reports whether there was that much left. Once it has
// failed it fails always: what is decoded after a part was left out is not
// the image.
func (w *jbig2Work) take(n int) bool {
	if w == nil {
		return true
	}
	if w.over || n < 0 || n > w.left {
		w.over = true
		return false
	}
	w.left -= n
	return true
}

// spent reports whether the work has run out.
func (w *jbig2Work) spent() bool { return w != nil && w.over }

// bitmap is a bitmap of width x height, charged what it holds, and an empty
// one when a side is not positive, it is past the size of an image, or the
// work left does not cover it.
func (w *jbig2Work) bitmap(width, height int) jbig2Bitmap {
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
func (w *jbig2Work) blit(dst, src jbig2Bitmap, x0, y0, op int) {
	_, _, cols, rows := jbig2Overlap(dst, src, x0, y0)
	if rows == 0 {
		return
	}
	if w.take(rows * (cols + 1)) {
		jbig2Blit(dst, src, x0, y0, op)
	}
}
