// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"
	"unicode/utf16"
)

// removedMark is in the data each case removes, and kept is in what stays.
const (
	removedMark = "ZQREMOVED7"
	keptMark    = "ZQKEPT7"
)

// fileHolds reports whether text is anywhere in a saved file. It reads the
// bytes, not the objects the library parses out of them: the file as it is,
// and every stream inflated, each searched for the text as a literal, in
// hexadecimal, and in UTF-16BE (a text string outside PDFDocEncoding).
func fileHolds(file []byte, text string) bool { return fileHoldsText(file, text, false) }

// fileHoldsWhole is fileHolds for a text another text may begin with: it
// counts the text only where no letter, digit or hyphen follows it, so that
// "-kept" is not found in "-kept-too".
func fileHoldsWhole(file []byte, text string) bool { return fileHoldsText(file, text, true) }

func fileHoldsText(file []byte, text string, whole bool) bool {
	units := utf16.Encode([]rune(text))
	wide := make([]byte, 0, 2*len(units))
	for _, u := range units {
		wide = append(wide, byte(u>>8), byte(u))
	}
	forms := [][]byte{
		[]byte(text),
		[]byte(hex.EncodeToString([]byte(text))),
		[]byte(strings.ToUpper(hex.EncodeToString([]byte(text)))),
		wide,
		[]byte(hex.EncodeToString(wide)),
		[]byte(strings.ToUpper(hex.EncodeToString(wide))),
	}
	// next returns the character written after a form of the text, in the
	// way that form is written; false when none is.
	next := func(form int, rest []byte) (byte, bool) {
		unhex := func(digits []byte) (byte, bool) {
			out, err := hex.DecodeString(string(digits))
			return append(out, 0)[0], err == nil && len(out) == 1
		}
		switch {
		case form == 0 && len(rest) >= 1:
			return rest[0], true
		case (form == 1 || form == 2) && len(rest) >= 2:
			return unhex(rest[:2])
		case form == 3 && len(rest) >= 2 && rest[0] == 0:
			return rest[1], true
		case form >= 4 && len(rest) >= 4 && rest[0] == '0' && rest[1] == '0':
			return unhex(rest[2:4])
		}
		return 0, false
	}
	in := func(b []byte) bool {
		for i, f := range forms {
			for rest := b; ; {
				at := bytes.Index(rest, f)
				if at < 0 {
					break
				}
				rest = rest[at+len(f):]
				c, more := next(i, rest)
				if !whole || !more || !(c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
					return true
				}
			}
		}
		return false
	}
	if in(file) {
		return true
	}
	rest := file
	for {
		i := bytes.Index(rest, []byte("stream"))
		if i < 0 {
			return false
		}
		rest = rest[i+len("stream"):]
		body := bytes.TrimLeft(rest, "\r\n")
		if end := bytes.Index(body, []byte("endstream")); end >= 0 {
			body = body[:end]
		}
		if zr, err := zlib.NewReader(bytes.NewReader(body)); err == nil {
			plain, _ := io.ReadAll(zr) // what inflates before an error counts too
			if in(plain) {
				return true
			}
		}
	}
}

func TestFileHoldsWholeDoesNotFindTheStartOfAnotherText(t *testing.T) {
	wide := func(s string) []byte {
		var out []byte
		for _, u := range utf16.Encode([]rune(s)) {
			out = append(out, byte(u>>8), byte(u))
		}
		return out
	}
	written := map[string]func(s string) []byte{
		"a literal":       func(s string) []byte { return []byte("(" + s + ")") },
		"hexadecimal":     func(s string) []byte { return []byte("<" + hex.EncodeToString([]byte(s)) + ">") },
		"capitals":        func(s string) []byte { return []byte("<" + strings.ToUpper(hex.EncodeToString([]byte(s))) + ">") },
		"UTF-16":          func(s string) []byte { return append(append([]byte("(\xfe\xff"), wide(s)...), ')') },
		"UTF-16 in hex":   func(s string) []byte { return []byte("<feff" + hex.EncodeToString(wide(s)) + ">") },
		"UTF-16 capitals": func(s string) []byte { return []byte("<FEFF" + strings.ToUpper(hex.EncodeToString(wide(s))) + ">") },
	}
	for name, as := range written {
		for _, longer := range []string{keptMark + "-other-kid", keptMark + "-otherkid", keptMark + "-other2", keptMark + "-otherKid"} {
			file := as(longer)
			if !fileHolds(file, keptMark+"-other") {
				t.Errorf("%s: the start of %q is not found at all", name, longer)
			}
			if fileHoldsWhole(file, keptMark+"-other") {
				t.Errorf("%s: the start of %q is taken for the whole text", name, longer)
			}
			if !fileHoldsWhole(file, longer) {
				t.Errorf("%s: %q is not found whole", name, longer)
			}
			// After the longer text, the text itself.
			if both := append(file, as(keptMark+"-other")...); !fileHoldsWhole(both, keptMark+"-other") {
				t.Errorf("%s: the text is not found after %q", name, longer)
			}
		}
		for _, after := range []string{" more", ".", ""} {
			if !fileHoldsWhole(as(keptMark+"-other"+after), keptMark+"-other") {
				t.Errorf("%s: the text is not found before %q", name, after)
			}
		}
	}
}

func TestFileHoldsFindsTextHoweverItIsWritten(t *testing.T) {
	d := NewDocument(595, 842)
	page := d.Pages()[0]
	// Deflate may keep data as it is where compressing would not make it
	// shorter, which Go 1.27 does for a stream of one short line: the text
	// was then in the plain bytes. Repeated words make it worth compressing.
	if err := page.AddText(strings.Repeat("deflated ", 40)+removedMark, TextStyle{Size: 12}, Rectangle{LLX: 50, LLY: 100, URX: 500, URY: 700}); err != nil {
		t.Fatal(err)
	}
	if file := saved(t, d); bytes.Contains(file, []byte(removedMark)) || !fileHolds(file, removedMark) {
		t.Error("text in a deflated content stream: want it found, and not in the plain bytes")
	}
	d = NewDocument(595, 842)
	d.SetInfo(DocumentInfo{Title: removedMark + " Ж"})
	if file := saved(t, d); bytes.Contains(file, []byte(removedMark)) || !fileHolds(file, removedMark) {
		t.Error("text in a UTF-16BE string: want it found, and not in the plain bytes")
	}
	if fileHolds(saved(t, NewDocument(595, 842)), removedMark) {
		t.Error("found in a file that does not have it")
	}
}

// markedJPEG is a small JPEG with text in a comment segment; a JPEG is
// stored as it is.
func markedJPEG(text string) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < 64; i++ {
		img.Set(i%8, i/8, color.RGBA{R: uint8(i * 3), G: 100, B: 50, A: 255})
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		panic(err)
	}
	raw := b.Bytes()
	out := append([]byte{}, raw[:2]...)
	out = append(out, 0xFF, 0xFE, 0, byte(len(text)+2))
	out = append(out, text...)
	return append(out, raw[2:]...)
}

