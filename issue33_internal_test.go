// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
)

// hiddenTextForm is a page drawing a form whose text is set in a font that
// is not embedded. The form decodes to more than opening decodes, so it is
// left encoded.
func hiddenTextForm(t *testing.T) []byte {
	t.Helper()
	form := append([]byte("BT /F9 12 Tf 10 50 Td (Hidden) Tj ET\n"), bytes.Repeat([]byte(" "), maxEagerDecode+1<<20)...)
	objs := pageWith("", "", "<< /XObject << /Fm0 5 0 R >> >>", "q /Fm0 Do Q")
	objs = append(objs,
		streamObject("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F9 6 0 R >> >> /Filter [/FlateDecode /FlateDecode]", flateTwice(t, form)),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	return hardeningPDF(objs...)
}

// allowanceLeft starts a call on d that may decode no more than left bytes
// of the streams left encoded; release ends it.
func allowanceLeft(d *Document, left int) *lazyDecodes {
	l := d.holdDecoded()
	l.mu.Lock()
	l.left = left
	l.mu.Unlock()
	return l
}

// GitHub issue #33 point 1: once a call's decoding allowance is spent, a
// stream left encoded reads as one that does not decode, and the PDF/A passes
// saw no text in it: ConvertToPDFA neither embedded the font the text is set
// in nor reported it, and called the file conformant. A report now says what
// the call was not let to read.
func TestPDFAReportSaysWhatWasNotDecoded(t *testing.T) {
	file := hiddenTextForm(t)
	for _, left := range []int{0, 1 << 20} { // spent, and too little for the form
		d, err := openCrafted(t, file)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		form := d.objects[5].Value.(*pdfStream)
		if form.Decoded {
			t.Fatal("the form was decoded at open; the test needs it left encoded")
		}
		l := allowanceLeft(d, left)
		if _, err := decodeStreamOnce(form); !errors.Is(err, errLazyBudget) {
			t.Errorf("%d left: the form read with %v, want the allowance spent", left, err)
		}
		v := d.ValidatePDFA(PDFA2B)
		if v.Conformant || !pdfaHasRule(v, "STREAM_NOT_DECODED") {
			t.Errorf("%d left: ValidatePDFA: conformant %v, issues %v", left, v.Conformant, v.Issues)
		}
		r, err := d.ConvertToPDFA(PDFA2B)
		if err != nil {
			t.Fatal(err)
		}
		if r.Conformant || !pdfaHasRule(r, "STREAM_NOT_DECODED") {
			t.Errorf("%d left: ConvertToPDFA: conformant %v, issues %v", left, r.Conformant, r.Issues)
		}
		if !strings.Contains(fmt.Sprint(r.Issues), "1 stream or page was not decoded") {
			t.Errorf("%d left: the issue does not count one stream: %v", left, r.Issues)
		}
		ua := d.ValidatePDFUA()
		found := false
		for _, i := range ua.Issues {
			found = found || i.Rule == "UA_STREAM_NOT_DECODED"
		}
		if !found {
			t.Errorf("%d left: ValidatePDFUA does not say a stream was not decoded: %v", left, ua.Issues)
		}
		l.release()

		// The next call has its own allowance: it reads the form, embeds the
		// font, and has nothing of the kind to report.
		r, err = d.ConvertToPDFA(PDFA2B)
		if err != nil {
			t.Fatal(err)
		}
		if !r.Conformant {
			t.Errorf("%d left: converted with an allowance of its own: issues %v", left, r.Issues)
		}
		if font, _ := d.objects[6].Value.(pdfDict); !fontDescriptorHasFile(d.objects, font) {
			t.Errorf("%d left: the font of the form's text is not embedded", left)
		}
	}
}

// A stream whose data is damaged is not one left unread: there is nothing in
// it to check, and veraPDF passes such a file.
func TestDamagedStreamIsNotReportedUndecoded(t *testing.T) {
	bad := "x\x9c" + strings.Repeat("\xff\x00garbage", 20)
	objs := pageWith("", "", "<< /XObject << /Fm0 5 0 R >> >>", "q /Fm0 Do Q")
	objs = append(objs, streamObject("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << >> /Filter /FlateDecode", []byte(bad)))
	d, err := openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	r, err := d.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Conformant {
		t.Errorf("a damaged form: issues %v", r.Issues)
	}
	for _, c := range []struct {
		err  error
		want bool
	}{
		{errLazyBudget, true},
		{errDecodedTooLarge, true},
		{fmt.Errorf("page 3: %w", errDecodedTooLarge), true},
		{errors.New("zlib: invalid header"), false},
		{nil, false},
	} {
		if got := notDecodedForLimit(c.err); got != c.want {
			t.Errorf("notDecodedForLimit(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

// What a call was not let to read is counted once for each stream and page,
// while the call runs, and forgotten with it.
func TestUnreadIsCountedForTheCall(t *testing.T) {
	d := NewDocument(200, 200)
	l := d.decodes()
	page := d.pages[0]
	l.notRead(page) // no call is running
	if n := l.unread(); n != 0 {
		t.Errorf("outside a call: %d unread, want none", n)
	}
	h := d.holdDecoded()
	l.notRead(page)
	l.notRead(page)
	l.notRead(nil)
	if n := l.unread(); n != 1 {
		t.Errorf("a page reported twice: %d unread, want 1", n)
	}
	if msg := d.contentNotRead(); !strings.HasPrefix(msg, "1 stream or page was ") {
		t.Errorf("message %q", msg)
	}
	inner := d.holdDecoded() // a nested call sees what the outer one was refused
	if n := l.unread(); n != 1 {
		t.Errorf("in a nested call: %d unread, want 1", n)
	}
	inner.release()
	if n := l.unread(); n != 1 {
		t.Errorf("after the nested call: %d unread, want 1", n)
	}
	h.release()
	if n := l.unread(); n != 0 {
		t.Errorf("after the call: %d unread, want none", n)
	}
	if msg := d.contentNotRead(); msg != "" {
		t.Errorf("message %q after the call", msg)
	}
	var none *lazyDecodes
	none.notRead(page)
	if none.unread() != 0 {
		t.Error("a nil record counts something")
	}
}

// What is made of a stream is kept with it for as long as the document
// lives. Made of a stream the call was refused, a CMap of its encoded bytes
// stayed for every later call; nothing is kept of it now.
func TestMemoizedKeepsNothingOfARefusedStream(t *testing.T) {
	d := NewDocument(200, 200)
	plain := []byte("what the stream holds")
	s := &pdfStream{Dict: pdfDict{"/Filter": pdfName("/FlateDecode")}, Data: flateOf(t, plain)}
	d.ownStream(s)
	made := 0
	mk := func(b []byte) string { made++; return string(b) }

	l := allowanceLeft(d, 0)
	if got := memoized(s, "kind", mk); got != "" {
		t.Errorf("made of a refused stream: %q, want it made of nothing", got)
	}
	l.release()

	l = d.holdDecoded()
	if got := memoized(s, "kind", mk); got != string(plain) {
		t.Errorf("the next call made %q, want %q", got, plain)
	}
	l.release()
	if got := memoized(s, "kind", mk); got != string(plain) || made != 2 {
		t.Errorf("then %q, made %d times; want what was kept, made twice in all", got, made)
	}

	// A stream that does not decode reads as it is stored, as before, and
	// what is made of that is kept.
	bad := &pdfStream{Dict: pdfDict{"/Filter": pdfName("/FlateDecode")}, Data: []byte("not zlib")}
	d.ownStream(bad)
	made = 0
	for i := 0; i < 2; i++ {
		if got := memoized(bad, "kind", mk); got != "not zlib" {
			t.Errorf("a damaged stream: made %q", got)
		}
	}
	if made != 1 {
		t.Errorf("a damaged stream: made %d times, want once", made)
	}
}

// GitHub issue #33 point 2: a real with a whole value was written without a
// decimal point, so one past 2,147,483,647 became an integer PDF/A does not
// allow, and 3000000000.0 in a file that conformed came back as 3000000000.
func TestWholeRealPastIntegerRangeIsWrittenAsReal(t *testing.T) {
	// Where an int is 32 bits, an integer up to 32 bits unsigned is read as
	// a real and written back as the integer it was.
	wide := strconv.IntSize == 64
	pick := func(real, integer string) string {
		if wide {
			return real
		}
		return integer
	}
	for _, c := range []struct {
		val  float64
		want string
	}{
		{0, "0"},
		{200, "200"},
		{-200, "-200"},
		{0.5, "0.5"},
		{math.MaxInt32, "2147483647"},
		{math.MinInt32, "-2147483648"},
		{math.MaxInt32 + 0.5, "2147483647.5"},
		{math.MaxInt32 + 1, pick("2147483648.0", "2147483648")},
		{math.MinInt32 - 1, pick("-2147483649.0", "-2147483649")},
		{3e9, pick("3000000000.0", "3000000000")},
		{math.MaxUint32, pick("4294967295.0", "4294967295")},
		{math.MaxUint32 + 1, "4294967296.0"},
		{1e20, "100000000000000000000.0"},
		{-1e20, "-100000000000000000000.0"},
		{9223372036854775808, "9223372036854776000.0"}, // the shortest digits that read back as 2^63
	} {
		if got := realString(c.val); got != c.want {
			t.Errorf("realString(%v) = %q, want %q", c.val, got, c.want)
		}
		var buf bytes.Buffer
		if err := writeValue(&buf, c.val, nil, nil); err != nil || buf.String() != c.want {
			t.Errorf("writeValue(%v) = %q, %v; want %q", c.val, buf.String(), err, c.want)
		}
		buf.Reset()
		serializeOperand(&buf, c.val)
		if buf.String() != c.want {
			t.Errorf("serializeOperand(%v) = %q, want %q", c.val, buf.String(), c.want)
		}
		if got := formNum(c.val); got != c.want {
			t.Errorf("formNum(%v) = %q, want %q", c.val, got, c.want)
		}
		// Written and read again, the number is what it was, and of the kind
		// it was written as.
		back, err := parseValue(newLexer([]byte(c.want)))
		if err != nil {
			t.Errorf("%q does not parse: %v", c.want, err)
			continue
		}
		f, isReal := back.(float64)
		if n, isInt := back.(int); isInt {
			f = float64(n)
		}
		if f != c.val {
			t.Errorf("%q reads back as %v, want %v", c.want, back, c.val)
		}
		if strings.Contains(c.want, ".") && !isReal {
			t.Errorf("%q reads back as %T, want a real", c.want, back)
		}
	}
	// Content numbers are rounded to six places, and a whole one that
	// comes of it is a real still.
	for _, c := range []struct {
		val  float64
		want string
	}{
		{200, "200"},
		{0.25, "0.25"},
		{3e9, pick("3000000000.0", "3000000000")},
		{3e9 + 0.0000001, pick("3000000000.0", "3000000000")},
		{3e9 + 0.5, "3000000000.5"},
		{-1e12, "-1000000000000.0"},
		{math.Nextafter(math.MaxInt32, math.Inf(1)), "2147483647"}, // rounds to an integer within the range
		{math.Nextafter(math.MinInt32, math.Inf(-1)), "-2147483648"},
	} {
		if got := formatFloat(c.val); got != c.want {
			t.Errorf("formatFloat(%v) = %q, want %q", c.val, got, c.want)
		}
	}
	// What is no number is not made to look like one.
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if got := wholeAsReal("x", v); got != "x" {
			t.Errorf("wholeAsReal of %v appended to it: %q", v, got)
		}
	}
}

// extGStateFile is a page using a graphics state with the entry /X of the
// given value.
func extGStateFile(x string) []byte {
	objs := pageWith("", "", "<< /ExtGState << /G0 5 0 R >> >>", "/G0 gs 0 0 m 10 10 l S")
	return hardeningPDF(append(objs, "<< /Type /ExtGState /LW 1 /X "+x+" >>")...)
}

// The numbers of GitHub issue #33 point 2 through a file, each verdict as
// veraPDF 1.30 gives it for the file written, and the limits on a real that
// parts 2 and 3 set and nothing checked: none larger than 3.403e38, none but
// zero closer to it than 1.175e-38 (veraPDF 6.1.13-2 and 6.1.13-5).
func TestPDFANumberLimitsThroughAFile(t *testing.T) {
	if strconv.IntSize != 64 {
		t.Skip("an integer past 32 bits is read as a real where an int is 32 bits")
	}
	zeros := func(n int) string { return strings.Repeat("0", n) }
	for _, c := range []struct {
		x       string
		format  PDFAFormat
		written string // "" when not looked at
		bad     bool
	}{
		{"3000000000.0", PDFA2B, "/X 3000000000.0", false},
		{"3000000000.0", PDFA3B, "/X 3000000000.0", false},
		// An integer of 32 bits unsigned is taken for the signed one it was
		// written for (fixOutOfRangeNumbers), a larger one is left.
		{"3000000000", PDFA2B, "/X -1294967296", false},
		{"5000000000", PDFA2B, "/X 5000000000", true},
		{"-5000000000", PDFA3B, "/X -5000000000", true},
		{"100000000000000000000", PDFA2B, "/X 100000000000000000000.0", false},
		{"9223372036854775808", PDFA2B, "/X 9223372036854776000.0", false},
		{"-2147483648", PDFA2B, "/X -2147483648", false},
		{"-2147483649.0", PDFA2B, "/X -2147483649.0", false},
		{"3000000000.0", PDFA1B, "", true},            // past the ±32767 of part 1
		{"5000000000", PDFA4, "/X 5000000000", false}, // PDF 2.0 has no such limit
		// As large as a real may be.
		{"34029" + zeros(34) + ".0", PDFA2B, "", false},
		{"3403" + zeros(35) + ".0", PDFA2B, "", false},
		{"340301" + zeros(33) + ".0", PDFA2B, "", true},
		{"-1" + zeros(39) + ".0", PDFA2B, "", true},
		{"1" + zeros(39) + ".0", PDFA3B, "", true},
		{"1" + zeros(39) + ".0", PDFA4, "", false},
		// As close to zero. Closer, and it is written as 0, which a conversion
		// makes it (GitHub issue #35); as opened it is reported
		// (TestPDFAConversionZeroesRealsNearZero).
		{"0." + zeros(37) + "1176", PDFA2B, "/X 0." + zeros(37) + "1176", false},
		{"0." + zeros(37) + "1175", PDFA2B, "/X 0." + zeros(37) + "1175", false},
		{"0." + zeros(37) + "11749", PDFA2B, "/X 0", false},
		{"-0." + zeros(42) + "1", PDFA2B, "/X 0", false},
		{"0." + zeros(42) + "1", PDFA3B, "/X 0", false},
		{"0." + zeros(42) + "1", PDFA1B, "/X 0", false}, // veraPDF's part 1 has no such rule
		{"0." + zeros(42) + "1", PDFA4, "/X 0", false},
		{"0.0", PDFA2B, "", false},
	} {
		d, err := openCrafted(t, extGStateFile(c.x))
		if err != nil {
			t.Fatalf("/X %s: open: %v", c.x, err)
		}
		r, err := d.ConvertToPDFA(c.format)
		if err != nil {
			t.Fatal(err)
		}
		if got := pdfaHasRule(r, "NUMBER_OUT_OF_RANGE"); got != c.bad || r.Conformant == c.bad {
			t.Errorf("%s, /X %.30s: conformant %v, issues %v; want out of range %v", c.format, c.x, r.Conformant, r.Issues, c.bad)
		}
		if c.written == "" {
			continue
		}
		var out bytes.Buffer
		if _, err := d.WriteTo(&out); err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out.Bytes(), []byte(c.written+"\n")) {
			t.Errorf("%s, /X %s: the file written has no %q", c.format, c.x, c.written)
		}
	}
	// Saved as it is, a real stays a real and an integer an integer.
	for x, want := range map[string]string{"3000000000.0": "/X 3000000000.0\n", "3000000000": "/X 3000000000\n", "200.0": "/X 200\n"} {
		d, err := openCrafted(t, extGStateFile(x))
		if err != nil {
			t.Fatal(err)
		}
		if got := pdfaHasRule(d.ValidatePDFA(PDFA2B), "NUMBER_OUT_OF_RANGE"); got != (x == "3000000000") {
			t.Errorf("/X %s as opened: out of range reported %v", x, got)
		}
		var out bytes.Buffer
		if _, err := d.WriteTo(&out); err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out.Bytes(), []byte(want)) {
			t.Errorf("/X %s: the file saved has no %q", x, want)
		}
	}
	// The issue says which range it is.
	for x, want := range map[PDFAFormat]string{PDFA1B: "±32767", PDFA2B: "±3.403e38", PDFA3B: "±1.175e-38"} {
		d, err := openCrafted(t, extGStateFile("1"+zeros(39)+".0"))
		if err != nil {
			t.Fatal(err)
		}
		if issues := fmt.Sprint(d.ValidatePDFA(x).Issues); !strings.Contains(issues, want) || strings.Contains(issues, "±32767") != (x == PDFA1B) {
			t.Errorf("%s: issues %v, want the range %s named", x, issues, want)
		}
	}
	// In a content stream too.
	for _, c := range []struct {
		content string
		bad     bool
	}{
		{"0 0 m 3000000000.0 10 l S", false},
		{"0 0 m 0." + zeros(42) + "1 10 l S", true},
		{"0 0 m 1" + zeros(39) + ".0 10 l S", true},
	} {
		d, err := openCrafted(t, hardeningPDF(pageWith("", "", "<< >>", c.content)...))
		if err != nil {
			t.Fatal(err)
		}
		if got := pdfaHasRule(d.ValidatePDFA(PDFA2B), "NUMBER_OUT_OF_RANGE"); got != c.bad {
			t.Errorf("content %.40q: out of range reported %v, want %v", c.content, got, c.bad)
		}
	}
	// The case of the report: the page box is written as a real, and is not
	// conformant for its size alone (point 3).
	d := NewDocument(3e9, 200)
	r, err := d.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if pdfaHasRule(r, "NUMBER_OUT_OF_RANGE") || !pdfaHasRule(r, "PAGE_SIZE_OUT_OF_RANGE") {
		t.Errorf("NewDocument(3e9, 200): issues %v", r.Issues)
	}
	var out bytes.Buffer
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if want := "/MediaBox [0 0 3000000000.0 200]"; !bytes.Contains(out.Bytes(), []byte(want)) {
		t.Errorf("the file written has no %q", want)
	}
}

// GitHub issue #33 point 3: parts 2 and 3 keep a page boundary between 3 and
// 14,400 units in each direction, and nothing checked it:
// NewDocument(20000, 200) was called conformant. Each verdict is veraPDF
// 1.30's (rule 6.1.13-11) for the file written.
func TestPDFAPageBoundaries(t *testing.T) {
	const rule = "PAGE_SIZE_OUT_OF_RANGE"
	for _, c := range []struct {
		w, h   float64
		format PDFAFormat
		bad    bool
	}{
		{20000, 200, PDFA2B, true},
		{20000, 200, PDFA3B, true},
		{20000, 200, PDFA2U, true},
		{20000, 200, PDFA2A, true},
		{200, 20000, PDFA2B, true},
		{20000, 200, PDFA1B, false}, // veraPDF's part 1 has no such rule
		{20000, 200, PDFA4, false},  // PDF 2.0 has no such limit
		{2, 200, PDFA1B, false},
		{2, 200, PDFA4, false},
		{2, 200, PDFA2B, true},
		{200, 2, PDFA3B, true},
		{14400, 14400, PDFA2B, false},
		{3, 3, PDFA2B, false},
		{595, 842, PDFA2B, false},
	} {
		r, err := NewDocument(c.w, c.h).ConvertToPDFA(c.format)
		if err != nil {
			t.Fatal(err)
		}
		if got := pdfaHasRule(r, rule); got != c.bad {
			t.Errorf("%s, a page of %v by %v: reported %v, want %v (%v)", c.format, c.w, c.h, got, c.bad, r.Issues)
		}
		if c.format.part() != 1 && r.Conformant == c.bad {
			t.Errorf("%s, a page of %v by %v: conformant %v", c.format, c.w, c.h, r.Conformant)
		}
	}
	// Every boundary counts, by the distance between its edges.
	for _, c := range []struct {
		name string
		page string // the page's entries
		tree string // the page tree node's
		bad  string // the box named, "" when the page is fine
	}{
		{"a media box of 2.999", "/MediaBox [0 0 2.999 200]", "", "/MediaBox"},
		{"a media box of 14400.001", "/MediaBox [0 0 14400.001 200]", "", "/MediaBox"},
		{"a media box written backwards", "/MediaBox [200 200 0 0]", "", ""},
		{"a large one written backwards", "/MediaBox [20000 200 0 0]", "", "/MediaBox"},
		{"a media box away from the origin", "/MediaBox [-7200 0 7200.5 200]", "", "/MediaBox"},
		{"one of 14400 away from the origin", "/MediaBox [-7200 0 7200 200]", "", ""},
		{"an inherited media box", "", "/MediaBox [0 0 20000 200]", "/MediaBox"},
		{"an inherited crop box", "", "/MediaBox [0 0 200 200] /CropBox [0 0 20000 200]", "/CropBox"},
		{"a crop box", "/MediaBox [0 0 200 200] /CropBox [0 0 20000 200]", "", "/CropBox"},
		{"a bleed box", "/MediaBox [0 0 200 200] /BleedBox [0 0 200 20000]", "", "/BleedBox"},
		{"a trim box", "/MediaBox [0 0 200 200] /TrimBox [0 0 2 2]", "", "/TrimBox"},
		{"an art box", "/MediaBox [0 0 200 200] /ArtBox [10 10 12.5 100]", "", "/ArtBox"},
		{"boxes within the limits", "/MediaBox [0 0 14400 3] /CropBox [0 0 3 3] /TrimBox [1 0 4 3] /ArtBox [0 0 100 3] /BleedBox [0 0 14400 3]", "", ""},
		{"a user unit", "/MediaBox [0 0 14400 200] /UserUnit 10", "", ""},
	} {
		d, err := openCrafted(t, hardeningPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 "+c.tree+" >>",
			"<< /Type /Page /Parent 2 0 R "+c.page+" /Resources << >> >>"))
		if err != nil {
			t.Fatalf("%s: open: %v", c.name, err)
		}
		r, err := d.ConvertToPDFA(PDFA2B)
		if err != nil {
			t.Fatal(err)
		}
		if got := pdfaHasRule(r, rule); got != (c.bad != "") || r.Conformant == (c.bad != "") {
			t.Errorf("%s: conformant %v, issues %v", c.name, r.Conformant, r.Issues)
		}
		if c.bad != "" && !strings.Contains(fmt.Sprint(r.Issues), "page 1: "+c.bad+" is ") {
			t.Errorf("%s: the issue does not name %s of page 1: %v", c.name, c.bad, r.Issues)
		}
	}
	// The page is named, and the size given.
	d := NewDocument(200, 200)
	if err := d.AddBlankPage(200, 15000.5); err != nil {
		t.Fatal(err)
	}
	r := d.ValidatePDFA(PDFA3B)
	if want := "page 2: /MediaBox is 200 by 15000.5 units; PDF/A-3B allows 3 to 14400 in each direction"; !strings.Contains(fmt.Sprint(r.Issues), want) {
		t.Errorf("issues %v, want %q", r.Issues, want)
	}
}

// Where an int is 32 bits, an integer past its range is read as a real. One
// of 32 bits unsigned is written back as the integer it was, a flag or a
// permission word with the high bit set among them, and conversion takes it
// for the signed number it was written for, as where an int is 64 bits.
func TestUnsigned32WhereIntIs32Bits(t *testing.T) {
	if strconv.IntSize != 32 {
		t.Skip("an int holds such a number here")
	}
	d, err := openCrafted(t, extGStateFile("4294967076"))
	if err != nil {
		t.Fatal(err)
	}
	if _, isReal := d.objects[5].Value.(pdfDict)["/X"].(float64); !isReal {
		t.Fatalf("/X was read as %T", d.objects[5].Value.(pdfDict)["/X"])
	}
	if !pdfaHasRule(d.ValidatePDFA(PDFA2B), "NUMBER_OUT_OF_RANGE") {
		t.Error("the integer 4294967076 is not reported")
	}
	var out bytes.Buffer
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if want := "/X 4294967076\n"; !bytes.Contains(out.Bytes(), []byte(want)) {
		t.Errorf("the file saved has no %q", want)
	}
	r, err := d.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Conformant {
		t.Errorf("converted: issues %v", r.Issues)
	}
	out.Reset()
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if want := "/X -220\n"; !bytes.Contains(out.Bytes(), []byte(want)) {
		t.Errorf("the file converted has no %q", want)
	}
}

// A stream past the size a single stream may decode to is one the call did
// not read, whatever is left of its allowance, and so is a page whose content
// streams together are past that size: the report says so for both.
func TestPDFAReportCountsWhatIsPastTheStreamLimit(t *testing.T) {
	saved := maxDecodedStream
	defer func() { maxDecodedStream = saved }()
	maxDecodedStream = 1 << 20

	text := "BT /F9 12 Tf 10 50 Td (Hidden) Tj ET\n"
	font := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"

	// A form left encoded at open, of more than the megabyte a stream may
	// now decode to.
	d, err := openCrafted(t, hiddenTextForm(t))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	form := d.objects[5].Value.(*pdfStream)
	if form.Decoded {
		t.Fatal("the form was decoded at open; the test needs it left encoded")
	}
	l := d.holdDecoded()
	if _, err := decodeStreamOnce(form); !errors.Is(err, errDecodedTooLarge) || errors.Is(err, errLazyBudget) {
		t.Errorf("the form read with %v, want it too large and the allowance not blamed", err)
	}
	l.release()
	r, err := d.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if r.Conformant || !strings.Contains(fmt.Sprint(r.Issues), "STREAM_NOT_DECODED 1 stream or page was not decoded") {
		t.Errorf("a form past the limit of a stream: conformant %v, issues %v", r.Conformant, r.Issues)
	}

	// A page naming a stream of 64 KB two hundred times.
	objs := pageWith("", "", "<< /Font << /F9 6 0 R >> >>", "")
	objs[2] = strings.Replace(objs[2], "/Contents 4 0 R", "/Contents ["+refs(5, 200)+"]", 1)
	objs = append(objs, "<< /Length 0 >> stream\n"+text+strings.Repeat("0 0 m\n", (64<<10)/6)+"\nendstream", font)
	d, err = openCrafted(t, hardeningPDF(objs...))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := d.Pages()[0].contentStreams(); !errors.Is(err, errDecodedTooLarge) {
		t.Fatalf("the page's content read with %v; the test needs it past the limit", err)
	}
	if n := d.decodes().unread(); n != 0 {
		t.Errorf("read outside a call: %d unread", n)
	}
	r, err = d.ConvertToPDFA(PDFA2B)
	if err != nil {
		t.Fatal(err)
	}
	if r.Conformant || !strings.Contains(fmt.Sprint(r.Issues), "STREAM_NOT_DECODED 1 stream or page was not decoded") {
		t.Errorf("a page with content past the limit: conformant %v, issues %v", r.Conformant, r.Issues)
	}
}
