// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"sync"
	"testing"
)

// What a call makes from a stream beyond decoding it was made again at every
// reference to the stream, whether the stream was decoded at open or not: the
// state of a JBIG2 globals stream for every image naming it, the alpha of a
// mask for every image under it, the samples of an image the render cache had
// no room for at every Do, the PNG of an image for every placement.

const sharers = 6

// eachSharer returns format repeated for every sharer, # replaced by its index
// and @ by its object number (6 and up: the shared stream is object 5).
func eachSharer(format string) string {
	var b strings.Builder
	for i := 0; i < sharers; i++ {
		b.WriteString(strings.NewReplacer("#", fmt.Sprint(i), "@", fmt.Sprint(6+i)).Replace(format))
	}
	return b.String()
}

// sharedBy is a one-page file whose object 5 is shared and whose objects 6 and
// up are sharer, drawn one after another as images /I0, /I1, ...
func sharedBy(shared, sharer string) []byte {
	objs := pageWith("", "", "<< /XObject << "+eachSharer("/I# @ 0 R ")+" >> >>", eachSharer("q 10 0 0 10 #0 0 cm /I# Do Q "))
	objs = append(objs, shared)
	for i := 0; i < sharers; i++ {
		objs = append(objs, sharer)
	}
	return hardeningPDF(objs...)
}

const grayImage = "/Type /XObject /Subtype /Image /ColorSpace /DeviceGray /BitsPerComponent 8"

// flateObject is a stream object whose data is stored Flate-coded: opening
// decodes it, so nothing of it is left to decode in a call.
func flateObject(dict string, data []byte) string {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, _ = w.Write(data)
	_ = w.Close()
	return streamObject(dict+" /Filter /FlateDecode", buf.Bytes())
}

// madeInCall runs op as one call and reports how many things of each kind
// the call made from streams.
func madeInCall(d *Document, op func(*Document)) map[string]int {
	l := d.holdDecoded()
	defer l.release()
	op(d)
	made := map[string]int{}
	for kind, n := range l.makes {
		made[kind] = n
	}
	return made
}

func TestSharedStreamWorkedOnOncePerCall(t *testing.T) {
	render := func(d *Document) { _, _ = d.RenderImage(1, RenderOptions{DPI: 36}) }
	extract := func(d *Document) { _, _ = d.ExtractImages() }
	mask16 := flateObject(grayImage+" /Width 16 /Height 16", bytes.Repeat([]byte{0x80}, 256))
	onePixel := func(mask string) string {
		return streamObject(grayImage+" /Width 1 /Height 1 "+mask, []byte{0})
	}
	placed := hardeningPDF(append(pageWith("", "", "<< /XObject << /Im 5 0 R >> >>", eachSharer("q 10 0 0 10 #0 0 cm /Im Do Q ")),
		flateObject(grayImage+" /Width 4 /Height 4", make([]byte, 16)))...)
	for _, c := range []struct {
		name string
		file []byte
		kind string
		ops  map[string]func(*Document)
	}{
		{"JBIG2 globals of several images",
			sharedBy(flateObject("", make([]byte, 64)),
				streamObject("/Type /XObject /Subtype /Image /Width 8 /Height 8 /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /JBIG2Decode /DecodeParms << /JBIG2Globals 5 0 R >>", []byte{0})),
			"jbig2globals", map[string]func(*Document){"RenderImage": render, "ExtractImages": extract}},
		{"soft mask of several images", sharedBy(mask16, onePixel("/SMask 5 0 R")),
			"softmask", map[string]func(*Document){"RenderImage": render, "ExtractImages": extract}},
		{"stencil mask of several images",
			sharedBy(flateObject("/Type /XObject /Subtype /Image /ImageMask true /BitsPerComponent 1 /Width 16 /Height 16", make([]byte, 32)),
				onePixel("/Mask 5 0 R")),
			"stencil", map[string]func(*Document){"RenderImage": render, "ExtractImages": extract}},
		{"image placed several times", placed, "extracted", map[string]func(*Document){"ExtractImages": extract}},
		{"image the render cache has no room for", placed, "samples", map[string]func(*Document){"RenderImage": func(d *Document) {
			saved := maxCachedImagePixels
			maxCachedImagePixels = 0
			defer func() { maxCachedImagePixels = saved }()
			render(d)
		}}},
	} {
		for name, op := range c.ops {
			t.Run(c.name+"/"+name, func(t *testing.T) {
				d := openHardening(t, c.file)
				if s, ok := d.objects[5].Value.(*pdfStream); !ok || !s.Decoded {
					t.Fatalf("object 5 is not a stream decoded at open: %T", d.objects[5].Value)
				}
				if got := madeInCall(d, op)[c.kind]; got != 1 {
					t.Errorf("made %d times in one call, want 1", got)
				}
				if l := d.decodes(); l.work != nil || l.made != nil || l.calls != 0 {
					t.Errorf("kept after the call: %d things, %d calls", len(l.work), l.calls)
				}
			})
		}
	}
}

