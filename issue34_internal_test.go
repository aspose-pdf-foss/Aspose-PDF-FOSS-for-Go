// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// GitHub issue #34 point 1: what is made of a stream is kept with it, and of
// a stream past the size a stream may decode to it was made of the encoded
// bytes. The call that made it said the stream was not decoded; the next one
// took the value kept, asked for no stream, and said nothing: of two
// ValidatePDFA calls in a row only the first had STREAM_NOT_DECODED, and the
// second could call the file conformant, its glyphs chosen by a table of
// compressed bytes. Every call given such a value reports it now.
func TestValueOfAStreamPastTheLimitIsReportedByEveryCall(t *testing.T) {
	saved := maxDecodedStream
	defer func() { maxDecodedStream = saved }()
	maxDecodedStream = 1 << 20

	const want = "STREAM_NOT_DECODED 1 stream or page was not decoded"
	d, err := openCrafted(t, sharedCIDMapFile(t, 2)) // two fonts, one stream
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if st := d.objects[5].Value.(*pdfStream); st.Decoded {
		t.Fatal("the map was decoded at open; the test needs it left encoded")
	}
	for i := 1; i <= 3; i++ {
		v := d.ValidatePDFA(PDFA2B)
		if v.Conformant || !strings.Contains(fmt.Sprint(v.Issues), want) {
			t.Errorf("ValidatePDFA, call %d: conformant %v, issues %v", i, v.Conformant, v.Issues)
		}
	}
	ua := d.ValidatePDFUA()
	found := false
	for _, i := range ua.Issues {
		found = found || i.Rule == "UA_STREAM_NOT_DECODED"
	}
	if !found {
		t.Errorf("ValidatePDFUA does not say a stream was not decoded: %v", ua.Issues)
	}
	for i := 1; i <= 2; i++ {
		r, err := d.ConvertToPDFA(PDFA2B)
		if err != nil {
			t.Fatal(err)
		}
		if r.Conformant || !strings.Contains(fmt.Sprint(r.Issues), want) {
			t.Errorf("ConvertToPDFA, call %d: conformant %v, issues %v", i, r.Conformant, r.Issues)
		}
	}
	if v := d.ValidatePDFA(PDFA2B); v.Conformant || !strings.Contains(fmt.Sprint(v.Issues), want) {
		t.Errorf("ValidatePDFA after converting: conformant %v, issues %v", v.Conformant, v.Issues)
	}
	// The table is made of nothing, not of the encoded bytes.
	if table := parseCIDToGIDMap(d.objects, pdfRef{Num: 5}); len(table) != 0 {
		t.Errorf("a table of %d entries was made of a stream that was not decoded", len(table))
	}

	// The page placed in another document takes the stream with it.
	target := NewDocument(300, 300)
	form, err := target.ImportPage(d, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := target.Pages()[0].AddForm(form, Rectangle{LLX: 0, LLY: 0, URX: 300, URY: 300}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if v := target.ValidatePDFA(PDFA2B); v.Conformant || !strings.Contains(fmt.Sprint(v.Issues), want) {
			t.Errorf("the page imported, call %d: conformant %v, issues %v", i, v.Conformant, v.Issues)
		}
	}
}

// A value made without its stream is kept, so that the stream is not decoded
// up to the limit for every reader, and each call given it counts the stream
// as one it did not read.
func TestMemoizedMarksWhatWasMadeWithoutItsStream(t *testing.T) {
	saved := maxDecodedStream
	defer func() { maxDecodedStream = saved }()
	maxDecodedStream = 1 << 20

	d := NewDocument(200, 200)
	l := d.decodes()
	s := &pdfStream{Dict: pdfDict{"/Filter": pdfName("/FlateDecode")}, Data: flateOf(t, make([]byte, 2<<20))}
	d.ownStream(s)
	made := 0
	mk := func(b []byte) string { made++; return string(b) }

	// Outside a call there is no report to tell, and the value is kept.
	if got := memoized(s, "kind", mk); got != "" || made != 1 {
		t.Errorf("made %q, %d times; want it made of nothing, once", got, made)
	}
	if n := l.unread(); n != 0 {
		t.Errorf("outside a call: %d unread", n)
	}
	for call := 1; call <= 2; call++ {
		h := d.holdDecoded()
		if n := l.unread(); n != 0 {
			t.Errorf("call %d, before the value is asked for: %d unread", call, n)
		}
		if got := memoized(s, "kind", mk); got != "" || made != 1 {
			t.Errorf("call %d: made %q, %d times in all; want what was kept", call, got, made)
		}
		if n := l.unread(); n != 1 {
			t.Errorf("call %d: %d unread, want the stream", call, n)
		}
		h.release()
	}

	// A value of another kind is made without the stream too, and the first
	// stays.
	h := d.holdDecoded()
	if got := memoized(s, "other", mk); got != "" || made != 2 {
		t.Errorf("another kind: made %q, %d times in all", got, made)
	}
	h.release()
	h = d.holdDecoded()
	if got := memoized(s, "kind", mk); got != "" || made != 2 {
		t.Errorf("the first kind after another: %q, made %d times in all", got, made)
	}
	if n := l.unread(); n != 1 {
		t.Errorf("after another kind: %d unread, want the stream", n)
	}
	h.release()

	// The stream given data that decodes is read, and nothing is reported.
	s.Data = flateOf(t, []byte("short"))
	h = d.holdDecoded()
	if got := memoized(s, "kind", mk); got != "short" {
		t.Errorf("new data: made %q", got)
	}
	if got := memoized(s, "kind", mk); got != "short" || made != 3 {
		t.Errorf("new data, again: %q, made %d times in all", got, made)
	}
	if n := l.unread(); n != 0 {
		t.Errorf("new data: %d unread, want none", n)
	}
	h.release()
}

// limitCase is a file past, or just within, one of the limits that count
// something, and the parts of PDF/A whose check must report it.
type limitCase struct {
	name  string
	objs  []string
	rule  string // "" where every part allows the file
	parts string // the parts reporting rule, as digits
}

func limitCases() []limitCase {
	rep := strings.Repeat
	var cases []limitCase
	add := func(name, rule, parts string, objs []string) {
		cases = append(cases, limitCase{name, objs, rule, parts})
	}
	gs := "<< /Type /ExtGState /LW 1 >>"
	form := func(content string) string {
		return "<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << >> /Length 0 >> stream\n" + content + "\nendstream"
	}
	for _, n := range []int{pdfaMaxName, pdfaMaxName + 1} {
		rule, name := "", "/"+rep("N", n)
		if n > pdfaMaxName {
			rule = "NAME_TOO_LONG"
		}
		// As the key of a resource, as a value, as an operand in content
		// alone, and written with escapes, which do not count.
		add(fmt.Sprintf("name of %d bytes, a key", n), rule, "123",
			append(pageWith("", "", "<< /ExtGState << "+name+" 5 0 R >> >>", name+" gs"), gs))
		add(fmt.Sprintf("name of %d bytes, a value", n), rule, "123", pageWith("", "/Probe "+name, "<< >>", "0 0 m"))
		add(fmt.Sprintf("name of %d bytes, a key alone", n), rule, "123", pageWith("", name+" 0", "<< >>", "0 0 m"))
		add(fmt.Sprintf("name of %d bytes, in content", n), rule, "123", pageWith("", "", "<< >>", name+" BMC EMC"))
		escaped := "/" + rep("N", n-2) + "#4E#4E"
		add(fmt.Sprintf("name of %d bytes, escaped", n), rule, "123",
			append(pageWith("", "", "<< /ExtGState << "+escaped+" 5 0 R >> >>", escaped+" gs"), gs))
	}
	for _, n := range []int{pdfaMaxQNesting, pdfaMaxQNesting + 1} {
		rule := ""
		if n > pdfaMaxQNesting {
			rule = "GRAPHICS_STATE_NESTING_TOO_DEEP"
		}
		add(fmt.Sprintf("q %d deep", n), rule, "123", pageWith("", "", "<< >>", rep("q ", n)+"0 0 m "+rep("Q ", n)))
		add(fmt.Sprintf("q %d deep, left open", n), rule, "123", pageWith("", "", "<< >>", rep("q ", n)+"0 0 m"))
		add(fmt.Sprintf("q %d deep in a form", n), rule, "123",
			append(pageWith("", "", "<< /XObject << /Fm0 5 0 R >> >>", "/Fm0 Do"), form(rep("q ", n)+"0 0 m "+rep("Q ", n))))
		add(fmt.Sprintf("q %d deep in a form with no resources", n), rule, "123",
			append(pageWith("", "", "<< /XObject << /Fm0 5 0 R >> >>", "/Fm0 Do"),
				strings.Replace(form(rep("q ", n)+"0 0 m "+rep("Q ", n)), "/Resources << >> ", "", 1)))
		// A page's streams are one content stream.
		two := pageWith("", "", "<< >>", rep("q ", 15))
		two[2] = strings.Replace(two[2], "/Contents 4 0 R", "/Contents [4 0 R 5 0 R]", 1)
		add(fmt.Sprintf("q %d deep over two streams of a page", n), rule, "123",
			append(two, "<< /Length 0 >> stream\n"+rep("q ", n-15)+"0 0 m "+rep("Q ", n)+"\nendstream"))
	}
	// Nesting is counted by content stream, not through the forms it draws,
	// and a Q with no q before it closes nothing.
	add("q 20 deep drawing a form 10 deep", "", "",
		append(pageWith("", "", "<< /XObject << /Fm0 5 0 R >> >>", rep("q ", 20)+"/Fm0 Do "+rep("Q ", 20)), form(rep("q ", 10)+"0 0 m "+rep("Q ", 10))))
	add("q 28 deep after stray Q", "", "", pageWith("", "", "<< >>", rep("Q ", 5)+rep("q ", 28)+"0 0 m "+rep("Q ", 28)))
	add("q 29 deep after stray Q", "GRAPHICS_STATE_NESTING_TOO_DEEP", "123", pageWith("", "", "<< >>", rep("Q ", 5)+rep("q ", 29)+"0 0 m "+rep("Q ", 29)))
	// Deliberately stricter than veraPDF, which reads a stream named twice
	// in /Contents once and passes this page: the streams of /Contents are
	// one stream, a stream named 29 times is drawn 29 times (51110.pdf of
	// the corpus names one holding q 135 times).
	repeated := pageWith("", "", "<< >>", "q")
	repeated[2] = strings.Replace(repeated[2], "/Contents 4 0 R", "/Contents ["+refs(4, 29)+" 5 0 R]", 1)
	add("q 29 deep from one stream named 29 times", "GRAPHICS_STATE_NESTING_TOO_DEEP", "123",
		append(repeated, "<< /Length 0 >> stream\n0 0 m "+rep("Q ", 29)+"\nendstream"))
	add("q opened 40 times, never more than 2 deep", "", "", pageWith("", "", "<< >>", rep("q q 0 0 m Q Q ", 20)))

	devn := func(n int, used string) []string {
		var names strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&names, "/S%d ", i)
		}
		space := "[/DeviceN [" + names.String() + "] /DeviceRGB 5 0 R]"
		fn := "<< /FunctionType 4 /Domain [" + rep("0 1 ", n) + "] /Range [0 1 0 1 0 1] /Length 0 >> stream\n{ " + rep("pop ", n) + "0 0 0 }\nendstream"
		switch used {
		case "content":
			return append(pageWith("", "", "<< /ColorSpace << /CS0 "+space+" >> >>", "/CS0 cs "+rep("0.5 ", n)+"scn 0 0 10 10 re f"), fn)
		case "stroke":
			return append(pageWith("", "", "<< /ColorSpace << /CS0 "+space+" >> >>", "/CS0 CS "+rep("0.5 ", n)+"SCN 0 0 10 10 re S"), fn)
		case "indexed":
			return append(pageWith("", "", "<< /ColorSpace << /CS0 [/Indexed "+space+" 0 <"+rep("00", n)+">] >> >>", "/CS0 cs 0 sc 0 0 10 10 re f"), fn)
		case "pattern": // the space under a Pattern space, which veraPDF does not count
			return append(pageWith("", "", "<< /ColorSpace << /CS0 [/Pattern "+space+"] >> /Pattern << /P0 6 0 R >> >>", "/CS0 cs "+rep("0.5 ", n)+"/P0 scn 0 0 10 10 re f"), fn,
				"<< /Type /Pattern /PatternType 1 /PaintType 2 /TilingType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >> /Length 0 >> stream\n0 0 5 5 re f\nendstream")
		case "image":
			return append(pageWith("", "", "<< /XObject << /Im0 6 0 R >> >>", "q 10 0 0 10 0 0 cm /Im0 Do Q"), fn,
				streamObject("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace "+space, make([]byte, n)))
		}
		// GitHub issue #36 point 1: an inline image names its space among the
		// resources, and one of 33 colourants went uncounted.
		inline := func(dict, data string) string {
			return "q 10 0 0 10 0 0 cm\nBI " + dict + " ID\n" + data + ">\nEI\nQ"
		}
		switch used {
		case "inline image":
			return append(pageWith("", "", "<< /ColorSpace << /CS0 "+space+" >> >>", inline("/W 1 /H 1 /BPC 8 /CS /CS0 /F /AHx", rep("80", n))), fn)
		case "inline image, its keys in full":
			return append(pageWith("", "", "<< /ColorSpace << /CS0 "+space+" >> >>",
				inline("/Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /CS0 /Filter /ASCIIHexDecode", rep("80", n))), fn)
		case "inline image, under an Indexed space":
			return append(pageWith("", "", "<< /ColorSpace << /CS0 [/Indexed "+space+" 0 <"+rep("00", n)+">] >> >>", inline("/W 1 /H 1 /BPC 8 /CS /CS0 /F /AHx", "00")), fn)
		case "inline image, named under an Indexed space written in it": // which is to rest on a device space; veraPDF does not look the name up
			return append(pageWith("", "", "<< /ColorSpace << /CS0 "+space+" >> >>", inline("/W 1 /H 1 /BPC 8 /CS [/I /CS0 0 <"+rep("00", n)+">] /F /AHx", "00")), fn)
		}
		return append(pageWith("", "", "<< /ColorSpace << /CS0 "+space+" >> >>", "0 0 m"), fn) // named by nothing
	}
	for _, n := range []int{pdfaMaxDeviceN1, pdfaMaxDeviceN1 + 1, pdfaMaxDeviceN, pdfaMaxDeviceN + 1} {
		rule, parts := "", ""
		if n > pdfaMaxDeviceN1 {
			rule, parts = "DEVICEN_TOO_MANY_COLORANTS", "1"
		}
		if n > pdfaMaxDeviceN {
			parts = "123"
		}
		for _, used := range []string{"content", "stroke", "indexed", "image", "inline image", "inline image, its keys in full", "inline image, under an Indexed space"} {
			add(fmt.Sprintf("DeviceN of %d colourants, %s", n, used), rule, parts, devn(n, used))
		}
		add(fmt.Sprintf("DeviceN of %d colourants, inline image, named under an Indexed space written in it", n), "", "",
			devn(n, "inline image, named under an Indexed space written in it"))
		add(fmt.Sprintf("DeviceN of %d colourants, not used", n), "", "", devn(n, ""))
		add(fmt.Sprintf("DeviceN of %d colourants, under a Pattern space", n), "", "", devn(n, "pattern"))
	}

	cid := func(body string, used bool) []string {
		cmap := "/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n/CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> def\n" +
			"/CMapName /Probe def /CMapType 1 def\n1 begincodespacerange <0000> <FFFF> endcodespacerange\n" + body + "\nendcmap CMapName currentdict /CMap defineresource pop end end"
		content := "0 0 m"
		if used {
			content = "BT /F1 12 Tf 10 50 Td <0000> Tj ET"
		}
		return append(pageWith("", "", "<< /Font << /F1 5 0 R >> >>", content),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Probe /Encoding 6 0 R /DescendantFonts [7 0 R] >>",
			"<< /Type /CMap /CMapName /Probe /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /WMode 0 /Length 0 >> stream\n"+cmap+"\nendstream",
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Probe /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /CIDToGIDMap /Identity /DW 600 >>")
	}
	const tooFar = "CID_OUT_OF_RANGE"
	add("CID 65535, a range of one", "", "", cid("1 begincidrange <0000> <0000> 65535 endcidrange", true))
	add("CID 65536, the end of a range", tooFar, "123", cid("1 begincidrange <0000> <0001> 65535 endcidrange", true))
	add("CID 65536, the start of a range", tooFar, "123", cid("1 begincidrange <0000> <0000> 65536 endcidrange", true))
	add("CID 65535, a cidchar", "", "", cid("1 begincidrange <0000> <0000> 3 endcidrange\n1 begincidchar <0005> 65535 endcidchar", true))
	add("CID 65536, a cidchar", tooFar, "123", cid("1 begincidrange <0000> <0000> 3 endcidrange\n1 begincidchar <0005> 65536 endcidchar", true))
	add("CIDs 0 to 65535 over every code", "", "", cid("1 begincidrange <0000> <FFFF> 0 endcidrange", true))
	add("CIDs 1 to 65536 over every code", tooFar, "123", cid("1 begincidrange <0000> <FFFF> 1 endcidrange", true))
	add("CID 65536 in a range of undefined codes", "", "", cid("1 begincidrange <0000> <0000> 3 endcidrange\n1 beginnotdefrange <0005> <0006> 65536 endnotdefrange", true))
	add("CID 65536 in the CMap of a font not used", "", "", cid("1 begincidrange <0000> <0001> 65535 endcidrange", false))
	simple := cid("1 begincidrange <0000> <0001> 65535 endcidrange", true)
	simple[4] = "<< /Type /Font /Subtype /TrueType /BaseFont /Probe /FirstChar 0 /LastChar 0 /Widths [600] /Encoding 6 0 R >>"
	add("CID 65536 in a CMap a simple font names", "", "", simple)

	for _, n := range []int{pdfaMaxArray1, pdfaMaxArray1 + 1} {
		rule := ""
		if n > pdfaMaxArray1 {
			rule = "ARRAY_TOO_LONG"
		}
		add(fmt.Sprintf("array of %d elements", n), rule, "1", pageWith("", "/Probe ["+rep("0 ", n)+"]", "<< >>", "0 0 m"))
		add(fmt.Sprintf("dash array of %d elements in content", n), rule, "1", pageWith("", "", "<< >>", "["+rep("1 ", n)+"] 0 d 0 0 m 10 10 l S"))
	}
	for _, n := range []int{pdfaMaxDict1, pdfaMaxDict1 + 1} {
		rule := ""
		if n > pdfaMaxDict1 {
			rule = "DICTIONARY_TOO_LARGE"
		}
		var entries strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&entries, "/K%d 0 ", i)
		}
		add(fmt.Sprintf("dictionary of %d entries", n), rule, "1", pageWith("", "/Probe << "+entries.String()+">>", "<< >>", "0 0 m"))
		add(fmt.Sprintf("stream dictionary of %d entries", n), rule, "1", // its /Length is one
			append(pageWith("", "/Probe 5 0 R", "<< >>", "0 0 m"), "<< "+strings.TrimPrefix(entries.String(), "/K0 0 ")+"/Length 0 >> stream\nx\nendstream"))
	}
	return cases
}

