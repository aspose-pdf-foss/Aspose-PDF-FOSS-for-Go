// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"math"
	"strings"
	"unicode"
)

// ApplyTextChanges draws the edits made to text fragments onto their pages:
// fragments found by a TextFragmentAbsorber or drawn by a TextBuilder whose
// Text, Position, TextState or segments changed since. The old glyphs are
// removed by position (as ReplaceText removes a match) and the fragment is
// drawn again from its current state: the whole fragment when its text,
// position, own state or segments changed, else only the segments whose
// state changed, each at its place. Unchanged fragments cost nothing: they
// are compared in place, without allocating.
//
// Every writer (WriteTo, Save, WriteToLinearized, WriteIncremental, the
// exporters, the renderers, and the operations building documents from
// pages: Split, Extract, Append, NUp, Booklet, NewPdfPageStamp, ImportForm)
// calls it first, so edits reach the output without calling it; call it to
// read the page back before saving, and before rendering pages from several
// goroutines (applying changes the document). The operations that rewrite
// page content (ReplaceText, ApplyRedactions, ConvertToGrayscale,
// ConvertDeviceCMYKToRGB, FlattenTransparency, AutoTag, RemoveAllText,
// MarkupParagraph.SetText, AbsorbedTextParagraph.SetHorizontalAlignment,
// ImageInfo.Remove, ResizeContents, Sanitize, ConvertToPDFA, ConvertToPDFUA,
// TableAbsorber.Remove and Replace) and TextFragmentAbsorber visits call it
// first too. Applying is idempotent. Neither applying nor a visit may run
// concurrently with other calls on the document. An
// incremental signature (an already signed document, SignOptions.Incremental)
// cannot carry pending edits: Save refuses then. Mirrors the effect of
// setting TextFragment.Text or TextFragment.TextState in Aspose.PDF for .NET,
// which changes the page at once.
//
// A segment whose Position changed is drawn at its new place (a drawn
// fragment is redrawn whole, so the segments following on from it move too).
// Setting Text on a found fragment replaces its segments with one in the
// first segment's state; a change to the fragment's TextState applies field
// by field to every segment. A changed fragment that cannot be edited (on a
// rotated baseline, a match across pages, a line of a paragraph, text on a
// form canvas, a page whose content was rewritten as a whole after the
// fragment was found, text an earlier edit replaced, or text another changed
// fragment covers too) makes the call fail, naming its page and text, before
// any page changes; so does one whose old glyphs the content rewriter cannot
// place (a font with unknown glyph positions on the page) or whose new text
// no font covers. Found text is drawn again in the page's own font when that
// font shows the new text (a style it lacks is emulated: bold as fill and
// stroke, italic as a slant), else in the Standard-14 face of its family,
// else that family by name, as ReplaceText chooses; a found segment whose
// text, position, font, size and spacing are unchanged keeps every glyph
// where it was, so a change of colour, background, decoration or style does
// not move the text.
// Edited right-to-left text keeps its right edge unless Position changed.
// A fragment drawn by a TextBuilder takes the background box and link it
// was drawn with along when redrawn; a found fragment's background and links
// are the page's and stay. Text that was changed or removed takes along what
// marked content and the structure tree carry for it, as in
// (*Page).ReplaceText; text only drawn in another colour, style or place
// leaves that as it is. A document carrying a revision appended in memory
// (AddValidationInfo) is written as it is, so edits to it are refused too.
func (d *Document) ApplyTextChanges() error {
	defer d.holdDecoded().release()
	var plans []*textEditPlan
	var fonts *replaceFonts
	// Planning may embed a fallback font; a refusal takes it out again, so
	// a refused call leaves the document as it was.
	planNext, planFonts := d.nextID, len(d.embeddedFonts)
	refuse := func(err error) error {
		for id := range d.objects {
			if id >= planNext {
				delete(d.objects, id)
			}
		}
		d.nextID = planNext
		d.embeddedFonts = d.embeddedFonts[:planFonts]
		return err
	}
	for _, f := range d.boundFragments {
		if b := f.bind; b == nil || b.page == nil || b.snap.matches(f, b.found) {
			continue
		}
		if fonts == nil {
			fonts = newReplaceFonts(nil)
		}
		pl, err := d.planTextEdit(f, fonts)
		if err != nil {
			return refuse(err)
		}
		if pl != nil {
			plans = append(plans, pl)
		}
	}
	if len(plans) == 0 {
		return nil
	}

	// Group by page, keeping the order fragments were bound in.
	var order []int
	byPage := map[int][]*textEditPlan{}
	for _, pl := range plans {
		if _, ok := byPage[pl.page]; !ok {
			order = append(order, pl.page)
		}
		byPage[pl.page] = append(byPage[pl.page], pl)
	}
	// A text change re-wrapping its paragraph (WholeWordsHyphenation)
	// removes and redraws the whole paragraph, once for every change in it.
	for _, idx := range order {
		if err := d.planReflows(idx, byPage[idx], fonts); err != nil {
			return refuse(err)
		}
	}
	// Two changed fragments whose old text overlaps (the same words found
	// twice, a line and a word in it) cannot both be redrawn: the second
	// would describe text the first replaces.
	for _, idx := range order {
		pls := byPage[idx]
		for i := range pls {
			for j := i + 1; j < len(pls); j++ {
				if bandsConflict(pls[i].regions, pls[j].regions) {
					return refuse(fmt.Errorf("apply text changes: page %d: %s and %s: cannot both be edited: their text overlaps", idx+1, pls[i].name, pls[j].name))
				}
			}
		}
	}
	// Removal goes by glyph band: a glyph of text left as it was (small
	// print set under a drop cap's baseline) can lie in a changed
	// fragment's band and would go with it. Such an edit is refused.
	for _, idx := range order {
		p, err := d.Page(idx + 1)
		if err != nil {
			return refuse(fmt.Errorf("apply text changes: page %d: %w", idx+1, err))
		}
		glyphs, err := d.pageEditGlyphs(p)
		if err != nil {
			return refuse(fmt.Errorf("apply text changes: page %d: %w", idx+1, err))
		}
		for _, pl := range byPage[idx] {
			if pl.boxRegions || pl.group != nil {
				continue
			}
			if n := glyphsIn(glyphs, pl.regions); n > pl.ownGlyphs() {
				return refuse(pl.errorf("cannot be edited: removing it would also remove other text on the page, set over or under it"))
			}
		}
	}
	pageNames := func(idx int) string {
		names := make([]string, len(byPage[idx]))
		for i, pl := range byPage[idx] {
			names[i] = pl.name
		}
		return strings.Join(names, ", ")
	}

	// Text the content rewriter cannot place (a font with unknown glyph
	// positions) is refused here, before any page changes: the page-level
	// rewrite is run on the page's content without keeping the result.
	//
	// Text drawn again as it was, in another colour or place, is removed
	// apart from text that is replaced: only the latter takes what the
	// structure tree and the marked content have of it.
	type removal struct{ regions, hidden, keep []QuadPoint }
	removals := map[int]*struct{ redrawn, replaced removal }{}
	for _, idx := range order {
		var regions []QuadPoint
		both := &struct{ redrawn, replaced removal }{}
		for _, pl := range byPage[idx] {
			r := &both.redrawn
			if pl.oldText != nil {
				r = &both.replaced
			}
			regions = append(regions, pl.regions...)
			r.regions = append(r.regions, pl.regions...)
			// A paragraph re-wrapped or laid out takes its spaces with it.
			if pl.keepSpace && pl.group == nil && pl.lay == nil {
				r.keep = append(r.keep, pl.regions...)
			}
			r.hidden = append(r.hidden, pl.hiddenOnly...)
		}
		removals[idx] = both
		p, err := d.Page(idx + 1)
		if err != nil {
			return refuse(fmt.Errorf("apply text changes: page %d: %w", idx+1, err))
		}
		if err := checkTextRemovable(p, regions); err != nil {
			return refuse(fmt.Errorf("apply text changes: page %d: %s: cannot be edited: %w", idx+1, pageNames(idx), err))
		}
	}

	shiftedOn := map[int][]QuadPoint{}
	tx := d.beginTextEdit(order)
	// A rollback also takes out what planning loaded (a fallback font).
	tx.nextID, tx.fonts = planNext, planFonts
	// The structure tree is changed once every page is done: a rollback
	// finds it as it was.
	done := d.recordRemovals()
	defer d.stopRecording()
	var old []int
	for _, idx := range order {
		p, err := d.Page(idx + 1)
		if err != nil {
			tx.rollback()
			return fmt.Errorf("apply text changes: page %d: %w", idx+1, err)
		}
		bgs := map[int]bool{}
		for _, pl := range byPage[idx] {
			pl.p = p
			for _, own := range pl.removed {
				if own.bg != 0 {
					bgs[own.bg] = true
				}
			}
			d.redacting.replaces(p.pageObj().Num, pl.oldText...)
		}
		old = append(old, p.replacedRefs()...)
		// Every region on the page is stripped before anything is drawn,
		// so one fragment's new text is not removed with another's old.
		data, err := p.contentStreams()
		if r := removals[idx].redrawn; err == nil && len(r.regions) > 0 {
			data, err = stripText(p, data, removeQuads(r.regions, r.keep), r.hidden, r.keep, true)
			// The copies of forms made here may be copied again below.
			old = append(old, formGraphRefs(d.objects, p.pageResources())...)
		}
		if r := removals[idx].replaced; err == nil && len(r.regions) > 0 {
			data, err = stripText(p, data, removeQuads(r.regions, r.keep), r.hidden, r.keep, false)
		}
		if err == nil {
			data, err = removeTextBackgrounds(data, bgs)
		}
		if err == nil {
			var bands []QuadPoint
			data, bands, err = applyLineShifts(p, data, byPage[idx])
			shiftedOn[idx] = bands
		}
		if err == nil {
			err = replacePageContents(p, data)
		}
		if err != nil {
			tx.rollback()
			return fmt.Errorf("apply text changes: page %d: %s: remove the old text: %w", idx+1, pageNames(idx), err)
		}
		for _, pl := range byPage[idx] {
			err := p.appendToContentStream([]byte(textEditTag + " BMC\n"))
			if err == nil {
				err = pl.draw(p)
			}
			if err == nil {
				err = p.appendToContentStream([]byte("EMC\n"))
			}
			if err != nil {
				tx.rollback()
				return pl.errorf("draw: %w", err)
			}
		}
	}
	for _, pl := range plans {
		pl.commit()
	}
	// The other fragments bound on an edited page still describe the page
	// unless this apply stripped their text or drew over it: those are
	// carried to the new generation, the ones overlapping a stripped region
	// or newly drawn text stay on the old one, so changing them later is
	// refused instead of redrawing text that is gone (or bringing it back)
	// or removing the new glyphs inside their box.
	edited := map[*TextFragment]bool{}
	for _, pl := range plans {
		edited[pl.f] = true
	}
	// touched holds the glyph bands of what was removed and drawn, whose
	// baselines are checked against a binding's band as well; boxes holds
	// regions with no baseline (moved lines, paragraph layouts), checked
	// against a binding's baselines only.
	type touchedRegions struct{ bands, boxes []QuadPoint }
	strippedOn := map[*pdfObject]touchedRegions{}
	for _, idx := range order {
		tr := touchedRegions{boxes: append([]QuadPoint(nil), shiftedOn[idx]...)}
		for _, pl := range byPage[idx] {
			if pl.boxRegions {
				tr.boxes = append(tr.boxes, pl.regions...)
			} else {
				tr.bands = append(tr.bands, pl.regions...)
			}
			if pl.bandsWhole != nil {
				tr.bands = append(tr.bands, pl.bandsWhole...)
			} else {
				tr.boxes = append(tr.boxes, pl.drawnWhole...)
			}
			for k, q := range pl.drawnSeg {
				if k < len(pl.bandsSeg) && pl.bandsSeg[k] != nil {
					tr.bands = append(tr.bands, pl.bandsSeg[k]...)
				} else {
					tr.boxes = append(tr.boxes, q...)
				}
			}
		}
		strippedOn[d.pages[idx]] = tr
	}
	for _, s := range tx.pages {
		now := s.obj.contentGen
		stripped := strippedOn[s.obj]
		for _, f := range d.boundFragments {
			b := f.bind
			if b == nil || b.obj != s.obj || b.gen != s.gen {
				continue
			}
			own := b.removal()
			if edited[f] || !(bandsConflict(own, stripped.bands) || baselinesIn(own, stripped.boxes)) {
				b.gen = now
			}
		}
	}
	done(false, func() { d.dropReplaced(old) })
	return nil
}

