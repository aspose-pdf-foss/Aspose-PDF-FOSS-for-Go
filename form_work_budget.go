// SPDX-License-Identifier: MIT

package asposepdf

// maxFormWorkOps bounds the content operators one walk of a page runs inside
// nested Form XObjects (and, for the renderer, tiling cells and Type3 glyph
// procedures). Such a walk re-runs a form's content at every placement, as
// drawing does, so a file of a few kilobytes whose forms each draw the next
// one ten times grows tenfold per level up to the depth cap (pdf-go-u2lc,
// a follow-up to pdf-go-wa32). Once spent, the walk stops descending into
// forms and keeps the rest of the page. Ordinary pages stay below it: on
// 2,407 corpus documents the most any page used was 1.9 million (rendering)
// and 0.8 million (text, images, paths), a large form drawn once.
//
// A variable only so tests can lower it.
var maxFormWorkOps = 4_000_000

// maxDashRuns bounds the dashes the lines of one render are cut into: a
// line of 200 units dashed every 1/40,000 unit made four million, 1.8 GB
// (GHSA-v53f-qf8p-f9r4), and each dash takes about a kilobyte to stroke.
// Past it a line is drawn solid. A variable only so
// tests can lower it.
var maxDashRuns = 1 << 18

// formWorkBudget is one walk's allowance of maxFormWorkOps, shared by the
// recursion (and by a renderer's sub-renderers). A nil budget is unlimited.
type formWorkBudget struct {
	left   int
	dashes int                       // what is left of maxDashRuns
	ops    map[formOpsKey]formOpsVal // parsed forms, by stream (formOps)
}

func newFormWorkBudget() *formWorkBudget {
	return &formWorkBudget{left: maxFormWorkOps, dashes: maxDashRuns}
}

// spendDashes charges the dashes a line is to be cut into and reports
// whether it may be; one refused is drawn solid.
func (b *formWorkBudget) spendDashes(n float64) bool {
	if b == nil {
		return true
	}
	if !(n <= float64(b.dashes)) {
		return false
	}
	b.dashes -= int(n)
	return true
}

// exhausted reports whether nothing is left, so a walk can skip a form
// before parsing its content.
func (b *formWorkBudget) exhausted() bool {
	return b != nil && b.left <= 0
}

// spend charges n operators and reports whether they may run. A charge that
// does not fit is refused and exhausts the budget, so the walk stops
// descending from there on.
func (b *formWorkBudget) spend(n int) bool {
	if b == nil {
		return true
	}
	if n > b.left {
		b.left = 0
		return false
	}
	b.left -= n
	return true
}

// formOpsKey identifies a form's parsed content in the cache: strict walks
// skip a form whose data does not decode, the others read it as stored.
type formOpsKey struct {
	s      *pdfStream
	strict bool
}

type formOpsVal struct {
	ops []contentOp
	err error
}

// formOps returns the parsed content of a form (or tiling cell, Type3 glyph
// procedure) for this walk, decoding and parsing it once however often it is
// drawn. Each placement decoded it again, up to 1 GiB, and parsed it again:
// a kilobyte of "/X Do" over a form of white space, which charges nothing to
// the operator budget, took 10 GB (GHSA-6246-g7hc-m9qm point 3). With strict
// a form whose data does not decode is an error; otherwise it is read as
// stored, as decodedStreamData does.
func (b *formWorkBudget) formOps(s *pdfStream, strict bool) ([]contentOp, error) {
	parse := func() ([]contentOp, error) {
		data := s.Data
		if !s.Decoded {
			if strict {
				d, err := decodeStream(s.Dict, s.Data)
				if err != nil {
					return nil, err
				}
				data = d
			} else {
				data = decodedStreamData(s)
			}
		}
		return parseContentStream(data)
	}
	if b == nil {
		return parse()
	}
	key := formOpsKey{s, strict}
	if v, ok := b.ops[key]; ok {
		return v.ops, v.err
	}
	ops, err := parse()
	if b.ops == nil {
		b.ops = map[formOpsKey]formOpsVal{}
	}
	b.ops[key] = formOpsVal{ops, err}
	return ops, err
}
