// SPDX-License-Identifier: MIT

package asposepdf

// Pattern-resource pruning after redaction (pdf-go-ifik).
//
// A tiling pattern's cell is its own content stream — it can hold text,
// paths, images — and it is reached from a page only through the page's
// /Resources/Pattern dict, by name, as a fill or stroke colour
// ("/Pattern cs /P0 scn"). When every shape filled with it lies inside a
// redaction region, the path rewriter drops those shapes and the pattern
// never paints anything on the page again — but its object stays
// reachable through /Resources/Pattern, so RemoveUnusedObjects keeps it
// and the cell's content is still in the saved file: the same class of
// leak as pdf-go-ye1z was for Image XObjects.
//
// The name alone is not enough to decide: the path rewriter removes a
// path's construction and painting operators but leaves the colour
// operators before it, so "/P0 scn" survives even when nothing is ever
// painted with /P0 again. drawnWalk therefore tracks the current fill and
// stroke pattern through the graphics state (q/Q, cs/CS, sc/scn/SC/SCN, the
// device-colour operators) and counts a pattern as drawn only when a painting
// operator actually runs under it.
//
// Scope: the /Resources/Pattern of the page, and of each copy redaction makes
// of a Form XObject or an appearance stream. A shape only PARTLY inside a
// region is painted with a copy of the pattern, without what the region hides
// (redact_apply_source.go). The same goes for the graphics states that set a
// soft mask, whose group is content as well. Other resources may list a pattern
// nothing paints with any more, a dictionary several pages share above all: see
// removed_listed.go.

// patternPaintOps are the operators that paint with the current fill
// and/or stroke colour. Do and BI are included because a Form XObject
// inherits the colour (and paints with it), and a stencil image mask
// paints with the current fill colour (ISO 32000-1 §8.9.6.2). Text-showing
// operators paint with it too (in any rendering mode but 3 and 7, which
// are not worth distinguishing for a conservative check).
var patternPaintOps = map[string]bool{
	"f": true, "F": true, "f*": true,
	"S": true, "s": true,
	"B": true, "B*": true, "b": true, "b*": true,
	"Tj": true, "TJ": true, "'": true, "\"": true,
	"Do": true, "BI": true,
}

// prunePagePaints is prunePaints for a page: its annotations' appearance
// streams that have no /Resources paint with its patterns and shadings too.
func prunePagePaints(p *Page, data []byte, resources pdfDict) {
	if resources["/Pattern"] == nil && resources["/Shading"] == nil && resources["/ExtGState"] == nil {
		return
	}
	var heirs []*pdfStream
	coll := p.Annotations()
	for i := 0; i < coll.Count(); i++ {
		ap, _ := resolveRefToDict(p.doc.objects, coll.At(i).annotationBaseRef().dict["/AP"])
		for _, state := range ap {
			heirs = append(heirs, appearanceStreams(p.doc.objects, state)...)
		}
	}
	prunePaints(p.doc, data, resources, heirs)
}

// prunePaints removes from the /Pattern and the /Shading of resources every
// entry that nothing paints with any more, and from the /ExtGState the states
// with a soft mask that nothing sets: not the final content (data), not a Form
// XObject or a Type3 glyph that inherits these resources, not one of others,
// streams that may inherit them too. It installs a fresh, pruned copy of the
// dict rather than editing the original in place — the original may
// be shared with other pages, or with a Form XObject clone built earlier in
// this pass, which must keep resolving it. What it removes is recorded
// (unlist). Nothing goes when the content cannot be read (drawnWalk).
func prunePaints(d *Document, data []byte, resources pdfDict, others []*pdfStream) {
	patterns, _ := resolveRefToDict(d.objects, resources["/Pattern"])
	shadings, _ := resolveRefToDict(d.objects, resources["/Shading"])
	states, _ := resolveRefToDict(d.objects, resources["/ExtGState"])
	masked := pdfDict{}
	for name, v := range states {
		if group, _ := maskGroup(d.objects, v); group != nil {
			masked[name] = v
		}
	}
	if len(patterns) == 0 && len(shadings) == 0 && len(masked) == 0 {
		return
	}
	w := newDrawnWalk(d.objects)
	w.painted = true
	w.content(data, resources, 0)
	for _, st := range others {
		w.stream(st, resources, 0)
	}
	prune := func(kind string, entries pdfDict) {
		pruned := make(pdfDict, len(entries))
		for name, v := range entries {
			if _, ok := masked[name]; kind == "/ExtGState" && !ok {
				pruned[name] = v
				continue
			}
			if key, ok := keyOfEntry(v); ok {
				if _, drawn := w.drawn[key]; drawn {
					pruned[name] = v
					continue
				}
			}
			d.unlist(v)
			switch kind {
			case "/Pattern":
				if cell, ok := resolveRef(d.objects, v).(*pdfStream); ok {
					d.unlistDrawn(cell, resources)
				}
			case "/ExtGState":
				group, _ := maskGroup(d.objects, v)
				d.unlistDrawn(group, resources)
			}
		}
		if len(pruned) < len(entries) {
			resources[kind] = pruned
		}
	}
	prune("/Pattern", patterns)
	prune("/Shading", shadings)
	if len(masked) > 0 {
		prune("/ExtGState", states)
	}
}