// quadsOverlap reports whether a box of one list overlaps a box of the
// other by more than a hairline (boxes that only touch, as neighbouring
// words' do, do not overlap).
func quadsOverlap(a, b []QuadPoint) bool {
	const eps = 0.01
	for _, qa := range a {
		ra := quadBounds(qa)
		for _, qb := range b {
			rb := quadBounds(qb)
			if math.Min(ra.URX, rb.URX)-math.Max(ra.LLX, rb.LLX) > eps &&
				math.Min(ra.URY, rb.URY)-math.Max(ra.LLY, rb.LLY) > eps {
				return true
			}
		}
	}
	return false
}

// textChangesPending reports whether a bound fragment changed since it was
// drawn, found or last applied.
func (d *Document) textChangesPending() bool {
	for _, f := range d.boundFragments {
		if b := f.bind; b != nil && b.page != nil && !b.snap.matches(f, b.found) {
			return true
		}
	}
	return false
}

// checkTextRemovable reports an error when the content rewriter refuses the
// page's text (a font whose glyph positions are unknown), without changing
// the page.
func checkTextRemovable(p *Page, regions []QuadPoint) error {
	data, err := p.contentStreams()
	if err != nil {
		return err
	}
	res := p.pageResources()
	fontMap := resolveFontResources(p.doc.objects, res)
	if _, err := rewriteTextOperatorsInStream(data, regions, fontMap, p.doc.objects, res, nil); err != nil {
		return fmt.Errorf("the positions of the page's glyphs are unknown: %w", err)
	}
	return nil
}

