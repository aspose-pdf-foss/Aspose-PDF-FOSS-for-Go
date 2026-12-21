// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"errors"
	"fmt"
)

// contentAppendMarkerKey is a private, non-spec dict entry (same
// convention as barcodeMarkerKey, barcode.go) written on the tiny "Q"
// stream appendToContentStream inserts the one time it needs to protect
// newly-appended content from whatever graphics state the page's
// PRE-EXISTING content might leave open (pdf-go-p1yc). Its presence
// anywhere in a page's /Contents array means that protective wrap has
// already happened — on this document instance, or (since the marker is
// an ordinary dict entry, so it round-trips through Save/Open like any
// other) in an earlier session — so a later append can just add one more
// array entry instead of wrapping again. Unknown dict keys are ignored by
// every conforming reader, so this is safe to carry in the file.
const contentAppendMarkerKey = "/AsposeCB"

// canvasFrozenMarkerKey is a private, non-spec dict entry (same convention
// as contentAppendMarkerKey) written on a detached drawing canvas's own
// dict (XForm.Canvas, TilingPattern.Canvas, a Type3Font glyph canvas) once
// its content has been harvested into the Form XObject/tiling-pattern
// cell/Type3 CharProc stream it feeds (pdf-go-nvpo / GitHub issue #17
// point 1). Every one of this library's drawing primitives funnels
// through appendToContentStream/prependToContentStream (and, for an
// Image XObject, addImageFromBytes's own object-creation step beforehand)
// — checking the marker there, rather than in every exported Draw*/Add*
// method individually, rejects a draw call made after the canvas was
// frozen instead of silently adding a new stream (or, for an image, a new
// XObject) that can never be reached by anything the canvas was built
// into, yet would otherwise still be written into the saved file.
const canvasFrozenMarkerKey = "/AsposeFrozen"

// detachedCanvasContentStreamIDs returns the object numbers backing a
// canvas's own /Contents entries — every one of them was created by
// newContentStream (the internal q/Q wrap pair included, when present)
// and is referenced from nowhere but this one dict's /Contents entry.
// Once that content has been copied by value into the Form
// XObject/pattern cell/CharProc stream the canvas feeds, these objects
// serve no further purpose and are safe to delete outright rather than
// linger as dead weight in the saved file.
func (p *Page) detachedCanvasContentStreamIDs() []int {
	d := p.pageDict()
	if d == nil {
		return nil
	}
	entries, _ := contentsEntries(p.doc.objects, d["/Contents"])
	ids := make([]int, 0, len(entries))
	for _, e := range entries {
		if ref, ok := e.(pdfRef); ok {
			ids = append(ids, ref.Num)
		}
	}
	return ids
}

// errCanvasContentRemoved is what building a form, pattern cell or glyph from
// a canvas returns when the canvas's content is gone.
var errCanvasContentRemoved = errors.New("what was drawn on this canvas has been removed from the document: " +
	"RemoveUnusedObjects, Optimize or ApplyRedactions ran before it was placed on a page, and they remove what no page uses; " +
	"create it again and place it before such a call")

// canvasContent is contentStreams for a detached canvas about to be built
// into the object it feeds. Until then nothing in the document names the
// canvas, so a removal of unused objects takes its content streams, and
// contentStreams read what was left: an obscure error for one stream, and
// for several an empty form, pattern or glyph with no error at all.
func (p *Page) canvasContent() ([]byte, error) {
	objects := p.doc.objects
	gone := func(v pdfValue) bool {
		ref, ok := v.(pdfRef)
		if !ok {
			return false
		}
		_, there := objects[ref.Num]
		return !there
	}
	contents := p.pageDict()["/Contents"]
	if gone(contents) {
		return nil, errCanvasContentRemoved
	}
	if entries, ok := resolveRef(objects, contents).(pdfArray); ok {
		for _, e := range entries {
			if gone(e) {
				return nil, errCanvasContentRemoved
			}
		}
	}
	return p.contentStreams()
}

// freezeDetachedCanvas deletes a detached canvas's own content-stream
// objects (already harvested by value into the object it feeds) and marks
// the canvas frozen, so a later draw call on it errors instead of leaking
// a new, permanently-unreferenced object into the saved file
// (pdf-go-nvpo / GitHub issue #17 point 1). Called once, from each of
// XForm.build, TilingPattern.ensureBuilt and Type3Font.ensureBuilt (per
// glyph canvas), right after that canvas's content has been read via
// contentStreams().
func freezeDetachedCanvas(canvas *Page) {
	for _, id := range canvas.detachedCanvasContentStreamIDs() {
		delete(canvas.doc.objects, id)
	}
	if d := canvas.pageDict(); d != nil {
		delete(d, "/Contents")
		d[canvasFrozenMarkerKey] = true
	}
}

