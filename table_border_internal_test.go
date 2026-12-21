// SPDX-License-Identifier: MIT

package asposepdf

import (
	"reflect"
	"testing"
)

// TestNormalizeRulesKeepsHowFarTheyArePainted: a rule made of several lines
// is painted as far as the furthest of them, on either side of where it is
// taken to lie (GitHub issue #38 point 8).
func TestNormalizeRulesKeepsHowFarTheyArePainted(t *testing.T) {
	got := normalizeRules([]rule{
		// Joined along the axis: a broad piece, then a thin one.
		{pos: 100, lo: 0, hi: 50, below: 2, above: 1},
		{pos: 100, lo: 51, hi: 100, below: 0.5, above: 0.5},
		// Two lines a little apart, taken for one in the middle.
		{pos: 300, lo: 0, hi: 100, below: 0.5, above: 0.5},
		{pos: 301.5, lo: 0, hi: 100, below: 0.5, above: 0.5},
		// Too far apart along the axis to join: each as painted.
		{pos: 500, lo: 0, hi: 20, below: 3, above: 3},
		{pos: 500, lo: 30, hi: 50, below: 1, above: 1},
	})
	want := []rule{
		{pos: 100, lo: 0, hi: 100, below: 2, above: 1},
		{pos: 300.75, lo: 0, hi: 100, below: 1.25, above: 1.25},
		{pos: 500, lo: 0, hi: 20, below: 3, above: 3},
		{pos: 500, lo: 30, hi: 50, below: 1, above: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// TestBorderPast: each side of a table goes as far as the rules on that
// edge are painted, and no rule that is not on it counts (GitHub issue #38
// point 8).
func TestBorderPast(t *testing.T) {
	r := Rectangle{LLX: 100, LLY: 400, URX: 340, URY: 600}
	h := []rule{
		{pos: 400, lo: 100, hi: 340, below: 1, above: 1},         // bottom
		{pos: 600.5, lo: 100, hi: 340, below: 0.25, above: 0.25}, // top, a little off
		{pos: 500, lo: 100, hi: 340, below: 5, above: 5},         // inside
		{pos: 390, lo: 100, hi: 340, below: 0.5, above: 0.5},     // under the table
		{pos: 610, lo: 100, hi: 340, below: 0.5, above: 0.5},     // over it
		{pos: 400, lo: 350, hi: 450, below: 4, above: 4},         // beside it
		{pos: 400, lo: 339, hi: 400, below: 3, above: 3},         // touching its corner
	}
	v := []rule{
		{pos: 100, lo: 400, hi: 600, below: 2, above: 2},
		{pos: 340, lo: 400, hi: 600, below: 0.5, above: 0.5},
		{pos: 90, lo: 400, hi: 600, below: 0.5, above: 0.5},
		{pos: 350, lo: 400, hi: 600, below: 0.5, above: 0.5},
	}
	want := margins{left: 2, bottom: 1, right: 0.5, top: 0.75}
	if got := borderPast(r, h, v); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