// textEditTx remembers what drawing changes on the pages an edit touches,
// so a failure part way through leaves the document as it was.
type textEditTx struct {
	d      *Document
	nextID int
	fonts  int // len(d.embeddedFonts) to restore
	pages  []savedPageKeys
}

type savedPageKeys struct {
	obj  *pdfObject
	gen  int
	dict pdfDict
	vals map[string]pdfValue
	has  map[string]bool
}

var textEditPageKeys = []string{"/Contents", "/Resources", "/Annots"}

func (d *Document) beginTextEdit(pages []int) *textEditTx {
	tx := &textEditTx{d: d, nextID: d.nextID, fonts: len(d.embeddedFonts)}
	for _, idx := range pages {
		o := d.pages[idx]
		pd, ok := o.Value.(pdfDict)
		if !ok {
			continue
		}
		s := savedPageKeys{obj: o, gen: o.contentGen, dict: pd, vals: map[string]pdfValue{}, has: map[string]bool{}}
		for _, k := range textEditPageKeys {
			v, ok := pd[k]
			s.vals[k], s.has[k] = v, ok
		}
		tx.pages = append(tx.pages, s)
	}
	return tx
}

// rollback restores the page keys and content generations, deletes every
// object created since and forgets the cached page views (their content and
// annotation caches).
func (tx *textEditTx) rollback() {
	for _, s := range tx.pages {
		for _, k := range textEditPageKeys {
			if s.has[k] {
				s.dict[k] = s.vals[k]
			} else {
				delete(s.dict, k)
			}
		}
		s.obj.contentGen = s.gen
	}
	for id := range tx.d.objects {
		if id >= tx.nextID {
			delete(tx.d.objects, id)
		}
	}
	tx.d.nextID = tx.nextID
	tx.d.embeddedFonts = tx.d.embeddedFonts[:tx.fonts]
	for _, p := range tx.d.pageCache {
		if p != nil {
			p.contentsBounded = false
			p.annotations = nil
		}
	}
}

