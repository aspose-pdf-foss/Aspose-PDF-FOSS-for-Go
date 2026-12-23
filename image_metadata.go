// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"maps"
	"slices"
)

// A JPEG and a JPEG 2000 image are in a document as their files were: with
// the place and the time a photograph was taken, the camera, the author, a
// caption, and often a small picture of the image as it was before it was cut
// or painted over. No viewer of the document reads any of it. What follows
// takes it out without decoding the image, so that no pixel changes.

// removeImageFileMetadata takes out of the data of every JPEG and JPEG 2000
// image what is not needed to draw it.
func (d *Document) removeImageFileMetadata() {
	for _, obj := range d.objects {
		if st, ok := obj.Value.(*pdfStream); ok && !st.Decoded {
			stripImageFile(st)
		}
	}
}

// removeInlineImageMetadata does the same for the JPEG images written in
// content streams (BI … ID … EI): those of pages, forms (annotation
// appearances among them), tiling cells and Type3 glyphs (pdf-go-4q9i). A
// stream with such an image that loses something is written again; a page
// whose content that is can no longer have its text edited by position.
func (d *Document) removeInlineImageMetadata() {
	changed := map[*pdfStream]bool{}
	for _, st := range d.contentStreamObjects() {
		data := decodedStreamData(st)
		if !bytes.Contains(data, []byte("ID")) || !bytes.Contains(data, []byte("DCT")) {
			continue // no JPEG written in it: most are not read at all
		}
		ops, err := parseContentStream(data)
		if err != nil {
			continue
		}
		found := false
		for i := range ops {
			if ops[i].Operator == "BI" && stripInlineImage(&ops[i]) {
				found = true
			}
		}
		if !found {
			continue
		}
		st.Data = serializeContentOps(ops)
		st.Decoded = true
		delete(st.Dict, "/Filter")
		delete(st.Dict, "/DecodeParms")
		st.memo.Store(nil)
		changed[st] = true
	}
	for _, p := range d.Pages() {
		if slices.ContainsFunc(d.pageContentObjects(p), func(st *pdfStream) bool { return changed[st] }) {
			p.bumpContentGen()
		}
	}
}

// contentStreamObjects lists the content streams of the document once each:
// the contents of its pages, their annotations' appearances, the forms and
// tiling cells, and the glyph procedures of Type3 fonts.
func (d *Document) contentStreamObjects() []*pdfStream {
	seen := map[*pdfStream]bool{}
	var out []*pdfStream
	add := func(st *pdfStream) {
		if st != nil && !seen[st] {
			seen[st] = true
			out = append(out, st)
		}
	}
	for _, p := range d.Pages() {
		for _, st := range d.pageContentObjects(p) {
			add(st)
		}
		annots, _ := resolveRefToArray(d.objects, p.pageDict()["/Annots"])
		for _, a := range annots {
			annot, _ := resolveRefToDict(d.objects, a)
			ap, _ := resolveRefToDict(d.objects, annot["/AP"])
			for _, key := range []string{"/N", "/R", "/D"} {
				switch v := resolveRef(d.objects, ap[key]).(type) {
				case *pdfStream:
					add(v)
				case pdfDict: // one appearance for each state
					for _, s := range v {
						st, _ := resolveRef(d.objects, s).(*pdfStream)
						add(st)
					}
				}
			}
		}
	}
	for _, num := range slices.Sorted(maps.Keys(d.objects)) {
		switch v := d.objects[num].Value.(type) {
		case *pdfStream:
			if dictGetName(v.Dict, "/Subtype") == "/Form" || resolveRef(d.objects, v.Dict["/PatternType"]) == 1 {
				add(v)
			}
		case pdfDict:
			if dictGetName(v, "/Subtype") != "/Type3" {
				continue
			}
			procs, _ := resolveRefToDict(d.objects, v["/CharProcs"])
			for _, name := range slices.Sorted(maps.Keys(procs)) {
				st, _ := resolveRef(d.objects, procs[name]).(*pdfStream)
				add(st)
			}
		}
	}
	return out
}

// pageContentObjects lists the streams of a page's /Contents.
func (d *Document) pageContentObjects(p *Page) []*pdfStream {
	v := resolveRef(d.objects, p.pageDict()["/Contents"])
	list, ok := v.(pdfArray)
	if !ok {
		list = pdfArray{v}
	}
	var out []*pdfStream
	for _, e := range list {
		if st, ok := resolveRef(d.objects, e).(*pdfStream); ok {
			out = append(out, st)
		}
	}
	return out
}

