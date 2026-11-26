# Editing found text on a rotated baseline and on tight-leading pages (pdf-go-0g79)

## Intent

`ApplyTextChanges` refuses two common cases that Aspose.PDF for .NET's text
object model edits:

- found text on a rotated baseline — mostly landscape pages made with
  `/Rotate 90`, where every glyph lies at 90 degrees (Aspose.Pdf/33211.pdf),
  and scans whose OCR layer is skewed or turned (-0.6, -90.5 degrees);
- two edited fragments whose text boxes overlap — on a page whose line
  pitch is smaller than the font's box (an OCR layer, 61724_1/_2), the boxes
  of words on neighbouring lines overlap although no glyph is shared.

## Goals

1. Overlap: two plans conflict only when a glyph of one lies in the other's
   removal region (the point the content rewriter tests: the advance centre
   on the baseline), not when their boxes intersect. The same test decides
   which other bindings stay on the old content generation after a commit.
2. Rotation: a found fragment on a baseline at any angle can have its text,
   state, segments and background changed. Its old glyphs are removed by a
   region that follows the rotated box; the new text is drawn rotated about
   the baseline start; a background box is rotated with it; a colour/style
   edit redraws glyph by glyph in place along the rotated baseline.
3. `TextBuilder.AppendText` draws a rotated fragment with several segments
   (the "rotated multi-segment fragments are not supported" error goes).

## Non-goals / refusals kept

- `ShiftRestOfLine` and the paragraph adjustments (`WholeWordsHyphenation`,
  `AdjustSpaceWidth`, `Rectangle`, `FontSizeAdjustment`, edge adjustments)
  on rotated text: refused with an error naming the rotation.
- A match across pages stays read-only.
- `Position` remains the baseline start in page space.

## Anti-goals

- Upright text must behave exactly as before (byte-identical content for
  the existing tests and an unchanged corpus edit sweep).
- No glyph of a neighbouring line may be removed or redrawn.

## Approaches considered

- (chosen) Rotated regions in the existing strip/redraw pipeline: removal
  regions become rotated quads tested in their own frame; drawing reuses the
  builder's rotation. Keeps one code path for every angle.
- Transform-to-frame: rewrite rotated text in its own frame by wrapping it
  in a `cm`. Rejected: changes content structure and breaks extraction
  positions of untouched glyphs.
- Only 90-degree multiples: smaller, but leaves skewed OCR layers refused.

## Left to the builder

How regions are represented (rotated `QuadPoint`s are already the
public quad type), the tolerance for "on the baseline", and where the
rotation refusal for adjustments is raised.
