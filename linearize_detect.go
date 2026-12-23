// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"regexp"
)

var reFirstObject = regexp.MustCompile(`(?:^|[\r\n\s])(\d+)[ \t\r\n]+(\d+)[ \t\r\n]+obj\b`)

// fileIsLinearized reports whether data is a linearized file (ISO 32000-1
// Annex F): its first indirect object, within the first 1024 bytes, is a
// linearization parameter dictionary whose /L equals the file's length. A
// file that has been appended to since (an incremental update) no longer
// matches /L and, as Annex F says, is no longer to be treated as linearized.
func fileIsLinearized(data []byte) bool {
	l, ok := linearizationDict(data)["/L"].(int)
	return ok && l == len(data)
}

// linearizationDict returns the linearization parameter dictionary of data:
// its first indirect object, within the first 1024 bytes, when that is a
// dictionary with /Linearized; nil otherwise.
func linearizationDict(data []byte) pdfDict {
	head := data[:min(len(data), 1024)]
	h := bytes.Index(head, []byte("%PDF-"))
	if h < 0 {
		return nil
	}
	m := reFirstObject.FindSubmatchIndex(head[h:])
	if m == nil {
		return nil
	}
	obj, err := parseIndirectObjectBudget(data, int64(h+m[2]), noEagerDecode()) // a dictionary is all that counts
	if err != nil {
		return nil
	}
	dict, _ := obj.Value.(pdfDict) // anything else has no /Linearized
	if _, ok := dict["/Linearized"]; !ok {
		return nil
	}
	return dict
}

// hintStreams returns the offsets of the hint streams /H of the
// linearization dictionary names: the primary one and an overflow one. A
// producer of an encrypted file may write them in the clear, and no reader
// takes content from them.
func hintStreams(data []byte) map[int64]bool {
	h, _ := linearizationDict(data)["/H"].(pdfArray)
	out := map[int64]bool{}
	for i := 0; i < len(h) && i < 4; i += 2 {
		if off, ok := h[i].(int); ok {
			out[int64(off)] = true
		}
	}
	return out
}

// IsLinearized reports whether the file the document was opened from is
// linearized ("fast web view", ISO 32000-1 Annex F); false for a document built
// in memory. Write a linearized file with SaveLinearized or WriteToLinearized.
// Mirrors reading Aspose.PDF for .NET's Document.IsLinearized.
func (d *Document) IsLinearized() bool { return d.linearized }
