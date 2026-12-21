// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

const blackSquare = "0 0 50 50 re f\n"

// withContent is a document of one page with the streams as its content, and
// the form as /Fm in its resources.
func withContent(form *pdfStream, streams ...string) *Document {
	d := NewDocument(200, 200)
	page := d.pages[0].Value.(pdfDict)
	var all pdfArray
	for _, s := range streams {
		all = append(all, asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(s), Decoded: true}))
	}
	page["/Contents"] = all
	font := pdfDict{"/Type": pdfName("/Font"), "/Subtype": pdfName("/Type1"), "/BaseFont": pdfName("/Helvetica")}
	res := pdfDict{"/Font": pdfDict{"/F": font}}
	if form != nil {
		form.Dict["/BBox"] = pdfArray{0, 0, 200, 200}
		form.Dict["/Resources"] = pdfDict{"/Font": pdfDict{"/F": font}}
		res["/XObject"] = pdfDict{"/Fm": asObject(d, form)}
	}
	page["/Resources"] = res
	return d
}

// looks renders the first page.
func looks(t *testing.T, d *Document) []byte {
	t.Helper()
	var b bytes.Buffer
	mustT(t, pageOf(t, d, 1).RenderPNG(&b, RenderOptions{DPI: 72}))
	return b.Bytes()
}

func sameLook(t *testing.T, what string, got, want *Document) {
	t.Helper()
	blank := looks(t, NewDocument(200, 200))
	g, w := looks(t, got), looks(t, want)
	if bytes.Equal(w, blank) {
		t.Fatalf("%s: the page to compare with is blank", what)
	}
	if !bytes.Equal(g, w) {
		t.Errorf("%s: the page looks different", what)
	}
}

func TestSavedStates(t *testing.T) {
	for _, tc := range []struct {
		content            string
		strays, left, peak int
	}{
		{"", 0, 0, 0},
		{"q Q", 0, 0, 1},
		{"q q 1 0 0 1 5 5 cm Q", 0, 1, 2},
		{"q\nq\nq", 0, 3, 3},
		{"Q", 1, 0, 0},
		{"Q Q q", 2, 1, 0},
		{"q Q Q q Q Q", 2, 0, 1},
		{"Q q q q Q Q Q Q", 2, 0, 2},
		{"(q q) Tj /q gs [(q)] TJ <71> Tj % q q\n", 0, 0, 0},
		{"BI /W 3 /H 1 /BPC 8 /CS /G ID q q EI Q q q", 1, 2, 1},
		{"q q << /A", 0, 2, 2}, // cut short
	} {
		if strays, left, peak := savedStates([]byte(tc.content)); strays != tc.strays || left != tc.left || peak != tc.peak {
			t.Errorf("%q: %d Q restoring nothing, %d states left open, %d at most, want %d, %d and %d", tc.content, strays, left, peak, tc.strays, tc.left, tc.peak)
		}
	}
}

// What is drawn on a page after its own content does not have the matrix, clip
// or text state the content leaves, however many states it leaves saved.
func TestDrawingAfterContentThatLeavesStatesOpen(t *testing.T) {
	for name, content := range map[string][]string{
		"one":                      {"q 0.2 0 0 0.2 40 40 cm 3 Tr 9 Tc\n"},
		"several":                  {"q 0.5 0 0 0.5 0 0 cm\n", "q 0 0 10 10 re W n\n", "q 3 Tr\n"},
		"none, the state is bare":  {"0.5 0 0 0.5 0 0 cm 3 Tr\n"},
		"one closed, one left":     {"q q 0.5 0 0 0.5 9 9 cm Q 0 0 1 1 re W n\n"},
		"closed more than it open": {"q Q Q 0.5 0 0 0.5 9 9 cm Q\n"},
	} {
		if strings.HasPrefix(name, "closed more") {
			// The state such content leaves cannot be taken back; what counts is
			// that nothing is closed that is not open.
			d := withContent(nil, content...)
			mustT(t, pageOf(t, d, 1).AddText("x", TextStyle{Size: 12}, Rectangle{URX: 100, URY: 100}))
			data, err := pageOf(t, d, 1).contentStreams()
			mustT(t, err)
			if strays, left, _ := savedStates(data); strays != 0 || left != 0 {
				t.Errorf("%s: %d Q restoring nothing, %d states left open", name, strays, left)
			}
			continue
		}
		draws := map[string]func(d *Document) error{
			"AddText": func(d *Document) error {
				return pageOf(t, d, 1).AddText("drawn after", TextStyle{Size: 20}, Rectangle{LLX: 20, LLY: 20, URX: 180, URY: 180})
			},
			"AddImage": func(d *Document) error {
				return pageOf(t, d, 1).AddImageFromStream(bytes.NewReader(markedJPEG("x")), Rectangle{LLX: 50, LLY: 60, URX: 150, URY: 120})
			},
		}
		for call, draw := range draws {
			d, clean := withContent(nil, content...), withContent(nil, "\n")
			for _, x := range []*Document{d, clean} {
				mustT(t, draw(x))
				mustT(t, draw(x)) // the second takes the short way
			}
			sameLook(t, name+", "+call, d, clean)
		}
		// So it is with the content scaled.
		d, clean := withContent(nil, content...), withContent(nil, "\n")
		for _, x := range []*Document{d, clean} {
			mustT(t, pageOf(t, x, 1).ResizeContents(ResizePage(300, 300)))
			mustT(t, draws["AddText"](x))
		}
		sameLook(t, name+", ResizeContents", d, clean)
	}
}

