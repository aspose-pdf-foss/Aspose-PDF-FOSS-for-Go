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
	vals    map[string]any
}

// memoized returns make(decodedStreamData(s)) for kind, made once while the
// stream's data stays the same. The map is replaced, never changed, so
// concurrent readers of a document see a consistent one.
//
// A stream the call is refused, its allowance spent (errLazyBudget), gives
// make(nil), and that is not kept: the next call decodes the stream, and a
// CMap made of the encoded bytes would have stayed with the document.
func memoized[T any](s *pdfStream, kind string, make func(data []byte) T) T {
	var src *byte
	if len(s.Data) > 0 {
		src = &s.Data[0]
	}
	m := s.memo.Load()
	if m != nil && m.src == src && m.n == len(s.Data) && m.decoded == s.Decoded {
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
	if err != nil {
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
	s.memo.Store(&streamMemo{src: src, n: len(s.Data), decoded: s.Decoded, vals: vals})
	return v
}
