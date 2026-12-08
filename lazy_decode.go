// SPDX-License-Identifier: MIT

package asposepdf

import "sync"

// lazyDecodes is what a validator or converter decodes, while it runs, of the
// streams opening left encoded (larger than maxEagerDecode, or past the open
// budget), which several dictionaries may name: each is decoded once for the
// call, and together they decode to no more than maxEagerTotal, past which a
// stream is read as it is stored, as one that does not decode is. Nothing is
// kept once the last call ends.
//
// A font program left encoded was decoded for every font dictionary sharing
// its descriptor, at each of the places that read it, and the fonts in use
// are collected several times in one conversion: 8.6 KB of fonts sharing one
// program took ConvertToPDFA 17 s and 43 GB (GHSA-j4cj-9rcv-35mc point 5).
type lazyDecodes struct {
	mu    sync.Mutex
	calls int
	left  int
	data  map[*pdfStream]lazyDecoded
}

type lazyDecoded struct {
	src  *byte // the stored data this was decoded from
	n    int
	data []byte // nil: does not decode within the budget
}

// holdDecoded starts a call that reads streams through streamDataOnce; the
// function it returns ends it.
func (d *Document) holdDecoded() func() {
	l := &d.lazy
	l.mu.Lock()
	if l.calls == 0 {
		l.left, l.data = maxEagerTotal, map[*pdfStream]lazyDecoded{}
	}
	l.calls++
	l.mu.Unlock()
	return func() {
		l.mu.Lock()
		if l.calls--; l.calls == 0 {
			l.data = nil
		}
		l.mu.Unlock()
	}
}

// streamDataOnce is decodedStreamData for a stream several dictionaries may
// name. Outside a call that holds what it decodes (holdDecoded) it is
// decodedStreamData.
func (d *Document) streamDataOnce(s *pdfStream) []byte {
	if s.Decoded {
		return s.Data
	}
	l := &d.lazy
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls == 0 {
		return decodedStreamData(s)
	}
	var src *byte
	if len(s.Data) > 0 {
		src = &s.Data[0]
	}
	if e, ok := l.data[s]; ok && e.src == src && e.n == len(s.Data) {
		if e.data == nil {
			return s.Data
		}
		return e.data
	}
	e := lazyDecoded{src: src, n: len(s.Data)}
	if limit := min(maxDecodedStream, l.left); limit > 0 {
		out, spent, err := decodeStreamSpent(s.Dict, s.Data, limit)
		l.left -= spent
		if err == nil {
			if out == nil {
				out = []byte{}
			}
			e.data = out
		}
	}
	l.data[s] = e
	if e.data == nil {
		return s.Data
	}
	return e.data
}