// A form's states are its own: a Q too many in it does not take the state of
// the page that draws it, and a q left open does not outlive it.
func TestFormKeepsToItsOwnStates(t *testing.T) {
	const page = "q 1 0 0 1 60 70 cm 4 Tc /Fm Do 0 60 20 20 re f BT /F 10 Tf 0 90 Td (after) Tj ET Q " +
		"5 5 20 20 re f BT /F 10 Tf 30 10 Td (outside) Tj ET\n"
	draws := blackSquare + "BT /F 10 Tf 60 10 Td (inside) Tj ET\n"
	clean := withContent(plainForm(pdfDict{}, draws), page)
	want, err := pageOf(t, clean, 1).ExtractTextWithLayout()
	mustT(t, err)
	for name, form := range map[string]string{
		"a Q first":      "Q " + draws,
		"several":        "Q q Q Q " + draws + "Q Q",
		"a q left open":  draws + "q 0.5 0 0 0.5 0 0 cm q 7 Tc",
		"one after a cm": "q 0.5 0 0 0.5 0 0 cm Q " + draws,
	} {
		d := withContent(plainForm(pdfDict{}, form), page)
		sameLook(t, name, d, clean)
		got, err := pageOf(t, d, 1).ExtractTextWithLayout()
		mustT(t, err)
		if len(got) != len(want) {
			t.Fatalf("%s: %d lines of text, want %d", name, len(got), len(want))
		}
		for i := range want {
			g, w := got[i].Fragments[0], want[i].Fragments[0]
			if g.Text != w.Text || math.Abs(g.X-w.X) > 0.01 || math.Abs(g.Y-w.Y) > 0.01 {
				t.Errorf("%s: %q at %.1f, %.1f, want %q at %.1f, %.1f", name, g.Text, g.X, g.Y, w.Text, w.X, w.Y)
			}
		}
	}
}

// A pattern cell keeps to its own as well.
func TestPatternCellKeepsToItsOwnStates(t *testing.T) {
	build := func(cell string) *Document {
		d := withContent(nil, "q 1 0 0 1 20 20 cm /Pattern cs /P scn 0 0 60 60 re f 0 g 80 80 30 30 re f Q\n")
		pattern := &pdfStream{Dict: pdfDict{"/Type": pdfName("/Pattern"), "/PatternType": 1, "/PaintType": 1, "/TilingType": 1,
			"/BBox": pdfArray{0, 0, 20, 20}, "/XStep": 20, "/YStep": 20, "/Resources": pdfDict{}}, Data: []byte(cell), Decoded: true}
		d.pages[0].Value.(pdfDict)["/Resources"].(pdfDict)["/Pattern"] = pdfDict{"/P": asObject(d, pattern)}
		return d
	}
	const cell = "1 0 0 rg 0 0 10 10 re f\n"
	for _, c := range []string{"Q " + cell, cell + "Q Q", cell + "q 0.5 0 0 0.5 0 0 cm"} {
		sameLook(t, c, build(c), build(cell))
	}
}

