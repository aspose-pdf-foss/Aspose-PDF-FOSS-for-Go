// SPDX-License-Identifier: MIT

package asposepdf

// The header of a JPEG 2000 stream sizes the image, its tiles, code-blocks and
// precincts; every packet, one byte when it is empty, went through all the
// code-blocks of its level; and a code-block names the passes to run over it,
// which the arithmetic decoder feeds past the end of the data. None of it was
// bounded but by the size of the image: precincts of one sample made a
// code-block of every sample, and a stream of 1 KB took 1.4 GB and 55 seconds
// (pdf-go-q830). A stream is decoded within a codecWork (codec_work.go) of
// jpxWorkLimit, in bytes made and samples gone through.
const (
	// jpxWorkFloor is what any stream may take and jpxWorkPerSample what each
	// sample of the image adds. The images of the test corpus take up to 37 a
	// sample: some 10, and one for each coding pass over it, of which 8-bit
	// samples kept without loss have up to about 30.
	jpxWorkFloor     = 16 << 20
	jpxWorkPerSample = 128
	// Whatever the header says, no more than jpxWorkMost and jpxWorkPerByte
	// for each byte of the stream. Not less: a blank scan of 26 million
	// samples in 1,143 bytes takes 227 MiB, about 9 a sample, which no fixed
	// amount much under 1 GiB leaves room for at larger sizes, and one of 194
	// million samples in 408 KB takes 1,742 MiB, 0.95 of its limit (the
	// 7,694 images of the corpus, GHSA-v53f-qf8p-f9r4 point 8).
	jpxWorkMost    = 1 << 30
	jpxWorkPerByte = 2048

	// What things take: about their size, and no less than their time.
	jpxWorkTilePart   = 256 // beside 8 for each entry of the quantization list copied
	jpxWorkBand       = 256
	jpxWorkCodeblock  = 256
	jpxWorkPacket     = 16 // beside one for each of its code-blocks
	jpxWorkSample     = 8  // the coefficients and the 8-bit plane of a tile
	jpxWorkModelState = 8  // what tier 1 keeps of a sample, beside one for each pass
)

// jpxWorkLimit is what decoding size bytes into an image of that many samples
// may take.
func jpxWorkLimit(samples, size int) int {
	limit := int64(jpxWorkFloor) + jpxWorkPerSample*int64(samples)
	limit = min(limit, jpxWorkMost+jpxWorkPerByte*int64(size))
	return int(min(limit, int64(^uint(0)>>1)))
}

// need charges n things of each, and panics when the work left does not cover
// them: the decoder has no way on without them, and jpxDecodeStream recovers.
func (w *codecWork) need(n, each int) {
	if n > 0 && n > w.left/each {
		w.over = true
	}
	if !w.take(n * each) {
		panic(errDecodedTooLarge)
	}
}
