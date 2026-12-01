# Rotated and Tightly Set Found Text Editing Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `ApplyTextChanges` edits found text on a baseline at any angle, and fragments on neighbouring lines whose text boxes overlap.

**Architecture:** The content rewriter removes a glyph when its advance centre on the baseline lies in a removal region. Text-model plans therefore remove by a *glyph band* (a thin quad along each segment's baseline) instead of the whole text box, and conflicts and stale bindings are judged by bands. Rotated fragments get exact geometry from per-glyph start points (`runeX`/`runeY`), so their bands, positions and in-place glyph offsets follow the baseline; drawing advances along the rotated baseline.

**Tech Stack:** Go, stdlib only.

**Spec:** `docs/superpowers/specs/2026-11-26-rotated-overlap-edit-design.md`

## Global Constraints

- Upright text behaves exactly as before: the existing test suite passes unchanged (one exception, named in Task 2, is a refusal that stops being one).
- No glyph of a neighbouring line may be removed or redrawn.
- `ShiftRestOfLine` and the paragraph adjustments stay refused on rotated text; a match across pages stays read-only.
- `Position` is the baseline start in page space.
- New `.go` files carry `// SPDX-License-Identifier: MIT`; public regression tests use synthetic fixtures only (no corpus files).
- Before each commit: `go vet ./...`, `go test ./...`, `golangci-lint run ./...`. Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A page with `/Rotate 90` and all text at 90 degrees (the common landscape case): colour, background and text edits land where the old text was, and extraction reads the result in order. Covered by Task 3's tests.
2. Lines whose pitch is smaller than the font's box (OCR layers): editing every word on the page succeeds, and no line loses glyphs. Covered by Task 2.
3. The same words found twice (a line and a word inside it) are still refused. Covered by Task 2.
4. Text skewed by under a degree (scans): it already reached the editor; its geometry now comes from the glyph positions too, so the redraw must not drift. Covered by Task 3 (a −0.6 degree case).
5. A ruled-table cell cut (`stripInCell`) must cut the band as it cuts the box. Covered by the existing `text_cell_clip_test.go`, which must stay green.

---

### Task 1: Exact point-in-quad for removal regions

**Files:**
- Modify: `redact_apply_text.go` (`pointInAnyQuad`)
- Test: `redact_apply_positions_internal_test.go` (append)

**Interfaces:**
- Produces: `pointInAnyQuad(x, y float64, regions []QuadPoint) bool` keeps its signature. It now tests the convex quad UL(X1,Y1), UR(X2,Y2), LR(X4,Y4), LL(X3,Y3), boundary inclusive, with a tolerance of 1e-9.

- [ ] **Step 1: Write the failing test** `TestPointInAnyQuadRotated`: build a square of side 10 rotated 45 degrees about (50, 50) with `rotateQuad`. Assert that (50, 50) is inside; that (50+4.9, 50+4.9), the corner of the bounding box, is outside; and that an axis-aligned quad's four corners and its centre are inside, as before.
- [ ] **Step 2: Run** `go test -run TestPointInAnyQuadRotated .`. It must FAIL on the corner assertion.
- [ ] **Step 3: Implement** with cross products along the polygon edges in that order (every edge gives the same sign, or zero).
- [ ] **Step 4: Run** `go test ./...`. Everything must PASS, the redaction tests included.
- [ ] **Step 5: Commit** `fix: removal regions test the quad itself, not its bounding box`.

### Task 2: Glyph bands for removal, conflicts and stale bindings

**Files:**
- Modify: `text_builder.go` (`fragmentBinding`, `drawTextPiece`, `drawFragment`)
- Modify: `text_fragment_absorber.go` (`build`)
- Modify: `text_apply.go` (`planTextEdit` regions, the overlap refusal, the generation carry-over around line 206)
- Test: `text_apply_overlap_test.go` (new)

**Interfaces:**
- Produces: `fragmentBinding.bands []QuadPoint`, parallel to `drawn`. Each band is the quad along one segment's baseline, from its start to its end. Across the baseline it runs from −0.25·size to +0.25·size (size = the segment's font size), rotated with the baseline.
- Produces: `glyphBand(x0, y0, length, size, rotation float64) QuadPoint` in `text_builder.go`.
- Produces: `drawTextPiece` returns the band as well: `(Rectangle, QuadPoint, QuadPoint, ownedPiece, error)`, i.e. box, quad, band.
- Produces: `drawFragment(p, f, place) (drawn, bands []QuadPoint, owned []ownedPiece, err error)`.
- In `build`:
  - a found segment's band is `glyphBand(start, length along the baseline, |FontSize|, Rotation)`;
  - where `stripInCell` cuts `drawn[i]` to `c`, `bands[i]` is cut to the same x-range, which is only reached for upright text.