// stripInlineImage does what stripImageFile does for an image written in a
// content stream, and reports whether it took anything out. Its end is found
// by the EI after its data, so data that has what reads as one inside it, as
// a file packed again may, is written in hex.
func stripInlineImage(op *contentOp) bool {
	dict, ok := at(*op, 0).(pdfDict)
	data, isData := at(*op, 1).(string)
	if !ok || !isData {
		return false
	}
	st := &pdfStream{Dict: maps.Clone(dict), Data: []byte(data)}
	stripImageFile(st)
	if string(st.Data) == data {
		return false
	}
	out := string(st.Data)
	if inlineEndInside(st.Data) {
		out = hex.EncodeToString(st.Data) + ">"
		chain := filterChain(st.Dict)
		filters, parms := pdfArray{pdfName("/ASCIIHexDecode")}, pdfArray{pdfNull{}}
		for i, p := range toParamsList(st.Dict["/DecodeParms"], len(chain)) {
			filters = append(filters, pdfName(chain[i]))
			if p == nil {
				parms = append(parms, pdfNull{})
			} else {
				parms = append(parms, p)
			}
		}
		st.Dict["/Filter"] = filters
		if _, ok := st.Dict["/DecodeParms"]; ok {
			st.Dict["/DecodeParms"] = parms
		}
	}
	op.Operands = []pdfValue{st.Dict, out}
	return true
}

// inlineEndInside reports whether data has what a reader may take for the
// end of an inline image: EI after white space or '>', before a delimiter.
func inlineEndInside(data []byte) bool {
	for i := 0; i+2 < len(data); i++ {
		if (isWhitespace(data[i]) || data[i] == '>') && data[i+1] == 'E' && data[i+2] == 'I' &&
			(i+3 == len(data) || isDelimiter(data[i+3])) {
			return true
		}
	}
	return false
}

// stripImageFile does that for one stream. An image file may be packed once
// more, /Filter [/FlateDecode /DCTDecode]: unpacked, it is charged to what the
// call may decode, and packed again with Flate when something is taken out of
// it. Left unpacked, a file of zeros grew a thousandfold in the output.
func stripImageFile(st *pdfStream) {
	filters := filterChain(st.Dict)
	if len(filters) == 0 {
		return
	}
	last := len(filters) - 1
	var strip func([]byte) []byte
	switch filters[last] {
	case "/DCTDecode", "/DCT":
		// The colors of an image with a /ColorSpace are in that space: no
		// reader looks at the profile of its file, which may name the device
		// or the person who made it.
		profile := st.Dict["/ColorSpace"] == nil
		strip = func(data []byte) []byte { return stripJPEG(data, profile) }
	case "/JPXDecode":
		strip = stripJPX
	default:
		return
	}
	data, parms, err := unwrapImageFile(st, filters)
	if err != nil {
		return // no reader gets to the image either, or not within the call
	}
	out := strip(data)
	if bytes.Equal(out, data) {
		return
	}
	st.Data = out
	st.memo.Store(nil)
	if last > 0 {
		st.Data = flateEncode(out)
		st.Dict["/Filter"] = pdfArray{pdfName("/FlateDecode"), pdfName(filters[last])}
		delete(st.Dict, "/DecodeParms")
		if parms != nil {
			st.Dict["/DecodeParms"] = pdfArray{pdfNull{}, parms}
		}
	}
}

// unwrapImageFile undoes the filters of a stream around the last one, which is
// the image file's own, and gives that one's parameters. What they make is
// charged to the stream's document as its decoding is.
func unwrapImageFile(st *pdfStream, filters []string) ([]byte, pdfDict, error) {
	last := len(filters) - 1
	list := toParamsList(st.Dict["/DecodeParms"], len(filters))
	if last == 0 {
		return st.Data, list[0], nil
	}
	outer, inner := pdfArray{}, pdfArray{}
	for i, f := range filters[:last] {
		outer = append(outer, pdfName(f))
		inner = append(inner, list[i])
	}
	data, err := decodeStreamOnce(&pdfStream{Dict: pdfDict{"/Filter": outer, "/DecodeParms": inner}, Data: st.Data, lazy: st.lazy})
	return data, list[last], err
}