// textEditPlan is one changed fragment: what to remove and what to draw.
type textEditPlan struct {
	f       *TextFragment
	page    int    // index in d.pages
	name    string // `page N: fragment "old" (new text "new")`, for errors
	regions []QuadPoint
	// oldText is the text of a fragment whose text changed, and of its
	// segments; nil for one drawn again with the text it had.
	oldText []string
	// boxRegions marks regions that are text boxes, not glyph bands (a
	// binding recorded without bands).
	boxRegions bool
	// keepSpace: the fragment's old text has no white space, so the white
	// space its regions reach is a neighbour's (OCR words overlap at their
	// ends, a space set over the next word's first glyph) and stays.
	keepSpace bool
	// hiddenOnly are boxes whose glyphs go only where the clip hides them
	// (fragmentBinding.full).
	hiddenOnly []QuadPoint

	// whole redraws the fragment from tmp; else segs lists the segments
	// redrawn, each from its own one-segment fragment.
	whole bool
	tmp   *TextFragment
	place []Position // where tmp's segments given a position go
	segs  []int
	one   []*TextFragment

	drawnWhole []QuadPoint
	drawnSeg   [][]QuadPoint
	// bandsWhole and bandsSeg are the glyph bands of what was drawn
	// (nil for a paragraph layout, which records boxes only).
	bandsWhole []QuadPoint
	bandsSeg   [][]QuadPoint
	ownWhole   []ownedPiece
	ownSeg     [][]ownedPiece

	// removed is what the old drawing owned besides its glyphs (background
	// boxes, links), removed with it; p is the page drawn on.
	removed []ownedPiece
	p       *Page

	// adj and lay are the fragment's ReplaceOptions for a text change
	// (text_apply_replace.go); snap is the fragment as bound.
	adj  ReplaceAdjustment
	lay  *replaceLayout
	snap fragmentSnapshot
	// reflow is the text change a found fragment's WholeWordsHyphenation
	// re-wraps its paragraph with (pdf-go-1vv8); group is the paragraph,
	// drawn by its first plan (leader).
	reflow *reflowEdit
	group  *reflowGroup
	leader bool
}

func (pl *textEditPlan) errorf(format string, args ...any) error {
	return fmt.Errorf("apply text changes: page %d: %s: %w", pl.page+1, pl.name, fmt.Errorf(format, args...))
}

// fragmentName names a fragment in errors by the text it was found or drawn
// with, and its new text when that changed.
func fragmentName(f *TextFragment) string {
	if old := f.bind.snap.text; f.Text != old {
		return fmt.Sprintf("fragment %q (new text %q)", old, f.Text)
	}
	return fmt.Sprintf("fragment %q", f.bind.snap.text)
}

