// SPDX-License-Identifier: MIT

package asposepdf

import (
	"container/list"
	"errors"
	"sync"
)

// lazyDecodes is what a call decodes of the streams opening left encoded
// (larger than maxEagerDecode, or past the open budget). Such a stream is
// decoded when something reads it, and nothing was remembered: a font program
// was decoded for every font dictionary sharing its descriptor, an image at
// every placement, a page's content by every pass over it. 8.6 KB of fonts
// sharing one program took ConvertToPDFA 17 s and 43 GB (GHSA-j4cj-9rcv-35mc
// point 5), and what was fixed there for the PDF/A and PDF/UA calls held for
// the rest: 2.9 KB of images sharing one JBIG2 globals stream took RenderImage
// 37 GB.
//
// While a call that reads content runs (holdDecoded), each such stream is
// decoded once and kept, the least recently read ones dropped once more than
// maxEagerTotal is kept. Together the streams decode to no more than the
// call's allowance (lazyDecodeFloor and lazyDecodePerByte of the file), so
// streams read in turn so that none stays kept cost no more than that; past
// it a stream reads as one that does not decode. Nothing is kept once the
// last call ends. Outside such a call a stream is decoded at each read, as
// before.
type lazyDecodes struct {
	mu    sync.Mutex
	calls int
	size  int // length of the file the streams came from
	left  int // what the running calls may still decode
	held  int // bytes kept
	data  map[*pdfStream]*lazyDecoded
	order *list.List // of *pdfStream, the most recently read first

	// What the calls made from streams (call_work.go).
	again  int // what the running calls may still spend on repeated work
	wheld  int // cost of what is kept
	work   map[workKey]*workEntry
	made   map[workKey]workDone // everything made in the running calls, kept or not
	worder *list.List           // of workKey, the most recently used first
	makes  map[string]int       // things made, by kind, for tests
}

type lazyDecoded struct {
	src  *byte // the stored data this was decoded from
	n    int
	data []byte
	err  error
	at   *list.Element
}

const (
	// lazyDecodeFloor is what a call may decode of the streams left encoded
	// whatever the size of the file, and lazyDecodePerByte what each byte of
	// the file adds: Flate and LZW expand at most some 1,030 and 1,300 times,
	// so every such stream of a file decodes once within it, bar a file of
	// blank CCITT pages.
	lazyDecodeFloor   = 1 << 30
	lazyDecodePerByte = 2048
)

// errLazyBudget reports a stream left encoded once the call's allowance is
// spent.
var errLazyBudget = errors.New("stream not decoded: the call's decoding allowance is spent")

// decodes returns the document's record of what its calls decode.
func (d *Document) decodes() *lazyDecodes {
	if l := d.lazy.Load(); l != nil {
		return l
	}
	d.lazy.CompareAndSwap(nil, &lazyDecodes{})
	return d.lazy.Load()
}

// ownStream makes d the document whose calls keep what v decodes to, when v
// is a stream left encoded, and what they make from it (call_work.go): at
// open, when an object is added, and when one is copied in from another
// document, whose file then counts for the allowance of d's calls.
func (d *Document) ownStream(v pdfValue) {
	s, ok := v.(*pdfStream)
	if !ok {
		return
	}
	l := d.decodes()
	if from := s.lazy; from != nil && from != l {
		l.size = max(l.size, from.size)
	}
	s.lazy = l
}

// ownStreams is ownStream for every object of the document, opened from a
// file of size bytes (0 for one made of another document's objects).
func (d *Document) ownStreams(size int) *Document {
	d.decodes().size = size
	for _, obj := range d.objects {
		d.ownStream(obj.Value)
	}
	return d
}

// holdDecoded starts a call that reads content, and release on what it
// returns ends it: defer d.holdDecoded().release(). Calls may nest and run
// side by side: what is decoded is kept until the last one ends. A call that
// reads no stream left encoded allocates nothing for it.
func (d *Document) holdDecoded() *lazyDecodes {
	if d == nil {
		return nil
	}
	l := d.decodes()
	l.mu.Lock()
	if l.calls == 0 {
		l.left, l.again = callAllowance(l.size), callAllowance(l.size)
		l.held, l.wheld = 0, 0
	}
	l.calls++
	l.mu.Unlock()
	return l
}

func (l *lazyDecodes) release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.calls--; l.calls == 0 {
		l.data, l.order = nil, nil
		l.work, l.made, l.worder, l.makes = nil, nil, nil, nil
	}
	l.mu.Unlock()
}

// holdDecoded is Document.holdDecoded for the page's document.
func (p *Page) holdDecoded() *lazyDecodes {
	if p == nil {
		return nil
	}
	return p.doc.holdDecoded()
}

// decodeStreamOnce is decodeStream for a stream of a document: within a call
// that holds what it decodes (holdDecoded) the stream is decoded once. The
// data is shared, as that of a stream decoded at open is, and must not be
// changed.
func decodeStreamOnce(s *pdfStream) ([]byte, error) {
	if s.Decoded {
		return s.Data, nil
	}
	if _, filtered := s.Dict["/Filter"]; !filtered {
		return s.Data, nil
	}
	if s.lazy != nil {
		return s.lazy.decode(s)
	}
	return decodeStream(s.Dict, s.Data)
}

// decodedStreamData returns a stream's content with its filters applied, and
// as it is stored when they do not apply.
func decodedStreamData(s *pdfStream) []byte {
	if out, err := decodeStreamOnce(s); err == nil {
		return out
	}
	return s.Data
}

func (l *lazyDecodes) decode(s *pdfStream) ([]byte, error) {
	l.mu.Lock()
	if l.calls == 0 {
		l.mu.Unlock()
		return decodeStream(s.Dict, s.Data)
	}
	defer l.mu.Unlock()
	var src *byte
	if len(s.Data) > 0 {
		src = &s.Data[0]
	}
	if l.data == nil {
		l.data, l.order = map[*pdfStream]*lazyDecoded{}, list.New()
	}
	e := l.data[s]
	if e != nil && e.src == src && e.n == len(s.Data) {
		l.order.MoveToFront(e.at)
		return e.data, e.err
	}
	if e != nil { // the stream's data was replaced since
		l.drop(s, e)
	}
	e = &lazyDecoded{src: src, n: len(s.Data)}
	if l.left <= 0 {
		e.err = errLazyBudget
	} else {
		var spent int
		e.data, spent, e.err = decodeStreamSpent(s.Dict, s.Data, min(maxDecodedStream, l.left))
		l.left -= spent
		if e.err != nil {
			e.data = nil
		}
		// Shared by every reader: an append to it must not write into room
		// another reader's append would use.
		e.data = e.data[:len(e.data):len(e.data)]
	}
	l.data[s], e.at = e, l.order.PushFront(s)
	l.held += len(e.data)
	// The stream just read stays, whatever its size.
	for l.held > maxEagerTotal && l.order.Len() > 1 {
		oldest := l.order.Back().Value.(*pdfStream)
		l.drop(oldest, l.data[oldest])
	}
	return e.data, e.err
}

func (l *lazyDecodes) drop(s *pdfStream, e *lazyDecoded) {
	l.held -= len(e.data)
	l.order.Remove(e.at)
	delete(l.data, s)
}