- In `planTextEdit`, `pl.regions` takes `b.bands` (or `b.bands[i]` per segment) instead of `b.drawn`. `hiddenOnly` keeps `b.full`.
- `textEditPlan` gains `drawnBands`, the new text's bands.
- The overlap refusal and the generation carry-over compare bands with bands, through `quadsOverlap`: the old bands against the stripped bands and the new text's bands.
- A binding without bands, i.e. bound before this change in the same process, falls back to `drawn`.

- [ ] **Step 1: Write the failing tests** in `text_apply_overlap_test.go`:
  - `TestEditTightLeadingLines`:
    - Draw two lines with `AddTextAt`, Helvetica 11, baselines 6pt apart ("upper words" at y=700, "lower words" at y=694); reopen.
    - Absorb `\S+` (Regex), set every fragment's `ForegroundColor` red, call `ApplyTextChanges()`, and expect no error.
    - After a save and reopen, `ExtractText` of page 1 still contains "upper words" and "lower words", and each word is found exactly once by `SearchText`.
  - `TestEditTightLeadingOneLineThenOther`:
    - Same document; edit "upper"'s text to "UPPER" and apply.
    - Then edit "lower"'s text (found in the same visit) to "LOWER" and apply. Both must succeed (no stale refusal).
    - The page reads "UPPER words" and "LOWER words".
  - `TestEditSameWordsTwiceStillRefused`:
    - Absorb "aa bb" and, in a second absorber, "bb" on a one-line document.
    - Change both texts; `ApplyTextChanges` must return an error containing "cannot both be edited".
- [ ] **Step 2: Run** `go test -run 'TestEditTightLeading|TestEditSameWordsTwice' .`. The two TightLeading tests must FAIL with "their text overlaps" or "rewritten".
- [ ] **Step 3: Implement** the interfaces above.
- [ ] **Step 4: Run** `go test ./...`. Everything must PASS.
  - Search for tests that assert the old overlap refusal on boxes. If one exists for lines that do not share glyphs, update it to the new behaviour and name it in the commit message.
- [ ] **Step 5: Commit** `fix: text edits remove and compare by glyph bands, not text boxes`.

### Task 3: Found text on a rotated baseline

**Files:**
- Modify: `text_layout.go` (public `TextFragment` gains unexported `runeY []float64`, copied from `textFragment.runeY` where `runeX` is)
- Modify: `text_clip.go` and `CloneWithSegments` (carry `runeY` where `runeX` is carried)
- Modify: `text_search.go` (new `matchQuad`)
- Modify: `text_fragment_absorber.go` (`build`, `segmentGlyphX`)
- Modify: `text_apply.go` / `text_apply_replace.go` (refusal of adjustments on rotated text)
- Test: `text_apply_rotated_test.go` (new)

**Interfaces:**
- Produces: `matchQuad(frags []TextFragment, owner, local, runeCounts []int, r0, r1 int) (q QuadPoint, start, end [2]float64, ok bool)`. It returns the text box along the baseline: the start is the first glyph's (runeX, runeY); the end is the next glyph's start, or the fragment end `(X+Width, endY)`. Across the baseline the box runs from `descent` to `descent+Height`, rotated by the fragment's `Rotation`. Without `runeY` it falls back to `matchRect`'s quad.
- `build`, for a run whose source `Rotation != 0`:
  - `Position` is `start`;
  - `Rectangle` is `quadBounds(q)`;
  - `drawn` gets `q`, and `bands` gets `glyphBand(start, |end−start|, size, Rotation)`;
  - `TextState.Rotation` is the source rotation;
  - `glyphX[i]` is the segment start's X plus the distance of glyph i's start from the segment start along the baseline, which for upright text equals `runeX[i]`.
  - Upright runs (`Rotation == 0`) keep the current code path untouched.
- `build` no longer sets `noEdit` for rotation.
- In `planTextEdit`, a text change on a fragment with `Rotation != 0` and `ReplaceOptions` whose adjustment is not None, or with any paragraph layout, is refused with `pl.errorf("cannot be edited with %s: text on a rotated baseline (%.0f degrees)", <adjustment name>, rotation)`.

