// SPDX-License-Identifier: MIT

package asposepdf

import (
	"container/list"
	"errors"
	"math"
)

// What a call makes from a stream, beyond decoding it, was made again at every
// reference to the stream: the symbols of a JBIG2 globals stream for every
// image naming it, the alpha of a soft mask for every image under it, the
// samples of an image the render cache has no room for at every Do, the PNG of
// an image for every placement. None of it depends on whether the stream was
// decoded at open, so keeping what a call decodes (lazyDecodes) did not help:
// 2.7 KB of images sharing one globals stream took RenderImage 22 GB, 7 KB of
// one-pixel images under one mask ExtractImages 36 s.
//
// While a call that reads content runs (holdDecoded), madeOnce keeps what was
// made from a stream, by kind, the least recently used dropped once the kept
// ones cost more than maxEagerTotal. Making again what the call has made before
// and dropped, and doing again what mayRepeat counts, is charged to the call's
// allowance for repeated work (the size of the one for decoding, counted apart
// from it); once that is spent the work is refused and the caller does without.
// Nothing is kept once the last call ends, and a stream no document owns, or
// one read outside a call, is worked on at each use, as before.

// errRepeatedWork reports work refused once the call's allowance for doing it
// again is spent.
var errRepeatedWork = errors.New("not done again: the call's allowance for repeated work is spent")

// workKey names a thing made from a stream.
type workKey struct {
	s    *pdfStream
	kind string
}

// workDone is what a call remembers of a thing it made, kept or not.
type workDone struct {
	src  *byte // the stored data it was made from
	n    int
	work int // what making it again is charged
}

type workEntry struct {
	workDone
	v    any
	kept int // bytes it holds
	at   *list.Element
}

// callAllowance is what a call may decode of the streams left encoded, and
// what it may spend on repeated work, for a file of size bytes.
func callAllowance(size int) int {
	if size > (math.MaxInt-lazyDecodeFloor)/lazyDecodePerByte {
		return math.MaxInt
	}
	return lazyDecodeFloor + lazyDecodePerByte*size
}

// storedData identifies the data a stream holds: replaced data is other data.
func storedData(s *pdfStream) (*byte, int) {
	if len(s.Data) == 0 {
		return nil, 0
	}
	return &s.Data[0], len(s.Data)
}

// madeOnce returns mk() for the stream and kind, made once while a call that
// reads content runs and the stream's data stays the same. mk also gives the
// bytes the value holds and what making it took, in bytes worked through: an
// image of one colour is a few kilobytes as a PNG and all its pixels to make.
// The value is shared by every reader and must not be changed. ok is false
// when the call made the thing before, has dropped it since and has no
// allowance left to make it again.
func madeOnce[T any](s *pdfStream, kind string, mk func() (v T, kept, work int)) (v T, ok bool) {
	if s == nil || s.lazy == nil {
		v, _, _ = mk()
		return v, true
	}
	l := s.lazy
	key := workKey{s, kind}
	src, n := storedData(s)

	l.mu.Lock()
	if e := l.work[key]; e != nil {
		if e.src == src && e.n == n {
			l.worder.MoveToFront(e.at)
			l.mu.Unlock()
			return e.v.(T), true
		}
		l.dropWork(key, e)
	}
	if done, again := l.made[key]; again && done.src == src && done.n == n {
		if l.again < done.work {
			l.mu.Unlock()
			return v, false
		}
		l.again -= done.work
	}
	l.mu.Unlock()

	// Made without the lock: mk decodes streams, which takes it.
	v, kept, work := mk()

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls == 0 { // outside a call: nothing is kept
		return v, true
	}
	l.startWork()
	l.makes[kind]++
	if e := l.work[key]; e != nil { // made by another goroutine meanwhile
		l.dropWork(key, e)
	}
	done := workDone{src: src, n: n, work: work}
	l.made[key] = done
	l.work[key] = &workEntry{workDone: done, v: v, kept: kept, at: l.worder.PushFront(key)}
	l.wheld += kept
	// The thing just made stays, whatever it costs.
	for l.wheld > maxEagerTotal && l.worder.Len() > 1 {
		oldest := l.worder.Back().Value.(workKey)
		l.dropWork(oldest, l.work[oldest])
	}
	return v, true
}

func (l *lazyDecodes) startWork() {
	if l.made == nil {
		l.work, l.made, l.worder = map[workKey]*workEntry{}, map[workKey]workDone{}, list.New()
		l.makes = map[string]int{}
	}
}

func (l *lazyDecodes) dropWork(key workKey, e *workEntry) {
	l.wheld -= e.kept
	l.worder.Remove(e.at)
	delete(l.work, key)
}

// mayRepeat reports whether the running call may do, for the stream, work of
// the given cost in bytes that is done anew at each use: the first time is
// free, later ones are charged to the call's allowance for repeated work.
// Always true outside a call and for a stream no document owns.
func mayRepeat(s *pdfStream, kind string, cost int) bool {
	if s == nil || s.lazy == nil {
		return true
	}
	if cost < 0 {
		cost = math.MaxInt // a size that is no size: not done twice
	}
	l := s.lazy
	key := workKey{s, kind}
	src, n := storedData(s)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls == 0 {
		return true
	}
	l.startWork()
	if done, again := l.made[key]; !again || done.src != src || done.n != n {
		l.made[key] = workDone{src: src, n: n, work: cost}
		return true
	}
	if l.again < cost {
		return false
	}
	l.again -= cost
	return true
}