// The appearance of an annotation begins with a text state of its own, not with
// what the page's content leaves.
func TestAppearanceBeginsWithItsOwnTextState(t *testing.T) {
	build := func(content string) *Document {
		d := withContent(nil, content)
		look := plainForm(pdfDict{}, "BT /F 12 Tf 2 5 Td (Value 12) Tj ET\n")
		look.Dict["/BBox"] = pdfArray{0, 0, 100, 20}
		look.Dict["/Resources"] = d.pages[0].Value.(pdfDict)["/Resources"]
		field := asObject(d, pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"), "/FT": pdfName("/Btn"), "/T": "a",
			"/F": 4, "/Rect": pdfArray{50, 50, 150, 70}, "/AP": pdfDict{"/N": asObject(d, look)}})
		d.pages[0].Value.(pdfDict)["/Annots"] = pdfArray{field}
		d.catalog = pdfDict{"/AcroForm": pdfDict{"/Fields": pdfArray{field}}}
		return d
	}
	clean := build("\n")
	for _, state := range []string{"3 Tr", "9 Tc", "20 Tw", "40 Tz", "6 Ts", "2 Tr 3 w", "q 3 Tr"} {
		sameLook(t, state, build(state+"\n"), clean)
		flat := build(state + "\n")
		mustT(t, flat.Flatten())
		sameLook(t, state+", flattened", flat, clean)
	}
}

// An appearance viewers draw although its dictionary says less than it should
// is drawn when it is flattened too, and one of no size is not.
func TestFlattenDrawsAnAppearanceAsItIsShown(t *testing.T) {
	build := func(change func(d *Document, look, widget pdfDict)) *Document {
		d := NewDocument(200, 200)
		look := plainForm(pdfDict{}, blackSquare)
		look.Dict["/BBox"], look.Dict["/Matrix"] = pdfArray{0, 0, 50, 50}, pdfArray{1, 0, 0, 1, 0, 0}
		widget := pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"), "/FT": pdfName("/Btn"), "/T": "a",
			"/F": 4, "/Rect": pdfArray{50, 60, 150, 100}, "/AP": pdfDict{"/N": asObject(d, look)}}
		change(d, look.Dict, widget)
		field := asObject(d, widget)
		d.pages[0].Value.(pdfDict)["/Annots"] = pdfArray{field}
		d.catalog = pdfDict{"/AcroForm": pdfDict{"/Fields": pdfArray{field}}}
		return d
	}
	blank := looks(t, NewDocument(200, 200))
	for name, tc := range map[string]struct {
		change func(d *Document, look, widget pdfDict)
		shown  bool
	}{
		"no subtype":         {func(_ *Document, look, _ pdfDict) { delete(look, "/Subtype"); delete(look, "/Type") }, true},
		"box an object":      {func(d *Document, look, _ pdfDict) { look["/BBox"] = asObject(d, pdfArray{0, 0, 50, 50}) }, true},
		"rect an object":     {func(d *Document, _, w pdfDict) { w["/Rect"] = asObject(d, pdfArray{50, 60, 150, 100}) }, true},
		"corners swapped":    {func(_ *Document, _, w pdfDict) { w["/Rect"] = pdfArray{150, 60, 50, 100} }, true},
		"turned and shifted": {func(_ *Document, look, _ pdfDict) { look["/Matrix"] = pdfArray{0, 1, -1, 0, 50, 7} }, true},
		"no width":           {func(_ *Document, _, w pdfDict) { w["/Rect"] = pdfArray{50, 60, 50, 100} }, false},
		"no height":          {func(_ *Document, _, w pdfDict) { w["/Rect"] = pdfArray{50, 60, 150, 60} }, false},
	} {
		before := looks(t, build(tc.change))
		if shown := !bytes.Equal(before, blank); shown != tc.shown {
			t.Fatalf("%s: shown = %v, want %v", name, shown, tc.shown)
		}
		d := build(tc.change)
		mustT(t, d.Flatten())
		if !bytes.Equal(looks(t, reopened(t, saved(t, d))), before) {
			t.Errorf("%s: flattening changed what the page shows", name)
		}
	}
	// With no /BBox the renderer has nothing to place it by; the content is
	// kept all the same, at the corner of the rectangle.
	d := build(func(_ *Document, look, _ pdfDict) { delete(look, "/BBox") })
	mustT(t, d.Flatten())
	data, err := pageOf(t, d, 1).contentStreams()
	mustT(t, err)
	if !strings.Contains(string(data), "1 0 0 1 50 60 cm") {
		t.Errorf("no /BBox: placed by %q", data)
	}
}