// Each placement of an image extracted once has its own place and its own
// data: changing one image's bytes leaves the others'.
func TestExtractedOncePlacementsAreTheirOwn(t *testing.T) {
	d := openHardening(t, hardeningPDF(append(pageWith("", "", "<< /XObject << /Im 5 0 R >> >>", eachSharer("q 10 0 0 10 #0 0 cm /Im Do Q ")),
		streamObject(grayImage+" /Width 4 /Height 4", make([]byte, 16)))...))
	pages, err := d.ExtractImages()
	if err != nil {
		t.Fatal(err)
	}
	images := pages[0]
	if len(images) != sharers {
		t.Fatalf("%d images, want %d", len(images), sharers)
	}
	want := append([]byte(nil), images[1].Data...)
	for i := range images[0].Data {
		images[0].Data[i] = 0
	}
	for i, img := range images {
		if img.X != float64(10*i) {
			t.Errorf("image %d at x=%v, want %d", i, img.X, 10*i)
		}
		if i > 0 && !bytes.Equal(img.Data, want) {
			t.Errorf("image %d changed with image 0", i)
		}
	}
}

// Several pages of one call that draw an image decode it once.
func TestSamplesSharedByThePagesOfACall(t *testing.T) {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>"}
	for i := 0; i < 2; i++ {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 6 0 R /Resources << /XObject << /Im 5 0 R >> >> >>")
	}
	objs = append(objs, streamObject(grayImage+" /Width 4 /Height 4", make([]byte, 16)), "<< /Length 0 >> stream\nq 10 0 0 10 0 0 cm /Im Do Q\nendstream")
	d := openHardening(t, hardeningPDF(objs...))
	made := madeInCall(d, func(d *Document) {
		for page := 1; page <= 2; page++ {
			if _, err := d.RenderImage(page, RenderOptions{DPI: 36}); err != nil {
				t.Fatal(err)
			}
		}
	})
	if made["samples"] != 1 {
		t.Errorf("decoded %d times for two pages of one call, want 1", made["samples"])
	}
}

// workStreams is a document with n streams of its own, each of one byte.
func workStreams(n int) (*Document, []*pdfStream) {
	d := NewDocument(100, 100)
	streams := make([]*pdfStream, n)
	for i := range streams {
		streams[i] = &pdfStream{Dict: pdfDict{}, Data: []byte{byte(i)}, Decoded: true}
		d.addObject(streams[i])
	}
	return d, streams
}

