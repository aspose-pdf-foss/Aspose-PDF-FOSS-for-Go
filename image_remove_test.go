// SPDX-License-Identifier: MIT

package asposepdf

import (
	"strings"
	"testing"
)

func TestRemoveImage(t *testing.T) {
	doc := createDocWithImage()
	page, _ := doc.Page(1)
	infos, _ := page.ImageInfos()
	if len(infos) != 1 {
		t.Fatalf("expected 1 image, got %d", len(infos))
	}

	err := infos[0].Remove()
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// Verify /XObject dict no longer has /Im0.
	resources := page.pageResources()
	xobjVal := resolveRef(page.doc.objects, resources["/XObject"])
	xobjDict, _ := xobjVal.(pdfDict)
	if xobjDict != nil {
		if _, exists := xobjDict["/Im0"]; exists {
			t.Error("/Im0 should be removed from XObject resources")
		}
	}

	// Verify content stream no longer has Do.
	data, _ := page.contentStreams()
	content := string(data)
	if strings.Contains(content, "Do") {
		t.Error("content stream should not contain Do after removal")
	}
}

func TestRemoveImageNestedQ(t *testing.T) {
	// Content stream with nested q/Q: outer text block + inner image block.
	contentData := "q\nBT\n/F1 12 Tf\n100 700 Td\n(Hello) Tj\nET\nQ\nq\n10 0 0 10 50 50 cm\n/Im0 Do\nQ\n"

	contentStream := &pdfStream{
		Dict:    pdfDict{},
		Data:    []byte(contentData),
		Decoded: true,
	}
	contentObj := &pdfObject{Num: 2, Value: contentStream}

	imgStream := &pdfStream{
		Dict: pdfDict{
			"/Type":             pdfName("/XObject"),
			"/Subtype":          pdfName("/Image"),
			"/Width":            10,
			"/Height":           10,
			"/BitsPerComponent": 8,
			"/ColorSpace":       pdfName("/DeviceRGB"),
			"/Filter":           pdfName("/DCTDecode"),
		},
		Data:    []byte{0xFF, 0xD8, 0xFF, 0xD9},
		Decoded: false,
	}
	imgObj := &pdfObject{Num: 1, Value: imgStream}

	pageDict := pdfDict{
		"/Type":     pdfName("/Page"),
		"/MediaBox": pdfArray{0.0, 0.0, 200.0, 300.0},
		"/Resources": pdfDict{
			"/XObject": pdfDict{
				"/Im0": pdfRef{Num: 1},
			},
			"/Font": pdfDict{
				"/F1": pdfRef{Num: 99},
			},
		},
		"/Contents": pdfRef{Num: 2},
	}
	pageObj := &pdfObject{Num: 3, Value: pageDict}

	doc := &Document{
		objects: map[int]*pdfObject{1: imgObj, 2: contentObj, 3: pageObj},
		pages:   []*pdfObject{pageObj},
		nextID:  4,
	}

	page, _ := doc.Page(1)
	infos, _ := page.ImageInfos()
	if len(infos) != 1 {
		t.Fatalf("expected 1 image, got %d", len(infos))
	}

	err := infos[0].Remove()
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// Content stream should still have the text block but not the image Do.
	data, _ := page.contentStreams()
	content := string(data)
	if strings.Contains(content, "Do") {
		t.Error("content stream should not contain Do after removal")
	}
	if !strings.Contains(content, "Tj") {
		t.Error("content stream should still contain Tj (text operator)")
	}
}

// The image goes, and nothing else the content draws.
func TestRemoveImageOps(t *testing.T) {
	cases := []struct{ name, content, want string }{
		{"a block of its own", "q 1 0 0 1 5 5 cm /Im0 Do Q 1 0 0 rg", "1 0 0 rg"},
		{"with a clip and a graphics state", "q 0 0 9 9 re W n /GS0 gs /Im0 Do Q", ""},
		{"drawn twice in a block", "q /Im0 Do 1 0 0 1 5 5 cm /Im0 Do Q", ""},
		{"two blocks", "q /Im0 Do Q q /Im1 Do Q q /Im0 Do Q", "q /Im1 Do Q"},
		{"a block inside a block", "q q /Im0 Do Q (a) Tj Q", "q (a) Tj Q"},
		{"a block without a picture inside", "q q 0 0 9 9 re n Q /Im0 Do Q", ""},
		{"text before it", "q (a) Tj 2 0 0 2 0 0 cm /Im0 Do Q", "q (a) Tj 2 0 0 2 0 0 cm Q"},
		{"text after it", "q 2 0 0 2 0 0 cm /Im0 Do (a) Tj Q", "q 2 0 0 2 0 0 cm (a) Tj Q"},
		{"a block beside it", "q 0 0 9 9 re W n Q q /Im0 Do Q", "q 0 0 9 9 re W n Q"},
		{"another image", "q /Im0 Do /Im1 Do Q", "q /Im1 Do Q"},
		{"a path", "q 0 0 9 9 re f /Im0 Do Q", "q 0 0 9 9 re f Q"},
		{"text in a block inside", "q q (a) Tj Q /Im0 Do Q", "q q (a) Tj Q Q"},
		{"no block", "2 0 0 2 0 0 cm /Im0 Do (a) Tj", "2 0 0 2 0 0 cm (a) Tj"},
		{"a block nothing closes", "q 2 0 0 2 0 0 cm /Im0 Do (a) Tj", "q 2 0 0 2 0 0 cm (a) Tj"},
		{"a Q nothing opens", "Q /Im0 Do Q (a) Tj", "Q Q (a) Tj"},
		{"marked content in the block", "q /Figure BMC /Im0 Do EMC Q", "/Figure BMC EMC"},
		{"marked content around the block", "/Figure BMC q /Im0 Do Q EMC", "/Figure BMC EMC"},
		{"marked content that opens in the block", "q /P <</MCID 1>> BDC /Im0 Do Q (a) Tj EMC", "q /P <</MCID 1>> BDC Q (a) Tj EMC"},
		{"marked content that closes in the block", "/P BMC (a) Tj q /Im0 Do EMC Q", "/P BMC (a) Tj q EMC Q"},
		{"one closes and another opens", "/P BMC q EMC /Im0 Do /P BMC Q EMC", "/P BMC q EMC /P BMC Q EMC"},
		{"one that opens in a block inside", "q q /P BMC Q /Im0 Do Q EMC", "q q /P BMC Q Q EMC"},
	}
	for _, c := range cases {
		ops, err := parseContentStream([]byte(c.content))
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Join(strings.Fields(string(serializeContentOps(removeImageOps(ops, "/Im0")))), " ")
		wantOps, err := parseContentStream([]byte(c.want))
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.Join(strings.Fields(string(serializeContentOps(wantOps))), " "); got != want {
			t.Errorf("%s: %q became %q, want %q", c.name, c.content, got, want)
		}
	}
}