- [ ] **Step 1: Write the failing tests** in `text_apply_rotated_test.go`. Fixture helper `rotatedDoc(t, deg float64)`: an A4 page; for 90 set `/Rotate 90` on the page dict through `SetRotation`; draw "Rotated words here" with `AddTextAt` (Helvetica 12, `Rotation: deg`) at (300, 200); reopen.
  - `TestEditRotatedColour` (table: 90, −90, −0.6):
    - Find "words" and set the colour red; apply.
    - The page text still contains "Rotated words here".
    - `SearchText("words")` gives a rectangle within 0.5pt of the one before.
    - After a reopen, the absorber finds "words" with `ForegroundColor` red.
  - `TestEditRotatedText` (90, −90):
    - Set "words"' text to "WORDS"; apply and reopen.
    - The page reads "Rotated WORDS here" (`ExtractText`, whitespace-insensitive).
    - The found fragment has `Rotation` within 0.5 of deg, and its `Position` is within 0.5pt of the old "words" Position.
  - `TestEditRotatedBackground`:
    - At 90, set `BackgroundColor` to green on "words"; apply; render at 72 DPI.
    - The pixel at the centre of the found fragment's `Rectangle` is green (G > 200, R < 80).
    - A pixel 3pt beyond the rectangle along the baseline's normal is not green.
  - `TestEditRotatedAdjustmentRefused`:
    - At 90, set `ReplaceOptions.Adjustment = ReplaceAdjustmentShiftRestOfLine` and change the text.
    - `ApplyTextChanges` returns an error containing "rotated baseline".
- [ ] **Step 2: Run** `go test -run TestEditRotated .`. It must FAIL with "text on a rotated baseline".
- [ ] **Step 3: Implement** the interfaces above. The background in `TestEditRotatedBackground` needs Task 4's rotated background. Write that test now, but mark it `t.Skip("Task 4")` until Task 4, and remove the skip there.
- [ ] **Step 4: Run** `go test ./...`. Everything must PASS.
- [ ] **Step 5: Commit** `feat: edit found text on a rotated baseline (pdf-go-0g79)`.

### Task 4: Rotated multi-segment drawing and rotated backgrounds

**Files:**
- Modify: `text_builder.go` (`drawFragment`, `drawTextPiece`)
- Modify: `text_apply_owned.go` (`drawTextBackground` takes a `QuadPoint`)
- Test: `text_builder_test.go` (append), `text_apply_rotated_test.go` (remove the Task 3 skip)

**Interfaces:**
- Produces: `(p *Page) drawTextBackground(q QuadPoint, c *Color) (int, error)`, which fills the polygon UL-UR-LR-LL inside the existing `BDC` marker. Upright callers pass `rectAsQuadPoint(box)`, and their output must be unchanged.
- `drawFragment`:
  - The "rotated multi-segment fragments are not supported" error goes.
  - Segments drawn one after another advance along the baseline: `x += w·cos θ`, `y += w·sin θ`, where θ is the first segment's rotation.
  - Segments whose rotations differ by more than 0.01 degrees are refused with `"text builder: segments with different rotations"`.
  - A segment with `glyphX` starts at the fragment's start plus `(glyphX[first] − f.Position.XIndent)` along θ, and passes `style.glyphX` shifted so that `glyphX[first]` equals the x it is drawn at.
- `drawTextPiece` draws the background as the rotated quad when `Rotation != 0` (the `st.Rotation == 0` condition goes).

- [ ] **Step 1: Write the failing test** `TestAppendTextRotatedSegments`:
  - A fragment at (200, 300) with two segments, "first " (Helvetica) and "second" (Times-Bold), with `TextState.Rotation = 90` on the fragment.
  - `AppendText` succeeds; after a reopen the page reads "first second".
  - The second segment's recorded Position has X within 0.5 of 200, and Y equal to 300 plus the width of "first " (±0.5).
- [ ] **Step 2: Run** it. It must FAIL with "not supported".
- [ ] **Step 3: Implement** the interfaces above and remove the skip in `TestEditRotatedBackground`.
- [ ] **Step 4: Run** `go test ./...`. Everything must PASS.
- [ ] **Step 5: Commit** `feat: rotated multi-segment fragments and rotated text backgrounds`.

### Task 5: Docs, corpus check, ported tests

**Files:**
- Modify: `CLAUDE.md` (text object model: Refusals, Limits, the absorber's rotated line, `AppendText`)
- Modify: `CHANGELOG.md` (`[Unreleased]` Added + Fixed)
- Modify (gitignored, local): `aspose_tests/go_tests/text/text_fragment_model_test.go` (`TestModelFragmentBackground15Refused` becomes a background check like Change_BackgroundColor14), `text_fragment_model2_test.go` (`TestModelFragment61724` edits every word), `aspose_tests/STATUS.md`

- [ ] **Step 1:** Update the docs as listed.
- [ ] **Step 2:** Corpus sweep on every 3rd file: absorb every page, set the first editable fragment to "EDITED", apply, reopen and find it. Compare refusals and failures with main's numbers: fewer rotated refusals are expected, and the new failures must be zero.
- [ ] **Step 3:** Port the two .NET tests as above and run `go test ./text/` in `aspose_tests/go_tests` against the worktree.
- [ ] **Step 4:** Commit `docs: rotated and tightly set text editing`.