func TestMadeOnce(t *testing.T) {
	d, s := workStreams(2)
	if s[0].lazy != d.decodes() {
		t.Fatal("a stream added to a document is not the document's")
	}
	calls := 0
	mk := func() (int, int, int) { calls++; return calls, 10, 100 }

	// Outside a call, and for a stream no document owns: made at each use.
	for i := 0; i < 2; i++ {
		madeOnce(s[0], "k", mk)
		madeOnce(&pdfStream{Data: []byte{1}}, "k", mk)
		madeOnce[int](nil, "k", mk)
	}
	if calls != 6 {
		t.Fatalf("made %d times outside a call, want 6", calls)
	}
	if l := d.decodes(); l.work != nil || l.made != nil {
		t.Fatal("kept outside a call")
	}

	l := d.holdDecoded()
	defer l.release()
	calls = 0
	first, _ := madeOnce(s[0], "k", mk)
	again, ok := madeOnce(s[0], "k", mk)
	if !ok || calls != 1 || again != first {
		t.Fatalf("second use: made %d times, value %d then %d, ok %v", calls, first, again, ok)
	}
	// Another kind and another stream are other things.
	madeOnce(s[0], "other", mk)
	madeOnce(s[1], "k", mk)
	if calls != 3 || l.wheld != 30 {
		t.Fatalf("made %d things holding %d, want 3 holding 30", calls, l.wheld)
	}
	// Replaced data is other data: made anew, and not as a repeat.
	before := l.again
	s[0].Data = []byte{9}
	if v, ok := madeOnce(s[0], "k", mk); !ok || v != 4 || l.again != before || l.wheld != 30 {
		t.Fatalf("after the data was replaced: value %d, ok %v, charged %d, holding %d", v, ok, before-l.again, l.wheld)
	}
}

func TestMadeOnceKeepsNoMoreThanTheOpenBudget(t *testing.T) {
	saved := maxEagerTotal
	maxEagerTotal = 25
	defer func() { maxEagerTotal = saved }()
	d, s := workStreams(3)
	l := d.holdDecoded()
	defer l.release()
	mk := func() (int, int, int) { return 0, 10, 100 }
	for _, stream := range s {
		madeOnce(stream, "k", mk)
	}
	if len(l.work) != 2 || l.wheld != 20 || l.work[workKey{s[0], "k"}] != nil {
		t.Fatalf("kept %d things holding %d, the first among them: %v", len(l.work), l.wheld, l.work[workKey{s[0], "k"}] != nil)
	}
	// One thing past the budget stays while it is the last made.
	madeOnce(s[0], "big", func() (int, int, int) { return 0, 1000, 1000 })
	if len(l.work) != 1 || l.wheld != 1000 {
		t.Fatalf("kept %d things holding %d after one past the budget", len(l.work), l.wheld)
	}
}

// Making again what the call made and dropped is charged what making it
// took, not what it held, and refused once the allowance is spent.
func TestRepeatedWorkAllowance(t *testing.T) {
	saved := maxEagerTotal
	maxEagerTotal = 0 // only the last thing made is kept
	defer func() { maxEagerTotal = saved }()
	d, s := workStreams(2)
	l := d.holdDecoded()
	defer l.release()
	if l.again != callAllowance(0) {
		t.Fatalf("allowance %d, want %d", l.again, callAllowance(0))
	}
	calls := 0
	mk := func() (int, int, int) { calls++; return 7, 1, 100 }
	madeOnce(s[0], "k", mk)
	madeOnce(s[1], "k", mk)
	if l.again != callAllowance(0) {
		t.Fatalf("the first making of a thing was charged %d", callAllowance(0)-l.again)
	}
	l.again = 250
	for i := 0; i < 2; i++ { // each pushes the other out
		if _, ok := madeOnce(s[i], "k", mk); !ok {
			t.Fatalf("repeat %d refused with %d left", i, l.again)
		}
	}
	if l.again != 50 || calls != 4 {
		t.Fatalf("left %d after %d makings, want 50 after 4", l.again, calls)
	}
	if v, ok := madeOnce(s[0], "k", mk); ok || v != 0 || calls != 4 {
		t.Fatalf("made past the allowance: value %d, ok %v, %d makings", v, ok, calls)
	}
	// What is kept is still given.
	if v, ok := madeOnce(s[1], "k", mk); !ok || v != 7 {
		t.Fatalf("the kept thing: value %d, ok %v", v, ok)
	}

	// mayRepeat: the first time is free, later ones are charged, then refused.
	l.again = 150
	for i, want := range []bool{true, true, false} {
		if got := mayRepeat(s[0], "grow", 100); got != want {
			t.Fatalf("mayRepeat %d = %v with %d left", i, got, l.again)
		}
	}
	if l.again != 50 {
		t.Fatalf("left %d, want 50", l.again)
	}
	// A negative cost, from a negative size in a dictionary, is no credit
	// (GHSA-47rr-m6qm-r2rh): done again it is refused, and the rest stays.
	for i, want := range []bool{true, false} {
		if got := mayRepeat(s[1], "negative", -1000); got != want {
			t.Fatalf("mayRepeat of a negative cost %d = %v with %d left", i, got, l.again)
		}
	}
	if l.again != 50 {
		t.Fatalf("left %d after a negative cost, want 50", l.again)
	}
	if !mayRepeat(nil, "grow", 100) || !mayRepeat(&pdfStream{}, "grow", 1<<30) {
		t.Fatal("a stream no document owns is refused")
	}
}

