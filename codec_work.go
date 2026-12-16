// SPDX-License-Identifier: MIT

package asposepdf

// A JBIG2 or JPEG 2000 stream says in a few bytes of header how much is to be
// made and how long to run, so each is decoded within a budget
// (jbig2_work.go, jpx_work.go).

// codecWork is what decoding one stream may still take, in bytes made and
// steps run, a step being about what a pixel takes: every bitmap is charged
// its size before it is made, and every loop a header or the coded data sizes
// is charged as it runs. Once it is spent nothing more is made and the stream
// is not decoded. A nil *codecWork has no limit.
type codecWork struct {
	left int
	over bool
	// from is the document whose running calls the work was taken from, and
	// short tells that they had less left than the stream may take.
	from  *lazyDecodes
	short bool
}

const (
	// codecWorkShare is the part of the work charged to the call's allowance
	// for decoding (lazy_decode.go): a bitmap holds a byte a pixel where the
	// image decoded holds a bit.
	codecWorkShare = 8
)

// codecWorkFor is the work the stream may take, up to limit: within a call
// that reads content no more than the call may still decode, which settle
// gives back what is left of.
func codecWorkFor(s *pdfStream, limit int) *codecWork {
	wk := &codecWork{left: limit}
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
	if share := limit / codecWorkShare; share > l.left {
		share = max(l.left, 0)
		wk.left, wk.short = share*codecWorkShare, true
	}
	l.left -= wk.left / codecWorkShare
	return wk
}

// settle ends the work a stream was given: what it did not take goes back to
// the calls it was taken from, and a stream left undecoded for the limit is
// recorded as one the calls did not read.
func (w *codecWork) settle(s *pdfStream) {
	if w == nil || w.from == nil {
		return
	}
	l := w.from
	l.mu.Lock()
	if l.calls > 0 {
		l.left += max(w.left, 0) / codecWorkShare
		if w.over {
			l.refuse(s)
		}
	}
	l.mu.Unlock()
	w.from = nil
}

// err is why the work ended a decode: the limit of a stream, or the call's
// allowance when that is what it ran out of.
func (w *codecWork) err() error {
	if w != nil && w.short {
		return errLazyBudget
	}
	return errDecodedTooLarge
}

// take charges n and reports whether there was that much left. Once it has
// failed it fails always: what is decoded after a part was left out is not
// the image.
func (w *codecWork) take(n int) bool {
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
func (w *codecWork) spent() bool { return w != nil && w.over }
