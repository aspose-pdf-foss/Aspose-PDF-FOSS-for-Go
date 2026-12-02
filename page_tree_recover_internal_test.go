// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"strings"
	"testing"
)

// pdf-go-ibfx: a corpus file's page-tree root was cut short ("<</Type/Pages
// /Count 1/") with no /Kids, so the document opened with no pages and could
// not be saved, though its one page object was intact. With no page reached
// through the tree, the page objects are collected instead, in number order,
// and the attributes their /Parent chain still provides are inherited.
func TestPagesRecoveredWithoutPageTree(t *testing.T) {
	for _, tc := range []struct{ name, root string }{
		{"no /Kids", "<< /Type /Pages /Count 2 /MediaBox [0 0 300 200] >>"},
		{"/Kids not an array", "<< /Type /Pages /Kids 7 /Count 2 /MediaBox [0 0 300 200] >>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objs := []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				tc.root,
				"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F1 6 0 R >> >> >>",
				"<< /Length 0 >> stream\nBT /F1 12 Tf 20 100 Td (First) Tj ET\nendstream",
				"<< /Type /Page /Parent 2 0 R /Contents 7 0 R /Resources << /Font << /F1 6 0 R >> >> >>",
				"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
				"<< /Length 0 >> stream\nBT /F1 12 Tf 20 100 Td (Second) Tj ET\nendstream",
			}
			d, err := openCrafted(t, hardeningPDF(objs...))
			if err != nil {
				t.Fatal(err)
			}
			if n := d.PageCount(); n != 2 {
				t.Fatalf("%d pages, want 2", n)
			}
			if !d.NeedsRepair() || !d.RepairReport().PageTreeRecovered {
				t.Errorf("repair report %+v, want the page tree recovered", d.RepairReport())
			}
			text, err := d.ExtractText()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(text[0], "First") || !strings.Contains(text[1], "Second") {
				t.Errorf("pages read %q", text)
			}
			p, _ := d.Page(1)
			if mb, err := p.MediaBox(); err != nil || mb.URX != 300 || mb.URY != 200 {
				t.Errorf("MediaBox %v, %v: want the one the root carried", mb, err)
			}
			var buf bytes.Buffer
			if _, err := d.WriteTo(&buf); err != nil {
				t.Fatalf("save: %v", err)
			}
			back, err := OpenStream(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			if back.PageCount() != 2 || back.NeedsRepair() {
				t.Errorf("saved copy: %d pages, repair %v", back.PageCount(), back.NeedsRepair())
			}
		})
	}
}

// A tree that says it has no pages (/Kids []) is taken at its word, as other
// readers take it: page objects nothing lists are not pages of the document.
// A corpus file holds five such objects under an empty /Kids.
func TestEmptyPageTreeStaysEmpty(t *testing.T) {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 0 /Kids [] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	}
	d, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	if d.PageCount() != 0 || d.NeedsRepair() {
		t.Errorf("%d pages, repair %v; want an empty document", d.PageCount(), d.NeedsRepair())
	}
}

// A document whose tree reaches its pages is read through the tree, whatever
// other page objects the file holds.
func TestPageTreeWinsOverStrayPageObjects(t *testing.T) {
	objs := pageWith("", "", "<< >>", "")
	objs = append(objs, "<< /Type /Page /MediaBox [0 0 10 10] >>")
	d, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatal(err)
	}
	if d.PageCount() != 1 || d.NeedsRepair() {
		t.Errorf("%d pages, repair %v", d.PageCount(), d.NeedsRepair())
	}
}