// decodedPNG decodes an extracted image.
func decodedPNG(t *testing.T, img Image) image.Image {
	t.Helper()
	m, err := png.Decode(bytes.NewReader(img.Data))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// One-pixel images under one larger mask were each brought to the mask's
// grid. The first of a call still is; the others are charged to the call's
// allowance for repeated work, and past it take the mask at their own size.
func TestImagesGrownToASharedMaskAreBounded(t *testing.T) {
	var onePixelJPEG bytes.Buffer
	if err := jpeg.Encode(&onePixelJPEG, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, mask, sharer string
		alpha              uint32
	}{
		{"soft mask", streamObject(grayImage+" /Width 16 /Height 16", bytes.Repeat([]byte{0x80}, 256)),
			streamObject(grayImage+" /Width 1 /Height 1 /SMask 5 0 R", []byte{0}), 0x80},
		// A stencil is brought to the mask's grid on the JPEG and JPEG 2000
		// paths only; elsewhere the mask comes to the image.
		{"stencil over a JPEG", streamObject("/Type /XObject /Subtype /Image /ImageMask true /BitsPerComponent 1 /Width 16 /Height 16", make([]byte, 32)),
			streamObject("/Type /XObject /Subtype /Image /ColorSpace /DeviceRGB /BitsPerComponent 8 /Width 1 /Height 1 /Filter /DCTDecode /Mask 5 0 R", onePixelJPEG.Bytes()), 0xff},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := openHardening(t, sharedBy(c.mask, c.sharer))
			l := d.holdDecoded()
			defer l.release()
			l.again = 2 * 4 * 16 * 16 // two more images of the mask's size
			pages, err := d.ExtractImages()
			if err != nil {
				t.Fatal(err)
			}
			if len(pages[0]) != sharers {
				t.Fatalf("%d images, want %d", len(pages[0]), sharers)
			}
			for i, img := range pages[0] {
				want := 1
				if i < 3 {
					want = 16
				}
				m := decodedPNG(t, img)
				if img.Width != want || img.Height != want || m.Bounds().Dx() != want {
					t.Errorf("image %d is %dx%d (PNG %d wide), want %d", i, img.Width, img.Height, m.Bounds().Dx(), want)
				}
				if _, _, _, a := m.At(0, 0).RGBA(); a>>8 != c.alpha {
					t.Errorf("image %d: alpha %#x, want the mask's %#x", i, a>>8, c.alpha)
				}
			}
			if l.again != 0 {
				t.Errorf("%d of the allowance left, want 0", l.again)
			}
		})
	}
}

