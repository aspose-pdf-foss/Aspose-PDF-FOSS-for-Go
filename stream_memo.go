// SPDX-License-Identifier: MIT

package asposepdf

import "errors"

// streamMemo holds what has been made from a stream's data, by kind, for the
// data it was made from: a CMap parsed from a /ToUnicode stream is shared by
// every font naming it. A stream left encoded at open (larger than
// maxEagerDecode, or past the open budget) was decoded again by every font
// dictionary naming it, and a few kilobytes of fonts sharing one turned a
// 100 MiB stream into 45 GB of decoding (GHSA-6246-g7hc-m9qm point 2).
type streamMemo struct {
	src     *byte // the data the values were made from
	n       int
	decoded bool
	// The data decodes past the size a stream may decode to, and the values
	// are made of nothing: a call given one of them did not read the stream.
	unread bool
	vals   map[string]any
}

// memoized returns make(decodedStreamData(s)) for kind, made once while the
// stream's data stays the same. The map is replaced, never changed, so
// concurrent readers of a document see a consistent one.
//
// A stream the call is refused, its allowance spent (errLazyBudget), gives
// make(nil), and that is not kept: the next call decodes the stream, and a
// CMap made of the encoded bytes would have stayed with the document.
//
// A stream past the size one stream may decode to (errDecodedTooLarge) gives
// make(nil) too, and that is kept, as no call will decode it and each font
// naming it would spend the limit trying. Every call given the value is
// recorded as one that did not read the stream (notRead): the value was made
// of the encoded bytes, a table of them kept with the document, and since
// the next call took it from here and asked for no stream, its report had no
// STREAM_NOT_DECODED and could be conformant (GitHub issue #34).
func memoized[T any](s *pdfStream, kind string, make func(data []byte) T) T {
	var src *byte
	if len(s.Data) > 0 {
		src = &s.Data[0]
	}
	m := s.memo.Load()
	if m != nil && m.src == src && m.n == len(s.Data) && m.decoded == s.Decoded {
		if m.unread {
			s.lazy.notRead(s)
		}
		if v, ok := m.vals[kind]; ok {
			return v.(T)
		}
	} else {
		m = nil
	}
	data, err := decodeStreamOnce(s)
	if errors.Is(err, errLazyBudget) {
		return make(nil)
	}
	unread := errors.Is(err, errDecodedTooLarge)
	switch {
	case unread:
		data = nil // decoding recorded it for the running calls
	case err != nil:
		data = s.Data // as decodedStreamData reads it
	}
	v := make(data)
	vals := map[string]any{kind: v}
	if m != nil {
		for k, old := range m.vals {
			if k != kind {
				vals[k] = old
			}
		}
	}
	s.memo.Store(&streamMemo{src: src, n: len(s.Data), decoded: s.Decoded, unread: unread, vals: vals})
	return v
}
