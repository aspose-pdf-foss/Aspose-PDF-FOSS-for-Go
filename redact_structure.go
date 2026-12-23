// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

// What redaction leaves in the logical structure of a tagged document. An
// element of the structure tree carries text for its content: /ActualText in
// its place, /Alt describing it, /E the expansion of an abbreviation, /T a
// title. Redaction removes content from the page; the element kept that
// text, and so did the saved file.
//
// While redactions are applied, redactMarks records what content they
// changed: by comparing each content stream before and after, operator for
// operator, inside each marked-content sequence. That does not depend on
// which of the rewriters removed something or how. When all pages are done,
// scrubRedactedStructure takes the text of the elements that stood for the
// changed content, and of the elements above them, which hold it too.
//
// Marked content carries such text itself, in its property list, tagged
// document or not: the same comparison finds the sequences whose content
// changed, and changes writes their lists without it.
//
// Every call that takes content off a page goes through this: the ones that
// remove or replace text (RemoveAllText, ReplaceText, ApplyTextChanges,
// MarkupParagraph.SetText), a table (TableAbsorber) or an image
// (ImageInfo.Remove) as well as redaction, each between recordRemovals and the function it returns. What is said of
// redaction below holds of them.

// redactMarks is what applying a document's redactions changed that its
// structure tree may stand for.
type redactMarks struct {
	pages   map[int]map[int]bool // by page object: the marked-content ids whose content changed
	streams map[int]map[int]bool // by Form XObject: the same, for marked content of its own
	byKey   map[int]map[int]bool // the same by the /StructParents of the page or form, a key of the parent tree
	objects map[int]bool         // annotations taken or redacted into, and Form XObjects redacted into
	keys    map[int]bool         // their /StructParent, a key of the parent tree
	// A form a redaction reaches is copied before it is redacted into, and the
	// copy drawn in its place, whether or not anything in it was removed.
	// same has the copies nothing was removed from, with the form each
	// copies; changed the others.
	same    map[int]int
	changed map[int]bool
	// By page object: the forms it drew that it now draws a changed copy of,
	// with the copy, and the other objects it no longer draws. The structure
	// tree may refer to either, and the object stays in the file while it
	// does. cur is the page being redacted.
	moved   map[int]map[int]int
	undrawn map[int]map[int]bool
	cur     int
	// The pages redaction changed anything on, marked content or not. An
	// element that names such a page and no content stands for something on
	// it, and nothing says for what. The same holds for one whose marked
	// content draws nothing: paints has, by page object, the marked-content
	// ids whose content drew something before the page was redacted.
	touched map[int]bool
	paints  map[int]map[int]bool
	// By page object, for a page a call replaced some text on and took
	// nothing else from: that text, as plainText has it. An element there
	// that nothing ties to content is taken to stand for what the page lost
	// only when its own text has some of it: a word replaced is no reason
	// for the pictures of the page to lose their descriptions.
	replaced map[int][]string
	// Whether the call takes a picture off a page and nothing else. The same
	// element is then taken to stand for it when it may be a picture's by its
	// type, which roles, the tree's role map, may give: a paragraph with
	// nothing in it is none.
	picture bool
	roles   pdfDict
	// undo, while a checkpoint is open, collects what takes out again what
	// the record gained since.
	undo *[]func()
}

// notPictures are the standard structure types (ISO 32000-1 §14.8.4) other
// than the ones for illustrations: an element of one holds words or other
// elements. A type that is in neither may be anything.
var notPictures = strings.Fields(`/Document /Part /Art /Sect /Div /BlockQuote /Caption /TOC /TOCI /Index /NonStruct /Private
	/P /H /H1 /H2 /H3 /H4 /H5 /H6 /L /LI /Lbl /LBody /Table /TR /TH /TD /THead /TBody /TFoot
	/Span /Quote /Note /Reference /BibEntry /Code /Link /Annot /Ruby /RB /RT /RP /Warichu /WT /WP`)

// newRedactMarks returns the record for one ApplyRedactions, or nil for a
// document with no structure tree, which needs none.
func (d *Document) newRedactMarks() *redactMarks {
	if _, tagged := d.catalog["/StructTreeRoot"]; !tagged {
		return nil
	}
	return &redactMarks{
		pages: map[int]map[int]bool{}, streams: map[int]map[int]bool{}, byKey: map[int]map[int]bool{},
		objects: map[int]bool{}, keys: map[int]bool{}, same: map[int]int{}, changed: map[int]bool{},
		moved: map[int]map[int]int{}, undrawn: map[int]map[int]bool{}, touched: map[int]bool{},
		paints: map[int]map[int]bool{}, replaced: map[int][]string{},
	}
}