// stripJPEG returns a JPEG file without its comments, its application
// segments but for the ones a decoder reads (the color profile only when
// profile is set), and whatever follows its end. A comment or an application
// segment in coded data is emptied. Data that is no JPEG is returned as it is,
// and so is the rest of one from where it cannot be followed.
func stripJPEG(data []byte, profile bool) []byte {
	if len(data) < 2 || data[0] != 0xff || data[1] != 0xd8 {
		return data
	}
	out := append(make([]byte, 0, len(data)), 0xff, 0xd8)
	for p := 2; ; {
		// The next marker, past what lies before it and fill bytes: a
		// decoder skips both.
		for p+1 < len(data) && (data[p] != 0xff || data[p+1] == 0xff || data[p+1] == 0) {
			p++
		}
		if p+1 >= len(data) {
			return out
		}
		marker := data[p+1]
		switch {
		case marker == 0xd9: // the end
			return append(out, 0xff, marker)
		case marker == 0x01 || marker >= 0xd0 && marker <= 0xd8: // has no length
			p += 2
			continue
		}
		end := len(data)
		if p+4 <= end {
			end = p + 2 + int(binary.BigEndian.Uint16(data[p+2:]))
		}
		if end < p+4 || end > len(data) {
			if !isJPEGExtra(marker) {
				out = append(out, data[p:]...)
			}
			return out
		}
		out = append(out, jpegSegment(marker, data[p:end], profile)...)
		p = end
		if marker == 0xda {
			p = codedEnd(data, p)
			out = append(out, emptyExtras(data[end:p])...)
		}
	}
}

// codedEnd returns where the coded data of a JPEG that starts at p ends: at
// the marker of the end, or at a segment. Restart markers are part of it, with
// fill bytes before them or not. So is what looks like a segment and has no
// marker after it: in damaged data a decoder goes on at the next restart. A
// comment or an application segment that runs past the data ends it: nothing
// after it is read.
func codedEnd(data []byte, p int) int {
	for ; p < len(data); p++ {
		if data[p] != 0xff {
			continue
		}
		start := p
		for p+1 < len(data) && data[p+1] == 0xff {
			p++
		}
		if p+1 >= len(data) || data[p+1] == 0xd9 {
			return start
		}
		m := data[p+1]
		if m <= 0x01 || m >= 0xd0 && m <= 0xd8 {
			continue
		}
		end := len(data) + 1
		if p+4 <= len(data) {
			end = p + 2 + int(binary.BigEndian.Uint16(data[p+2:]))
		}
		switch {
		case end == len(data) || end < len(data) && data[end] == 0xff:
			return start
		case isJPEGExtra(m) && end > len(data):
			return start
		case isJPEGExtra(m) && end >= p+4:
			p = end - 1 // its body is not coded data
		}
	}
	return len(data)
}

// emptyExtras returns coded data with the comments and application segments
// in it emptied. Such a marker is not coded data: a decoder stops there and
// skips the segment, and goes on from the same place after an empty one.
func emptyExtras(coded []byte) []byte {
	var out []byte
	last := 0
	for p := 0; p+1 < len(coded); p++ {
		if coded[p] != 0xff || p+4 > len(coded) || !isJPEGExtra(coded[p+1]) {
			continue
		}
		end := p + 2 + int(binary.BigEndian.Uint16(coded[p+2:]))
		if end < p+4 || end > len(coded) {
			continue
		}
		out = append(append(out, coded[last:p]...), 0xff, coded[p+1], 0, 2)
		last, p = end, end-1
	}
	if out == nil {
		return coded
	}
	return append(out, coded[last:]...)
}

// isJPEGExtra reports whether a segment is an application's or a comment.
func isJPEGExtra(marker byte) bool { return marker >= 0xe0 && marker <= 0xef || marker == 0xfe }

// jpegSegment returns what stays of a segment, given with its marker and its
// length. Of the application segments that is the JFIF header without its
// thumbnail, the color profile when profile is set, and Adobe's, which tells
// how the colors are coded.
func jpegSegment(marker byte, seg []byte, profile bool) []byte {
	if !isJPEGExtra(marker) {
		return seg
	}
	body := seg[4:]
	keep := 0
	switch {
	case marker == 0xe0 && len(body) >= 14 && bytes.HasPrefix(body, []byte("JFIF\x00")):
		keep = 14
	case profile && marker == 0xe2 && bytes.HasPrefix(body, []byte("ICC_PROFILE\x00")):
		keep = len(body)
	case marker == 0xee && len(body) >= 12 && bytes.HasPrefix(body, []byte("Adobe")):
		keep = 12
	}
	if keep == 0 {
		return nil
	}
	out := append([]byte{0xff, marker, 0, 0}, body[:keep]...)
	binary.BigEndian.PutUint16(out[2:], uint16(keep+2))
	if marker == 0xe0 {
		out[4+12], out[4+13] = 0, 0 // the size of the thumbnail
	}
	return out
}