// planTextEdit returns the plan for a changed fragment f, nil when f is
// unchanged or its page is gone, or an error when f cannot be edited.
// Nothing is changed on the page.
func (d *Document) planTextEdit(f *TextFragment, fonts *replaceFonts) (*textEditPlan, error) {
	b := f.bind
	snap := b.snap
	found := b.found
	cur := snapshotOf(f)
	textChanged := f.Text != snap.text
	whole := textChanged || f.Position != snap.position || !sameState(f.TextState, snap.state) ||
		len(cur.segments) != len(snap.segments)
	if !whole {
		for i := range cur.segments {
			if cur.segments[i].text != snap.segments[i].text || cur.segments[i].link != snap.segments[i].link {
				whole = true
				break
			}
			// A moved segment of a drawn fragment moves the segments
			// following on from it too: the whole fragment is redrawn.
			if !found && cur.segments[i].pos != snap.segments[i].pos {
				whole = true
				break
			}
		}
	}
	var changedSegs []int
	if !whole {
		for i := range cur.segments {
			if !sameState(cur.segments[i].state, snap.segments[i].state) || cur.segments[i].pos != snap.segments[i].pos {
				changedSegs = append(changedSegs, i)
			}
		}
		if len(changedSegs) == 0 {
			return nil, nil
		}
	}

	idx := -1
	for i, o := range d.pages {
		if o == b.obj {
			idx = i
			break
		}
	}
	pl := &textEditPlan{f: f, page: idx, whole: whole, name: fragmentName(f)}
	switch {
	case b.page.obj != nil:
		return nil, fmt.Errorf("apply text changes: %s: drawn on a form canvas, not a page", pl.name)
	case idx < 0:
		return nil, nil // its page was removed from the document
	case b.noEdit != "":
		return nil, pl.errorf("cannot be edited: %s", b.noEdit)
	case b.gen != b.obj.contentGen:
		return nil, pl.errorf("cannot be edited: page content was rewritten after the fragment was found")
	case d.revisionAppended:
		return nil, pl.errorf("cannot be edited: the document carries a revision appended in memory (AddValidationInfo) and is written as it is; save it, reopen and edit")
	}

	perSegment := len(b.drawn) == len(snap.segments)
	if !whole && !perSegment {
		pl.whole = true
	}

	// segState is segment i's state with the edits applied: for a found
	// fragment its own explicit state plus every field of the fragment's
	// state that changed; for an authored one its own (inheriting) state.
	// Always a copy: no colour is shared with the caller's fragment.
	segState := func(s *TextSegment) TextState {
		if found {
			return copyState(applyStateDiff(s.TextState, snap.state, f.TextState))
		}
		return copyState(s.TextState)
	}

	was, now := []string{snap.text}, []string{f.Text}
	for _, s := range snap.segments {
		was = append(was, s.text)
	}
	for _, s := range cur.segments {
		now = append(now, s.text)
	}
	if textChanged || strings.Join(was[1:], "") != strings.Join(now[1:], "") {
		pl.oldText = was
	}

	owned := len(b.owned) == len(b.drawn)
	pl.snap = snap
	pl.boxRegions = len(b.bands) != len(b.drawn) || b.bands == nil
	pl.keepSpace = !strings.ContainsFunc(snap.text, unicode.IsSpace)
	if pl.whole && textChanged {
		adj, lay, err := replaceAdjustment([]ReplaceOptions{f.ReplaceOptions})
		if err != nil {
			return nil, pl.errorf("%w", err)
		}
		pl.adj, pl.lay = adj, lay
		if rot := snap.state.Rotation; math.Abs(rot) > 1 && (adj != ReplaceAdjustmentNone || lay != nil) {
			return nil, pl.errorf("cannot be edited with %s: text on a rotated baseline (%.0f degrees)", adjustmentName(adj), rot)
		}
	}
	if pl.whole {
		pl.regions = append(pl.regions, b.removal()...)
		pl.hiddenOnly = append(pl.hiddenOnly, b.full...)
		if owned {
			pl.removed = append(pl.removed, b.owned...)
		}
		// The fragment's link stays on the fragment (segments keep only
		// their own), so a later change to it is still seen.
		tmp := &TextFragment{Position: f.Position, Hyperlink: f.Hyperlink}
		if !found {
			tmp.TextState = copyState(f.TextState)
		}
		switch {
		case textChanged && len(f.Segments) > 0:
			tmp.Segments = []*TextSegment{{Text: f.Text, TextState: segState(f.Segments[0]), Hyperlink: f.Segments[0].Hyperlink}}
		case textChanged || len(f.Segments) == 0:
			if found {
				// No segments left (an emptied fragment): the fragment's
				// own state is its first segment's.
				tmp.Segments = []*TextSegment{{Text: f.Text, TextState: copyState(f.TextState)}}
			} else {
				tmp.Text = f.Text
			}
		default:
			for i, s := range f.Segments {
				ts := &TextSegment{Text: s.Text, TextState: segState(s), Hyperlink: s.Hyperlink}
				if found && f.Position == snap.position && i < len(snap.segments) {
					ts.glyphX = keptGlyphs(s, ts.TextState, snap.segments[i])
				}
				tmp.Segments = append(tmp.Segments, ts)
			}
		}
		// Segments given a position of their own are drawn there; the
		// first one's starts the fragment unless its Position changed.
		place := f.explicitPositions()
		if len(tmp.Segments) != len(place) {
			place = place[:min(len(place), 1)]
		}
		for i, ts := range tmp.Segments {
			// A segment redrawn glyph by glyph stays on its own baseline.
			if i > 0 && i < len(place) && ts.glyphX != nil {
				place[i] = Position{XIndent: f.Segments[i].Position.XIndent, YIndent: snap.segments[i].pos.YIndent}
			}
		}
		if len(place) > 0 && place[0] != (Position{}) && f.Position == snap.position {
			tmp.Position = place[0]
		}
		pl.place = place
		if err := d.prepareDrawing(tmp, found, fonts, &snap, b.noChar); err != nil {
			return nil, pl.errorf("%w", err)
		}
		// The line's own direction counts only when ReplaceOptions fit the
		// new text in (as ReplaceText does); a plain edit keeps the rule it
		// had: its old text's direction.
		rtlEdge := bidiBaseLevel(snap.text, false) == 1 ||
			((pl.adj != ReplaceAdjustmentNone || pl.lay != nil) && (pl.rtl() || bidiBaseLevel(f.Text, false) == 1))
		if found && tmp.Position == snap.position && rtlEdge {
			// Right-to-left text keeps its right edge on its line.
			if err := keepRightEdge(tmp, b.drawn, snap); err != nil {
				return nil, pl.errorf("%w", err)
			}
		}
		pl.tmp = tmp
		if found && pl.lay != nil && pl.lay.reflow {
			e := &reflowEdit{}
			full := b.full
			if full == nil {
				full = b.drawn
			}
			for _, q := range full {
				e.rects = append(e.rects, quadBounds(q))
			}
			for _, s := range tmp.segmentsToDraw() {
				if s.Text != "" {
					e.runs = append(e.runs, reflowRun{text: s.Text, st: s.TextState.resolved(), edit: true})
				}
			}
			pl.reflow = e
		}
		return pl, nil
	}

	for _, i := range changedSegs {
		s := f.Segments[i]
		pos := snap.segments[i].pos
		if s.Position != pos {
			pos = s.Position // the segment was moved
		}
		pl.regions = append(pl.regions, b.removal()[i])
		if b.full != nil {
			pl.hiddenOnly = append(pl.hiddenOnly, b.full[i])
		}
		if owned {
			pl.removed = append(pl.removed, b.owned[i])
		}
		one := &TextFragment{Position: pos, Hyperlink: f.Hyperlink,
			Segments: []*TextSegment{{Text: s.Text, TextState: segState(s), Hyperlink: s.Hyperlink}}}
		if found && s.Position == snap.segments[i].pos {
			one.Segments[0].glyphX = keptGlyphs(s, one.Segments[0].TextState, snap.segments[i])
		}
		if !found {
			one.TextState = copyState(f.TextState)
		}
		if err := d.prepareDrawing(one, found, fonts, &snap, b.noChar); err != nil {
			return nil, pl.errorf("%w", err)
		}
		pl.segs = append(pl.segs, i)
		pl.one = append(pl.one, one)
	}
	return pl, nil
}

// keptGlyphs returns the glyph positions a found segment s is redrawn at,
// st being its state with the edits applied: where they were, when its text
// and position are unchanged and so is everything that sets its glyphs'
// advances (font, size, spacing, scaling); a change of colour, background,
// decoration or style keeps every glyph in its place. Nil otherwise.
func keptGlyphs(s *TextSegment, st TextState, was segmentSnapshot) []float64 {
	o := was.state
	if s.Text != was.text || s.Position != was.pos || st.Font != o.Font || st.FontSize != o.FontSize ||
		st.CharacterSpacing != o.CharacterSpacing || st.WordSpacing != o.WordSpacing ||
		st.HorizontalScaling != o.HorizontalScaling || st.Rotation != o.Rotation {
		return nil
	}
	if _, _, ok := glyphSpan(s.glyphX, s.Text); !ok {
		return nil
	}
	return s.glyphX
}

