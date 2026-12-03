// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// pdf-go-lvm2: the gap that starts a new fragment, and so a word, was measured
// along the page's X axis, and a line change along its Y. On a baseline turned
// 90 degrees the advance runs along Y, so a TJ gap of 0.4 em did not separate
// "col" from "ours", while at 30 degrees it did. Gaps are now measured along the
// baseline, line changes across it.
func TestTJGapStartsAWordAtAnyAngle(t *testing.T) {
	for _, deg := range []float64{0, 30, 90, 135, 180, 270} {
		for _, tc := range []struct {
			tj, want string
		}{
			{"[(col) -400 (ours)]", "col ours"},
			{"[(col) (ours)]", "colours"},
			{"[(col) -40 (ours)]", "colours"}, // kerning, not a word gap
			// Tucked back under the W's advance but past its start, as
			// compressed CJK punctuation is: still the same run.
			{"[(ABW) 650 (C)]", "ABWC"},
			// Stepping back past the run's start is another run (in either
			// reading order: the second word lies before the first).
			{"[(Start) 4000 (end)]", "end Start"},
		} {
			c, s := math.Cos(deg*math.Pi/180), math.Sin(deg*math.Pi/180)
			content := fmt.Sprintf("BT /F1 12 Tf %.6f %.6f %.6f %.6f 300 300 Tm %s TJ ET", c, s, -s, c, tc.tj)
			objs := []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 600] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
				"<< /Length 0 >> stream\n" + content + "\nendstream",
				"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
			}
			d := openHardening(t, hardeningPDF(objs...))
			text, err := d.ExtractText()
			if err != nil {
				t.Fatal(err)
			}
			words := strings.Fields(text[0])
			slices.Sort(words)
			got, want := strings.Join(words, " "), strings.Fields(tc.want)
			slices.Sort(want)
			if got != strings.Join(want, " ") {
				t.Errorf("%g degrees, %s: %q, want %q", deg, tc.tj, got, tc.want)
			}
		}
	}
}