func translucentPNG() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < 64; i++ {
		img.Set(i%8, i/8, color.NRGBA{R: uint8(i * 3), G: 100, B: 50, A: uint8(i * 4)})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

var removedRect = Rectangle{LLX: 50, LLY: 600, URX: 400, URY: 700}

func pageOf(t testing.TB, d *Document, n int) *Page {
	t.Helper()
	p, err := d.Page(n)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// keptAndRemovedPages gives d a second page with the text to remove; the first has the
// text that stays.
func keptAndRemovedPages(t testing.TB, d *Document) {
	t.Helper()
	if err := d.AddBlankPage(595, 842); err != nil {
		t.Fatal(err)
	}
	if err := pageOf(t, d, 1).AddText(keptMark, TextStyle{Size: 12}, removedRect); err != nil {
		t.Fatal(err)
	}
	if err := pageOf(t, d, 2).AddText(removedMark, TextStyle{Size: 12}, removedRect); err != nil {
		t.Fatal(err)
	}
}

// asObject makes the value an object of its own, as other producers write
// what this library writes in place.
func asObject(d *Document, v pdfValue) pdfRef {
	return pdfRef{Num: d.addObject(v)}
}

type removalCase struct {
	name string
	// build puts the data to remove into a new document, with removedMark in
	// it, and may put keptMark into what the call must leave.
	build func(t *testing.T, d *Document)
	// remove is the call under test.
	remove func(t *testing.T, d *Document)
	// keeps says the file saved after the call must hold keptMark: what the
	// call leaves, or what it puts in place of the data.
	keeps bool
}

func removalCases() []removalCase {
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	deletePage2 := func(t *testing.T, d *Document) { must(t, d.DeletePage(2)) }
	fitPage := func(t *testing.T, d *Document, n int) Destination { return NewDestinationFit(pageOf(t, d, n)) }
	stamp := func(t *testing.T, d *Document) {
		a := NewStampAnnotation(pageOf(t, d, 1), removedRect, StampNameDraft)
		must(t, pageOf(t, d, 1).Annotations().Add(a))
		must(t, a.SetCustomImageFromStream(bytes.NewReader(markedJPEG(removedMark))))
	}
	theStamp := func(t *testing.T, d *Document) *StampAnnotation {
		a, ok := pageOf(t, d, 1).Annotations().At(0).(*StampAnnotation)
		if !ok {
			t.Fatal("the annotation is not a stamp")
		}
		return a
	}
	attach := func(t *testing.T, d *Document) {
		_, err := d.EmbeddedFiles().AddFromStream("gone.txt", strings.NewReader("data "+removedMark))
		must(t, err)
		_, err = d.EmbeddedFiles().AddFromStream("stays.txt", strings.NewReader("data "+keptMark))
		must(t, err)
	}
	field := func(t *testing.T, d *Document) {
		f, err := d.Form().AddTextField(1, removedRect, "gone")
		must(t, err)
		must(t, f.SetValue(removedMark))
		g, err := d.Form().AddTextField(1, Rectangle{LLX: 50, LLY: 400, URX: 400, URY: 500}, "stays")
		must(t, err)
		must(t, g.SetValue(keptMark))
	}
	bookmarks := func(t *testing.T, d *Document, action Action) {
		stays := NewOutlineItemCollection(d)
		stays.SetTitle(keptMark)
		stays.SetAction(NewGoToAction(1, 700))
		must(t, d.Outlines().Add(stays))
		gone := NewOutlineItemCollection(d)
		gone.SetTitle(removedMark)
		gone.SetAction(action)
		must(t, d.Outlines().Add(gone))
	}
	return []removalCase{
		{"DeletePage", keptAndRemovedPagesT, deletePage2, true},
		{"DeletePages", keptAndRemovedPagesT, func(t *testing.T, d *Document) { must(t, d.DeletePages(2)) }, true},
		{"Reorder leaving a page out", keptAndRemovedPagesT, func(t *testing.T, d *Document) { must(t, d.Reorder([]int{1})) }, true},
		{"DeletePage, an annotation's appearance", func(t *testing.T, d *Document) {
			must(t, d.AddBlankPage(595, 842))
			a := NewFreeTextAnnotation(pageOf(t, d, 2), removedRect, removedMark, TextStyle{Size: 12})
			must(t, pageOf(t, d, 2).Annotations().Add(a))
		}, deletePage2, false},
		{"DeletePage, an image", func(t *testing.T, d *Document) {
			must(t, d.AddBlankPage(595, 842))
			must(t, pageOf(t, d, 2).AddImageFromStream(bytes.NewReader(markedJPEG(removedMark)), removedRect))
		}, deletePage2, false},
		{"DeletePage a bookmark points at", func(t *testing.T, d *Document) {
			keptAndRemovedPages(t, d)
			it := NewOutlineItemCollection(d)
			it.SetTitle("to the second page")
			it.SetDestination(fitPage(t, d, 2))
			must(t, d.Outlines().Add(it))
		}, deletePage2, true},
		{"DeletePage a named destination points at", func(t *testing.T, d *Document) {
			keptAndRemovedPages(t, d)
			must(t, d.NamedDestinations().Add("second", fitPage(t, d, 2)))
		}, deletePage2, true},
		{"DeletePage a link points at", func(t *testing.T, d *Document) {
			keptAndRemovedPages(t, d)
			a := NewLinkAnnotation(pageOf(t, d, 1), removedRect)
			must(t, pageOf(t, d, 1).Annotations().Add(a))
			a.SetAction(NewGoToDestinationAction(fitPage(t, d, 2)))
		}, deletePage2, true},
		{"DeletePage the open action points at", func(t *testing.T, d *Document) {
			keptAndRemovedPages(t, d)
			d.SetOpenAction(NewGoToDestinationAction(fitPage(t, d, 2)))
		}, deletePage2, true},
		{"ClearXMP", func(t *testing.T, d *Document) {
			must(t, d.SetXMP(XMPMetadata{Title: removedMark}))
		}, func(t *testing.T, d *Document) { d.ClearXMP() }, false},
		{"SetXMP over a packet", func(t *testing.T, d *Document) {
			must(t, d.SetXMP(XMPMetadata{Title: removedMark}))
		}, func(t *testing.T, d *Document) { must(t, d.SetXMP(XMPMetadata{Title: keptMark})) }, true},
		{"ImageInfo.Remove", func(t *testing.T, d *Document) {
			must(t, pageOf(t, d, 1).AddImageFromStream(bytes.NewReader(markedJPEG(removedMark)), removedRect))
			must(t, pageOf(t, d, 1).AddText(keptMark, TextStyle{Size: 12}, Rectangle{LLX: 50, LLY: 400, URX: 400, URY: 500}))
		}, func(t *testing.T, d *Document) {
			infos, err := pageOf(t, d, 1).ImageInfos()
			must(t, err)
			if len(infos) != 1 {
				t.Fatalf("%d images on the page", len(infos))
			}
			must(t, infos[0].Remove())
		}, true},
		{"annotation deleted, its appearance", func(t *testing.T, d *Document) {
			a := NewFreeTextAnnotation(pageOf(t, d, 1), removedRect, removedMark, TextStyle{Size: 12})
			must(t, pageOf(t, d, 1).Annotations().Add(a))
		}, func(t *testing.T, d *Document) { must(t, pageOf(t, d, 1).Annotations().DeleteAt(0)) }, false},
		{"annotation deleted, the file it attached", func(t *testing.T, d *Document) {
			a := NewFileAttachmentAnnotation(pageOf(t, d, 1), Point{X: 100, Y: 100})
			must(t, pageOf(t, d, 1).Annotations().Add(a))
			must(t, a.SetFileFromStream(strings.NewReader("data "+removedMark), "a.txt"))
		}, func(t *testing.T, d *Document) { must(t, pageOf(t, d, 1).Annotations().DeleteAt(0)) }, false},
		{"annotation deleted, a stamp's image", stamp,
			func(t *testing.T, d *Document) { must(t, pageOf(t, d, 1).Annotations().DeleteAt(0)) }, false},
		{"StampAnnotation.ClearCustomImage", stamp,
			func(t *testing.T, d *Document) { theStamp(t, d).ClearCustomImage() }, false},
		{"StampAnnotation.SetCustomImage over an image", stamp, func(t *testing.T, d *Document) {
			must(t, theStamp(t, d).SetCustomImageFromStream(bytes.NewReader(markedJPEG(keptMark))))
		}, true},
		{"EmbeddedFiles.Remove", attach, func(t *testing.T, d *Document) {
			if !d.EmbeddedFiles().Remove("gone.txt") {
				t.Fatal("no such attachment")
			}
		}, true},
		{"EmbeddedFiles.Clear", attach, func(t *testing.T, d *Document) { d.EmbeddedFiles().Clear() }, false},
		{"Form.RemoveField", field, func(t *testing.T, d *Document) {
			if !d.Form().RemoveField("gone") {
				t.Fatal("no such field")
			}
		}, true},
		{"NamedDestinations.Remove", func(t *testing.T, d *Document) {
			must(t, d.NamedDestinations().Add(removedMark, fitPage(t, d, 1)))
			must(t, d.NamedDestinations().Add(keptMark, fitPage(t, d, 1)))
		}, func(t *testing.T, d *Document) {
			if !d.NamedDestinations().Remove(removedMark) {
				t.Fatal("no such destination")
			}
		}, true},
		{"NamedDestinations.Clear", func(t *testing.T, d *Document) {
			must(t, d.NamedDestinations().Add(removedMark, fitPage(t, d, 1)))
		}, func(t *testing.T, d *Document) { d.NamedDestinations().Clear() }, false},
		{"bookmark removed, its title", func(t *testing.T, d *Document) {
			bookmarks(t, d, NewGoToAction(1, 700))
		}, func(t *testing.T, d *Document) { must(t, d.Outlines().RemoveAt(1)) }, true},
		{"bookmark removed, its action", func(t *testing.T, d *Document) {
			bookmarks(t, d, NewJavaScriptAction("app.alert('"+removedMark+"')"))
			d.Outlines().At(1).SetTitle("scripted")
		}, func(t *testing.T, d *Document) {
			if !d.Outlines().Remove(d.Outlines().At(1)) {
				t.Fatal("no such bookmark")
			}
		}, true},
		{"JavaScript.Remove", func(t *testing.T, d *Document) {
			must(t, d.JavaScript().Add("gone", "app.alert('"+removedMark+"');"))
			must(t, d.JavaScript().Add("stays", "app.alert('"+keptMark+"');"))
		}, func(t *testing.T, d *Document) {
			if !d.JavaScript().Remove("gone") {
				t.Fatal("no such script")
			}
		}, true},
		{"JavaScript.Clear", func(t *testing.T, d *Document) {
			must(t, d.JavaScript().Add("gone", "app.alert('"+removedMark+"');"))
		}, func(t *testing.T, d *Document) { d.JavaScript().Clear() }, false},
		{"RemoveOpenAction", func(t *testing.T, d *Document) {
			d.SetOpenAction(NewJavaScriptAction("app.alert('" + removedMark + "')"))
		}, func(t *testing.T, d *Document) { d.RemoveOpenAction() }, false},
		{"SetOpenAction over an action", func(t *testing.T, d *Document) {
			d.SetOpenAction(NewJavaScriptAction("app.alert('" + removedMark + "')"))
		}, func(t *testing.T, d *Document) {
			d.SetOpenAction(NewJavaScriptAction("app.alert('" + keptMark + "')"))
		}, true},
		{"ClearPageLabels", func(t *testing.T, d *Document) {
			must(t, d.SetPageLabels([]PageLabelRange{{StartPage: 1, Prefix: removedMark}}))
		}, func(t *testing.T, d *Document) { d.ClearPageLabels() }, false},
		{"SetPageLabels over labels", func(t *testing.T, d *Document) {
			must(t, d.SetPageLabels([]PageLabelRange{{StartPage: 1, Prefix: removedMark}}))
		}, func(t *testing.T, d *Document) {
			must(t, d.SetPageLabels([]PageLabelRange{{StartPage: 1, Prefix: keptMark}}))
		}, true},
		{"Collection.Remove", func(t *testing.T, d *Document) {
			d.Collection().Schema().Add("k", removedMark, CollectionFieldText)
		}, func(t *testing.T, d *Document) { d.Collection().Remove() }, false},
	}
}

func keptAndRemovedPagesT(t *testing.T, d *Document) { keptAndRemovedPages(t, d) }

// What a call removes from a document is not in the file saved afterwards,
// with no RemoveUnusedObjects in between: built and removed in one session,
// and removed from a document opened from a file.
func TestRemovedDataIsNotSaved(t *testing.T) {
	for _, c := range removalCases() {
		for _, from := range []string{"built", "opened"} {
			t.Run(c.name+"/"+from, func(t *testing.T) {
				d := NewDocument(595, 842)
				c.build(t, d)
				before := saved(t, d)
				if !fileHolds(before, removedMark) {
					t.Fatal("the file does not hold the data before the call: the case tests nothing")
				}
				if from == "opened" {
					d = reopened(t, before)
				}
				c.remove(t, d)
				after := saved(t, d)
				if fileHolds(after, removedMark) {
					t.Error("the saved file still holds what was removed")
				}
				if c.keeps && !fileHolds(after, keptMark) {
					t.Error("the saved file lost what was not removed")
				}
				back := reopened(t, after)
				if back.NeedsRepair() {
					t.Errorf("the saved file needs repair: %+v", back.repair)
				}
				if n := back.RemoveUnusedObjects(); n != 0 {
					t.Errorf("the saved file has %d objects nothing uses", n)
				}
				if again := saved(t, d); !bytes.Equal(after, again) {
					t.Errorf("a second save differs: %d bytes, then %d", len(after), len(again))
				}
			})
		}
	}
}

// The other ways of saving leave it out as well.
func TestRemovedDataIsInNoKindOfSave(t *testing.T) {
	writers := map[string]func(d *Document, b *bytes.Buffer) error{
		"linearized": func(d *Document, b *bytes.Buffer) error { _, err := d.WriteToLinearized(b); return err },
		"object streams": func(d *Document, b *bytes.Buffer) error {
			if _, err := d.Optimize(OptimizationOptions{CompressObjects: true}); err != nil {
				return err
			}
			_, err := d.WriteTo(b)
			return err
		},
		"appended to": func(d *Document, b *bytes.Buffer) error {
			var other bytes.Buffer
			if _, err := NewDocument(595, 842).WriteTo(&other); err != nil {
				return err
			}
			target, err := OpenStream(&other)
			if err != nil {
				return err
			}
			if err := target.Append(d); err != nil {
				return err
			}
			_, err = target.WriteTo(b)
			return err
		},
	}
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			d := NewDocument(595, 842)
			keptAndRemovedPages(t, d)
			if err := d.SetXMP(XMPMetadata{Title: removedMark}); err != nil {
				t.Fatal(err)
			}
			d = reopened(t, saved(t, d))
			if err := d.DeletePage(2); err != nil {
				t.Fatal(err)
			}
			d.ClearXMP()
			var b bytes.Buffer
			if err := write(d, &b); err != nil {
				t.Fatal(err)
			}
			if fileHolds(b.Bytes(), removedMark) {
				t.Error("the saved file still holds what was removed")
			}
			if !fileHolds(b.Bytes(), keptMark) {
				t.Error("the saved file lost what was not removed")
			}
		})
	}
}