// checkCanvasNotFrozen reports an error if p is a detached canvas whose
// content has already been frozen (see canvasFrozenMarkerKey) — a no-op
// for a real page, which never carries the marker.
func (p *Page) checkCanvasNotFrozen() error {
	d := p.pageDict()
	if d == nil {
		return nil
	}
	if frozen, _ := d[canvasFrozenMarkerKey].(bool); frozen {
		return fmt.Errorf("asposepdf: this canvas's content was already frozen into its Form XObject/tiling pattern/Type3 glyph (draw everything before the first use)")
	}
	return nil
}

// contentsEntries normalizes a page's current /Contents value (absent,
// null, a single stream, or an array — ISO 32000-1 §7.8.2 allows all
// four read-side, and page.contentStreams() already concatenates an
// array when reading) into a flat list of entries ready to be rebuilt as
// a fresh array, and reports whether any entry already carries
// contentAppendMarkerKey.
//
// The returned slice is always a fresh copy, never an alias into
// whatever resolved it (a resolved pdfArray value could in principle be
// shared, e.g. an indirect /Contents reference reused by more than one
// page in an unusual third-party file) — callers go on to mutate it
// (append/prepend an entry), and mutating a shared backing array in
// place would corrupt that OTHER page's content too.
func contentsEntries(objects map[int]*pdfObject, contentsVal pdfValue) (entries []pdfValue, bounded bool) {
	if contentsVal == nil {
		return nil, false
	}
	resolved := resolveRef(objects, contentsVal)
	switch rv := resolved.(type) {
	case pdfArray:
		entries = make([]pdfValue, len(rv))
		copy(entries, rv)
		for _, e := range entries {
			if st, ok := resolveRef(objects, e).(*pdfStream); ok {
				if b, _ := st.Dict[contentAppendMarkerKey].(bool); b {
					bounded = true
				}
			}
		}
		return entries, bounded
	case *pdfStream:
		// Keep the original reference form (contentsVal, not a freshly
		// built one) — it may itself be an indirect reference the rest
		// of the document still expects to resolve the same way.
		return []pdfValue{contentsVal}, false
	default:
		return nil, false // absent, null, or unresolvable
	}
}

// newContentStream allocates a fresh, raw (Decoded: true — the writer
// Flate-compresses on output, same convention as replacePageContents and
// every other content-stream constructor in this codebase) stream object
// holding data, merges extraDict into its own dict, and returns a pdfRef
// to it.
func newContentStream(doc *Document, data []byte, extraDict pdfDict) pdfRef {
	dict := make(pdfDict, len(extraDict))
	for k, v := range extraDict {
		dict[k] = v
	}
	id := doc.nextID
	doc.nextID++
	doc.objects[id] = &pdfObject{Num: id, Value: &pdfStream{
		Dict:    dict,
		Data:    data,
		Decoded: true,
	}}
	return pdfRef{Num: id}
}

