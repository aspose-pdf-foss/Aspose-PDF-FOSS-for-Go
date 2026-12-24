// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// directEncrypt is an encrypted file written by this library with its
// encryption dictionary moved into the trailer, as some producers write it.
// With a cross-reference table the object is cut out and its entry freed;
// with a cross-reference stream the dictionary is put into the stream's own,
// and the object stays, unnamed.
func directEncrypt(t *testing.T, xrefStream bool, user, owner string) []byte {
	t.Helper()
	d := NewDocument(200, 200)
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.AddText("Hello", TextStyle{Font: FontHelvetica}, Rectangle{10, 10, 190, 190}); err != nil {
		t.Fatal(err)
	}
	d.SetPassword(user, owner)
	d.SetPermissions(Permissions{AllowPrint: true})
	d.compressObjects = xrefStream
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	m := regexp.MustCompile(`/Encrypt (\d+) 0 R`).FindAllSubmatchIndex(data, -1)
	if len(m) != 1 {
		t.Fatalf("%d references to an encryption dictionary", len(m))
	}
	ref := m[0]
	num := string(data[ref[2]:ref[3]])
	head := []byte("\n" + num + " 0 obj\n")
	start := bytes.Index(data, head) + 1
	end := start + bytes.Index(data[start:], []byte("endobj\n")) + len("endobj\n")
	if start == 0 || end < start {
		t.Fatal("no encryption dictionary")
	}
	dict := bytes.TrimSpace(data[start+len(head)-1 : end-len("endobj\n")])
	out := append([]byte(nil), data[:ref[0]]...)
	out = append(out, "/Encrypt "...)
	out = append(out, dict...)
	out = append(out, data[ref[1]:]...)
	if xrefStream {
		return out
	}
	// The object stands just before the table: cut it, free its entry and
	// move startxref back by what was cut.
	cut := end - start
	if !bytes.HasPrefix(out[end:], []byte("xref\n")) {
		t.Fatal("the encryption dictionary is not the last object")
	}
	out = append(out[:start:start], out[end:]...)
	n, _ := strconv.Atoi(num)
	table := start + len("xref\n")
	table += bytes.IndexByte(out[table:], '\n') + 1 // "0 N"
	entry := table + n*20
	copy(out[entry:], "0000000000 00001 f \n")
	sx := bytes.LastIndex(out, []byte("startxref\n")) + len("startxref\n")
	eol := sx + bytes.IndexByte(out[sx:], '\n')
	old, _ := strconv.Atoi(string(out[sx:eol]))
	tail := append([]byte(strconv.Itoa(old-cut)), out[eol:]...)
	return append(out[:sx], tail...)
}

func openDirect(t *testing.T, data []byte, password string) *Document {
	t.Helper()
	d, err := OpenStreamWithPassword(bytes.NewReader(data), password)
	if err != nil {
		t.Fatal(err)
	}
	if d.repair.XRefReconstructed {
		t.Fatal("the file was repaired")
	}
	return d
}

func directText(t *testing.T, d *Document) string {
	t.Helper()
	text, err := d.ExtractText()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(text, "\n")
}

// A trailer with the encryption dictionary in place, which ISO 32000-1
// Table 15 allows, was refused: "/Encrypt is not an indirect ref".
func TestEncryptDictionaryInTheTrailer(t *testing.T) {
	for _, xs := range []bool{false, true} {
		name := map[bool]string{false: "cross-reference table", true: "cross-reference stream"}[xs]
		t.Run(name, func(t *testing.T) {
			data := directEncrypt(t, xs, "u", "o")
			if bytes.Contains(data, []byte(" 0 R\n/Filter /Standard")) || !bytes.Contains(data, []byte("/Encrypt <<")) {
				t.Fatal("the fixture names an encryption object")
			}
			if _, err := OpenStream(bytes.NewReader(data)); !errors.Is(err, ErrEncrypted) {
				t.Fatalf("opened without the password: %v", err)
			}
			d := openDirect(t, data, "u")
			if got := directText(t, d); !strings.Contains(got, "Hello") {
				t.Fatalf("text %q", got)
			}
			if p, ok := d.Permissions(); !ok || !p.AllowPrint || p.AllowModify {
				t.Fatalf("permissions %+v, %v", p, ok)
			}
			if d := openDirect(t, data, "o"); !strings.Contains(directText(t, d), "Hello") {
				t.Fatal("the owner password does not open it")
			}

			t.Run("saved whole", func(t *testing.T) {
				var b bytes.Buffer
				if _, err := openDirect(t, data, "u").WriteTo(&b); err != nil {
					t.Fatal(err)
				}
				if _, err := OpenStream(bytes.NewReader(b.Bytes())); !errors.Is(err, ErrEncrypted) {
					t.Fatalf("opened without the password: %v", err)
				}
				if got := directText(t, openDirect(t, b.Bytes(), "u")); !strings.Contains(got, "Hello") {
					t.Fatalf("text %q", got)
				}
			})

			// A revision appended to the file names the dictionary again: the
			// newest trailer is what a reader goes by.
			t.Run("saved incrementally", func(t *testing.T) {
				d := openDirect(t, data, "u")
				p, err := d.Page(1)
				if err != nil {
					t.Fatal(err)
				}
				if err := p.AddText("World", TextStyle{Font: FontHelvetica}, Rectangle{10, 10, 190, 100}); err != nil {
					t.Fatal(err)
				}
				var b bytes.Buffer
				if _, err := d.WriteIncremental(&b); err != nil {
					t.Fatal(err)
				}
				out := b.Bytes()
				if !bytes.HasPrefix(out, data) || len(out) == len(data) {
					t.Fatal("not appended to the file")
				}
				if _, err := OpenStream(bytes.NewReader(out)); !errors.Is(err, ErrEncrypted) {
					t.Fatalf("opened without the password: %v", err)
				}
				got := directText(t, openDirect(t, out, "u"))
				if !strings.Contains(got, "Hello") || !strings.Contains(got, "World") {
					t.Fatalf("text %q", got)
				}
				if bytes.Contains(out[len(data):], []byte("World")) {
					t.Fatal("the new text is in the clear")
				}
			})

			t.Run("decrypted, not saved incrementally", func(t *testing.T) {
				d := openDirect(t, data, "u")
				d.RemoveEncryption()
				var b bytes.Buffer
				_, err := d.WriteIncremental(&b)
				if err == nil || !strings.Contains(err.Error(), "encryption was removed") {
					t.Fatalf("a revision in the clear appended to an encrypted file: %v", err)
				}
			})
		})
	}

	// Protected by an owner password alone, it opens without one, as viewers
	// open it.
	t.Run("no user password", func(t *testing.T) {
		d, err := OpenStream(bytes.NewReader(directEncrypt(t, false, "", "o")))
		if err != nil {
			t.Fatal(err)
		}
		if got := directText(t, d); !strings.Contains(got, "Hello") {
			t.Fatalf("text %q", got)
		}
	})
}