// An incremental save keeps the file's bytes, so what the file had stays in
// them; what was added and removed since is not appended.
func TestIncrementalSaveDoesNotAppendWhatWasRemoved(t *testing.T) {
	src := NewDocument(595, 842)
	if err := pageOf(t, src, 1).AddText(keptMark, TextStyle{Size: 12}, removedRect); err != nil {
		t.Fatal(err)
	}
	d := reopened(t, saved(t, src))
	if err := d.AddBlankPage(595, 842); err != nil {
		t.Fatal(err)
	}
	if err := pageOf(t, d, 2).AddImageFromStream(bytes.NewReader(markedJPEG(removedMark)), removedRect); err != nil {
		t.Fatal(err)
	}
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := d.WriteIncremental(&b); err != nil {
		t.Fatal(err)
	}
	if fileHolds(b.Bytes(), removedMark) {
		t.Error("the appended revision holds the image of a page added and deleted")
	}
	if got := reopened(t, b.Bytes()).PageCount(); got != 1 {
		t.Errorf("%d pages after the incremental save, want 1", got)
	}
}

// Other producers write as objects of their own what this library writes in
// place: the entries are removed from where they hang, and the objects must
// go too.
func TestRemovedDataHeldAsObjectsIsNotSaved(t *testing.T) {
	script := func(d *Document, text string) pdfRef {
		code := asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("app.alert('" + text + "')"), Decoded: true})
		return asObject(d, pdfDict{"/S": pdfName("/JavaScript"), "/JS": code})
	}
	names := func(d *Document) pdfDict {
		nd := pdfDict{}
		d.catalog["/Names"] = asObject(d, nd)
		return nd
	}
	cases := []struct {
		name   string
		build  func(d *Document)
		remove func(t *testing.T, d *Document)
		keeps  bool
	}{
		{"JavaScript.Remove, a tree of nodes", func(d *Document) {
			leaf := asObject(d, pdfDict{"/Names": pdfArray{"gone", script(d, removedMark), "stays", script(d, keptMark)}})
			names(d)["/JavaScript"] = asObject(d, pdfDict{"/Kids": pdfArray{leaf}})
		}, func(t *testing.T, d *Document) {
			if !d.JavaScript().Remove("gone") {
				t.Fatal("no such script")
			}
		}, true},
		{"RemoveOpenAction", func(d *Document) {
			d.catalog["/OpenAction"] = script(d, removedMark)
		}, func(t *testing.T, d *Document) { d.RemoveOpenAction() }, false},
		{"SetOpenAction(nil)", func(d *Document) {
			d.catalog["/OpenAction"] = script(d, removedMark)
		}, func(t *testing.T, d *Document) { d.SetOpenAction(nil) }, false},
		{"ClearPageLabels", func(d *Document) {
			label := asObject(d, pdfDict{"/P": removedMark})
			d.catalog["/PageLabels"] = asObject(d, pdfDict{"/Nums": pdfArray{0, label}})
		}, func(t *testing.T, d *Document) { d.ClearPageLabels() }, false},
		{"SetPageLabels", func(d *Document) {
			label := asObject(d, pdfDict{"/P": removedMark})
			d.catalog["/PageLabels"] = asObject(d, pdfDict{"/Nums": pdfArray{0, label}})
		}, func(t *testing.T, d *Document) {
			if err := d.SetPageLabels([]PageLabelRange{{StartPage: 1, Prefix: keptMark}}); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"Collection.Remove", func(d *Document) {
			f := asObject(d, pdfDict{"/Subtype": pdfName("/S"), "/N": removedMark})
			d.catalog["/Collection"] = asObject(d, pdfDict{"/Schema": asObject(d, pdfDict{"/k": f})})
		}, func(t *testing.T, d *Document) { d.Collection().Remove() }, false},
		{"CollectionSchema.Remove", func(d *Document) {
			gone := asObject(d, pdfDict{"/Subtype": pdfName("/S"), "/N": removedMark})
			stays := asObject(d, pdfDict{"/Subtype": pdfName("/S"), "/N": keptMark})
			d.catalog["/Collection"] = asObject(d, pdfDict{"/Schema": asObject(d, pdfDict{"/gone": gone, "/stays": stays})})
		}, func(t *testing.T, d *Document) {
			if !d.Collection().Schema().Remove("gone") {
				t.Fatal("no such field")
			}
		}, true},
		{"CollectionItem.Remove", func(d *Document) {
			spec := d.buildEmbeddedFilespec([]byte("data"), "a.txt", "text/plain", "")
			d.objects[spec].Value.(pdfDict)["/CI"] = asObject(d, pdfDict{
				"/gone":  asObject(d, pdfDict{"/D": removedMark}),
				"/stays": asObject(d, pdfDict{"/D": keptMark}),
			})
			names(d)["/EmbeddedFiles"] = pdfDict{"/Names": pdfArray{"a.txt", pdfRef{Num: spec}}}
		}, func(t *testing.T, d *Document) {
			f := d.EmbeddedFiles().Get("a.txt")
			if f == nil || !f.CollectionItem().Remove("gone") {
				t.Fatal("no such value")
			}
		}, true},
		{"ConvertToPDF20, a signature of a kind PDF 2.0 dropped", func(d *Document) {
			sig := asObject(d, pdfDict{"/Type": pdfName("/Sig"), "/SubFilter": pdfName("/adbe.pkcs7.sha1"), "/Name": removedMark})
			field := asObject(d, pdfDict{"/FT": pdfName("/Sig"), "/T": "signature", "/V": sig})
			d.catalog["/AcroForm"] = pdfDict{"/Fields": pdfArray{field}}
		}, func(t *testing.T, d *Document) {
			if err := d.ConvertToPDF20(); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"ConvertToPDF20, usage rights", func(d *Document) {
			rights := asObject(d, pdfDict{"/Type": pdfName("/Sig"), "/Name": removedMark})
			d.catalog["/Perms"] = asObject(d, pdfDict{"/UR3": rights})
		}, func(t *testing.T, d *Document) {
			if err := d.ConvertToPDF20(); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"ConvertToPDF20, the CID set of a font", func(d *Document) {
			set := asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(removedMark), Decoded: true})
			descriptor := asObject(d, pdfDict{"/Type": pdfName("/FontDescriptor"), "/FontName": pdfName("/F"), "/CIDSet": set})
			d.pages[0].Value.(pdfDict)["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": asObject(d, pdfDict{"/Type": pdfName("/Font"), "/FontDescriptor": descriptor})}}
		}, func(t *testing.T, d *Document) {
			if err := d.ConvertToPDF20(); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"EmbeddedFiles.Remove, a tree of nodes", func(d *Document) {
			gone := pdfRef{Num: d.buildEmbeddedFilespec([]byte("data "+removedMark), "gone.txt", "text/plain", "")}
			stays := pdfRef{Num: d.buildEmbeddedFilespec([]byte("data "+keptMark), "stays.txt", "text/plain", "")}
			leaf := asObject(d, pdfDict{"/Names": pdfArray{"gone.txt", gone, "stays.txt", stays}})
			names(d)["/EmbeddedFiles"] = asObject(d, pdfDict{"/Kids": pdfArray{leaf}})
		}, func(t *testing.T, d *Document) {
			if !d.EmbeddedFiles().Remove("gone.txt") {
				t.Fatal("no such attachment")
			}
		}, true},
		{"Page.RemoveTransition", func(d *Document) {
			d.pages[0].Value.(pdfDict)["/Trans"] = asObject(d, pdfDict{"/S": pdfName("/Wipe"), "/Note": removedMark})
		}, func(t *testing.T, d *Document) { pageOf(t, d, 1).RemoveTransition() }, false},
		{"Page.SetTransition", func(d *Document) {
			d.pages[0].Value.(pdfDict)["/Trans"] = asObject(d, pdfDict{"/S": pdfName("/Wipe"), "/Note": removedMark})
		}, func(t *testing.T, d *Document) {
			if err := pageOf(t, d, 1).SetTransition(PageTransition{Style: TransitionFade}); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"NamedDestinations.Remove, the catalog's /Dests", func(d *Document) {
			page := pdfRef{Num: d.pages[0].Num}
			d.catalog["/Dests"] = asObject(d, pdfDict{
				"/" + removedMark: asObject(d, pdfArray{page, pdfName("/Fit")}),
				"/" + keptMark:    asObject(d, pdfArray{page, pdfName("/Fit")}),
			})
		}, func(t *testing.T, d *Document) {
			for _, name := range d.NamedDestinations().Names() {
				if strings.Contains(name, removedMark) {
					d.NamedDestinations().Remove(name)
					return
				}
			}
			t.Fatal("no such destination")
		}, true},
		{"NamedDestinations.Clear, the catalog's /Dests", func(d *Document) {
			page := pdfRef{Num: d.pages[0].Num}
			d.catalog["/Dests"] = asObject(d, pdfDict{"/" + removedMark: asObject(d, pdfArray{page, pdfName("/Fit")})})
		}, func(t *testing.T, d *Document) { d.NamedDestinations().Clear() }, false},
		{"UnembedFonts, the font program", func(d *Document) {
			std, _ := standard14Widths("/Helvetica")
			widths := make(pdfArray, 0, 224)
			for code := 32; code < 256; code++ {
				widths = append(widths, std[code])
			}
			program := asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(removedMark + " font program"), Decoded: true})
			descriptor := asObject(d, pdfDict{"/Type": pdfName("/FontDescriptor"), "/FontName": pdfName("/Helvetica"), "/FontFile2": program})
			font := asObject(d, pdfDict{
				"/Type": pdfName("/Font"), "/Subtype": pdfName("/TrueType"), "/BaseFont": pdfName("/Helvetica"),
				"/FirstChar": 32, "/LastChar": 255, "/Widths": widths, "/FontDescriptor": descriptor,
			})
			d.pages[0].Value.(pdfDict)["/Resources"] = pdfDict{"/Font": pdfDict{"/F1": font}}
		}, func(t *testing.T, d *Document) {
			// Without the removal of unused objects, which takes it anyway.
			if res, err := d.Optimize(OptimizationOptions{UnembedFonts: true}); err != nil || res.UnembeddedFonts != 1 {
				t.Fatalf("Optimize = %+v, %v", res, err)
			}
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := NewDocument(595, 842)
			if src.catalog == nil {
				src.catalog = pdfDict{}
			}
			c.build(src)
			before := saved(t, src)
			if !fileHolds(before, removedMark) {
				t.Fatal("the file does not hold the data before the call: the case tests nothing")
			}
			d := reopened(t, before)
			c.remove(t, d)
			after := saved(t, d)
			if fileHolds(after, removedMark) {
				t.Error("the saved file still holds what was removed")
			}
			if c.keeps && !fileHolds(after, keptMark) {
				t.Error("the saved file lost what was not removed")
			}
			if n := reopened(t, after).RemoveUnusedObjects(); n != 0 {
				t.Errorf("the saved file has %d objects nothing uses", n)
			}
		})
	}
}