// appendToContentStream adds data as a new entry at the END of the
// page's content, after everything already there, without rewriting (or
// leaving dead in the file) a single byte of the existing content —
// closing pdf-go-jbiu: the previous implementation decoded the whole
// existing content, concatenated data onto it, and wrote the result as
// one brand-new stream, abandoning the old one in d.objects; the writer
// has no reachability pass of its own, so every such call left one more
// dead copy in the saved file, and file size grew roughly quadratically
// with the number of calls on a page (GitHub issue #16 point 1,
// shadowhunter1470-svg — the root cause this report traced GitHub issue
// #9/pdf-go-qgrn and the pdf-go-2qkq redaction advisory back to; both of
// those only ever swept up the SYMPTOM with a RemoveUnusedObjects call
// after the fact, an ordinary document that never calls
// Optimize/ApplyRedactions still accumulated the dead copies this closes
// at the source).
//
// Every one of this library's own drawing calls (AddText, Draw*,
// AddImage, …) already wraps its own emitted operators in q…Q, so the
// NEW entry never needs protecting from itself. What it DOES need
// protecting from is whatever graphics state the page's EXISTING
// content — on a page opened from a real-world, third-party-produced
// file, not guaranteed self-balanced at its own end: an unmatched `cm`,
// an active clip, a lingering `3 Tr` — leaves open, since per ISO
// 32000-1 §7.8.2 the graphics state is NOT reset between the streams
// making up one /Contents (array or otherwise) (pdf-go-p1yc; GitHub
// issue #16 point 2, same reporter, concrete repro: a page ending in an
// open `3 Tr`+half-scale `cm` rendered newly-added text invisible and a
// newly-added rectangle half-size/mispositioned). Fixed by wrapping the
// existing content in a one-time `q`…`Q` pair — by the time `Q` runs,
// the state is back to whatever it was before that content started
// (the default state, on the very first append) — the MOMENT this page's
// content transitions from "whatever was there before" into this
// method's own managed array form; contentAppendMarkerKey records that
// the transition has already happened so it is never redone. If there
// was no existing content at all, there is nothing to protect against
// and nothing to wrap — the new stream simply becomes /Contents outright,
// the same minimal single-stream shape a brand-new page always had. Content
// that leaves states of its own saved is closed with as many `Q` more, and
// content with a `Q` that restores nothing opened with as many `q` more
// (isolation).
func (p *Page) appendToContentStream(data []byte) error {
	if err := p.checkCanvasNotFrozen(); err != nil {
		return err
	}
	pageDict := p.pageDict()
	if pageDict == nil {
		return fmt.Errorf("page has no dict")
	}
	newRef := newContentStream(p.doc, data, nil)

	// Fast path: this *Page already established, on an earlier call,
	// that /Contents is a direct pdfArray it exclusively owns, already
	// carrying the one-time q...Q wrap — append to it in place instead
	// of paying contentsEntries' O(n) resolve-and-scan-for-the-marker
	// again, which otherwise costs O(n) on every one of n draw calls on
	// one page/canvas, O(n²) overall (GitHub issue #20 point 1,
	// shadowhunter1470-svg; the O(n) cache this method itself uses
	// elsewhere, newContentStream, is unaffected — only the array
	// bookkeeping here was quadratic).
	//
	// The type assertion alone already rules out the aliasing risk
	// contentsEntries' own doc comment worries about (an indirect
	// /Contents array shared by more than one page resolves through a
	// pdfRef, never a direct pdfArray — this method only ever stores a
	// freshly-built array it alone holds). The length check catches a
	// DIFFERENT, real risk: something else (replacePageContents, for
	// ApplyRedactions/ConvertToGrayscale/ImageInfo.Remove, most
	// commonly) replacing /Contents with its OWN direct pdfArray that
	// was never wrapped with this method's own q...Q isolation
	// (pdf-go-p1yc) — reading /Contents fresh each time means blindly
	// trusting such an array couldn't lose or corrupt ITS bytes either
	// way, but it WOULD append the new content completely unprotected,
	// able to inherit whatever graphics state that array's own content
	// leaves open, exactly the bug the wrap exists to prevent. Either
	// check failing clears the cache and falls to the slow path below,
	// which re-derives bounded/entries correctly (including re-wrapping
	// an unmarked array) — this is a performance cache, never a source
	// of truth.
	if p.contentsBounded {
		if arr, ok := pageDict["/Contents"].(pdfArray); ok && len(arr) == p.contentsLen {
			grown := append(arr, newRef)
			pageDict["/Contents"] = grown
			p.contentsLen = len(grown)
			return nil
		}
		p.contentsBounded = false
	}

	entries, bounded := contentsEntries(p.doc.objects, pageDict["/Contents"])
	switch {
	case len(entries) == 0:
		// /Contents becomes a bare stream reference, not an array yet —
		// the fast path above doesn't apply until the NEXT append wraps
		// it (the default case below), so contentsBounded stays false.
		pageDict["/Contents"] = newRef
	case bounded:
		grown := append(entries, newRef)
		pageDict["/Contents"] = pdfArray(grown)
		p.contentsBounded, p.contentsLen = true, len(grown)
	default:
		qRef, endRef := p.isolation("q\n")
		wrapped := make(pdfArray, 0, len(entries)+3)
		wrapped = append(wrapped, qRef)
		wrapped = append(wrapped, entries...)
		wrapped = append(wrapped, endRef)
		wrapped = append(wrapped, newRef)
		pageDict["/Contents"] = wrapped
		p.contentsBounded, p.contentsLen = true, len(wrapped)
	}
	return nil
}

