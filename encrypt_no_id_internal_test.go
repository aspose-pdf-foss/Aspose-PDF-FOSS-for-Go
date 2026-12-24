// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"
)

// noIDEncrypted is an encrypted file whose trailer has no /ID, as some
// producers write it: the key is derived with an empty file identifier, as
// readers take a missing one. AES-256 does not use the identifier.
func noIDEncrypted(t *testing.T, alg EncryptionAlgorithm, user, owner string) []byte {
	t.Helper()
	d := NewDocument(200, 200)
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.AddText("Hello", TextStyle{Font: FontHelvetica}, Rectangle{10, 10, 190, 190}); err != nil {
		t.Fatal(err)
	}
	d.SetEncryption(EncryptionOptions{UserPassword: user, OwnerPassword: owner, Algorithm: alg})
	st, err := newEncryptState(d.encrypt)
	if err != nil {
		t.Fatal(err)
	}
	if alg != EncryptionAlgAES256 {
		r, keyLen := alg.rc4Revision()
		st.fileID = []byte{}
		st.key = computeEncKeyR(user, st.ownerEntry, st.permissions, st.fileID, r, keyLen)
		st.userEntry = computeUserEntryR(st.key, st.fileID, r)
	}
	d.preserved = st
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	at := bytes.LastIndex(data, []byte("/ID ["))
	end := at + bytes.IndexByte(data[at:], '\n') + 1
	if at < bytes.LastIndex(data, []byte("trailer")) {
		t.Fatal("no /ID in the trailer")
	}
	return append(data[:at:at], data[end:]...)
}

// A trailer without /ID was refused for the RC4 and AES-128 handlers: "trailer
// missing /ID (required for encryption)". A revision appended to such a file
// must go on with the empty identifier the file's key was derived with.
func TestEncryptedFileWithoutID(t *testing.T) {
	for _, c := range []struct {
		name string
		alg  EncryptionAlgorithm
	}{
		{"RC4 40-bit", EncryptionAlgRC4_40},
		{"RC4 128-bit", EncryptionAlgRC4_128},
		{"AES-128", EncryptionAlgAES128},
		{"AES-256", EncryptionAlgAES256},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := noIDEncrypted(t, c.alg, "u", "o")
			if bytes.Contains(data, []byte("/ID")) {
				t.Fatal("the fixture has an /ID")
			}
			if _, err := OpenStream(bytes.NewReader(data)); !errors.Is(err, ErrEncrypted) {
				t.Fatalf("opened without the password: %v", err)
			}
			for _, pw := range []string{"u", "o"} {
				if got := directText(t, openDirect(t, data, pw)); !strings.Contains(got, "Hello") {
					t.Fatalf("with %q: text %q", pw, got)
				}
			}

			t.Run("saved whole", func(t *testing.T) {
				var b bytes.Buffer
				if _, err := openDirect(t, data, "u").WriteTo(&b); err != nil {
					t.Fatal(err)
				}
				for _, pw := range []string{"u", "o"} {
					if got := directText(t, openDirect(t, b.Bytes(), pw)); !strings.Contains(got, "Hello") {
						t.Fatalf("with %q: text %q", pw, got)
					}
				}
			})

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
				if !bytes.HasPrefix(out, data) || bytes.Contains(out[len(data):], []byte("World")) {
					t.Fatal("not appended, or the new text is in the clear")
				}
				for _, pw := range []string{"u", "o"} {
					got := directText(t, openDirect(t, out, pw))
					if !strings.Contains(got, "Hello") || !strings.Contains(got, "World") {
						t.Fatalf("with %q: text %q", pw, got)
					}
				}
			})
		})
	}

	// With an /ID the appended trailer carries it on as it is.
	t.Run("an /ID of two parts", func(t *testing.T) {
		d := NewDocument(200, 200)
		d.SetPassword("u", "o")
		var b bytes.Buffer
		if _, err := d.WriteTo(&b); err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`/ID \[<([0-9a-f]+)> <([0-9a-f]+)>\]`).FindSubmatchIndex(b.Bytes())
		if m == nil {
			t.Fatal("no /ID")
		}
		data := b.Bytes()
		second := bytes.Repeat([]byte("7"), m[5]-m[4]) // the key comes from the first
		copy(data[m[4]:m[5]], second)
		first := string(data[m[2]:m[3]])
		o := openDirect(t, data, "u")
		p, err := o.Page(1)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.AddText("World", TextStyle{Font: FontHelvetica}, Rectangle{10, 10, 190, 100}); err != nil {
			t.Fatal(err)
		}
		var inc bytes.Buffer
		if _, err := o.WriteIncremental(&inc); err != nil {
			t.Fatal(err)
		}
		tail := strings.ToLower(string(inc.Bytes()[len(data):]))
		want := regexp.MustCompile(`/id \[<` + first + `>\s*<` + string(second) + `>\]`)
		if !want.MatchString(tail) {
			t.Fatalf("appended trailer %q, want the /ID of the file", tail[strings.LastIndex(tail, "trailer"):])
		}
		if got := directText(t, openDirect(t, inc.Bytes(), "u")); !strings.Contains(got, "World") {
			t.Fatalf("text %q", got)
		}
	})

	t.Run("no user password", func(t *testing.T) {
		d, err := OpenStream(bytes.NewReader(noIDEncrypted(t, EncryptionAlgRC4_40, "", "o")))
		if err != nil {
			t.Fatal(err)
		}
		if got := directText(t, d); !strings.Contains(got, "Hello") {
			t.Fatalf("text %q", got)
		}
	})
}