// What a removed thing shared with something that stays is kept.
func TestRemovingKeepsWhatIsStillUsed(t *testing.T) {
	t.Run("a form of two pages", func(t *testing.T) {
		d := NewDocument(595, 842)
		if err := d.AddBlankPage(595, 842); err != nil {
			t.Fatal(err)
		}
		form := d.CreateForm(100, 100)
		if err := form.Canvas().AddImageFromStream(bytes.NewReader(markedJPEG(keptMark)), Rectangle{URX: 100, URY: 100}); err != nil {
			t.Fatal(err)
		}
		for n := 1; n <= 2; n++ {
			if err := pageOf(t, d, n).AddForm(form, removedRect); err != nil {
				t.Fatal(err)
			}
		}
		d = reopened(t, saved(t, d))
		if err := d.DeletePage(2); err != nil {
			t.Fatal(err)
		}
		after := saved(t, d)
		if !fileHolds(after, keptMark) {
			t.Fatal("the image the first page still draws went with the second")
		}
		if infos, err := reopened(t, after).ImageInfos(); err != nil || len(infos[0]) != 1 {
			t.Errorf("images of the page left: %v, %v", infos, err)
		}
	})
	t.Run("a page listed twice", func(t *testing.T) {
		d := NewDocument(595, 842)
		keptAndRemovedPages(t, d)
		if err := d.Reorder([]int{1, 2, 2}); err != nil {
			t.Fatal(err)
		}
		if err := d.DeletePage(3); err != nil {
			t.Fatal(err)
		}
		if after := saved(t, d); !fileHolds(after, removedMark) || reopened(t, after).PageCount() != 2 {
			t.Error("the page went with its second place")
		}
		if err := d.DeletePage(2); err != nil {
			t.Fatal(err)
		}
		if fileHolds(saved(t, d), removedMark) {
			t.Error("the page stayed in the file with no place left")
		}
	})
	t.Run("a file two things attach", func(t *testing.T) {
		d := NewDocument(595, 842)
		if _, err := d.EmbeddedFiles().AddFromStream("a.txt", strings.NewReader("data "+keptMark)); err != nil {
			t.Fatal(err)
		}
		// The same file specification under a second name.
		nd := d.namesDict()
		tree := nd["/EmbeddedFiles"].(pdfDict)
		arr := tree["/Names"].(pdfArray)
		tree["/Names"] = append(arr, "b.txt", arr[1])
		if !d.EmbeddedFiles().Remove("a.txt") {
			t.Fatal("no such attachment")
		}
		if !fileHolds(saved(t, d), keptMark) {
			t.Error("the file went though another name still attaches it")
		}
	})
	t.Run("a form placed again before the save", func(t *testing.T) {
		d := NewDocument(595, 842)
		if err := d.AddBlankPage(595, 842); err != nil {
			t.Fatal(err)
		}
		form := d.CreateForm(100, 100)
		if err := form.Canvas().AddImageFromStream(bytes.NewReader(markedJPEG(keptMark)), Rectangle{URX: 100, URY: 100}); err != nil {
			t.Fatal(err)
		}
		if err := pageOf(t, d, 2).AddForm(form, removedRect); err != nil {
			t.Fatal(err)
		}
		if err := d.DeletePage(2); err != nil {
			t.Fatal(err)
		}
		if err := pageOf(t, d, 1).AddForm(form, removedRect); err != nil {
			t.Fatal(err)
		}
		after := saved(t, d)
		if infos, err := reopened(t, after).ImageInfos(); err != nil || len(infos[0]) != 1 {
			t.Errorf("images of the page: %v, %v", infos, err)
		}
	})
}

