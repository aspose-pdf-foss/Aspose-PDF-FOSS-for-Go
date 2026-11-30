// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
)

// The tests below pin GHSA-5497-vcm7-rxqr: crafted font programs, cached
// names and text under /ActualText.

// wrappingTTF is a 768-byte sfnt whose table records all lie at offset
// 0xFFFFFF00 with length 0x200: offset + length wraps a 32-bit sum to 0x100.
func wrappingTTF() []byte {
	tags := []string{"head", "hhea", "maxp", "hmtx", "cmap", "glyf", "loca"}
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(0x00010000))
	binary.Write(&b, binary.BigEndian, uint16(len(tags)))
	binary.Write(&b, binary.BigEndian, [3]uint16{})
	for _, t := range tags {
		b.WriteString(t)
		binary.Write(&b, binary.BigEndian, [3]uint32{0, 0xFFFFFF00, 0x200})
	}
	b.Write(make([]byte, 768-b.Len()))
	return b.Bytes()
}

// wrappingTTC is a collection whose one sub-font sits at 0xFFFFFFF8: the
// sub-font's offset + 12 wraps.
func wrappingTTC() []byte {
	var b bytes.Buffer
	b.WriteString("ttcf")
	binary.Write(&b, binary.BigEndian, uint32(0x00010000))
	binary.Write(&b, binary.BigEndian, uint32(1))
	binary.Write(&b, binary.BigEndian, uint32(0xFFFFFFF8))
	b.Write(make([]byte, 64))
	return b.Bytes()
}

// noPanic runs f and fails the test if it panics.
func noPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: panic: %v", what, r)
		}
	}()
	f()
}

// Point 1: a table directory whose offset + length wraps 32 bits panicked
// every parser of the program; it is now a font that does not parse.
func TestFontTableOffsetWrapRefused(t *testing.T) {
	font := wrappingTTF()
	noPanic(t, "LoadFontFromStream", func() {
		if _, err := NewDocument(200, 200).LoadFontFromStream(bytes.NewReader(font)); err == nil {
			t.Error("LoadFontFromStream accepted a font whose tables lie outside it")
		}
	})
	noPanic(t, "parseFontCollection", func() {
		if _, err := parseFontCollection(wrappingTTC()); err == nil {
			t.Error("a collection whose sub-font lies outside it was accepted")
		}
	})
	objs := pageWith("", "", "<< /Font << /F1 5 0 R >> >>", "BT /F1 12 Tf 50 100 Td (A) Tj ET")
	objs = append(objs,
		"<< /Type /Font /Subtype /TrueType /BaseFont /X /FirstChar 65 /LastChar 65 /Widths [500] /Encoding /WinAnsiEncoding /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /X /Flags 32 /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile2 7 0 R >>",
		fmt.Sprintf("<< /Length 0 /Length1 %d >> stream\n%s\nendstream", len(font), font))
	for _, step := range []struct {
		name string
		run  func(d *Document)
	}{
		{"ValidatePDFA 2B", func(d *Document) { d.ValidatePDFA(PDFA2B) }},
		{"ValidatePDFA 4", func(d *Document) { d.ValidatePDFA(PDFA4) }},
		{"ConvertToPDFA", func(d *Document) { _, _ = d.ConvertToPDFA(PDFA2B) }},
		{"RenderImage", func(d *Document) { _, _ = mustPage(t, d).RenderImage(RenderOptions{DPI: 36}) }},
		{"ExtractText", func(d *Document) { _, _ = mustPage(t, d).ExtractText() }},
	} {
		d, err := openCrafted(t, hardeningPDF(objs...))
		if err != nil {
			t.Fatal(err)
		}
		noPanic(t, step.name, func() { step.run(d) })
	}
}