// viewerStates runs the streams of a page's /Contents as a viewer does, one
// after another with one stack of saved states, where a Q restores what the q
// before it saved, whichever stream that was in, and with nothing saved does
// nothing. It returns, for each stream, the operators in effect where it
// starts: those that set the state since the start, less those a Q undid.
func viewerStates(t *testing.T, d *Document, p *Page) [][]string {
	t.Helper()
	entries, _ := contentsEntries(d.objects, p.pageDict()["/Contents"])
	var state []string
	var stack [][]string
	var at [][]string
	for _, e := range entries {
		at = append(at, append([]string(nil), state...))
		st, ok := resolveRef(d.objects, e).(*pdfStream)
		if !ok {
			t.Fatalf("content %v is not a stream", e)
		}
		ops, err := parseContentStream(decodedStreamData(st))
		mustT(t, err)
		for _, op := range ops {
			switch op.Operator {
			case "q":
				stack = append(stack, append([]string(nil), state...))
			case "Q":
				if n := len(stack); n > 0 {
					state, stack = stack[n-1], stack[:n-1]
				}
			case "cm", "Tr", "Tc", "W", "gs":
				state = append(state, op.Operator)
			}
		}
	}
	return at
}

// A Q in the page's content that restores nothing does not, in a viewer, undo
// the state saved before the content: what is drawn after it starts from the
// page's own state, and the content keeps the matrix ResizeContents gives it
// (GitHub issue #38 point 2).
func TestQRestoringNothingDoesNotUndoTheIsolation(t *testing.T) {
	for name, content := range map[string][]string{
		"one, as in the issue":    {"Q 0.5 0 0 0.5 0 0 cm 3 Tr\n"},
		"two":                     {"Q Q 0.5 0 0 0.5 0 0 cm 3 Tr\n"},
		"after a pair":            {"q Q Q 0.5 0 0 0.5 0 0 cm\n"},
		"in the second stream":    {"q 3 Tr Q\n", "Q 0.5 0 0 0.5 0 0 cm\n"},
		"one, and one left open":  {"Q 0.5 0 0 0.5 0 0 cm q 3 Tr\n"},
		"none, the state is bare": {"0.5 0 0 0.5 0 0 cm 3 Tr\n"},
		"one closed, one left":    {"q q 0.5 0 0 0.5 9 9 cm Q 0 0 1 1 re W n\n"},
	} {
		d := withContent(nil, content...)
		p := pageOf(t, d, 1)
		original := len(content)
		mustT(t, p.AddText("first", TextStyle{Size: 12}, Rectangle{URX: 100, URY: 100}))
		mustT(t, p.AddText("second", TextStyle{Size: 12}, Rectangle{URX: 100, URY: 100}))
		at := viewerStates(t, d, p)
		// The wrap's opening stream, the content, its closing stream, then
		// what was drawn.
		if len(at) != original+4 {
			t.Fatalf("%s: %d content streams, want %d", name, len(at), original+4)
		}
		for i := original + 2; i < len(at); i++ {
			if len(at[i]) != 0 {
				t.Errorf("%s: stream %d starts with %v in effect", name, i, at[i])
			}
		}

		d = withContent(nil, content...)
		p = pageOf(t, d, 1)
		mustT(t, p.ResizeContents(ResizePage(300, 300)))
		mustT(t, p.AddText("after", TextStyle{Size: 12}, Rectangle{URX: 100, URY: 100}))
		at = viewerStates(t, d, p)
		if len(at) != original+3 {
			t.Fatalf("%s, resized: %d content streams, want %d", name, len(at), original+3)
		}
		// Each stream of the content after its first Q has the scaling in effect.
		for i := 1; i <= original; i++ {
			if len(at[i]) == 0 || at[i][0] != "cm" {
				t.Errorf("%s, resized: stream %d starts with %v in effect, want the scaling first", name, i, at[i])
			}
		}
		if last := at[len(at)-1]; len(last) != 0 {
			t.Errorf("%s, resized: what is drawn after starts with %v in effect", name, last)
		}
	}
}