// keepRightEdge moves tmp's start so its text ends where the old text's
// first line ended (the right edge of the quads drawn on the first baseline).
func keepRightEdge(tmp *TextFragment, drawn []QuadPoint, snap fragmentSnapshot) error {
	// Along the baseline: on rotated text its far end is not the right
	// edge on the page (pdf-go-0g79).
	segs := tmp.segmentsToDraw()
	angle := tmp.TextState.resolved().angle()
	if len(segs) > 0 {
		angle = segs[0].TextState.resolved().angle()
	}
	sin, cos := math.Sincos(angle * math.Pi / 180)
	x0, y0 := snap.position.XIndent, snap.position.YIndent
	far, ok := 0.0, false
	for i, q := range drawn {
		if i < len(snap.segments) {
			p := snap.segments[i].pos
			if math.Abs(-(p.XIndent-x0)*sin+(p.YIndent-y0)*cos) > 0.01 {
				continue // a segment on another line
			}
		}
		for _, c := range [4][2]float64{{q.X1, q.Y1}, {q.X2, q.Y2}, {q.X3, q.Y3}, {q.X4, q.Y4}} {
			if t := (c[0]-x0)*cos + (c[1]-y0)*sin; !ok || t > far {
				far, ok = t, true
			}
		}
	}
	if !ok {
		return nil
	}
	w := 0.0
	for _, s := range segs {
		sw, err := s.TextState.MeasureString(s.Text)
		if err != nil {
			return err
		}
		w += sw
	}
	tmp.Position.XIndent = x0 + (far-w)*cos
	tmp.Position.YIndent = y0 + (far-w)*sin
	return nil
}

// prepareDrawing resolves the fonts tmp's segments are drawn in. Fonts found
// on the page (documentFont) are not drawable as they are; drawingFont picks
// one.
func (d *Document) prepareDrawing(tmp *TextFragment, found bool, fonts *replaceFonts, snap *fragmentSnapshot, noChar NoCharacterAction) error {
	if len(tmp.Segments) == 0 {
		f, err := d.drawingFont(tmp.TextState, tmp.Text, fonts, snap, noChar)
		if err != nil {
			return err
		}
		tmp.TextState.Font = f
		return nil
	}
	if !found {
		f, err := d.drawingFont(tmp.TextState, "", fonts, snap, noChar)
		if err != nil {
			return err
		}
		tmp.TextState.Font = f
	}
	for _, s := range tmp.Segments {
		st := s.TextState
		if !found {
			st = st.inherit(tmp.TextState)
		}
		f, err := d.drawingFont(st, s.Text, fonts, snap, noChar)
		if err != nil {
			return err
		}
		if s.TextState.Font != nil || found {
			s.TextState.Font = f
		}
	}
	return nil
}

// drawingFont is the font text in state st is drawn in when an edited
// fragment is redrawn: a font found on the page is drawn with again when it
// covers text and the style can be had from it (pageFont); else it is
// replaced by the closest Standard-14 face of its family and style, or that
// family by name when the face lacks a character of text (as ReplaceText
// chooses); any other font is used as it is. snap is the fragment as it was
// found (the characters it showed in each font). The single place the
// drawing font of an edit is chosen. noChar other than FontReplace keeps the
// page's font: ThrowException refuses text it cannot show, ReplaceAnyway
// draws it without the characters it has no code for.
func (d *Document) drawingFont(st TextState, text string, fonts *replaceFonts, snap *fragmentSnapshot, noChar NoCharacterAction) (Font, error) {
	var df documentFont
	switch f := st.Font.(type) {
	case documentFont:
		df = f
	case *pageFont:
		df = f.src
	default:
		return st.Font, nil
	}
	// The font the text is drawn in on the page, when it shows the text
	// and the style can be had from it.
	if pf := fonts.pageFont(d, df, snap); pf != nil {
		if _, _, ok := pf.emulatedStyle(st.FontStyle); ok {
			if pf.covers(text) {
				return pf, nil
			}
			// The page's font lacks a character of the new text.
			switch noChar {
			case NoCharacterActionReplaceAnyway:
				return pf, nil
			case NoCharacterActionThrowException:
				return nil, fmt.Errorf("font %s has no glyph for %q, and the edit options forbid replacing it", df.name, pf.missing(text))
			}
		}
	}
	bold, italic := st.FontStyle&FontStyleBold != 0, st.FontStyle&FontStyleItalic != 0
	m := replaceMatch{font: standard14ForFragment(df.name, bold, italic), fontName: df.name, bold: bold, italic: italic}
	if text == "" {
		return m.font, nil
	}
	return fonts.fontFor(d, m, text)
}

// applyStateDiff returns st with every field in which now differs from was
// set to now's value.
func applyStateDiff(st, was, now TextState) TextState {
	if now.Font != was.Font {
		st.Font = now.Font
	}
	if now.FontSize != was.FontSize {
		st.FontSize = now.FontSize
	}
	if now.FontStyle != was.FontStyle {
		st.FontStyle = now.FontStyle
	}
	if !sameColor(now.ForegroundColor, was.ForegroundColor) {
		st.ForegroundColor = copyColor(now.ForegroundColor)
	}
	if !sameColor(now.BackgroundColor, was.BackgroundColor) {
		st.BackgroundColor = copyColor(now.BackgroundColor)
	}
	if !sameColor(now.StrokingColor, was.StrokingColor) {
		st.StrokingColor = copyColor(now.StrokingColor)
	}
	if now.RenderingMode != was.RenderingMode {
		st.RenderingMode = now.RenderingMode
	}
	if now.Underline != was.Underline {
		st.Underline = now.Underline
	}
	if now.StrikeOut != was.StrikeOut {
		st.StrikeOut = now.StrikeOut
	}
	if now.Invisible != was.Invisible {
		st.Invisible = now.Invisible
	}
	if now.CharacterSpacing != was.CharacterSpacing {
		st.CharacterSpacing = now.CharacterSpacing
	}
	if now.WordSpacing != was.WordSpacing {
		st.WordSpacing = now.WordSpacing
	}
	if now.HorizontalScaling != was.HorizontalScaling {
		st.HorizontalScaling = now.HorizontalScaling
	}
	if now.LineSpacing != was.LineSpacing {
		st.LineSpacing = now.LineSpacing
	}
	if now.Rotation != was.Rotation {
		st.Rotation = now.Rotation
	}
	return st
}