// A mask's alpha is shared by the images under it: an image that also has a
// colour key or a stencil must not write its own masking into it.
func TestSharedMaskAlphaIsNotChanged(t *testing.T) {
	const two = grayImage + " /Width 2 /Height 2 /SMask 5 0 R"
	objs := pageWith("", "", "<< /XObject << /A 6 0 R /C 7 0 R /B 8 0 R >> >>",
		"q 10 0 0 10 0 0 cm /A Do Q q 10 0 0 10 20 0 cm /C Do Q q 10 0 0 10 40 0 cm /B Do Q")
	objs = append(objs,
		streamObject(grayImage+" /Width 2 /Height 2", []byte{255, 255, 255, 255}), // 5: the soft mask
		streamObject(two+" /Mask [0 0]", []byte{0, 10, 20, 30}),                   // 6: colour key takes the first pixel
		streamObject(two+" /Mask 9 0 R", []byte{10, 10, 10, 10}),                  // 7: stencil takes the first pixel
		streamObject(two, []byte{10, 10, 10, 10}),                                 // 8: the mask alone
		streamObject("/Type /XObject /Subtype /Image /ImageMask true /BitsPerComponent 1 /Width 2 /Height 2", []byte{0x80, 0x00}))
	d := openHardening(t, hardeningPDF(objs...))
	pages, err := d.ExtractImages()
	if err != nil {
		t.Fatal(err)
	}
	if len(pages[0]) != 3 {
		t.Fatalf("%d images, want 3", len(pages[0]))
	}
	alpha := func(i, x, y int) uint32 {
		_, _, _, a := decodedPNG(t, pages[0][i]).At(x, y).RGBA()
		return a >> 8
	}
	for i, name := range []string{"colour key", "stencil"} {
		if a := alpha(i, 0, 0); a != 0 {
			t.Errorf("image with a %s: first pixel alpha %d, want 0", name, a)
		}
		if a := alpha(i, 1, 1); a != 255 {
			t.Errorf("image with a %s: last pixel alpha %d, want 255", name, a)
		}
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			if a := alpha(2, x, y); a != 255 {
				t.Errorf("image under the mask alone: alpha %d at %d,%d, want 255", a, x, y)
			}
		}
	}
}

// jbig2Seg is a segment of an embedded JBIG2 stream.
func jbig2Seg(number uint32, typ byte, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, number)
	b = append(b, typ, 0, 1) // no referred-to segments, page 1
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

