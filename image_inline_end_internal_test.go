// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// An inline image ends at an EI that content follows: compressed samples can
// hold "EI" between two bytes of white space (48571_p27.pdf).
func TestInlineImageEndInSamples(t *testing.T) {
	const head = "BI /W 9 /H 9 /BPC 8 /CS /G /F /Fl ID "
	for _, c := range []struct{ name, data, rest, samples, next string }{
		{"EI in the samples", "x\x9c\fEI\f\x00c\x0e", "\nEI Q", "x\x9c\fEI\f\x00c\x0e", "Q"},
		{"two of them", "\nEI\n\x01\nEI \xff", "\nEI\nQ", "\nEI\n\x01\nEI \xff", "Q"},
		{"binary after nine bytes", "a\nEI Q 123456\x80", "\nEI Q", "a\nEI Q 123456\x80", "Q"},
		// From here on an EI comes later, in a string, that is not to be taken.
		{"binary after ten bytes", "a", "\nEI Q (123456\x80\nEI ) Tj", "a", "Q"},
		{"a line feed", "a", "\nEI\nQ (\nEI ) Tj", "a", "Q"},
		{"a carriage return", "a", "\nEI\rQ (\nEI ) Tj", "a", "Q"},
		{"a tab", "a", "\nEI\tQ (\nEI ) Tj", "a", "Q"},
		{"at the end", "a", "\nEI", "a", ""},
		{"no other EI", "a", "\nEI \x00Q", "a", "Q"},
		{"the first of two such", "a", "\nEI \x01 b\nEI \x02", "a", "\x01"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ops, err := parseContentStream([]byte(head + c.data + c.rest))
			mustT(t, err)
			if len(ops) == 0 || ops[0].Operator != "BI" || len(ops[0].Operands) != 2 {
				t.Fatalf("read as %v", ops)
			}
			if got := ops[0].Operands[1].(string); got != c.samples {
				t.Errorf("samples %q, want %q", got, c.samples)
			}
			next := ""
			if len(ops) > 1 {
				next = ops[1].Operator
			}
			if next != c.next {
				t.Errorf("then %q, want %q", next, c.next)
			}
		})
	}
}

// One image that ends well says nothing of the next.
func TestInlineImageEndOfTheNext(t *testing.T) {
	ops, err := parseContentStream([]byte("BI /F /Fl ID a\nEI Q BI /F /Fl ID b\nEI \x01c\nEI Q"))
	mustT(t, err)
	if len(ops) != 4 || ops[2].Operands[1] != "b\nEI \x01c" {
		t.Errorf("read as %q", ops)
	}
}

// Where no EI has content after it, the search does not go to the end of the
// content for every image.
func TestInlineImageEndSearchTime(t *testing.T) {
	const images = 200_000
	content := strings.Repeat("BI ID a\nEI \x01 ", images)
	start := time.Now()
	ops, err := parseContentStream([]byte(content))
	mustT(t, err)
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("%d bytes took %v", len(content), took)
	}
	if n := len(ops); n != 2*images {
		t.Errorf("%d operators, want %d", n, 2*images)
	}
}

// Nothing compressed can be written with no DEFLATE block: a header, then the
// checksum of nothing. It was refused, and its six bytes were read as content.
func TestFlateDecodeNothing(t *testing.T) {
	for _, c := range []struct {
		data string
		ok   bool
	}{
		{"x\x9c\x00\x00\x00\x01", true},
		{"X\x09\x00\x00\x00\x01", true},
		{"x\x9c\x00\x00\x00\x02", false},
		{"x\x9c\x00\x00\x00\x01\x00", false},
		{"x\x9c", false},
		{"xy\x00\x00\x00\x01", false}, // not a header
		{"", false},
	} {
		out, err := flateDecode([]byte(c.data))
		if (err == nil) != c.ok || len(out) != 0 {
			t.Errorf("%q: %q, %v; want ok %v", c.data, out, err, c.ok)
		}
	}
	d := NewDocument(200, 200)
	d.pages[0].Value.(pdfDict)["/Contents"] = asObject(d, &pdfStream{
		Dict: pdfDict{"/Filter": pdfName("/FlateDecode")}, Data: []byte("x\x9c\x00\x00\x00\x01")})
	data, err := pageOf(t, reopened(t, saved(t, d)), 1).contentStreams()
	mustT(t, err)
	if len(bytes.TrimSpace(data)) != 0 {
		t.Errorf("the page has the content %q", data)
	}
}
