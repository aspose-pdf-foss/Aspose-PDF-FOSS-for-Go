// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// withGeneration rewrites object num of a hardeningPDF file, and every
// reference to it, as generation 1.
func withGeneration(data []byte, num int) []byte {
	s := string(data)
	n := strconv.Itoa(num)
	s = strings.Replace(s, "\n"+n+" 0 obj", "\n"+n+" 1 obj", 1)
	s = regexp.MustCompile(`\b`+n+` 0 R\b`).ReplaceAllString(s, n+" 1 R")
	x := strings.Index(s, "xref\n")
	rows := strings.SplitAfter(s[x:], "\n")
	// rows[0] "xref", rows[1] "0 N", rows[2] object 0, rows[2+num] object num.
	rows[2+num] = strings.Replace(rows[2+num], "00000 n", "00001 n", 1)
	return []byte(s[:x] + strings.Join(rows, ""))
}

// GitHub issue #29 point 3: a reference to an object of generation 1 kept
// its generation while the object was written as generation 0, by a save
// and by ImportPage.
func TestIssue29GenerationNotKept(t *testing.T) {
	objs := pageWith("", "", "<< /XObject << /Logo 5 0 R >> >>", "/Logo Do")
	objs = append(objs, "<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length 0 >> stream\n0 0 5 5 re f\nendstream")
	src, err := openCrafted(t, withGeneration(hardeningPDF(objs...), 5))
	if err != nil {
		t.Fatal(err)
	}
	if len(mustPage(t, src).Forms()) != 1 {
		t.Fatal("the source's form is not read")
	}
	check := func(what string, d *Document) {
		t.Helper()
		var buf bytes.Buffer
		if _, err := d.WriteTo(&buf); err != nil {
			t.Fatal(err)
		}
		if m := regexp.MustCompile(`\b\d+ [1-9]\d* R\b`).Find(buf.Bytes()); m != nil {
			t.Errorf("%s: wrote the reference %q to an object written as generation 0", what, m)
		}
	}
	dst := NewDocument(240, 140)
	f, err := dst.ImportPage(src, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := mustPage(t, dst).AddForm(f, Rectangle{URX: 240, URY: 140}); err != nil {
		t.Fatal(err)
	}
	check("ImportPage", dst)
	check("WriteTo", src)

	// An appended revision keeps the file's generations.
	inc, err := openCrafted(t, withGeneration(hardeningPDF(objs...), 5))
	if err != nil {
		t.Fatal(err)
	}
	if err := inc.Rotate(Rotate90, 1); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := inc.WriteIncremental(&buf); err != nil {
		t.Fatal(err)
	}
	back, err := openCrafted(t, buf.Bytes())
	if err != nil || len(mustPage(t, back).Forms()) != 1 {
		t.Errorf("after an incremental save the form is not found (%v)", err)
	}
}
