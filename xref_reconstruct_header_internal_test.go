// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"strings"
	"testing"
)

// pdf-go-ble7: rebuilding the cross-reference table found an object header only
// with spaces or tabs inside it, but ISO 32000-1 §7.2.2 allows any white space,
// and a corpus file writes its page as "7\n 0 obj". The page was lost.
func TestReconstructFindsHeadersWithLineBreaks(t *testing.T) {
	for _, sep := range []string{"\n", "\r\n", "\r", "\x0c", "\x00", " \n\t"} {
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.4\n")
		buf.WriteString("1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n")
		buf.WriteString("2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj\n")
		buf.WriteString("3" + sep + "0" + sep + "obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >> endobj\n")
		content := "BT /F1 12 Tf 20 100 Td (Broken) Tj ET"
		buf.WriteString("4 0 obj << /Length " + itoa(len(content)) + " >> stream\n" + content + "\nendstream endobj\n")
		buf.WriteString("5 0 obj << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> endobj\n")
		buf.WriteString("trailer << /Size 6 /Root 1 0 R >>\nstartxref\n999999\n%%EOF\n") // no table at all

		d := openHardening(t, buf.Bytes())
		if !d.NeedsRepair() {
			t.Errorf("%q: the table was not rebuilt", sep)
		}
		if n := d.PageCount(); n != 1 {
			t.Errorf("%q: %d pages, want 1", sep, n)
			continue
		}
		text, _ := d.ExtractText()
		if !strings.Contains(text[0], "Broken") {
			t.Errorf("%q: page reads %q", sep, text[0])
		}
	}
}