// The largest CID of a CMap is read as it is written, whatever its size: a
// CID is kept as 16 bits, and 65536 would read as 0.
func TestCMapLargestCID(t *testing.T) {
	for _, c := range []struct {
		body string
		want uint32
	}{
		{"", 0},
		{"1 begincidrange <0000> <00FF> 0 endcidrange", 255},
		{"1 begincidrange <0000> <0001> 65535 endcidrange", 65536},
		{"2 begincidrange <0000> <0001> 7 <0010> <0013> 100 endcidrange", 103},
		{"1 begincidchar <0005> 70000 endcidchar", 70000},
		{"2 begincidchar <0005> 9 <0006> 8 endcidchar", 9},
		{"1 begincidrange <0005> <0001> 65535 endcidrange", 0},                                    // a range that ends before it starts maps nothing
		{"1 beginnotdefrange <0005> <0006> 70000 endnotdefrange", 0},                              // what undefined codes show is no CID in use
		{"1 beginbfchar <0005> <FFFFF> endbfchar 1 beginbfrange <00> <01> <FFFFF> endbfrange", 0}, // text, not CIDs
		{"1 begincidrange <0000> <0001> 4294967295 endcidrange", 4294967295},
		{"1 begincidchar <0005> 99999999999999999999 endcidchar", 4294967295},
		{"1 begincidrange <00000000> <FFFFFFFF> 4294967295 endcidrange", 4294967295},
	} {
		cm := parseEmbeddedCIDCMap([]byte("begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange\n" + c.body + "\nendcmap"))
		if cm.maxCID != c.want {
			t.Errorf("%s: largest CID %d, want %d", c.body, cm.maxCID, c.want)
		}
	}
}

