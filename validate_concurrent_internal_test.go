// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"sync"
	"testing"
)

// Validations may run at once, also right after calls that removed something
// from the document, which a validation drops first as a save does (GitHub
// issue #38 point 3: data races, found with -race). Each gives the report a
// validation alone gives.
func TestValidationsRunAtOnceAfterRemovals(t *testing.T) {
	prepare := func() *Document {
		d := reopened(t, saved(t, structuredByHand(t)))
		mustT(t, d.SetXMP(XMPMetadata{Title: "validated"}))
		d = reopened(t, saved(t, d))
		d.ClearXMP()
		mustT(t, d.DeletePage(2))
		return d
	}
	report := func(d *Document) string {
		a := fmt.Sprintf("%+v", *d.ValidatePDFA(PDFA2B))
		return a + "\n" + fmt.Sprintf("%+v", *d.ValidatePDFUA())
	}
	want := report(prepare())

	d := prepare()
	got := make([]string, 8)
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				got[i] = report(d)
			} else {
				ua := fmt.Sprintf("%+v", *d.ValidatePDFUA())
				got[i] = fmt.Sprintf("%+v", *d.ValidatePDFA(PDFA2B)) + "\n" + ua
			}
		}()
	}
	wg.Wait()
	for i, r := range got {
		if r != want {
			t.Errorf("goroutine %d:\n%s\nwant\n%s", i, r, want)
		}
	}
}
