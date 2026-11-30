// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/binary"
	"os"
	"runtime"
	"testing"
	"time"
)

// FuzzFontProgram damages a font program — one table record's offset or
// length, and bytes inside a table — and runs it through everything that
// reads one: loading, measuring and drawing (shaping included), subsetting,
// saving, and reading it back as an embedded program for extraction,
// rendering and PDF/A validation. None of it may panic (GHSA-5497-vcm7-rxqr).
func FuzzFontProgram(f *testing.F) {
	for _, path := range []string{"fonts/Arimo-Regular.ttf", "testdata/SourceSerif4-Regular.otf"} {
		if b, err := os.ReadFile(path); err == nil {
			f.Add(b, uint8(0), uint8(0), uint32(0), uint16(0), []byte{})
		}
	}
	f.Fuzz(func(t *testing.T, font []byte, rec, field uint8, val uint32, pos uint16, patch []byte) {
		if len(font) < 12 || len(font) > 4<<20 {
			return
		}
		// A run this long is a hang: crash so the input is kept.
		watchdog := time.AfterFunc(20*time.Second, func() {
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			panic("font input runs over 20s: " + string(buf[:n]))
		})
		defer watchdog.Stop()
		font = append([]byte(nil), font...)
		n := int(binary.BigEndian.Uint16(font[4:6]))
		if n > 0 && 12+16*n <= len(font) {
			r := 12 + 16*(int(rec)%n)
			if field%3 == 1 {
				binary.BigEndian.PutUint32(font[r+8:r+12], val)
			} else if field%3 == 2 {
				binary.BigEndian.PutUint32(font[r+12:r+16], val)
			}
			if start := int(binary.BigEndian.Uint32(font[r+8 : r+12])); start >= 0 && start < len(font) {
				copy(font[min(len(font), start+int(pos)):], patch)
			}
		}
		d := NewDocument(200, 200)
		fnt, err := d.LoadFontFromStream(bytes.NewReader(font))
		if err != nil {
			return
		}
		st := TextStyle{Font: fnt, Size: 12}
		_, _ = MeasureText("Hello fi ffi 12", st)
		p := mustPage(t, d)
		_ = p.AddTextAt("Hello fi ffi 12 ب ש", st, 10, 100)
		_ = p.AddText("Wrapped text that runs on", st, Rectangle{LLX: 10, LLY: 10, URX: 80, URY: 90})
		_, _ = d.SubsetFonts()
		var buf bytes.Buffer
		if _, err := d.WriteTo(&buf); err != nil {
			return
		}
		back, err := OpenStream(bytes.NewReader(buf.Bytes()))
		if err != nil {
			return
		}
		bp := mustPage(t, back)
		_, _ = bp.ExtractText()
		_, _ = bp.RenderImage(RenderOptions{DPI: 20})
		back.ValidatePDFA(PDFA2B)
	})
}
