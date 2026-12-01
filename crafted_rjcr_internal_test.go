// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// GHSA-rjcr-8c3j-4jpm point 1: a stream whose /BBox, /Matrix or
// /DecodeParms names the stream itself was taken into its own dictionary
// on open, and importing, saving or converting it overflowed the stack.
func TestSelfReferencingStreamKeys(t *testing.T) {
	for _, c := range []struct{ name, dict string }{
		{"BBox element", "/Type /XObject /Subtype /Form /BBox [5 0 R 0 10 10]"},
		{"Matrix element", "/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Matrix [5 0 R 0 0 1 0 0]"},
		{"BBox array object", "/Type /XObject /Subtype /Form /BBox 6 0 R"},
		{"DecodeParms", "/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Filter /FlateDecode /DecodeParms [5 0 R]"},
		{"BBox a dictionary", "/Type /XObject /Subtype /Form /BBox 7 0 R"},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := pageWith("", "", "<< /XObject << /X 5 0 R >> >>", "/X Do")
			objs = append(objs, "<< "+c.dict+" /Length 0 >> stream\n0 0 5 5 re f\nendstream",
				"[5 0 R 0 10 10]", "<< /A 5 0 R >>")
			src, err := openCrafted(t, hardeningPDF(objs...))
			if err != nil {
				t.Fatal(err)
			}
			noPanic(t, "ImportPage", func() {
				dst := NewDocument(595, 842)
				if f, err := dst.ImportPage(src, 1); err == nil {
					_ = mustPage(t, dst).AddForm(f, Rectangle{URX: 100, URY: 100})
				}
				_, _ = dst.WriteTo(&bytes.Buffer{})
			})
			noPanic(t, "WriteTo", func() { _, _ = src.WriteTo(&bytes.Buffer{}) })
			noPanic(t, "ConvertToPDFA", func() { _, _ = src.ConvertToPDFA(PDFA2B) })
		})
	}
}

// A chain of forms each naming the next twice in /BBox doubled the output
// per level: the referenced form was copied in as a value.
func TestStreamKeysNotCopiedAsValues(t *testing.T) {
	const n = 16
	objs := pageWith("", "", "<< /XObject << /X 5 0 R >> >>", "/X Do")
	for k := 0; k < n; k++ {
		num := 5 + k
		bbox := "[0 0 10 10]"
		if k+1 < n {
			bbox = fmt.Sprintf("[%d 0 R %d 0 R 10 10]", num+1, num+1)
		}
		objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox "+bbox+" /Length 0 >> stream\n0 0 5 5 re f\nendstream")
	}
	src, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	withinDeadline(t, hardeningDeadline, func() { _, _ = src.WriteTo(&buf) })
	if buf.Len() > 64<<10 {
		t.Errorf("output %d bytes from a %d-form chain", buf.Len(), n)
	}
	if strings.Count(buf.String(), "/Subtype /Form") > n {
		t.Errorf("forms written more than once")
	}
}
