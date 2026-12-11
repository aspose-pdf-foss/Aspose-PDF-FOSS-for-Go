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
//
// What a call was refused for a limit it remembers (refused), so that a check
// can say it did not see everything: a stream read as one that does not
// decode shows a PDF/A pass no fonts, and ConvertToPDFA called a file
// conformant whose text was set in a font it had not embedded (GitHub issue
// #33).
type lazyDecodes struct {
	mu    sync.Mutex
	calls int
	size  int // length of the file the streams came from
	left  int // what the running calls may still decode
	held  int // bytes kept
	data  map[*pdfStream]*lazyDecoded
	order *list.List // of *pdfStream, the most recently read first
	// What the running calls did not read for a limit: streams, and pages (by
	// their object) whose content together is past the limit of a stream.
	refused map[any]struct{}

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
		l.data, l.order, l.refused = nil, nil, nil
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
		limit := min(maxDecodedStream, l.left)
		e.data, spent, e.err = decodeStreamSpent(s.Dict, s.Data, limit)
		l.left -= spent
		if e.err != nil {
			e.data = nil
		}
		if limit < maxDecodedStream && errors.Is(e.err, errDecodedTooLarge) {
			// Stopped by what was left of the allowance, not by the limit
			// of a stream: another call may decode it.
			e.err = errLazyBudget
		}
		// Shared by every reader: an append to it must not write into room
		// another reader's append would use.
		e.data = e.data[:len(e.data):len(e.data)]
	}
	if notDecodedForLimit(e.err) {
		l.refuse(s)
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

// notDecodedForLimit reports whether err is a stream left encoded for a
// limit of ours, the call's allowance or the size a stream may decode to,
// where its data may well be sound. A stream whose data is damaged is another
// matter: it has no content to miss, and veraPDF passes a file holding one.
func notDecodedForLimit(err error) bool {
	return errors.Is(err, errLazyBudget) || errors.Is(err, errDecodedTooLarge)
}

// refuse records that the running calls did not read what: a stream, or a
// page's object. The caller holds l.mu.
func (l *lazyDecodes) refuse(what any) {
	if l.refused == nil {
		l.refused = map[any]struct{}{}
	}
	l.refused[what] = struct{}{}
}

// notRead records that the running calls did not read what, as decode does
// for a stream it leaves encoded: a page's object, when its content together
// is past the limit, or a stream whose kept value was made without it
// (memoized).
func (l *lazyDecodes) notRead(what any) {
	if l == nil || what == nil {
		return
	}
	l.mu.Lock()
	if l.calls > 0 {
		l.refuse(what)
	}
	l.mu.Unlock()
}

// unread is the number of streams and pages the running calls did not read
// for a limit.
func (l *lazyDecodes) unread() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.refused)
}

func (l *lazyDecodes) drop(s *pdfStream, e *lazyDecoded) {
	l.held -= len(e.data)
	l.order.Remove(e.at)
	delete(l.data, s)
}
