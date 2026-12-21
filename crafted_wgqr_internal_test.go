// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"strings"
	"testing"
)

// GHSA-wgqr-r96r-69vj point 2: to leave the /Contents of a signature
// unencrypted, the writer took any dictionary with a /ByteRange and
// /Contents for one, and an annotation carrying a stray /ByteRange had its
// comment saved in the clear in an encrypted file. Read back, it is the
// comment again; a signature's /Contents stays as it is. GHSA-v53f-qf8p-f9r4
// point 10: a field dictionary with a stray /ByteRange, which has none of an
// annotation's keys, still had its /Contents saved in the clear; one with any
// key of a field (/FT, /T, /Kids, /Parent) is no signature either, but for an
// /FT of /Sig, which some signers write into the signature dictionary.
func TestByteRangeOutsideASignatureIsEncrypted(t *testing.T) {
	objs := append(pageWith("", "/Annots [5 0 R 6 0 R] ", "<< >>", ""),
		"<< /Type /Annot /Subtype /Text /Rect [10 10 30 30] /Contents (COMMENT-WITH-BYTERANGE) /ByteRange [0 0 0 0] >>",
		"<< /Type /Annot /Subtype /Text /Rect [40 10 60 30] /Contents (COMMENT-WITHOUT) >>",
		"<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 0 0 0] /Contents <5349474E45442D5459504544> >>",
		"<< /Filter /Adobe.PPKLite /ByteRange [0 0 0 0] /Contents <5349474E45442D554E5459504544> >>",
		"<< /Type /DocTimeStamp /Filter /Adobe.PPKLite /SubFilter /ETSI.RFC3161 /ByteRange [0 0 0 0] /Contents <5349474E45442D5354414D50> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Sig /Rect [0 0 0 0] /T (S) /V 7 0 R /Contents (WIDGET-WITH-BYTERANGE) /ByteRange [0 0 0 0] >>",
		"<< /Type /Other /ByteRange [0 0 0 0] /Contents (OTHER-TYPE) >>",
		// Annotations that leave out /Type, and one of the keys they must have.
		"<< /Subtype /Text /ByteRange [0 0 0 0] /Contents (UNTYPED-SUBTYPE) >>",
		"<< /Rect [0 0 1 1] /ByteRange [0 0 0 0] /Contents (UNTYPED-RECT) >>",
		"<< /Filter /Adobe.PPKLite /Contents (NO-BYTERANGE) >>",
		// Fields, each with one of a field's keys.
		"<< /FT /Tx /ByteRange [0 0 0 0] /Contents (FIELD-FT) >>",
		"<< /T (f) /ByteRange [0 0 0 0] /Contents (FIELD-T) >>",
		"<< /Kids [] /ByteRange [0 0 0 0] /Contents (FIELD-KIDS) >>",
		"<< /Parent 4 0 R /ByteRange [0 0 0 0] /Contents (FIELD-PARENT) >>",
		"<< /FT /Sig /Filter /Adobe.PPKMS /ByteRange [0 0 0 0] /Contents <5349474E45442D4654> >>")
	d := openHardening(t, hardeningPDF(objs...))
	d.SetPassword("user", "owner")
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	for text, clear := range map[string]bool{
		"COMMENT-WITH-BYTERANGE": false, "COMMENT-WITHOUT": false, "WIDGET-WITH-BYTERANGE": false, "OTHER-TYPE": false,
		"UNTYPED-SUBTYPE": false, "UNTYPED-RECT": false, "NO-BYTERANGE": false,
		"FIELD-FT": false, "FIELD-T": false, "FIELD-KIDS": false, "FIELD-PARENT": false,
		"SIGNED-FT": true, "SIGNED-TYPED": true, "SIGNED-UNTYPED": true, "SIGNED-STAMP": true,
	} {
		if got := fileHolds(b.Bytes(), text); got != clear {
			t.Errorf("%s in the clear: %v, want %v", text, got, clear)
		}
	}
	back, err := OpenStreamWithPassword(bytes.NewReader(b.Bytes()), "user")
	if err != nil {
		t.Fatal(err)
	}
	read := map[string]bool{}
	for _, obj := range back.objects {
		dict, _ := obj.Value.(pdfDict)
		switch c := dict["/Contents"].(type) {
		case string:
			read[c] = true
		case pdfHexString:
			read[string(c)] = true
		}
	}
	for _, want := range []string{"COMMENT-WITH-BYTERANGE", "COMMENT-WITHOUT", "WIDGET-WITH-BYTERANGE", "OTHER-TYPE", "UNTYPED-SUBTYPE", "UNTYPED-RECT", "NO-BYTERANGE", "FIELD-FT", "FIELD-T", "FIELD-KIDS", "FIELD-PARENT", "SIGNED-FT", "SIGNED-TYPED", "SIGNED-UNTYPED", "SIGNED-STAMP"} {
		if !read[want] {
			t.Errorf("%s not read back: %v", want, read)
		}
	}
}

// GHSA-v53f-qf8p-f9r4 point 5: for each corner of a stroke cut at a region
// the corner's two pieces were looked for among all the pieces of its
// subpath: 100,000 segments took 42 seconds. Point 6: every segment of a cut
// subpath was measured, to place dashes, by halving a curve up to 24 times:
// 20,000 small loops took 22 seconds, solid or dashed.
func TestRedactionOfAStrokeOfManySegments(t *testing.T) {
	regions := []Rectangle{{LLX: 100, LLY: 0, URX: 200, URY: 50}}
	for name, content := range map[string]string{
		"corners":       "1 w 50 25 m " + strings.Repeat("150 20 l 151 30 l ", 50000) + "S",
		"curves":        "1 w 50 25 m 150 20 l " + strings.Repeat("190 45 110 45 150 20 c ", 20000) + "S",
		"dashed curves": "1 w [3] 0 d 50 25 m 150 20 l " + strings.Repeat("190 45 110 45 150 20 c ", 20000) + "S",
	} {
		t.Run(name, func(t *testing.T) {
			_, p := paintedPage(t, content)
			withinDeadline(t, quick, func() {
				mustT(t, redactPageContent(p, quadsOf(regions), false, nil))
			})
			data, err := p.contentStreams()
			mustT(t, err)
			if !strings.Contains(string(data), "50 25 m") || strings.Contains(string(data), "190 45") {
				t.Errorf("the part outside was not kept or a curve inside was: %.200s", data)
			}
		})
	}
}
