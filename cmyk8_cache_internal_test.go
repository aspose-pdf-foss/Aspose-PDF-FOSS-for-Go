// SPDX-License-Identifier: MIT

package asposepdf

import (
	"math/rand"
	"testing"
)

// The cache gives what a direct conversion gives, for values seen before, for
// values sharing a slot with another, and without a cache (small images).
func TestCMYK8CacheMatchesDirectConversion(t *testing.T) {
	c := newCMYK8Cache(1 << 20)
	if c == nil || newCMYK8Cache(100) != nil {
		t.Fatal("cache chosen wrongly by size")
	}
	rng := rand.New(rand.NewSource(1))
	var seen [][4]uint8
	for i := 0; i < 400000; i++ {
		var p [4]uint8
		if len(seen) > 0 && i%3 == 0 {
			p = seen[rng.Intn(len(seen))] // a repeat: served from the cache unless evicted
		} else {
			p = [4]uint8{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256))}
			seen = append(seen, p)
		}
		wr, wg, wb := adobeCMYKToRGB(float64(p[0])/255, float64(p[1])/255, float64(p[2])/255, float64(p[3])/255)
		for _, conv := range []*cmyk8Cache{c, nil} {
			if r, g, b := conv.rgb8(p[0], p[1], p[2], p[3]); r != wr || g != wg || b != wb {
				t.Fatalf("%v: %d %d %d, want %d %d %d", p, r, g, b, wr, wg, wb)
			}
		}
	}
}