// draw draws the plan's text on p (the page's old glyphs already removed).
// Segments with no text draw nothing: an emptied fragment is a deletion.
func (pl *textEditPlan) draw(p *Page) error {
	if pl.group != nil {
		if pl.leader {
			drawn, err := pl.group.lay.draw(p)
			if err != nil {
				return err
			}
			pl.drawnWhole = drawn
		}
		return nil
	}
	if pl.whole {
		pl.place = dropEmptySegments(pl.tmp, pl.place)
		if pl.tmp.Text == "" && len(pl.tmp.Segments) == 0 {
			return nil
		}
		if pl.lay != nil {
			return pl.drawParagraph(p)
		}
		var drawn, bands []QuadPoint
		var owned []ownedPiece
		clip, err := pl.cellClip(p)
		if err != nil {
			return err
		}
		if err := p.clipped(clip, func() (err error) {
			drawn, bands, owned, err = drawFragment(p, pl.tmp, pl.place)
			return err
		}); err != nil {
			return err
		}
		pl.drawnWhole, pl.bandsWhole, pl.ownWhole = drawn, bands, owned
		return nil
	}
	for _, one := range pl.one {
		if one.Segments[0].Text == "" {
			pl.drawnSeg = append(pl.drawnSeg, nil)
			pl.bandsSeg = append(pl.bandsSeg, nil)
			pl.ownSeg = append(pl.ownSeg, nil)
			continue
		}
		drawn, bands, owned, err := drawFragment(p, one, nil)
		if err != nil {
			return err
		}
		pl.drawnSeg = append(pl.drawnSeg, drawn)
		pl.bandsSeg = append(pl.bandsSeg, bands)
		pl.ownSeg = append(pl.ownSeg, owned)
	}
	return nil
}

// dropEmptySegments removes f's segments with no text, and their entries of
// place (the positions given per segment), which it returns.
func dropEmptySegments(f *TextFragment, place []Position) []Position {
	if len(f.Segments) == 0 {
		return place
	}
	kept := f.Segments[:0]
	var keptPlace []Position
	for i, s := range f.Segments {
		if s.Text != "" {
			kept = append(kept, s)
			if i < len(place) {
				keptPlace = append(keptPlace, place[i])
			}
		}
	}
	f.Segments = kept
	return keptPlace
}

// commit records the drawn result on the fragment, removes the links the
// old drawing made and refreshes the snapshot, so a later apply finds nothing
// changed.
func (pl *textEditPlan) commit() {
	f, b := pl.f, pl.f.bind
	for _, own := range pl.removed {
		if own.link != nil && pl.p != nil {
			pl.p.Annotations().Delete(own.link)
		}
	}
	if pl.whole {
		f.Segments = pl.tmp.Segments
		if b.found {
			for _, s := range f.Segments {
				s.TextState = documentFontOf(s.TextState)
			}
		}
		if pl.drawnWhole != nil {
			f.Text = pl.tmp.Text
			f.Position = pl.tmp.Position
		}
		b.drawn, b.bands, b.full = pl.drawnWhole, pl.bandsWhole, nil
		b.placed = placedFlags(pl.place)
		if pl.lay != nil {
			// Laid out as a paragraph: its lines are not this fragment's
			// segments, so it is not edited again (as AppendParagraph's).
			b.noEdit = "text laid out as a paragraph by its ReplaceOptions"
		}
		// What this commit drew is the fragment's, found or drawn: a later
		// edit removes it. A found fragment's original links and boxes
		// were never recorded, so they stay.
		b.owned = pl.ownWhole
	} else {
		for k, i := range pl.segs {
			s := f.Segments[i]
			one := pl.one[k].Segments[0]
			if b.found {
				s.TextState = documentFontOf(one.TextState)
			}
			s.Position, s.Rectangle = one.Position, one.Rectangle
			if q := pl.drawnSeg[k]; len(q) == 1 {
				b.drawn[i] = q[0]
				if len(b.bands) == len(b.drawn) && k < len(pl.bandsSeg) && len(pl.bandsSeg[k]) == 1 {
					b.bands[i] = pl.bandsSeg[k][0]
				}
				if b.full != nil {
					b.full[i] = q[0]
				}
			}
			if b.found && b.owned == nil {
				b.owned = make([]ownedPiece, len(b.drawn))
			}
			if len(b.owned) == len(b.drawn) {
				b.owned[i] = ownedPiece{}
				if o := pl.ownSeg[k]; len(o) == 1 {
					b.owned[i] = o[0]
				}
			}
		}
	}
	if b.found {
		refreshValueFields(f)
	}
	b.snap = snapshotOf(f)
}

// refreshValueFields sets a found fragment's value fields (those
// ExtractTextWithLayout fills) to what was drawn: its first segment's
// font, size and colour, and the extent of its first line.
func refreshValueFields(f *TextFragment) {
	if len(f.Segments) == 0 {
		f.Text, f.Width = "", 0
		return
	}
	var all strings.Builder
	for _, s := range f.Segments {
		all.WriteString(s.Text)
	}
	f.Text = all.String()
	s0 := f.Segments[0]
	st := s0.TextState.resolved()
	f.Y = s0.Position.YIndent
	f.FontSize = st.FontSize
	if st.Font != nil {
		f.FontName = styledFont(st.Font, st.FontStyle).BaseFont()
	}
	if c := st.ForegroundColor; c != nil {
		f.Color = *c
	}
	f.Bold, f.Italic = st.FontStyle&FontStyleBold != 0, st.FontStyle&FontStyleItalic != 0
	left, right := s0.Rectangle.LLX, s0.Rectangle.URX
	for _, s := range f.Segments[1:] {
		if s.Position.YIndent != s0.Position.YIndent {
			continue
		}
		left, right = math.Min(left, s.Rectangle.LLX), math.Max(right, s.Rectangle.URX)
	}
	f.X, f.Width = left, right-left
}

