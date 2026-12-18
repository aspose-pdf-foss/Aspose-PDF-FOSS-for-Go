// SPDX-License-Identifier: MIT

//go:build !race

package asposepdf

// raceSlowdown scales the time bounds of internal tests: under the data-race
// detector code runs several times slower.
const raceSlowdown = 1