var limitRules = []string{"NAME_TOO_LONG", "GRAPHICS_STATE_NESTING_TOO_DEEP", "DEVICEN_TOO_MANY_COLORANTS", "CID_OUT_OF_RANGE",
	"ARRAY_TOO_LONG", "DICTIONARY_TOO_LARGE", "TOO_MANY_OBJECTS"}

// GitHub issue #34 point 2: the limits of ISO 19005-1 §6.1.12 and ISO 19005-2
// §6.1.13 that count something went unchecked, and a file with a name of 128
// bytes, or q nested 29 deep, was called conformant. Each case here was given
// to veraPDF 1.30 for parts 1, 2, 3 and 4 after ConvertToPDFA, and the report
// has the rule for the parts veraPDF fails the file for, and for no other
// (but for one case, marked, where we are stricter):
// part 1 alone limits arrays and dictionaries and allows a DeviceN space 8
// colourants where parts 2 and 3 allow 32, and part 4 has no such limits.
func TestPDFALimitsThatCount(t *testing.T) {
	formats := []PDFAFormat{PDFA1B, PDFA2B, PDFA3B, PDFA4}
	for _, c := range limitCases() {
		file := hardeningPDF(c.objs...)
		for _, f := range formats {
			d, err := openCrafted(t, file)
			if err != nil {
				t.Fatalf("%s: open: %v", c.name, err)
			}
			r := d.ValidatePDFA(f)
			want := c.rule != "" && strings.Contains(c.parts, fmt.Sprint(f.part()))
			for _, rule := range limitRules {
				if got := pdfaHasRule(r, rule); got != (want && rule == c.rule) {
					t.Errorf("%s, %s: %s reported %v, want %v; issues %v", c.name, f, rule, got, want && rule == c.rule, r.Issues)
				}
			}
		}
	}
}