// adjustmentName names a ReplaceOptions adjustment in errors.
func adjustmentName(adj ReplaceAdjustment) string {
	if adj == ReplaceAdjustmentShiftRestOfLine {
		return "ShiftRestOfLine"
	}
	return "a paragraph layout"
}

// removeQuads returns qs without the quads in drop (by value).
func removeQuads(qs, drop []QuadPoint) []QuadPoint {
	if len(drop) == 0 {
		return qs
	}
	skip := map[QuadPoint]int{}
	for _, q := range drop {
		skip[q]++
	}
	var out []QuadPoint
	for _, q := range qs {
		if skip[q] > 0 {
			skip[q]--
			continue
		}
		out = append(out, q)
	}
	return out
}

// editGlyph is where the content rewriter tests a glyph: the middle of
// its advance on the baseline, with its character.
type editGlyph struct {
	x, y float64
	r    rune
}

// editGlyphKey identifies a page's content as the glyph check read it: the
// page, its content generation (whole rewrites) and its /Contents value's
// shape (appends add an entry).
type editGlyphKey struct {
	obj      *pdfObject
	gen      int
	contents string
}

// pageEditGlyphs is editGlyphs of the page's text, kept while the page's
// content stays as it was: an application trying edit after edit on a
// large page, each refused, extracted it again every time.
func (d *Document) pageEditGlyphs(p *Page) ([]editGlyph, error) {
	obj := p.pageObj()
	var key editGlyphKey
	if obj != nil {
		key = editGlyphKey{obj: obj, gen: obj.contentGen}
		if dict, ok := obj.Value.(pdfDict); ok {
			switch c := dict["/Contents"].(type) {
			case pdfRef:
				key.contents = fmt.Sprintf("r%d", c.Num)
			case pdfArray:
				key.contents = fmt.Sprintf("a%d", len(c))
				if len(c) > 0 {
					if r, ok := c[len(c)-1].(pdfRef); ok {
						key.contents += fmt.Sprintf(":%d", r.Num)
					} else {
						key.contents += fmt.Sprintf(":%p", c[len(c)-1])
					}
				}
			}
		}
		if g, ok := d.editGlyphCache[key]; ok {
			return g, nil
		}
	}
	frs, err := p.extractFragments()
	if err != nil {
		return nil, err
	}
	glyphs := editGlyphs(frs)
	if obj != nil {
		if d.editGlyphCache == nil {
			d.editGlyphCache = map[editGlyphKey][]editGlyph{}
		}
		for k := range d.editGlyphCache {
			if k.obj == obj {
				delete(d.editGlyphCache, k)
			}
		}
		d.editGlyphCache[key] = glyphs
	}
	return glyphs, nil
}

// editGlyphs lists the glyphs of frs, white space and glyphs hidden by a
// clip left out.
func editGlyphs(frs []textFragment) []editGlyph {
	var out []editGlyph
	for i := range frs {
		f := &frs[i]
		runes := []rune(f.text.String())
		if len(f.runeX) != len(runes) || len(f.runeY) != len(runes) {
			continue
		}
		for k, r := range runes {
			if unicode.IsSpace(r) || (f.runeHidden != nil && k < len(f.runeHidden) && f.runeHidden[k]) {
				continue
			}
			ex, ey := f.endX, f.endY
			if k+1 < len(runes) {
				ex, ey = f.runeX[k+1], f.runeY[k+1]
			}
			out = append(out, editGlyph{(f.runeX[k] + ex) / 2, (f.runeY[k] + ey) / 2, r})
		}
	}
	return out
}

// glyphsIn counts the glyphs whose centre lies in regions, a glyph drawn
// again over itself (the same character within half a point: a faked bold,
// a shadow) counted once.
func glyphsIn(glyphs []editGlyph, regions []QuadPoint) int {
	// Glyphs counted so far by character and half-point cell: a copy within
	// half a point lies in the same cell or a neighbouring one. Comparing
	// each glyph with every one before it took seconds on one long line
	// (GHSA-6246-g7hc-m9qm point 6).
	type cell struct {
		r    rune
		x, y int64
	}
	at := func(v float64) int64 { return int64(math.Floor(v / 0.5)) }
	seen := map[cell][]editGlyph{}
	n := 0
	for _, g := range glyphs {
		if !pointInAnyQuad(g.x, g.y, regions) {
			continue
		}
		cx, cy := at(g.x), at(g.y)
		dup := false
		for dx := int64(-1); dx <= 1 && !dup; dx++ {
			for dy := int64(-1); dy <= 1 && !dup; dy++ {
				for _, s := range seen[cell{g.r, cx + dx, cy + dy}] {
					if math.Abs(s.x-g.x) <= 0.5 && math.Abs(s.y-g.y) <= 0.5 {
						dup = true
						break
					}
				}
			}
		}
		if !dup {
			k := cell{g.r, cx, cy}
			seen[k] = append(seen[k], g)
			n++
		}
	}
	return n
}

// ownGlyphs is how many glyphs, white space aside, the text the plan
// removes had: the fragment's old text, or the old text of the segments it
// redraws.
func (pl *textEditPlan) ownGlyphs() int {
	count := func(s string) int {
		n := 0
		for _, r := range s {
			if !unicode.IsSpace(r) {
				n++
			}
		}
		return n
	}
	if pl.whole {
		return count(pl.snap.text)
	}
	n := 0
	for _, i := range pl.segs {
		if i < len(pl.snap.segments) {
			n += count(pl.snap.segments[i].text)
		}
	}
	return n
}
