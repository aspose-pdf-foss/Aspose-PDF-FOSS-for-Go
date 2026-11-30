// SPDX-License-Identifier: MIT

package asposepdf

import (
	"strings"
	"testing"
)

// GitHub issue #28 point 1: a string over the implementation limit passed
// ValidatePDFA and ConvertToPDFA.
func TestIssue28LongStringReported(t *testing.T) {
	for _, c := range []struct {
		format PDFAFormat
		n      int
		want   bool
	}{
		{PDFA2B, 32767, false},
		{PDFA2B, 40000, true},
		{PDFA3B, 40000, true},
		{PDFA1B, 40000, false},
		{PDFA1B, 70000, true},
		{PDFA4, 70000, false},
	} {
		d := NewDocument(595, 842)
		d.SetInfo(DocumentInfo{Title: strings.Repeat("a", c.n)})
		rep, err := d.ConvertToPDFA(c.format)
		if err != nil {
			t.Fatal(err)
		}
		if got := hasPDFARule(rep, "STRING_TOO_LONG"); got != c.want {
			t.Errorf("%s, title of %d bytes: reported %v, want %v (%v)", c.format, c.n, got, c.want, rep.Issues)
		}
		if c.want && rep.Conformant {
			t.Errorf("%s, title of %d bytes: conformant", c.format, c.n)
		}
		if got := hasPDFARule(reopenDoc(t, d).ValidatePDFA(c.format), "STRING_TOO_LONG"); got != c.want {
			t.Errorf("%s, title of %d bytes, reopened: reported %v, want %v", c.format, c.n, got, c.want)
		}
	}
	// A string drawn in a content stream counts too.
	d := NewDocument(595, 842)
	if err := mustPage(t, d).appendToContentStream([]byte("BT /F1 1 Tf [(" + strings.Repeat("a", 40000) + ")] TJ ET\n")); err != nil {
		t.Fatal(err)
	}
	if !hasPDFARule(d.ValidatePDFA(PDFA2B), "STRING_TOO_LONG") {
		t.Error("a string in a content stream's TJ array was not reported")
	}
}

// GitHub issue #28 point 2: a character XML cannot hold became U+FFFD in
// XMP and stayed in /Info.
func TestIssue28InfoAndXMPAgree(t *testing.T) {
	for _, title := range []string{"a\x01b", "a\vb", "a￾b", "plain"} {
		d := NewDocument(595, 842)
		d.SetInfo(DocumentInfo{Title: title, Author: title, Subject: title, Keywords: title})
		if _, err := d.ConvertToPDFA(PDFA2B); err != nil {
			t.Fatal(err)
		}
		back := reopenDoc(t, d)
		info, err := back.Info()
		if err != nil {
			t.Fatal(err)
		}
		x, err := back.XMP()
		if err != nil {
			t.Fatal(err)
		}
		if info.Title != x.Title || info.Subject != x.Description || len(x.Authors) != 1 || info.Author != x.Authors[0] {
			t.Errorf("%+q: /Info title %+q subject %+q author %+q, XMP %+q %+q %+q", title, info.Title, info.Subject, info.Author, x.Title, x.Description, x.Authors)
		}
		if title == "plain" && info.Title != "plain" {
			t.Errorf("an ordinary title changed: %q", info.Title)
		}
	}
}

// GitHub issue #28 point 3: the language can be set without marking the
// document tagged.
func TestIssue28SetLanguage(t *testing.T) {
	d := NewDocument(595, 842)
	d.SetLanguage("de-DE")
	back := reopenDoc(t, d)
	if got := back.Language(); got != "de-DE" {
		t.Errorf("Language() = %q, want de-DE", got)
	}
	if _, ok := back.catalog["/MarkInfo"]; ok {
		t.Error("/MarkInfo written")
	}
	if _, ok := back.catalog["/StructTreeRoot"]; ok {
		t.Error("/StructTreeRoot written")
	}
	back.SetLanguage("")
	if got := reopenDoc(t, back).Language(); got != "" {
		t.Errorf("after clearing, Language() = %q", got)
	}
	tagged := NewDocument(595, 842)
	tagged.TaggedContent().SetLanguage("fr")
	if got := tagged.Language(); got != "fr" {
		t.Errorf("TaggedContent().SetLanguage: Language() = %q", got)
	}
}