// isolation makes the streams to stand before and after the page's present
// content, so that nothing it does reaches what is drawn after it: before,
// head, which saves the state with a `q`, then a `q` for every `Q` of the
// content that restores nothing; after, the `Q` of head and one for every `q`
// the content leaves open. In a viewer such a `Q` restores what the `q` before
// it saved: with head's `q` alone it was head's, and what was drawn next had
// the matrix, clip and text state of the content (GitHub issue #38 point 2);
// with a single `Q` after, the innermost state the content left open was
// closed instead of head's (pdf-go-b77z). The `q` added before do not take
// the page past the nesting PDF/A allows (pdfaMaxQNesting) with head's and
// the content's own: content with more `Q` that restore nothing than that
// leaves room for, which no producer writes, restores head's state with the
// rest, and what is drawn after it is not guarded (GHSA-v53f-qf8p-f9r4: 28
// such `Q` made a page fail PDF/A after AddText).
func (p *Page) isolation(head string) (before, after pdfRef) {
	strays, left, peak := 0, 0, 0
	if data, err := p.contentStreams(); err == nil {
		strays, left, peak = savedStates(data)
	}
	strays = min(strays, max(pdfaMaxQNesting-1-peak, 0))
	before = newContentStream(p.doc, append([]byte(head), bytes.Repeat([]byte("q\n"), strays)...), nil)
	after = newContentStream(p.doc, bytes.Repeat([]byte("Q\n"), 1+left), pdfDict{contentAppendMarkerKey: true})
	return before, after
}

// savedStates reads content as run with no state saved before it: strays is
// the number of its `Q` that have nothing to restore, left the number of states
// it leaves saved, and peak the most states it has saved at once beyond those
// its stray `Q` close. What cannot be read further ends the count.
func savedStates(content []byte) (strays, left, peak int) {
	for l := newLexer(content); ; {
		tok, err := l.Next()
		if err != nil || tok.kind == tokEOF {
			return strays, left, peak
		}
		if tok.kind != tokKeyword {
			continue
		}
		switch string(tok.raw) {
		case "q":
			left++
			peak = max(peak, left-strays)
		case "Q":
			if left == 0 {
				strays++
			} else {
				left--
			}
		case "BI":
			parseInlineImage(l)
		}
	}
}

// prependToContentStream inserts data BEFORE the page's existing
// content, closing the same pdf-go-jbiu dead-copy bug for the "draw
// behind everything" path (stamp.go's Background option, stamp_pdfpage.go,
// and TextStyle.Behind in text_add.go): the new entry becomes a new
// leading array entry instead of the whole page being decoded,
// re-concatenated, and rewritten as one brand-new stream. No q…Q
// protection is needed here the way appendToContentStream needs it for
// the opposite direction: the new content runs FIRST, before anything
// else, so it can only ever inherit the page's own default initial
// graphics state (never anything a prior drawing call left open), and
// — like every other drawing call in this codebase — it already wraps
// its own emitted operators in q…Q, so it cannot itself leak state
// forward into the content now running after it either.
func (p *Page) prependToContentStream(data []byte) error {
	if err := p.checkCanvasNotFrozen(); err != nil {
		return err
	}
	pageDict := p.pageDict()
	if pageDict == nil {
		return fmt.Errorf("page has no dict")
	}
	newRef := newContentStream(p.doc, data, nil)

	// Fast path: /Contents is still the array this page built here last
	// time, with room left in front of it (GitHub issue #26 point 7: a
	// copy per call made n Behind draws O(n²)).
	if arr, ok := pageDict["/Contents"].(pdfArray); ok && p.frontBuf != nil && len(arr) > 0 &&
		len(arr) == len(p.frontBuf)-p.frontStart && &arr[0] == &p.frontBuf[p.frontStart] {
		if p.frontStart == 0 {
			grown := make([]pdfValue, 2*len(p.frontBuf)+8)
			start := len(grown) - len(arr)
			copy(grown[start:], arr)
			p.frontBuf, p.frontStart = grown, start
		}
		p.frontStart--
		p.frontBuf[p.frontStart] = newRef
		pageDict["/Contents"] = pdfArray(p.frontBuf[p.frontStart:])
		return nil
	}
	p.frontBuf = nil

	entries, _ := contentsEntries(p.doc.objects, pageDict["/Contents"])
	if len(entries) == 0 {
		pageDict["/Contents"] = newRef
		return nil
	}
	n := len(entries) + 1
	buf := make([]pdfValue, 2*n+8)
	start := len(buf) - n
	buf[start] = newRef
	copy(buf[start+1:], entries)
	p.frontBuf, p.frontStart = buf, start
	pageDict["/Contents"] = pdfArray(buf[start:])
	return nil
}