// Content added to a page puts what was there between q and Q: an image drawn
// in no block of its own is then in one with the whole page.
func TestRemoveImageKeepsTheRestOfThePage(t *testing.T) {
	doc := createDocWithImage()
	page, _ := doc.Page(1)
	page.pageDict()["/Contents"] = asObject(doc, &pdfStream{Dict: pdfDict{}, Decoded: true,
		Data: []byte("0 0 1 rg 100 100 50 50 re f 10 0 0 10 5 5 cm /Im0 Do")})
	mustT(t, page.AddText("added", TextStyle{Font: FontHelvetica, Size: 12}, Rectangle{LLX: 10, LLY: 200, URX: 190, URY: 250}))
	infos, err := page.ImageInfos()
	mustT(t, err)
	mustT(t, infos[0].Remove())
	if !paintedAt(t, doc, 1, 125, 125) {
		t.Error("the rectangle went with the image")
	}
	if text, err := page.ExtractText(); err != nil || !strings.Contains(text, "added") {
		t.Errorf("text %q, %v", text, err)
	}
}

func TestRemoveImageInvalidInfo(t *testing.T) {
	info := &ImageInfo{}
	err := info.Remove()
	if err == nil {
		t.Fatal("expected error for nil page/stream")
	}
}

func TestSerializeContentOps(t *testing.T) {
	// Build a simple content stream, parse it, serialize it, parse again.
	original := "q\n10 0 0 20 50.5 100 cm\n/Im0 Do\nQ\n"
	ops, err := parseContentStream([]byte(original))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	serialized := serializeContentOps(ops)
	result := string(serialized)

	// Re-parse and verify structural equivalence.
	ops2, err := parseContentStream(serialized)
	if err != nil {
		t.Fatalf("re-parse: %v", err)
	}

	if len(ops2) != len(ops) {
		t.Fatalf("op count: got %d, want %d", len(ops2), len(ops))
	}

	for i, op := range ops {
		if ops2[i].Operator != op.Operator {
			t.Errorf("op[%d]: got %q, want %q", i, ops2[i].Operator, op.Operator)
		}
		if len(ops2[i].Operands) != len(op.Operands) {
			t.Errorf("op[%d] operands: got %d, want %d", i, len(ops2[i].Operands), len(op.Operands))
		}
	}

	// Verify key operators are present in output.
	if !strings.Contains(result, "cm") {
		t.Error("serialized should contain cm")
	}
	if !strings.Contains(result, "Do") {
		t.Error("serialized should contain Do")
	}
	if !strings.Contains(result, "/Im0") {
		t.Error("serialized should contain /Im0")
	}
}

func TestSerializeContentOpsWithText(t *testing.T) {
	// Content stream with text operators and TJ array.
	original := "BT\n/F1 12 Tf\n100 700 Td\n[(Hello) -50 (World)] TJ\nET\n"
	ops, err := parseContentStream([]byte(original))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	serialized := serializeContentOps(ops)
	ops2, err := parseContentStream(serialized)
	if err != nil {
		t.Fatalf("re-parse: %v", err)
	}

	if len(ops2) != len(ops) {
		t.Fatalf("op count: got %d, want %d", len(ops2), len(ops))
	}

	// Verify TJ operator preserved.
	found := false
	for _, op := range ops2 {
		if op.Operator == "TJ" {
			found = true
			if len(op.Operands) != 1 {
				t.Errorf("TJ operands: got %d, want 1", len(op.Operands))
			}
		}
	}
	if !found {
		t.Error("TJ operator not found in re-parsed output")
	}
}