// Images share the state their globals stream left. Globals that draw on the
// page give each image a page of its own; what they export is found from the
// image's segments, which may replace it for themselves.
func TestJBIG2GlobalsStateIsShared(t *testing.T) {
	info := func(height uint32) []byte { // page information: 8 wide, default pixel 1
		d := make([]byte, 19)
		binary.BigEndian.PutUint32(d[0:], 8)
		binary.BigEndian.PutUint32(d[4:], height)
		d[16] = 4
		return d
	}
	region := func(coded ...byte) []byte { // generic region 8x8 at 0,0, combined by XOR
		d := make([]byte, 17, 64)
		binary.BigEndian.PutUint32(d[0:], 8)
		binary.BigEndian.PutUint32(d[4:], 8)
		d[16] = 2
		d = append(d, 0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe) // template 0 and its AT pixels
		return append(d, coded...)
	}
	img := jbig2Seg(2, 38, region(0x5a, 0xc3, 0x17, 0x99, 0x2e, 0x71, 0x08, 0xd4, 0x63, 0xb0, 0x4f, 0x21))
	drawn := jbig2Seg(1, 38, region(0x11, 0xe7, 0x40, 0x3c, 0x9a, 0x05, 0xf2, 0x68, 0xbd, 0x26, 0x7f, 0x93))
	var shared *jbig2State
	for name, globals := range map[string][]byte{
		"a page":              jbig2Seg(0, 48, info(8)),
		"a page drawn on":     append(jbig2Seg(0, 48, info(8)), drawn...),
		"a page of no height": jbig2Seg(0, 48, info(0xffffffff)),
	} {
		// What one stream of the globals' segments and the image's gives.
		want, err := jbig2Decode(append(append([]byte(nil), globals...), img...), nil, 8, 8)
		if err != nil {
			t.Fatal(err)
		}
		if blank, _ := jbig2Decode(globals, nil, 8, 8); bytes.Equal(want, blank) {
			t.Fatalf("globals with %s: the image draws nothing, the test shows nothing", name)
		}
		shared = jbig2GlobalsState(globals, nil)
		var before jbig2Bitmap
		if shared != nil {
			for _, row := range shared.page {
				before = append(before, append([]byte(nil), row...))
			}
		}
		for i := 0; i < 2; i++ {
			got, err := jbig2Decode(img, shared, 8, 8)
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("globals with %s, decode %d: %x, want %x (%v)", name, i, got, want, err)
			}
		}
		if shared != nil && fmt.Sprint(shared.page) != fmt.Sprint(before) {
			t.Errorf("globals with %s: their page was drawn on", name)
		}
	}
	shared = jbig2GlobalsState(jbig2Seg(0, 48, info(8)), nil)

	a, b := jbig2Bitmap{{1}}, jbig2Bitmap{{0}}
	shared.symbols[7] = []jbig2Bitmap{a}
	shared.patterns[8] = []jbig2Bitmap{a}
	shared.tables[9] = newHuffTable(nil)
	st := newJBIG2State()
	st.globals = shared
	if got := st.gatherInputSymbols([]uint32{7, 70}); len(got) != 1 {
		t.Errorf("%d symbols found in the globals, want 1", len(got))
	}
	if got, ok := st.patternsOf(8); !ok || len(got) != 1 {
		t.Errorf("patterns of the globals not found")
	}
	if got := st.gatherCustomTables([]uint32{9}); len(got.tables) != 1 {
		t.Errorf("%d tables found in the globals, want 1", len(got.tables))
	}
	st.symbols[7] = []jbig2Bitmap{a, b}
	if got := st.gatherInputSymbols([]uint32{7}); len(got) != 2 {
		t.Errorf("the image's own segment 7 gives %d symbols, want its 2", len(got))
	}
	if len(shared.symbols[7]) != 1 {
		t.Error("the image's segment replaced the globals' for other images")
	}
	if shared.cost() <= 0 || (*jbig2State)(nil).cost() != 0 {
		t.Errorf("cost %d, and %d for none", shared.cost(), (*jbig2State)(nil).cost())
	}
}

// Calls reading one document side by side share what is made, and each gets
// the same result as alone (run with -race).
func TestCallWorkConcurrentReaders(t *testing.T) {
	d := openHardening(t, sharedBy(streamObject(grayImage+" /Width 16 /Height 16", bytes.Repeat([]byte{0x80}, 256)),
		streamObject(grayImage+" /Width 1 /Height 1 /SMask 5 0 R", []byte{0})))
	alone, err := d.ExtractImages()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if g%2 == 0 {
				if _, err := d.RenderImage(1, RenderOptions{DPI: 36}); err != nil {
					t.Error(err)
				}
				return
			}
			pages, err := d.ExtractImages()
			if err != nil || len(pages[0]) != len(alone[0]) {
				t.Errorf("%d images (%v), want %d", len(pages[0]), err, len(alone[0]))
				return
			}
			for i := range pages[0] {
				if !bytes.Equal(pages[0][i].Data, alone[0][i].Data) {
					t.Errorf("image %d differs from the one extracted alone", i)
				}
			}
		}()
	}
	wg.Wait()
	if l := d.decodes(); l.calls != 0 || l.work != nil {
		t.Errorf("after the calls: %d running, %d things kept", l.calls, len(l.work))
	}
}