// The boxes of a JPEG 2000 file that are needed to draw the image, and the
// ones that have boxes inside.
var (
	jpxDrawnBoxes = []string{"jP  ", "ftyp", "rreq", "jp2h", "ihdr", "bpcc", "colr", "pclr", "cmap", "cdef", "res ", "jpch", "jplh", "cgrp",
		"opct", "creg", "comp", "copt", "inst", "dtbl", "ftbl", "flst", "jp2c"}
	jpxSuperBoxes = []string{"jp2h", "jpch", "jplh", "comp"}
)

// stripJPX returns a JPEG 2000 file, or a bare codestream, without its
// metadata: the boxes no decoder needs and the comments of the codestream.
// Data in which no image is found is returned as it is.
func stripJPX(data []byte) []byte {
	if bytes.HasPrefix(data, []byte{0xff, 0x4f}) {
		return stripCodestream(data)
	}
	if jpxParseBoxes(data) == nil {
		return data
	}
	return stripBoxes(data, 0)
}

// maxJPXBoxDepth bounds the superboxes gone into: a file has two or three
// levels, and below the bound a box is kept as it is. Each level copies what
// is below it, so a file of nested boxes took time and memory as the square
// of its length.
const maxJPXBoxDepth = 8

func stripBoxes(data []byte, depth int) []byte {
	var out []byte
	for p := 0; p+8 <= len(data); {
		// As jpxParseBoxes reads them.
		size, header := int64(binary.BigEndian.Uint32(data[p:])), 8
		if size == 1 {
			if p+16 > len(data) {
				break
			}
			size, header = int64(binary.BigEndian.Uint64(data[p+8:])), 16
		}
		end := len(data)
		if size >= int64(header) && size < int64(len(data)-p) {
			end = p + int(size)
		}
		kind := string(data[p+4 : p+8])
		body := data[p+header : end]
		p = end
		if !slices.Contains(jpxDrawnBoxes, kind) {
			continue
		}
		if kind == "jp2c" {
			body = stripCodestream(body)
		} else if slices.Contains(jpxSuperBoxes, kind) && depth < maxJPXBoxDepth {
			body = stripBoxes(body, depth+1)
		}
		if n := len(body) + 8; int64(n) <= 0xffffffff {
			out = binary.BigEndian.AppendUint32(out, uint32(n))
			out = append(out, kind...)
		} else {
			out = binary.BigEndian.AppendUint32(out, 1)
			out = append(out, kind...)
			out = binary.BigEndian.AppendUint64(out, uint64(n+8))
		}
		out = append(out, body...)
	}
	return out
}

// stripCodestream returns a JPEG 2000 codestream with its comments blanked,
// since the parts of it say how long they are, and without what follows its
// end.
func stripCodestream(data []byte) []byte {
	out := bytes.Clone(data)
	tileEnd := 0 // where the tile part ends whose header is read, when known
	for p := 2; p+2 <= len(out); {
		marker := binary.BigEndian.Uint16(out[p:])
		switch marker {
		case 0xffd9: // the end
			return out[:p+2]
		case 0xff93: // the data of the part
			if tileEnd <= p {
				// Its length is not known. No marker but the end is above
				// 0xff92 in coded data.
				if at := bytes.Index(out[p:], []byte{0xff, 0xd9}); at >= 0 {
					return out[:p+at+2]
				}
				return out
			}
			p = tileEnd
			continue
		}
		if p+4 > len(out) || marker < 0xff00 {
			return out
		}
		end := p + 2 + int(binary.BigEndian.Uint16(out[p+2:]))
		if end < p+4 || end > len(out) {
			return out
		}
		switch {
		case marker == 0xff90 && end >= p+12: // a tile part
			tileEnd = 0
			if size := int64(binary.BigEndian.Uint32(out[p+6:])); size <= int64(len(out)-p) {
				tileEnd = p + int(size) // 0 for the last part of some files: up to the end
			}
		case marker == 0xff64 && end > p+6:
			clear(out[p+6 : end])
		}
		p = end
	}
	return out
}
