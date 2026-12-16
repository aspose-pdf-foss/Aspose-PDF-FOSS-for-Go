// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strconv"
)

// serializeContentOps converts parsed operators back to content stream bytes.
func serializeContentOps(ops []contentOp) []byte {
	var buf bytes.Buffer
	for _, op := range ops {
		if op.Operator == "BI" {
			// Inline image: write BI, dict key/values, ID, data, EI.
			serializeInlineImage(&buf, op)
			continue
		}
		for i, operand := range op.Operands {
			if i > 0 {
				buf.WriteByte(' ')
			}
			serializeOperand(&buf, operand)
		}
		if len(op.Operands) > 0 {
			buf.WriteByte(' ')
		}
		buf.WriteString(op.Operator)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func serializeOperand(buf *bytes.Buffer, v pdfValue) {
	switch val := v.(type) {
	case int:
		buf.WriteString(strconv.Itoa(val))
	case float64:
		// Shortest exact form, never the 6-decimal formatFloat: a rewritten
		// stream must keep the original's numbers, and a small-scale cm
		// (0.001968504) rounded to six places shifts everything drawn after
		// it by up to a point.
		if math.IsNaN(val) || math.IsInf(val, 0) {
			buf.WriteByte('0')
			break
		}
		buf.WriteString(realString(val))
	case pdfName:
		// Same escaping as the main writer's pdfValue path (writeValue,
		// writer.go) — content-stream operands go through this
		// SEPARATE serializer, which had the identical verbatim-write
		// gap. Errors (an empty name) are deliberately swallowed here:
		// this function has no error return (used throughout as a
		// fire-and-forget operand writer), and a malformed name
		// reaching this specific path is not the caller-data injection
		// this fix targets — see writeNameValue's own doc comment.
		_ = writeNameValue(buf, val)
	case string:
		buf.WriteByte('(')
		buf.WriteString(escapeLiteral(val))
		buf.WriteByte(')')
	case pdfArray:
		buf.WriteByte('[')
		for i, item := range val {
			if i > 0 {
				buf.WriteByte(' ')
			}
			serializeOperand(buf, item)
		}
		buf.WriteByte(']')
	case pdfDict:
		buf.WriteString("<<")
		// Sorted, so a rewritten stream is the same every run (GitHub
		// issue #26 point 3).
		for _, k := range sortedDictKeys(val) {
			dv := val[k]
			_ = writeNameValue(buf, pdfName(k)) // dict key is a name too — same reasoning as the pdfName case above
			buf.WriteByte(' ')
			serializeOperand(buf, dv)
			buf.WriteByte(' ')
		}
		buf.WriteString(">>")
	case bool:
		if val {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case pdfNull:
		buf.WriteString("null")
	case pdfRef:
		// An indirect reference as a content-stream operand (e.g. a
		// BDC properties dict value) — no remapping needed here, this
		// is the document's existing object-number space, not the
		// writer's output space. Without this case the default branch
		// below printed Go's own struct format ("{5 0}"), which is not
		// valid PDF syntax and would corrupt the content stream on
		// re-serialization; found by an independent review while
		// checking the /ActualText scrub's "copy the properties dict
		// minus /ActualText, re-emit it inline" path, which can carry
		// forward whatever OTHER values a producer's BDC dict had,
		// including a reference-valued one.
		fmt.Fprintf(buf, "%d %d R", val.Num, val.Gen)
	default:
		fmt.Fprintf(buf, "%v", val)
	}
}

// Remove removes the image from the page.
// Deletes the XObject reference from page resources and the drawing
// operators from the content stream. Other pages that draw the image keep it,
// also when they share their resources with this one. When nothing in the
// document draws it any more, the image itself is not saved either.
// An image the page draws in several places under one name goes from all of
// them. An inline image, and one drawn by a Form XObject of the page, cannot
// be removed: that is an error, and nothing changes.
//
// In a tagged document the structure elements that stood for the image, and
// those above them, lose their alternate and replacement text, expansion and
// title, as after ApplyRedactions; an element that had nothing but a reference
// to the image goes.
func (info *ImageInfo) Remove() error {
	if info.page == nil || info.stream == nil {
		return fmt.Errorf("image info: no image data")
	}
	// Pending text edits are drawn first: this rewrites page content.
	if err := info.page.doc.ApplyTextChanges(); err != nil {
		return err
	}
	if info.Name == "" {
		return fmt.Errorf("remove image: inline images cannot be removed")
	}
	if info.inForm {
		// Its name is one of the form's resources: the page may have none of
		// that name, or another image.
		return fmt.Errorf("remove image: %s is drawn by a form XObject of the page and cannot be removed", info.Name)
	}

	p, d := info.page, info.page.doc
	pageDict, resBefore := p.pageDict(), p.pageResources()
	names, _ := resolveRefToDict(d.objects, resBefore["/XObject"])
	image, ok := names[info.Name]
	if !ok {
		return nil // removed already: one drawn twice is listed twice
	}
	if image != info.formVal {
		return fmt.Errorf("remove image: %s is another image now", info.Name)
	}

	// 1. The content without the operators that draw it.
	before, err := p.contentStreams()
	if err != nil {
		return fmt.Errorf("remove image: %w", err)
	}
	ops, err := parseContentStream(before)
	if err != nil {
		return fmt.Errorf("remove image: %w", err)
	}
	data := serializeContentOps(removeImageOps(ops, info.Name))

	// 2. Resources of the page's own without its name: other pages may have
	// the dictionaries the page had. A form the page draws and an appearance
	// with no resources name things in the page's, and what these name stays.
	resources := privateXObjectResources(d.objects, resBefore)
	budget := &formRedactBudget{}
	needed := pagePreservedXObjectNames(p, d.objects, resources, budget)
	neededXObjectNames(data, d.objects, resources, 0, budget, needed, map[*pdfStream]bool{})
	if !needed[info.Name] {
		delete(resources["/XObject"].(pdfDict), info.Name)
		d.unlinkListed(image)
	}

	// 3. What the structure tree and the marked content have for the image: a
	// reference to it, and its description.
	done := d.recordRemovals()
	if d.redacting != nil {
		d.redacting.cur = p.pageObj().Num
		d.redacting.picture = true
	}
	data = d.redacting.pageChange(p, before, data, resBefore, resources)

	// 4. Install both. The content the page had still draws the image.
	d.unlink(pageDict["/Contents"])
	for _, v := range []pdfValue{pageDict["/Resources"], resBefore["/XObject"], resBefore["/Font"]} {
		if ref, ok := v.(pdfRef); ok {
			d.unlink(ref)
		}
	}
	pageDict["/Resources"] = resources
	if err := replacePageContents(p, data); err != nil {
		d.stopRecording()
		return fmt.Errorf("remove image: %w", err)
	}
	done(false, func() {})
	return nil
}

// removeImageOps removes the operators that draw the image of the given name:
// each Do, with the q ... Q it is in when that has nothing but the image. The
// rest of a block that draws something else too stays, the matrix set for the
// image included, since what follows it was drawn with that matrix. The
// operators that open and close marked content stay in any case: the structure
// tree may name the sequence.
func removeImageOps(ops []contentOp, name string) []contentOp {
	// block is a q whose Q has not come yet.
	type block struct {
		at     int  // the place of the q
		image  bool // the image is drawn directly in it
		other  bool // it does something a removed block would take with it
		marked int  // marked-content sequences open since the q
	}
	removed := make([]bool, len(ops))
	var open []block
	for i, op := range ops {
		var in *block
		if n := len(open); n > 0 {
			in = &open[n-1]
		}
		switch {
		case op.Operator == "q":
			open = append(open, block{at: i})
		case op.Operator == "Q" && in != nil:
			b := *in
			open = open[:len(open)-1]
			// A sequence that opens or closes outside keeps its other half.
			b.other = b.other || b.marked != 0
			if b.image && !b.other {
				for k := b.at; k <= i; k++ {
					removed[k] = !slices.Contains([]string{"BMC", "BDC", "EMC"}, ops[k].Operator)
				}
			}
			if n := len(open); n > 0 && b.other {
				open[n-1].other = true
			}
		case op.Operator == "Do" && len(op.Operands) > 0 && operandName(op.Operands[0]) == name:
			removed[i] = true
			if in != nil {
				in.image = true
			}
		case in == nil:
		case paintingOperators[op.Operator]:
			in.other = true
		case op.Operator == "BMC" || op.Operator == "BDC":
			in.marked++
		case op.Operator == "EMC":
			in.marked--
			in.other = in.other || in.marked < 0
		}
	}

	var result []contentOp
	for i, op := range ops {
		if !removed[i] {
			result = append(result, op)
		}
	}
	return result
}

func serializeInlineImage(buf *bytes.Buffer, op contentOp) {
	if len(op.Operands) < 2 {
		return
	}
	buf.WriteString("BI\n")
	if dict, ok := op.Operands[0].(pdfDict); ok {
		for _, k := range sortedDictKeys(dict) {
			v := dict[k]
			_ = writeNameValue(buf, pdfName(k)) // same escaping as every other dict-key write in this codebase
			buf.WriteByte(' ')
			serializeOperand(buf, v)
			buf.WriteByte('\n')
		}
	}
	buf.WriteString("ID ")
	if data, ok := op.Operands[1].(string); ok {
		buf.WriteString(data)
	}
	buf.WriteString("\nEI\n")
}
