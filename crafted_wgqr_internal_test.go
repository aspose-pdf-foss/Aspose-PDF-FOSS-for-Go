// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"testing"
)

// GHSA-wgqr-r96r-69vj point 2: to leave the /Contents of a signature
// unencrypted, the writer took any dictionary with a /ByteRange and
// /Contents for one, and an annotation carrying a stray /ByteRange had its
// comment saved in the clear in an encrypted file. Read back, it is the
// comment again; a signature's /Contents stays as it is.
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
		"<< /Filter /Adobe.PPKLite /Contents (NO-BYTERANGE) >>")
	d := openHardening(t, hardeningPDF(objs...))
	d.SetPassword("user", "owner")
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	for text, clear := range map[string]bool{
		"COMMENT-WITH-BYTERANGE": false, "COMMENT-WITHOUT": false, "WIDGET-WITH-BYTERANGE": false, "OTHER-TYPE": false,
		"UNTYPED-SUBTYPE": false, "UNTYPED-RECT": false, "NO-BYTERANGE": false,
		"SIGNED-TYPED": true, "SIGNED-UNTYPED": true, "SIGNED-STAMP": true,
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
	for _, want := range []string{"COMMENT-WITH-BYTERANGE", "COMMENT-WITHOUT", "WIDGET-WITH-BYTERANGE", "OTHER-TYPE", "UNTYPED-SUBTYPE", "UNTYPED-RECT", "NO-BYTERANGE", "SIGNED-TYPED", "SIGNED-UNTYPED", "SIGNED-STAMP"} {
		if !read[want] {
			t.Errorf("%s not read back: %v", want, read)
		}
	}
}