// The file of the report: a page with the name, or the nesting, placed in
// another document as a form and converted. A conversion cannot repair
// either, so its report is not conformant and says which limit.
func TestPDFALimitsThroughImportAndConvert(t *testing.T) {
	long := "/" + strings.Repeat("N", 128)
	for _, c := range []struct {
		name, rule, text string
		objs             []string
	}{
		{"a name of 128 bytes", "NAME_TOO_LONG", "a name of 128 bytes; PDF/A-2B allows at most 127",
			append(pageWith("", "", "<< /ExtGState << "+long+" 5 0 R >> >>", long+" gs 0 0 m 10 10 l S"), "<< /Type /ExtGState /LW 1 >>")},
		{"q 29 deep", "GRAPHICS_STATE_NESTING_TOO_DEEP", "nests the q operator 29 deep; PDF/A-2B allows at most 28",
			pageWith("", "", "<< >>", strings.Repeat("q ", 29)+"0 0 m 10 10 l S "+strings.Repeat("Q ", 29))},
	} {
		src, err := openCrafted(t, hardeningPDF(c.objs...))
		if err != nil {
			t.Fatalf("%s: open: %v", c.name, err)
		}
		d := NewDocument(200, 200)
		form, err := d.ImportPage(src, 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Pages()[0].AddForm(form, Rectangle{LLX: 0, LLY: 0, URX: 200, URY: 200}); err != nil {
			t.Fatal(err)
		}
		r, err := d.ConvertToPDFA(PDFA2B)
		if err != nil {
			t.Fatal(err)
		}
		if r.Conformant || !pdfaHasRule(r, c.rule) || !strings.Contains(fmt.Sprint(r.Issues), c.text) {
			t.Errorf("%s: conformant %v, issues %v", c.name, r.Conformant, r.Issues)
		}
		// The converted file read back says the same.
		var buf bytes.Buffer
		if _, err := d.WriteTo(&buf); err != nil {
			t.Fatal(err)
		}
		back, err := openCrafted(t, buf.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if v := back.ValidatePDFA(PDFA2B); v.Conformant || !pdfaHasRule(v, c.rule) {
			t.Errorf("%s, saved and reopened: conformant %v, issues %v", c.name, v.Conformant, v.Issues)
		}
	}
}

// What a save writes as one array without it being an object in memory
// counts for part 1: the pages of the page tree, and the named destinations,
// a name and a destination each. veraPDF fails the saved files of 8,192
// pages and of 4,096 destinations for 6.1.12-5, and passes 8,191 and 4,095.
func TestPDFA1ArraysTheWriterMakes(t *testing.T) {
	pages := func(n int) *Document {
		d := NewDocument(200, 200)
		for i := 1; i < n; i++ {
			if err := d.AddBlankPage(200, 200); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	dests := func(n int) *Document {
		d := NewDocument(200, 200)
		p, err := d.Page(1)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < n; i++ {
			if err := d.NamedDestinations().Add(fmt.Sprintf("dest%05d", i), NewDestinationFit(p)); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	for _, c := range []struct {
		name string
		d    *Document
		long bool
	}{
		{"8191 pages", pages(8191), false},
		{"8192 pages", pages(8192), true},
		{"4095 named destinations", dests(4095), false},
		{"4096 named destinations", dests(4096), true},
	} {
		r, err := c.d.ConvertToPDFA(PDFA1B)
		if err != nil {
			t.Fatal(err)
		}
		if got := pdfaHasRule(r, "ARRAY_TOO_LONG"); got != c.long || r.Conformant == c.long {
			t.Errorf("%s as PDF/A-1b: conformant %v, issues %v", c.name, r.Conformant, r.Issues)
		}
		if c.long && !strings.Contains(fmt.Sprint(r.Issues), "an array of 8192 elements") {
			t.Errorf("%s: the issue does not give the length: %v", c.name, r.Issues)
		}
		if v := c.d.ValidatePDFA(PDFA2B); pdfaHasRule(v, "ARRAY_TOO_LONG") {
			t.Errorf("%s as PDF/A-2b: %v", c.name, v.Issues)
		}
	}
}

// The objects of a file are counted as a save writes them: with object
// streams, those and the cross-reference stream are objects too. veraPDF
// passes a file of 8,388,607 and fails one of 8,388,608 (6.1.13-7).
func TestPDFAObjectCountLimit(t *testing.T) {
	saved := pdfaMaxObjects
	defer func() { pdfaMaxObjects = saved }()

	sizeRe := regexp.MustCompile(`/Size (\d+)`)
	written := func(d *Document) int {
		t.Helper()
		var buf bytes.Buffer
		if _, err := d.WriteTo(&buf); err != nil {
			t.Fatal(err)
		}
		m := sizeRe.FindAllSubmatch(buf.Bytes(), -1)
		if m == nil {
			t.Fatal("no /Size in the file")
		}
		size, _ := strconv.Atoi(string(m[len(m)-1][1]))
		return size - 1 // object 0 is the head of the free list
	}
	for _, c := range []struct {
		name     string
		extra    int
		compress bool
		info     bool
		format   PDFAFormat
	}{
		{"as converted", 0, false, true, PDFA2B},
		{"with 250 objects more", 250, false, true, PDFA2B},
		{"in object streams", 250, true, true, PDFA2B},
		{"in object streams, one full", 300 - 7, true, true, PDFA2B},
		{"no information dictionary", 250, true, false, PDFA2B},
		{"PDF/A-1, which has no object streams", 250, true, true, PDFA1B},
	} {
		d := NewDocument(200, 200)
		if _, err := d.ConvertToPDFA(c.format); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < c.extra; i++ {
			d.addObject(i)
		}
		d.compressObjects = c.compress
		if !c.info {
			d.info = nil
		}
		n := d.objectsWritten()
		if got := written(d); got != n {
			t.Errorf("%s: %d objects counted, %d written", c.name, n, got)
			continue
		}
		pdfaMaxObjects = n
		if v := d.ValidatePDFA(c.format); pdfaHasRule(v, "TOO_MANY_OBJECTS") {
			t.Errorf("%s: %d objects with %d allowed: %v", c.name, n, n, v.Issues)
		}
		pdfaMaxObjects = n - 1
		v := d.ValidatePDFA(c.format)
		if want := fmt.Sprintf("written with %d indirect objects; %s allows at most %d", n, c.format, n-1); v.Conformant || !strings.Contains(fmt.Sprint(v.Issues), want) {
			t.Errorf("%s: %d objects with %d allowed: conformant %v, issues %v", c.name, n, n-1, v.Conformant, v.Issues)
		}
		if v := d.ValidatePDFA(PDFA4); pdfaHasRule(v, "TOO_MANY_OBJECTS") {
			t.Errorf("%s: PDF/A-4 has no such limit: %v", c.name, v.Issues)
		}
		pdfaMaxObjects = saved
	}
	// A source file's own cross-reference and object streams are not written
	// again, and are not counted.
	d := NewDocument(200, 200)
	d.compressObjects = true
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	back, err := openCrafted(t, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if n, got := back.objectsWritten(), written(back); n != got {
		t.Errorf("a file with object streams reopened: %d objects counted, %d written", n, got)
	}
}