// recordRemovals starts the record of what a call takes off the document's
// pages. The function it returns ends it, to be called once the pages are
// done, the ones done before an error included. It takes the text the
// structure tree has for what was removed, calls drop, which is to drop what
// the pages no longer use, and then takes what nothing draws any more out of
// the other resources that list it (dropListed, where sweep is explained).
func (d *Document) recordRemovals() func(sweep bool, drop func()) {
	d.redacting = d.newRedactMarks()
	d.unlisted = map[entryKey]pdfValue{}
	return func(sweep bool, drop func()) {
		m, gone := d.redacting, d.unlisted
		d.stopRecording()
		d.scrubRedactedStructure(m)
		drop()
		d.dropListed(gone, sweep)
	}
}

// stopRecording ends the record recordRemovals started, with nothing done.
func (d *Document) stopRecording() { d.redacting, d.unlisted = nil, nil }

// checkpoint starts noting what the record gains from here that tells the
// structure tree what went: the marked content, forms and pages changed, and
// the copies drawn for forms. The function it returns stops noting, and with
// undo true first takes that out again. A call that keeps what it did on the
// pages before one it fails on undoes what that page recorded before it
// failed: the page shows its text still, and the tree keeps what it has for
// it (pdf-go-gay7). The rest that page recorded tells nothing: the copies it
// made are drawn by no page, and what it no longer listed it still draws.
func (m *redactMarks) checkpoint() (end func(undo bool)) {
	if m == nil {
		return func(bool) {}
	}
	var notes []func()
	m.undo = &notes
	return func(undo bool) {
		if undo {
			for i := len(notes) - 1; i >= 0; i-- {
				notes[i]()
			}
		}
		m.undo = nil
	}
}

// recordPage runs one page's part of a call that records removals. When it
// fails before it replaced the page's content, what it recorded is taken
// back: the page shows what it did, and the structure tree keeps the text it
// has for that (pdf-go-gay7). A page whose content was replaced has lost
// what it showed, whatever failed after.
func (d *Document) recordPage(p *Page, run func() error) error {
	end := d.redacting.checkpoint()
	gen := p.pageObj().contentGen
	err := run()
	end(err != nil && p.pageObj().contentGen == gen)
	return err
}

// mark sets set[k], noting how to unset it while a checkpoint is open.
func (m *redactMarks) mark(set map[int]bool, k int) {
	if set[k] {
		return
	}
	set[k] = true
	if m.undo != nil {
		*m.undo = append(*m.undo, func() { delete(set, k) })
	}
}

// replaces records text that a call replaces on a page.
func (m *redactMarks) replaces(page int, texts ...string) {
	if m == nil {
		return
	}
	list := m.replaced[page]
	for _, s := range texts {
		if s = plainText(s); s != "" {
			list = append(list, s)
		}
	}
	m.replaced[page] = list // said of the page also when it is empty
}