// A form whose only page was deleted is gone at the next save, and placing
// it afterwards is an error: it used to put a reference to no object on the
// page.
func TestPlacingAFormThatWasDroppedIsAnError(t *testing.T) {
	d := NewDocument(595, 842)
	if err := d.AddBlankPage(595, 842); err != nil {
		t.Fatal(err)
	}
	form := d.CreateForm(100, 100)
	if err := form.Canvas().AddText(removedMark, TextStyle{Size: 12}, Rectangle{URX: 100, URY: 100}); err != nil {
		t.Fatal(err)
	}
	if err := pageOf(t, d, 2).AddForm(form, removedRect); err != nil {
		t.Fatal(err)
	}
	pattern := d.CreateTilingPattern(10, 10)
	if err := pattern.Canvas().DrawRectangle(Rectangle{URX: 5, URY: 5}, ShapeStyle{FillColor: &Color{R: 1, A: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := pageOf(t, d, 2).DrawRectangle(removedRect, ShapeStyle{FillTiling: pattern}); err != nil {
		t.Fatal(err)
	}
	glyphs := d.CreateType3Font()
	canvas, err := glyphs.AddGlyph('A', 600)
	if err != nil {
		t.Fatal(err)
	}
	if err := canvas.DrawRectangle(Rectangle{URX: 500, URY: 700}, ShapeStyle{FillColor: &Color{A: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := pageOf(t, d, 2).AddText("A", TextStyle{Font: glyphs, Size: 12}, removedRect); err != nil {
		t.Fatal(err)
	}
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	if fileHolds(saved(t, d), removedMark) {
		t.Fatal("the form of the deleted page was saved")
	}
	page := pageOf(t, d, 1)
	if err := page.AddForm(form, removedRect); err == nil || !strings.Contains(err.Error(), "form is not in the document") {
		t.Errorf("AddForm with a dropped form: %v", err)
	}
	if err := page.DrawRectangle(removedRect, ShapeStyle{FillTiling: pattern}); err == nil || !strings.Contains(err.Error(), "tiling pattern is not in the document") {
		t.Errorf("a fill with a dropped pattern: %v", err)
	}
	if err := page.AddText("A", TextStyle{Font: glyphs, Size: 12}, removedRect); err == nil || !strings.Contains(err.Error(), "Type3 font is not in the document") {
		t.Errorf("text in a dropped Type3 font: %v", err)
	}
	// Nothing was put on the page by the refused calls.
	back := reopened(t, saved(t, d))
	if text, err := back.ExtractText(); err != nil || strings.TrimSpace(text[0]) != "" {
		t.Errorf("text of the page: %q, %v", text, err)
	}
	if forms := pageOf(t, back, 1).Forms(); len(forms) != 0 {
		t.Errorf("%d forms on the page", len(forms))
	}
}

// An object made after a call took something out is not part of it, though
// a reference in what was taken out names its number: a file may refer to an
// object it does not have, and a new object gets the next number.
func TestDroppingLeavesObjectsMadeSince(t *testing.T) {
	d := NewDocument(595, 842)
	d.catalog = pdfDict{}
	// The action names the next eight numbers, none of which is an object.
	var dangling pdfArray
	for n := d.nextID + 1; n <= d.nextID+8; n++ {
		dangling = append(dangling, pdfRef{Num: n})
	}
	d.catalog["/OpenAction"] = asObject(d, pdfDict{"/S": pdfName("/GoTo"), "/Next": dangling})
	d.RemoveOpenAction()
	form := d.CreateForm(100, 100) // its content is objects nothing names yet
	first := d.nextID
	if err := form.Canvas().AddText(keptMark, TextStyle{Size: 12}, Rectangle{URX: 100, URY: 100}); err != nil {
		t.Fatal(err)
	}
	if d.nextID == first || d.nextID > first+8 {
		t.Fatalf("the form's content took the numbers %d to %d: the case tests nothing", first, d.nextID-1)
	}
	made := len(d.objects)
	saved(t, d)
	if len(d.objects) != made-1 {
		t.Errorf("%d objects after the save, %d before: want the removed action gone and nothing else", len(d.objects), made)
	}
	if err := pageOf(t, d, 1).AddForm(form, removedRect); err != nil {
		t.Fatalf("the form drawn meanwhile: %v", err)
	}
	if !fileHolds(saved(t, d), keptMark) {
		t.Error("the form's content is gone")
	}
}

// A page's /Parent names the page-tree node of the file opened, which is not
// among the objects: on such a document a new object may have that number,
// and it does not go with a deleted page.
func TestDeletedPageDoesNotTakeWhatHasItsParentsNumber(t *testing.T) {
	src := NewDocument(595, 842)
	keptAndRemovedPages(t, src)
	d := reopened(t, saved(t, src))
	parent, ok := d.pages[1].Value.(pdfDict)["/Parent"].(pdfRef)
	if !ok {
		t.Fatal("the page has no /Parent reference")
	}
	if _, taken := d.objects[parent.Num]; taken || parent.Num < d.nextID {
		t.Fatalf("the page-tree node's number %d is not free for a new object (the next is %d): the case tests nothing", parent.Num, d.nextID)
	}
	// Objects nothing names yet, as the content of a form being drawn, until
	// one has the number.
	for d.nextID <= parent.Num {
		d.addObject(&pdfStream{Dict: pdfDict{}, Data: []byte(keptMark), Decoded: true})
	}
	probe := d.objects[parent.Num]
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	after := saved(t, d)
	if d.objects[parent.Num] != probe {
		t.Error("the object with the old page tree's number went with the deleted page")
	}
	if fileHolds(after, removedMark) {
		t.Error("the deleted page's content was saved")
	}
}

// RemoveUnusedObjects after a removal counts what the removal left, once.
func TestRemoveUnusedObjectsAfterARemoval(t *testing.T) {
	d := NewDocument(595, 842)
	keptAndRemovedPages(t, d)
	d = reopened(t, saved(t, d))
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	if n := d.RemoveUnusedObjects(); n == 0 {
		t.Error("RemoveUnusedObjects removed nothing after a page was deleted")
	}
	if len(d.unlinked) != 0 {
		t.Errorf("%d removals still recorded after everything unused went", len(d.unlinked))
	}
	if n := d.RemoveUnusedObjects(); n != 0 {
		t.Errorf("a second RemoveUnusedObjects removed %d", n)
	}
	if after := saved(t, d); fileHolds(after, removedMark) || !fileHolds(after, keptMark) {
		t.Error("the saved file is not the first page alone")
	}
}

// Deleting pages one by one does not walk the document each time: the
// objects go in one pass before the save.
func TestDeletingPagesOneByOneDropsOnce(t *testing.T) {
	d := NewDocument(595, 842)
	for i := 0; i < 50; i++ {
		if err := d.AddBlankPage(595, 842); err != nil {
			t.Fatal(err)
		}
		if err := pageOf(t, d, i+2).AddText(fmt.Sprintf("%s %d", removedMark, i), TextStyle{Size: 12}, removedRect); err != nil {
			t.Fatal(err)
		}
	}
	objects := len(d.objects)
	for d.PageCount() > 1 {
		if err := d.DeletePage(d.PageCount()); err != nil {
			t.Fatal(err)
		}
	}
	if got := objects - len(d.objects); got != 50 {
		t.Errorf("%d objects went with 50 pages before a save: want the page objects alone", got)
	}
	if after := saved(t, d); fileHolds(after, removedMark) {
		t.Error("the saved file holds the text of a deleted page")
	}
	if got := objects - len(d.objects); got <= 50 {
		t.Errorf("%d objects gone after the save: the pages' content stayed", got)
	}
}

// The PDF/A checks read every object: not those of what was removed.
func TestValidatePDFADoesNotReadWhatWasRemoved(t *testing.T) {
	d := NewDocument(595, 842)
	if err := d.AddBlankPage(595, 842); err != nil {
		t.Fatal(err)
	}
	// A translucent image makes a page fail PDF/A-1.
	if err := pageOf(t, d, 2).AddImageFromStream(bytes.NewReader(translucentPNG()), removedRect); err != nil {
		t.Fatal(err)
	}
	has := func(r *PDFAValidationReport) bool {
		for _, issue := range r.Issues {
			if issue.Rule == "TRANSPARENCY" {
				return true
			}
		}
		return false
	}
	if !has(d.ValidatePDFA(PDFA1B)) {
		t.Fatal("no transparency issue with the image on the page: the case tests nothing")
	}
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	if has(d.ValidatePDFA(PDFA1B)) {
		t.Error("the image of a deleted page is reported as the document's transparency")
	}
}

// fileBookmarks is a document as another producer writes its bookmarks: two
// entries, each with a JavaScript action that is an object of its own whose
// script is a stream. The first holds keptMark, the second removedMark.
func fileBookmarks(t *testing.T) *Document {
	t.Helper()
	src := NewDocument(595, 842)
	for _, text := range []string{keptMark, removedMark} {
		it := NewOutlineItemCollection(src)
		it.SetTitle("bookmark")
		it.SetAction(NewJavaScriptAction("app.alert('" + text + "')"))
		if err := src.Outlines().Add(it); err != nil {
			t.Fatal(err)
		}
	}
	d := reopened(t, saved(t, src))
	moved := 0
	for _, id := range sortedObjectIDs(d.objects) {
		item, ok := d.objects[id].Value.(pdfDict)
		if !ok {
			continue
		}
		action, ok := item["/A"].(pdfDict)
		if !ok {
			continue
		}
		code, _ := action["/JS"].(string)
		action["/JS"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(code), Decoded: true})
		item["/A"] = asObject(d, action)
		moved++
	}
	if moved != 2 {
		t.Fatalf("%d bookmark actions made objects, want 2", moved)
	}
	d = reopened(t, saved(t, d))
	if d.outlinesRoot != nil {
		t.Fatal("the bookmarks are loaded already")
	}
	return d
}

// bookmarkScripts lists which of the two marks the scripts of a saved file's
// bookmarks hold: the file is opened, everything its catalog and pages do
// not reach is removed, and what is left is searched. (An action's script
// held as a stream is not read into the action, so it cannot be asked for.)
func bookmarkScripts(t *testing.T, file []byte) []string {
	t.Helper()
	d := reopened(t, file)
	for _, it := range d.Outlines().All() {
		if _, ok := it.Action().(*JavaScriptAction); !ok {
			t.Errorf("a bookmark's action is %T, want a script", it.Action())
		}
	}
	d = reopened(t, file) // with the bookmarks as the file has them
	d.RemoveUnusedObjects()
	reached := saved(t, d)
	var marks []string
	for _, mark := range []string{keptMark, removedMark} {
		if fileHolds(reached, mark) {
			marks = append(marks, mark)
		}
	}
	return marks
}

// A bookmark read from a file and not changed is written back with the
// action its dictionary names. The tree the file had is not in use once the
// bookmarks are loaded, but those actions are: RemoveUnusedObjects deleted
// them, and the bookmarks were saved without an action.
func TestLoadedBookmarksKeepTheirActions(t *testing.T) {
	want := []string{keptMark, removedMark}
	for name, change := range map[string]func(d *Document){
		"saved":                           func(d *Document) {},
		"RemoveUnusedObjects":             func(d *Document) { d.RemoveUnusedObjects() },
		"saved, then RemoveUnusedObjects": func(d *Document) { saved(t, d); d.RemoveUnusedObjects() },
		"RemoveUnusedObjects, then saved": func(d *Document) { d.RemoveUnusedObjects(); saved(t, d) },
		"a page appended, the trees drop": func(d *Document) { _ = d.AddBlankPage(100, 100); d.dropUnlinked() },
	} {
		t.Run(name, func(t *testing.T) {
			d := fileBookmarks(t)
			if n := d.Outlines().Count(); n != 2 {
				t.Fatalf("%d bookmarks", n)
			}
			change(d)
			out := saved(t, d)
			if got := bookmarkScripts(t, out); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("scripts of the bookmarks: %q, want %q", got, want)
			}
			// An action that is an object stays one: written in place in the
			// bookmark, the object was saved too, named by nothing.
			if n := reopened(t, out).RemoveUnusedObjects(); n != 0 {
				t.Errorf("the saved file has %d objects nothing uses", n)
			}
		})
	}
}

// The tree the file had is not saved beside the one built from the loaded
// bookmarks: a removed bookmark's action went on being saved with it.
func TestRemovedBookmarkOfAFileIsNotSaved(t *testing.T) {
	stays := []string{keptMark}
	for name, remove := range map[string]func(t *testing.T, d *Document){
		"RemoveAt": func(t *testing.T, d *Document) {
			if err := d.Outlines().RemoveAt(1); err != nil {
				t.Fatal(err)
			}
		},
		"Remove": func(t *testing.T, d *Document) {
			if !d.Outlines().Remove(d.Outlines().At(1)) {
				t.Fatal("no such bookmark")
			}
		},
		"Remove after a save": func(t *testing.T, d *Document) {
			d.Outlines()
			saved(t, d)
			if !d.Outlines().Remove(d.Outlines().At(1)) {
				t.Fatal("no such bookmark")
			}
		},
		"RemoveAt after a save": func(t *testing.T, d *Document) {
			d.Outlines()
			saved(t, d)
			if err := d.Outlines().RemoveAt(1); err != nil {
				t.Fatal(err)
			}
		},
		"a bookmark below the removed one": func(t *testing.T, d *Document) {
			top := NewOutlineItemCollection(d)
			top.SetTitle("top")
			gone := d.Outlines().At(1)
			if err := d.Outlines().RemoveAt(1); err != nil {
				t.Fatal(err)
			}
			if err := top.Add(gone); err != nil {
				t.Fatal(err)
			}
			if err := d.Outlines().Add(top); err != nil {
				t.Fatal(err)
			}
			saved(t, d) // the bookmark is back in the tree: its action stays
			if !fileHolds(saved(t, d), removedMark) {
				t.Fatal("a bookmark put back into the tree lost its action")
			}
			if err := d.Outlines().RemoveAt(1); err != nil {
				t.Fatal(err)
			}
		},
		"SetAction over the action": func(t *testing.T, d *Document) {
			saved(t, d.Outlines().doc)
			d.Outlines().At(1).SetAction(nil)
			if err := d.Outlines().RemoveAt(1); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := fileBookmarks(t)
			remove(t, d)
			after := saved(t, d)
			if fileHolds(after, removedMark) {
				t.Error("the saved file still holds the removed bookmark's script")
			}
			if got := bookmarkScripts(t, after); fmt.Sprint(got) != fmt.Sprint(stays) {
				t.Errorf("scripts of the bookmarks: %q, want %q", got, stays)
			}
		})
	}
}

// Changing a bookmark read from a file reads its action into memory: the
// object the file had it in is not saved beside the one written from there.
func TestChangedBookmarkOfAFileLeavesItsActionObject(t *testing.T) {
	d := fileBookmarks(t)
	objects := func(file []byte) int { return len(reopened(t, file).objects) }
	untouched := objects(saved(t, d))
	d.Outlines().At(1).SetAction(NewJavaScriptAction("app.alert('" + keptMark + " again')"))
	after := saved(t, d)
	if fileHolds(after, removedMark) {
		t.Error("the saved file still holds the script the bookmark had")
	}
	// The action and its script were two objects; the new action is written in place.
	if got := objects(after); got != untouched-2 {
		t.Errorf("%d objects in the file, %d before the change: want two fewer", got, untouched)
	}
}

// A stamp whose image was cleared is not a custom one when the file is
// opened again: its appearance went on listing the image.
func TestClearedStampImageIsNotTheStampsAfterReopening(t *testing.T) {
	d := NewDocument(595, 842)
	a := NewStampAnnotation(pageOf(t, d, 1), removedRect, StampNameDraft)
	if err := pageOf(t, d, 1).Annotations().Add(a); err != nil {
		t.Fatal(err)
	}
	if err := a.SetCustomImageFromStream(bytes.NewReader(markedJPEG(removedMark))); err != nil {
		t.Fatal(err)
	}
	stampOf := func(d *Document) *StampAnnotation {
		s, ok := pageOf(t, d, 1).Annotations().At(0).(*StampAnnotation)
		if !ok {
			t.Fatal("the annotation is not a stamp")
		}
		return s
	}
	d = reopened(t, saved(t, d))
	if !stampOf(d).HasCustomImage() {
		t.Fatal("the stamp has no image after reopening: the case tests nothing")
	}
	stampOf(d).ClearCustomImage()
	back := reopened(t, saved(t, d))
	if stampOf(back).HasCustomImage() {
		t.Error("the stamp has its image again after reopening")
	}
	// The label is drawn in a font, which the appearance keeps listing.
	res := existingAPNResources(&stampOf(back).annotationBase)
	if fonts, ok := resolveRefToDict(back.objects, res["/Font"]); !ok || len(fonts) != 1 {
		t.Errorf("fonts of the stamp's appearance: %v", res["/Font"])
	}
	if _, ok := res["/XObject"]; ok {
		t.Errorf("the stamp's appearance lists XObjects: %v", res["/XObject"])
	}
}

// A destination made for a page keeps the page's number. With pages deleted
// the number may be past the end: saving panicked. The entry is written
// without a destination.
func TestDestinationPastTheLastPageIsLeftOut(t *testing.T) {
	d := NewDocument(595, 842)
	keptAndRemovedPages(t, d)
	second := NewDestinationFit(pageOf(t, d, 2))
	it := NewOutlineItemCollection(d)
	it.SetTitle("to the second page")
	it.SetDestination(second)
	if err := d.Outlines().Add(it); err != nil {
		t.Fatal(err)
	}
	if err := d.NamedDestinations().Add("second", second); err != nil {
		t.Fatal(err)
	}
	if err := d.NamedDestinations().Add("first", NewDestinationFit(pageOf(t, d, 1))); err != nil {
		t.Fatal(err)
	}
	d.SetOpenAction(NewGoToDestinationAction(second))
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	back := reopened(t, saved(t, d))
	items := back.Outlines().All()
	if len(items) != 1 || items[0].Title() != "to the second page" {
		t.Fatalf("bookmarks: %d", len(items))
	}
	if dest := items[0].Destination(); dest != nil {
		t.Errorf("the bookmark's destination: %#v, want none", dest)
	}
	if names := back.NamedDestinations().Names(); fmt.Sprint(names) != "[first]" {
		t.Errorf("named destinations: %v, want the one of the first page", names)
	}
}

// A bookmark's destination may be an object of the file too, and is read
// from there when the bookmark is written.
func TestLoadedBookmarkKeepsADestinationHeldAsAnObject(t *testing.T) {
	src := NewDocument(595, 842)
	it := NewOutlineItemCollection(src)
	it.SetTitle("bookmark")
	it.SetDestination(NewDestinationFit(pageOf(t, src, 1)))
	if err := src.Outlines().Add(it); err != nil {
		t.Fatal(err)
	}
	d := reopened(t, saved(t, src))
	moved := false
	for _, id := range sortedObjectIDs(d.objects) {
		if item, ok := d.objects[id].Value.(pdfDict); ok {
			if dest, ok := item["/Dest"].(pdfArray); ok {
				item["/Dest"] = asObject(d, dest)
				moved = true
			}
		}
	}
	if !moved {
		t.Fatal("no bookmark destination to make an object")
	}
	d = reopened(t, saved(t, d))
	if n := d.Outlines().Count(); n != 1 {
		t.Fatalf("%d bookmarks", n)
	}
	d.RemoveUnusedObjects()
	back := reopened(t, saved(t, d))
	if dest := back.Outlines().At(0).Destination(); dest == nil || dest.Page().Number() != 1 {
		t.Errorf("the bookmark's destination after the save: %#v", dest)
	}
}

// A font loaded in this session that only a removed page drew with goes with
// the page, its record of the characters drawn included; drawing with it
// afterwards embeds it again.
func TestSessionFontOfARemovedPageGoesAndComesBack(t *testing.T) {
	d := NewDocument(595, 842)
	if err := d.AddBlankPage(595, 842); err != nil {
		t.Fatal(err)
	}
	font, err := d.LoadFont("testdata/DejaVuSans.ttf")
	if err != nil {
		t.Fatal(err)
	}
	unused, err := d.LoadFont("testdata/SourceSerif4-Regular.otf")
	if err != nil {
		t.Fatal(err)
	}
	if err := pageOf(t, d, 2).AddText("QWXZ", TextStyle{Font: font, Size: 12}, removedRect); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(saved(t, d), []byte("/FontFile2")) {
		t.Fatal("the font is not embedded before the page is deleted: the case tests nothing")
	}
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	after := saved(t, d)
	if bytes.Contains(after, []byte("/FontFile2")) {
		t.Error("the font only the deleted page used was saved")
	}
	if !bytes.Contains(after, []byte("/FontFile3")) {
		t.Error("a font loaded and not used yet went with the page")
	}
	for _, f := range []Font{font, unused} {
		if err := pageOf(t, d, 1).AddText("again", TextStyle{Font: f, Size: 12}, removedRect); err != nil {
			t.Fatal(err)
		}
	}
	back := reopened(t, saved(t, d))
	text, err := back.ExtractText()
	if err != nil || strings.Count(text[0], "again") != 2 {
		t.Errorf("text drawn with the fonts afterwards: %q, %v", text, err)
	}
	// The font embedded again lists the characters drawn since, not those of
	// the deleted page.
	for _, ef := range d.embeddedFonts {
		if ef != nil && ef.present() && len(ef.usedGlyphs) != len("again")-1 {
			t.Errorf("%d glyphs recorded for a font that drew %q", len(ef.usedGlyphs), "again")
		}
	}
}

// A page object the document's pages do not list, which a removed entry
// pointed at, goes with the entry; not what has the number its /Parent
// names.
func TestRemovedEntryDoesNotTakeAPagesParent(t *testing.T) {
	d := NewDocument(595, 842)
	d.catalog = pdfDict{}
	probe := d.addObject(&pdfStream{Dict: pdfDict{}, Data: []byte(keptMark), Decoded: true})
	stray := asObject(d, pdfDict{"/Type": pdfName("/Page"), "/Parent": pdfRef{Num: probe}, "/Note": removedMark})
	d.catalog["/OpenAction"] = asObject(d, pdfDict{"/S": pdfName("/GoTo"), "/D": pdfArray{stray, pdfName("/Fit")}})
	if !fileHolds(saved(t, d), removedMark) {
		t.Fatal("the stray page is not saved: the case tests nothing")
	}
	d.RemoveOpenAction()
	after := saved(t, d)
	if fileHolds(after, removedMark) {
		t.Error("the page the removed action pointed at was saved")
	}
	if _, ok := d.objects[probe]; !ok || !fileHolds(after, keptMark) {
		t.Error("the object with the number of the page's /Parent went too")
	}
}

// Replacing an image takes what only the old one used with it.
func TestReplacedImageLeavesNothingOfTheOld(t *testing.T) {
	images := func(d *Document) int {
		n := 0
		for _, obj := range d.objects {
			if s, ok := obj.Value.(*pdfStream); ok && dictGetName(s.Dict, "/Subtype") == "/Image" {
				n++
			}
		}
		return n
	}
	replace := func(t *testing.T, d *Document) {
		infos, err := pageOf(t, d, 1).ImageInfos()
		if err != nil || len(infos) != 1 {
			t.Fatalf("images of the page: %d, %v", len(infos), err)
		}
		if err := infos[0].ReplaceFromStream(bytes.NewReader(markedJPEG(keptMark))); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("its soft mask", func(t *testing.T) {
		d := NewDocument(595, 842)
		if err := pageOf(t, d, 1).AddImageFromStream(bytes.NewReader(translucentPNG()), removedRect); err != nil {
			t.Fatal(err)
		}
		d = reopened(t, saved(t, d))
		if n := images(d); n != 2 {
			t.Fatalf("%d image streams with a translucent image, want the image and its mask", n)
		}
		replace(t, d)
		back := reopened(t, saved(t, d))
		if n := images(back); n != 1 {
			t.Errorf("%d image streams after the image was replaced with an opaque one", n)
		}
	})
	for _, key := range []string{"/ColorSpace", "/DecodeParms"} {
		t.Run("an object under "+key, func(t *testing.T) {
			d := NewDocument(595, 842)
			if err := pageOf(t, d, 1).AddImageFromStream(bytes.NewReader(markedJPEG("old")), removedRect); err != nil {
				t.Fatal(err)
			}
			for _, obj := range d.objects {
				if s, ok := obj.Value.(*pdfStream); ok && dictGetName(s.Dict, "/Subtype") == "/Image" {
					s.Dict[key] = asObject(d, pdfArray{pdfName("/DeviceRGB"), removedMark})
				}
			}
			d = reopened(t, saved(t, d))
			replace(t, d)
			if fileHolds(saved(t, d), removedMark) {
				t.Errorf("the object the old image had under %s was saved", key)
			}
		})
	}
}

// An appearance held as a dictionary of states is replaced by one stream:
// the states are not saved.
func TestRegeneratedAppearanceLeavesItsStates(t *testing.T) {
	d := NewDocument(595, 842)
	a := NewFreeTextAnnotation(pageOf(t, d, 1), removedRect, "note", TextStyle{Size: 12})
	if err := pageOf(t, d, 1).Annotations().Add(a); err != nil {
		t.Fatal(err)
	}
	state := asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/XObject"), "/Subtype": pdfName("/Form")}, Data: []byte("% " + removedMark), Decoded: true})
	a.dict["/AP"] = pdfDict{"/N": pdfDict{"/On": state}}
	d = reopened(t, saved(t, d))
	if !fileHolds(saved(t, d), removedMark) {
		t.Fatal("the appearance state is not saved: the case tests nothing")
	}
	note, ok := pageOf(t, d, 1).Annotations().At(0).(*FreeTextAnnotation)
	if !ok {
		t.Fatal("the annotation is not a free text one")
	}
	note.SetContents(keptMark)
	after := saved(t, d)
	if fileHolds(after, removedMark) {
		t.Error("the appearance state the annotation had was saved")
	}
	if !fileHolds(after, keptMark) {
		t.Error("the new appearance is not in the file")
	}
}

// RemoveUnusedObjects takes the trees read from the file as well, once the
// bookmarks and the named destinations are loaded: nothing is left for the
// save to drop.
func TestRemoveUnusedObjectsTakesTheTreesOfTheFile(t *testing.T) {
	src := NewDocument(595, 842)
	if err := src.NamedDestinations().Add(removedMark, NewDestinationFit(pageOf(t, src, 1))); err != nil {
		t.Fatal(err)
	}
	it := NewOutlineItemCollection(src)
	it.SetTitle(removedMark)
	if err := src.Outlines().Add(it); err != nil {
		t.Fatal(err)
	}
	d := reopened(t, saved(t, src))
	d.NamedDestinations().Clear()
	if err := d.Outlines().RemoveAt(0); err != nil {
		t.Fatal(err)
	}
	if n := d.RemoveUnusedObjects(); n < 3 {
		t.Errorf("RemoveUnusedObjects removed %d objects: want the two trees", n)
	}
	for id, obj := range d.objects {
		var b bytes.Buffer
		if err := writeValue(&b, obj.Value, func(n int) int { return n }, nil); err == nil && bytes.Contains(b.Bytes(), []byte(removedMark)) {
			t.Errorf("object %d still has a removed name: %s", id, b.String())
		}
	}
	if n := d.dropUnlinked(); n != 0 {
		t.Errorf("%d objects left for the save to drop", n)
	}
}

// A stamp drawn again draws its label in the font object it has: it does
// not make a new one each time.
func TestRegeneratedStampUsesItsFontAgain(t *testing.T) {
	d := NewDocument(595, 842)
	a := NewStampAnnotation(pageOf(t, d, 1), removedRect, StampNameDraft)
	if err := pageOf(t, d, 1).Annotations().Add(a); err != nil {
		t.Fatal(err)
	}
	font := func() pdfValue {
		fonts, _ := existingAPNResources(&a.annotationBase)["/Font"].(pdfDict)
		if len(fonts) != 1 {
			t.Fatalf("fonts of the stamp's appearance: %v", fonts)
		}
		for _, f := range fonts {
			return f
		}
		return nil
	}
	first, objects := font(), len(d.objects)
	a.SetName(StampNameApproved)
	if got := font(); got != first || len(d.objects) != objects {
		t.Errorf("the font is %v after the stamp was drawn again, %v before; %d objects, %d before", got, first, len(d.objects), objects)
	}
}

// What two removed things shared goes with the second of them, whatever it
// has come to hold in between: here the dictionary of images two pages share,
// and an image drawn on the second page after the first was deleted. Taken in
// the order of the calls, the first removal marked the shared dictionary by
// its own rule, which leaves everything made after it, and the second then
// found the dictionary dealt with.
func TestWhatRemovedThingsShareGoesWithTheLastOfThem(t *testing.T) {
	d := NewDocument(595, 842)
	for i := 0; i < 2; i++ {
		if err := d.AddBlankPage(595, 842); err != nil {
			t.Fatal(err)
		}
	}
	if err := pageOf(t, d, 1).AddText(keptMark, TextStyle{Size: 12}, removedRect); err != nil {
		t.Fatal(err)
	}
	// Each page has resources of its own, and the two name one dictionary
	// of images.
	shared := asObject(d, pdfDict{})
	d.pages[1].Value.(pdfDict)["/Resources"] = asObject(d, pdfDict{"/XObject": shared})
	d.pages[2].Value.(pdfDict)["/Resources"] = asObject(d, pdfDict{"/XObject": shared})
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	if err := pageOf(t, d, 2).AddImageFromStream(bytes.NewReader(markedJPEG(removedMark)), removedRect); err != nil {
		t.Fatal(err)
	}
	// No save in between: it would drop what the first removal left, and
	// the two would not meet.
	images, _ := d.objects[shared.Num].Value.(pdfDict)
	image, _ := images["/Im0"].(pdfRef)
	if stream, ok := d.objects[image.Num].Value.(*pdfStream); !ok || !bytes.Contains(stream.Data, []byte(removedMark)) {
		t.Fatalf("the image is not in the shared dictionary (%v): the case tests nothing", images)
	}
	if err := d.DeletePage(2); err != nil {
		t.Fatal(err)
	}
	after := saved(t, d)
	if fileHolds(after, removedMark) {
		t.Error("the saved file still holds the image of the deleted page")
	}
	if !fileHolds(after, keptMark) {
		t.Error("the saved file lost the page that was not deleted")
	}
	if n := reopened(t, after).RemoveUnusedObjects(); n != 0 {
		t.Errorf("the saved file has %d objects nothing uses", n)
	}
}

// A tree written anew on every call (the attachments here) is taken out and
// put back each time. What is recorded is the objects it named, which are no
// more than the document has, and none of them goes while the new tree names
// it.
func TestATreeWrittenAnewDropsNothingItStillNames(t *testing.T) {
	d := NewDocument(595, 842)
	for i := 0; i < 40; i++ {
		if _, err := d.EmbeddedFiles().AddFromStream(fmt.Sprintf("file%d.txt", i), strings.NewReader(keptMark)); err != nil {
			t.Fatal(err)
		}
	}
	if len(d.unlinked) > len(d.objects) {
		t.Errorf("%d removals recorded in a document of %d objects", len(d.unlinked), len(d.objects))
	}
	if n := d.dropUnlinked(); n != 0 {
		t.Errorf("%d objects dropped where nothing was removed", n)
	}
	if got := len(reopened(t, saved(t, d)).EmbeddedFiles().Names()); got != 40 {
		t.Errorf("%d files after a save, want 40", got)
	}
}

// Many pages removed in one call: a page listed twice stays while one of its
// places does, and the pages a Reorder keeps are not taken for removed ones
// because it was given every page there was.
func TestRemovingManyPagesKeepsThePagesStillListed(t *testing.T) {
	build := func(t *testing.T) *Document {
		d := NewDocument(595, 842)
		for i := 0; i < 7; i++ {
			if err := d.AddBlankPage(595, 842); err != nil {
				t.Fatal(err)
			}
		}
		for i := 1; i <= 8; i++ {
			mark := removedMark
			if i == 1 || i == 2 {
				mark = fmt.Sprintf("%s%d", keptMark, i)
			}
			if err := pageOf(t, d, i).AddText(mark, TextStyle{Size: 12}, removedRect); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	for name, remove := range map[string]func(t *testing.T, d *Document){
		"DeletePages, one of them listed twice": func(t *testing.T, d *Document) {
			d.pages = append(d.pages, d.pages[1]) // page 2 again, as page 9
			if err := d.DeletePages(3, 4, 5, 6, 7, 8, 9); err != nil {
				t.Fatal(err)
			}
		},
		"Reorder": func(t *testing.T, d *Document) {
			if err := d.Reorder([]int{2, 1}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := build(t)
			remove(t, d)
			after := saved(t, d)
			if fileHolds(after, removedMark) {
				t.Error("the saved file still holds a deleted page")
			}
			for _, mark := range []string{keptMark + "1", keptMark + "2"} {
				if !fileHolds(after, mark) {
					t.Errorf("the saved file lost %s", mark)
				}
			}
			back := reopened(t, after)
			if back.NeedsRepair() || back.PageCount() != 2 {
				t.Errorf("the saved file: %d pages, repair %v", back.PageCount(), back.NeedsRepair())
			}
		})
	}
}