// plainText is the letters and digits of a text in lower case: what is left
// to compare when one is written with other spaces, hyphens or capitals.
func plainText(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// mayStandFor reports whether an element that nothing ties to content of a
// page may stand for what the page lost.
func (m *redactMarks) mayStandFor(objects map[int]*pdfObject, page int, e pdfDict) bool {
	if !m.touched[page] {
		return false
	}
	if m.picture {
		return !slices.Contains(notPictures, resolveStructType(m.roles, dictGetName(e, "/S")))
	}
	texts, replaced := m.replaced[page]
	if !replaced {
		return true
	}
	for _, key := range redactedText {
		s, _ := resolveRef(objects, e[key]).(string)
		if s = plainText(decodeTextString(s)); s == "" {
			continue
		}
		for _, text := range texts {
			if strings.Contains(s, text) || strings.Contains(text, s) {
				return true
			}
		}
	}
	return false
}

// pageChange takes from the content a call made of a page, and from
// resources, the page's private copy its names are found in, the text their
// marked content has for what the call removed, and records what that was.
// It returns the content to install.
func (m *redactMarks) pageChange(p *Page, before, after []byte, resBefore, resources pdfDict) []byte {
	if p.obj != nil {
		m = nil // a canvas is no page: the structure has nothing of it
	}
	objects := p.doc.objects
	ch := m.changes(objects, before, after, resBefore, resources)
	m.page(objects, p.pageObj(), ch.ids, ch.paints)
	if ch.touched {
		m.touch(p.pageObj().Num)
	}
	m.noLongerDraws(ch.undrawn)
	p.doc.unlist(dropUnnamedLists(objects, resources, ch, false, !appearanceLists(p, resources, ch.listsNow))...)
	if ch.data != nil {
		return ch.data
	}
	return after
}

// touch records that redaction changed something on a page.
func (m *redactMarks) touch(page int) {
	if m != nil {
		m.mark(m.touched, page)
	}
}

// marksOf returns the record redaction under this budget writes to, nil when
// there is none.
func (b *formRedactBudget) marksOf() *redactMarks {
	if b == nil {
		return nil
	}
	return b.marks
}

func (m *redactMarks) addIDs(to map[int]map[int]bool, at int, ids map[int]bool) {
	if len(ids) == 0 {
		return
	}
	if to[at] == nil {
		to[at] = map[int]bool{}
	}
	for id := range ids {
		m.mark(to[at], id)
	}
}

// page records the marked content of a page that redaction changed, and the
// marked content that drew something on it before.
func (m *redactMarks) page(objects map[int]*pdfObject, page *pdfObject, ids, paints map[int]bool) {
	if m == nil {
		return
	}
	m.addIDs(m.pages, page.Num, ids)
	m.addIDs(m.paints, page.Num, paints)
	dict, _ := page.Value.(pdfDict)
	if key, ok := resolveRef(objects, dict["/StructParents"]).(int); ok {
		m.addIDs(m.byKey, key, ids)
	}
}

// noLongerDraws records objects the page being redacted drew and does not
// now.
func (m *redactMarks) noLongerDraws(nums map[int]bool) {
	if m != nil {
		m.addIDs(m.undrawn, m.cur, nums)
	}
}

// object records an annotation or a Form XObject that redaction took or
// changed, and for a form the marked content of its own that changed. num is
// 0 for one that is no object.
func (m *redactMarks) object(objects map[int]*pdfObject, num int, dict pdfDict, ids map[int]bool) {
	if num != 0 {
		m.mark(m.objects, num)
		m.addIDs(m.streams, num, ids)
	}
	if key, ok := resolveRef(objects, dict["/StructParent"]).(int); ok {
		m.mark(m.keys, key)
	}
	if key, ok := resolveRef(objects, dict["/StructParents"]).(int); ok {
		m.addIDs(m.byKey, key, ids)
	}
}

// clone records the copy of a form that was redacted into: as the same as
// the form when nothing in it changed, else as changed, with the form.
func (m *redactMarks) clone(objects map[int]*pdfObject, id, form int, st *pdfStream, ids map[int]bool, touched bool) {
	if of, ok := m.same[form]; ok {
		form = of // a copy of a copy that is the same as the form
	}
	if !touched {
		if form != 0 {
			m.same[id] = form
		}
		return
	}
	m.mark(m.changed, id)
	m.object(objects, form, st.Dict, ids)
	if m.moved[m.cur] == nil {
		m.moved[m.cur] = map[int]int{}
	}
	if moved := m.moved[m.cur]; form != 0 {
		if _, has := moved[form]; !has {
			moved[form] = id
			if m.undo != nil {
				*m.undo = append(*m.undo, func() { delete(moved, form) })
			}
		}
	}
}

// shareMoved has every one of the pages draw the copies made of forms,
// whichever page they were recorded for: a call that copies a form once for
// all pages records the copy once.
func (m *redactMarks) shareMoved(pages []*Page) {
	if m == nil || len(m.moved) == 0 {
		return
	}
	all := map[int]int{}
	for _, page := range slices.Sorted(maps.Keys(m.moved)) {
		maps.Copy(all, m.moved[page])
	}
	for _, p := range pages {
		m.moved[p.pageObj().Num] = all
	}
}

// markedOps is a content stream's operators as they are compared: all of
// them, and by the marked-content sequence each lies in.
type markedOps struct {
	ops    []contentOp
	all    []markedOp
	bounds []int              // the places of the operators that open and close marked content
	seqs   []sequence         // the marked-content sequences, in the order they open
	spans  map[int][]markedOp // by marked-content id; of nested ids, the innermost
	outer  map[int]int        // an id by the id whose content it lies inside
	drawn  map[int]bool       // the objects it draws
	paints map[int]bool       // the ids whose own operators draw something
}

// markedOp is an operator, and for a Do the object it draws: 0 when the
// resources do not have its name.
type markedOp struct {
	op  contentOp
	obj int
}

// sameMarked reports whether two operators do the same. A Do is compared by
// the object it draws, not the name: a copy redaction made of a form has a
// new name, and when nothing was removed from it, it draws what the form did.
func sameMarked(a, b markedOp) bool {
	if a.obj != 0 || b.obj != 0 {
		return a.obj == b.obj
	}
	return a.op.Operator == b.op.Operator && slices.EqualFunc(a.op.Operands, b.op.Operands, sameOperand)
}

// sameOperand reports whether two operands are written the same: a number is
// the same as an integer and as a real.
func sameOperand(a, b pdfValue) bool {
	switch x := a.(type) {
	case int:
		switch y := b.(type) {
		case int:
			return x == y
		case float64:
			return float64(x) == y
		}
		return false
	case float64:
		switch y := b.(type) {
		case float64:
			return x == y
		case int:
			return x == float64(y)
		}
		return false
	case pdfName:
		y, ok := b.(pdfName)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case pdfArray:
		y, ok := b.(pdfArray)
		return ok && slices.EqualFunc(x, y, sameOperand)
	}
	return reflect.DeepEqual(a, b)
}

// paintingOperators are the operators that put something on the page.
var paintingOperators = map[string]bool{
	"Tj": true, "TJ": true, "'": true, "\"": true, "Do": true, "sh": true, "BI": true,
	"S": true, "s": true, "f": true, "F": true, "f*": true, "B": true, "B*": true, "b": true, "b*": true,
}

// painted returns the marked content that draws something, by id: with its
// own operators or those of marked content inside it.
func (o markedOps) painted() map[int]bool {
	out := maps.Clone(o.paints)
	for id := range o.paints {
		for up, ok := o.outer[id]; ok && !out[up]; up, ok = o.outer[up] {
			out[up] = true
		}
	}
	return out
}

// sequence is a marked-content sequence of a content stream: the place of
// the operator that opens it, and which of the stream's bounds open and close
// it; the number of bounds for one that nothing closes.
type sequence struct{ at, open, close int }

// markedOps reads a content stream for changes.
func (m *redactMarks) markedOps(objects map[int]*pdfObject, data []byte, resources pdfDict) (markedOps, bool) {
	ops, err := parseContentStream(data)
	if err != nil {
		return markedOps{}, false
	}
	out := markedOps{ops: ops, all: make([]markedOp, 0, len(ops)), spans: map[int][]markedOp{}, outer: map[int]int{},
		drawn: map[int]bool{}, paints: map[int]bool{}}
	xobjects, _ := resolveRefToDict(objects, resources["/XObject"])
	inner := -1 // the id of the innermost marked content open that has one
	// For each marked content open: the value of inner before it, and which
	// of seqs it is.
	type opened struct{ inner, seq int }
	var open []opened
	for i, op := range ops {
		switch op.Operator {
		case "BDC", "BMC":
			open = append(open, opened{inner, len(out.seqs)})
			out.seqs = append(out.seqs, sequence{at: i, open: len(out.bounds), close: -1})
			out.bounds = append(out.bounds, i)
			if op.Operator == "BMC" {
				break
			}
			if id := bdcMCID(objects, resources, op.Operands); id >= 0 {
				if _, known := out.outer[id]; inner >= 0 && inner != id && !known {
					out.outer[id] = inner
				}
				inner = id
			}
		}
		marked := markedOp{op: op}
		switch op.Operator {
		case "scn", "SCN", "gs":
			// The copy of a pattern or a graphics state has a name of its own.
			// What was taken out of it is cut from what is painted too.
			if n := len(op.Operands); n > 0 {
				if _, named := op.Operands[n-1].(pdfName); named {
					marked.op.Operands = op.Operands[:n-1]
				}
			}
		}
		if op.Operator == "Do" {
			if ref, ok := xobjects[doName(op)].(pdfRef); ok {
				marked.obj = ref.Num
				if form, ok := m.sameAs(ref.Num); ok {
					marked.obj = form
				}
				out.drawn[marked.obj] = true
			}
		}
		out.all = append(out.all, marked)
		if inner >= 0 {
			out.spans[inner] = append(out.spans[inner], marked)
			if paintingOperators[op.Operator] {
				out.paints[inner] = true
			}
		}
		if op.Operator == "EMC" {
			if n := len(open); n > 0 {
				out.seqs[open[n-1].seq].close = len(out.bounds)
				inner, open = open[n-1].inner, open[:n-1]
			}
			out.bounds = append(out.bounds, i)
		}
	}
	for _, o := range open {
		out.seqs[o.seq].close = len(out.bounds)
	}
	return out, true
}

// doName returns the name a Do operator draws, "" for any other operator.
func doName(op contentOp) string {
	if op.Operator != "Do" || len(op.Operands) != 1 {
		return ""
	}
	return operandName(op.Operands[0])
}

// sameAs returns the form a copy redaction made draws the same as.
func (m *redactMarks) sameAs(num int) (int, bool) {
	if m == nil {
		return 0, false
	}
	form, ok := m.same[num]
	return form, ok
}

// contentChange is what redaction changed in one content stream.
type contentChange struct {
	touched bool         // whether anything it draws changed
	ids     map[int]bool // the marked content it changed something in, by id
	paints  map[int]bool // the marked content that drew something before, by id; nil when not known
	undrawn map[int]bool // the objects it drew and no longer draws
	// data is the content with the text taken out of the property lists of
	// the sequences that lost content; nil when none had any.
	data []byte
	// The property lists the content named before, and names now. Nil when
	// that is not known.
	listsWas, listsNow map[string]bool
}

// markedText are the entries of a marked-content property list that hold
// text for the content.
var markedText = []string{"/ActualText", "/Alt", "/E"}

// changes compares a content stream before and after redaction. m is nil for
// a document with no structure tree: the comparison is made all the same,
// for the text in the content's own property lists.
func (m *redactMarks) changes(objects map[int]*pdfObject, before, after []byte, resBefore, resAfter pdfDict) contentChange {
	// With no structure tree and no marked content there is no such text,
	// and with no property lists none to take out of the resources.
	if m == nil && resAfter["/Properties"] == nil &&
		!bytes.Contains(before, []byte("BDC")) && !bytes.Contains(after, []byte("BDC")) {
		return contentChange{}
	}
	was, ok := m.markedOps(objects, before, resBefore)
	if !ok {
		return contentChange{touched: true}
	}
	is, ok := m.markedOps(objects, after, resAfter)
	if !ok {
		return contentChange{touched: true}
	}
	ch := contentChange{}
	if !slices.EqualFunc(was.all, is.all, sameMarked) {
		ch = m.differences(objects, was, is, resAfter)
	}
	ch.paints = was.painted()
	ch.listsWas, ch.listsNow = map[string]bool{}, map[string]bool{}
	if !listsNamed(objects, resBefore, was.ops, ch.listsWas, 0, map[*pdfStream]bool{}) ||
		!listsNamed(objects, resAfter, is.ops, ch.listsNow, 0, map[*pdfStream]bool{}) {
		ch.listsWas, ch.listsNow = nil, nil
	}
	return ch
}

// differences is changes for content that is known to differ.
func (m *redactMarks) differences(objects map[int]*pdfObject, was, is markedOps, resAfter pdfDict) contentChange {
	ch := contentChange{touched: true, ids: map[int]bool{}, undrawn: map[int]bool{}}
	for id, ops := range was.spans {
		if !slices.EqualFunc(ops, is.spans[id], sameMarked) {
			ch.ids[id] = true
		}
	}
	// What lies inside marked content is part of it.
	for _, id := range slices.Collect(maps.Keys(ch.ids)) {
		for out, ok := was.outer[id]; ok && !ch.ids[out]; out, ok = was.outer[out] {
			ch.ids[out] = true
		}
	}
	for num := range was.drawn {
		if !is.drawn[num] {
			ch.undrawn[num] = true
		}
	}
	// A sequence whose content changed loses the text its property list has
	// for the content.
	rewritten := false
	for i, stale := range staleSequences(was, is) {
		if !stale {
			continue
		}
		at := is.seqs[i].at
		if op, ok := withoutMarkedText(objects, resAfter, is.ops[at]); ok {
			is.ops[at] = op
			rewritten = true
		}
	}
	if rewritten {
		ch.data = serializeContentOps(is.ops)
	}
	return ch
}

// staleSequences reports, for each marked-content sequence of the content
// after redaction, whether what is inside it changed: its own operators or
// those of a sequence inside it, the operator that opens that one included.
//
// Redaction leaves the operators that open and close marked content where
// they were, so the bounds of both streams cut them into the same pieces:
// the operators before the first bound, each bound, and the operators after
// each. The pieces are compared one to one, and a sequence is asked how many
// of those inside it differ: one pass, however deep the sequences lie in each
// other. Should the bounds not match, no sequence is known to be whole.
func staleSequences(was, is markedOps) []bool {
	stale := make([]bool, len(is.seqs))
	n := len(is.bounds)
	match := len(was.bounds) == n
	for j := 0; match && j < n; j++ {
		match = was.ops[was.bounds[j]].Operator == is.ops[is.bounds[j]].Operator
	}
	if !match {
		for i := range stale {
			stale[i] = true
		}
		return stale
	}
	// Piece 2j is the operators before bound j (after the last, for j = n),
	// piece 2j+1 bound j. differ[u] is how many of the pieces before u differ.
	between := func(m markedOps, j int) []markedOp {
		from, to := 0, len(m.all)
		if j > 0 {
			from = m.bounds[j-1] + 1
		}
		if j < n {
			to = m.bounds[j]
		}
		return m.all[from:to]
	}
	differ := make([]int, 2*n+2)
	for u := 0; u <= 2*n; u++ {
		var same bool
		if u%2 == 0 {
			same = slices.EqualFunc(between(was, u/2), between(is, u/2), sameMarked)
		} else {
			same = sameMarked(was.all[was.bounds[u/2]], is.all[is.bounds[u/2]])
		}
		differ[u+1] = differ[u]
		if !same {
			differ[u+1]++
		}
	}
	for i, s := range is.seqs {
		// Inside: from the piece after the bound that opens it, up to the
		// bound that closes it.
		stale[i] = differ[2*s.close+1] > differ[2*s.open+2]
	}
	return stale
}

// withoutMarkedText returns the operator that opens a marked-content
// sequence with its property list written in place, without the text for
// the content; false when the list has none. The list is written in place
// also when the operator named one: another sequence may name it too.
func withoutMarkedText(objects map[int]*pdfObject, resources pdfDict, op contentOp) (contentOp, bool) {
	if op.Operator != "BDC" || len(op.Operands) != 2 {
		return op, false
	}
	props, ok := resolveBDCProperties(objects, resources, op.Operands[1])
	if !ok {
		return op, false
	}
	bare := make(pdfDict, len(props))
	for k, v := range props {
		if !slices.Contains(markedText, k) {
			bare[k] = v
		}
	}
	if len(bare) == len(props) {
		return op, false
	}
	return contentOp{Operator: "BDC", Operands: []pdfValue{op.Operands[0], bare}}, true
}

// listsNamed adds to named the property lists a content stream names in its
// resources: by its own operators, and by those of the forms it draws that
// have no /Resources and so name things in the same ones. False when that
// cannot be told.
func listsNamed(objects map[int]*pdfObject, resources pdfDict, ops []contentOp, named map[string]bool, depth int, seen map[*pdfStream]bool) bool {
	for _, op := range ops {
		if (op.Operator == "BDC" || op.Operator == "DP") && len(op.Operands) == 2 {
			if name, ok := op.Operands[1].(pdfName); ok {
				named[string(name)] = true
			}
			continue
		}
		name := doName(op)
		if name == "" {
			continue
		}
		st := resolveXObjectStream(objects, resources, name)
		if st == nil || dictGetName(st.Dict, "/Subtype") != "/Form" || seen[st] {
			continue
		}
		if _, own := st.Dict["/Resources"]; own {
			continue
		}
		seen[st] = true
		inner, err := parseContentStream(decodedStreamData(st))
		if err != nil || depth >= maxFormRedactDepth || !listsNamed(objects, resources, inner, named, depth+1, seen) {
			return false
		}
	}
	return true
}

// dropUnnamedLists gives resources, the private copy redacted content names
// things in, a /Properties without the lists that content named before and
// does not now. A sequence that lost content has its properties written in
// the content, without the text; the list it named kept the text, and the
// resources kept the list.
//
// all is for the copy of a form that had no /Resources: its resources are a
// copy of those of what drew it, and of their lists it needs the ones it
// names and no other. shared is for a page with an annotation whose
// appearance has no /Resources, which may name the page's lists too: they
// are left.
//
// It returns the lists the content named before and does not now.
func dropUnnamedLists(objects map[int]*pdfObject, resources pdfDict, ch contentChange, all, shared bool) []pdfValue {
	lists, ok := resolveRefToDict(objects, resources["/Properties"])
	if !ok || ch.listsNow == nil || shared {
		return nil
	}
	kept := make(pdfDict, len(lists))
	var dropped []pdfValue
	for name, v := range lists {
		switch {
		case ch.listsNow[name] || !(all || ch.listsWas[name]):
			kept[name] = v
		case ch.listsWas[name]:
			dropped = append(dropped, v)
		}
	}
	if len(kept) != len(lists) {
		resources["/Properties"] = kept
	}
	return dropped
}

// formChanges is changes for a Form XObject and the content redaction made
// of it, with the resources that content names things in. A form with no
// /Resources uses those of what draws it, as redactFormXObject has it.
//
// It gives the copy's resources a /Properties without the lists the content
// no longer names, and records what the content no longer draws.
func (m *redactMarks) formChanges(d *Document, st *pdfStream, parentResources pdfDict, after []byte, resAfter pdfDict) contentChange {
	objects := d.objects
	own, heir := parentResources, true
	if rd, ok := resolveRefToDict(objects, st.Dict["/Resources"]); ok {
		own, heir = rd, false
	}
	ch := m.changes(objects, decodedStreamData(st), after, own, resAfter)
	d.unlist(dropUnnamedLists(objects, resAfter, ch, heir, false)...)
	m.noLongerDraws(ch.undrawn)
	return ch
}

// appearanceChanged reports whether an annotation's appearance dictionary
// names a stream redaction removed something from.
func (m *redactMarks) appearanceChanged(objects map[int]*pdfObject, ap pdfDict) bool {
	for _, key := range []string{"/N", "/D", "/R"} {
		if ref, ok := ap[key].(pdfRef); ok && m.changed[ref.Num] {
			return true
		}
		// One stream for each state of the annotation.
		states, _ := resolveRefToDict(objects, ap[key])
		for _, v := range states {
			if ref, ok := v.(pdfRef); ok && m.changed[ref.Num] {
				return true
			}
		}
	}
	return false
}

func (m *redactMarks) empty() bool {
	return len(m.pages) == 0 && len(m.streams) == 0 && len(m.byKey) == 0 && len(m.objects) == 0 && len(m.keys) == 0 &&
		len(m.moved) == 0 && len(m.undrawn) == 0 && len(m.touched) == 0
}

// redactedText are the entries of a structure element that hold text for
// its content.
var redactedText = []string{"/ActualText", "/Alt", "/E", "/T"}

// scrubRedactedStructure takes the text out of the structure elements that
// stood for content redaction changed, and of every element above one: the
// text of a section is the text of what is in it. The elements stay, with
// what is left of their content.
//
// An element is found from the content both ways the format ties them: by
// the tree, whose elements name their content in /K, and by the parent tree,
// which names the element of each marked-content sequence and object. A file
// may have either wrong, and may have elements the root does not lead to.
// One that names a page and no content at all, or marked content that draws
// nothing, is taken to stand for what its page lost.
func (d *Document) scrubRedactedStructure(m *redactMarks) {
	if m == nil || m.empty() {
		return
	}
	root, ok := resolveRefToDict(d.objects, d.catalog["/StructTreeRoot"])
	if !ok {
		return
	}
	m.roles, _ = resolveRefToDict(d.objects, root["/RoleMap"])
	hit := map[string]pdfDict{}

	// From the tree. path is the elements from the root down to the one
	// being read, and marked how many of them, from the root, are in hit.
	type step struct {
		id   string
		elem pdfDict
	}
	var path []step
	marked := 0
	mark := func() {
		for ; marked < len(path); marked++ {
			hit[path[marked].id] = path[marked].elem
		}
	}
	// Whether an element's marked content drew nothing, on a page that lost
	// something it may stand for.
	blank := func(page, id int, e pdfDict) bool {
		return m.touched[page] && !m.paints[page][id] && m.mayStandFor(d.objects, page, e)
	}
	// The objects an element no longer refers to, and those one still does.
	undrawn, referred := map[int]bool{}, map[int]bool{}
	seen := map[string]bool{}
	var walk func(e pdfDict, page, depth int)
	walk = func(e pdfDict, page, depth int) {
		if ref, ok := e["/Pg"].(pdfRef); ok {
			page = ref.Num
		}
		kids, ok := resolveRef(d.objects, e["/K"]).(pdfArray)
		if !ok {
			kids = pdfArray{e["/K"]} // one kid, written in place of the array
		}
		// An element with no content of its own, on a page that lost some.
		if bare := e["/K"] == nil || (ok && len(kids) == 0); bare && m.mayStandFor(d.objects, page, e) {
			mark()
		}
		for _, kid := range kids {
			if id, ok := kid.(int); ok {
				if m.pages[page][id] || blank(page, id, e) {
					mark()
				}
				continue
			}
			dict, ok := resolveRefToDict(d.objects, kid)
			if !ok {
				continue
			}
			switch dictGetName(dict, "/Type") {
			case "/MCR":
				id, _ := resolveRef(d.objects, dict["/MCID"]).(int)
				of := page
				if ref, ok := dict["/Pg"].(pdfRef); ok {
					of = ref.Num
				}
				on := m.pages[of]
				stm, inForm := dict["/Stm"].(pdfRef)
				if inForm {
					on = m.streams[stm.Num] // marked content of a form
					if copied, ok := m.movedOn(of, stm.Num); ok {
						dict["/Stm"] = pdfRef{Num: copied}
					}
				}
				if on[id] || (!inForm && blank(of, id, e)) {
					mark()
				}
				continue
			case "/OBJR":
				obj, ok := dict["/Obj"].(pdfRef)
				if !ok {
					continue
				}
				if m.objects[obj.Num] {
					mark()
				}
				of := page
				if ref, ok := dict["/Pg"].(pdfRef); ok {
					of = ref.Num
				}
				if copied, ok := m.movedOn(of, obj.Num); ok {
					dict["/Obj"] = pdfRef{Num: copied}
				} else if m.undrawnOn(of, obj.Num) {
					// As for an annotation that was deleted: the reference
					// goes when the tree is pruned, and the object with it.
					mark()
					d.goneRecord().refs[dictIdentity(dict)] = dict
					undrawn[obj.Num] = true
				} else {
					referred[obj.Num] = true
				}
				continue
			}
			id := dictIdentity(dict)
			if _, elem := dict["/S"]; !elem || depth >= structDepth || seen[id] {
				continue
			}
			seen[id] = true
			path = append(path, step{id, dict})
			walk(dict, page, depth+1)
			path = path[:len(path)-1]
			marked = min(marked, len(path))
		}
	}
	walk(root, 0, 0)

	// From the parent tree, and up from each element by /P.
	climbed := map[string]bool{}
	up := func(v pdfValue) {
		e, _ := resolveRefToDict(d.objects, v)
		for range structDepth {
			id := dictIdentity(e)
			if _, elem := e["/S"]; !elem || climbed[id] {
				return
			}
			climbed[id] = true
			hit[id] = e
			e, _ = resolveRefToDict(d.objects, e["/P"])
		}
	}
	// The pages that lost something, by their key of the parent tree.
	lost := map[int]int{}
	for page := range m.touched {
		if obj := d.objects[page]; obj != nil {
			dict, _ := obj.Value.(pdfDict)
			if key, ok := resolveRef(d.objects, dict["/StructParents"]).(int); ok {
				lost[key] = page
			}
		}
	}
	if tree, ok := resolveRefToDict(d.objects, root["/ParentTree"]); ok {
		d.eachNumber(tree, func(key int, v pdfValue) {
			if m.keys[key] {
				up(v)
			}
			if page, ok := lost[key]; ok {
				arr, _ := resolveRefToArray(d.objects, v)
				for id, v := range arr {
					if e, _ := resolveRefToDict(d.objects, v); blank(page, id, e) {
						up(v)
					}
				}
			}
			if ids := m.byKey[key]; len(ids) > 0 {
				// A page's elements by marked-content id, or a form's.
				arr, _ := resolveRefToArray(d.objects, v)
				for id := range ids {
					if id < len(arr) {
						up(arr[id])
					}
				}
			}
		}, map[string]bool{}, 0)
	}

	// The parts of a tree the root does not lead to. A file may have
	// elements no /K names from the root down, which stay in it by the /P of
	// an element that is named, with their text. Each such element is read
	// as the root was, with the page of the nearest element above that names
	// one, and what is found in it is found in the elements above.
	for _, num := range slices.Sorted(maps.Keys(d.objects)) {
		e, _ := d.objects[num].Value.(pdfDict)
		id := dictIdentity(e)
		if !d.structElement(e) || seen[id] {
			continue
		}
		seen[id] = true
		page := 0
		for above, n := e, 0; n < structDepth && page == 0; n++ {
			above, _ = resolveRefToDict(d.objects, above["/P"])
			if ref, ok := above["/Pg"].(pdfRef); ok {
				page = ref.Num
			}
		}
		path, marked = append(path[:0], step{id, e}), 0
		walk(e, page, 0)
		if _, found := hit[id]; found {
			up(e["/P"])
		}
	}

	// The entry of the parent tree goes with the last reference.
	for num := range undrawn {
		if st, ok := resolveRef(d.objects, pdfRef{Num: num}).(*pdfStream); ok && !referred[num] {
			if key, ok := resolveRef(d.objects, st.Dict["/StructParent"]).(int); ok {
				d.goneRecord().keys[key] = true
			}
		}
	}

	for _, e := range hit {
		for _, key := range redactedText {
			if v, has := e[key]; has {
				d.unlink(v)
				delete(e, key)
			}
		}
	}
}

// structElement reports whether a dictionary is a structure element: it has
// a structure type and a parent. An action, a page label, a transition have
// /S too.
func (d *Document) structElement(e pdfDict) bool {
	if _, named := resolveRef(d.objects, e["/S"]).(pdfName); !named {
		return false
	}
	if kind := dictGetName(e, "/Type"); kind != "" && kind != "/StructElem" {
		return false
	}
	_, has := resolveRefToDict(d.objects, e["/P"])
	return has
}

// movedOn returns the changed copy a page draws in place of a form. With no
// page known (0), any page's copy is taken: the form is not to stay in the
// file for the tree alone.
func (m *redactMarks) movedOn(page, form int) (int, bool) {
	if page != 0 {
		id, ok := m.moved[page][form]
		return id, ok
	}
	for _, p := range slices.Sorted(maps.Keys(m.moved)) {
		if id, ok := m.moved[p][form]; ok {
			return id, true
		}
	}
	return 0, false
}

// undrawnOn reports whether a page no longer draws an object it drew; with
// no page known (0), whether any page does not.
func (m *redactMarks) undrawnOn(page, num int) bool {
	if page != 0 {
		return m.undrawn[page][num]
	}
	for _, nums := range m.undrawn {
		if nums[num] {
			return true
		}
	}
	return false
}

// eachNumber calls fn for every pair of a number tree.
func (d *Document) eachNumber(node pdfDict, fn func(key int, v pdfValue), seen map[string]bool, depth int) {
	nums, _ := resolveRefToArray(d.objects, node["/Nums"])
	for i := 0; i+1 < len(nums); i += 2 {
		if key, ok := resolveRef(d.objects, nums[i]).(int); ok {
			fn(key, nums[i+1])
		}
	}
	kids, _ := resolveRefToArray(d.objects, node["/Kids"])
	for _, kid := range kids {
		sub, ok := resolveRefToDict(d.objects, kid)
		if id := dictIdentity(sub); ok && depth < treeDepth && !seen[id] {
			seen[id] = true
			d.eachNumber(sub, fn, seen, depth+1)
		}
	}
}
