// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"math"
	"testing"
)

// /P of an encryption dictionary is 32 flag bits, written signed (-4) or
// unsigned (4294967292). A 64-bit build writes the unsigned form, which a
// 32-bit build could not read: its parser refused an integer past the range of
// an int, so the file did not open (pdf-go-0rfx).
func TestPermissionBitsEitherForm(t *testing.T) {
	for _, c := range []struct {
		v    pdfValue
		want int32
	}{
		{-4, -4},
		{-3904, -3904},
		{2147483647, math.MaxInt32},
		{float64(4294967292), -4}, // as a 32-bit build reads the unsigned form
		{float64(4294963392), -3904},
		{float64(-4), -4},
		{float64(1e20), 0},
		{"x", 0},
		{nil, 0},
	} {
		if got := permissionBits(c.v); got != c.want {
			t.Errorf("permissionBits(%v) = %d, want %d", c.v, got, c.want)
		}
	}
	// Whatever holds the value in memory, it is written with the same digits.
	for bits, want := range map[int32]string{-4: "4294967292", -3904: "4294963392", 4: "4", math.MaxInt32: "2147483647"} {
		var buf bytes.Buffer
		if err := writeValue(&buf, permissionValue(bits), nil, nil); err != nil {
			t.Fatal(err)
		}
		if buf.String() != want {
			t.Errorf("permissionValue(%d) is written %q, want %q", bits, buf.String(), want)
		}
		v, err := parseValue(newLexer([]byte(want + " ")))
		if err != nil {
			t.Fatalf("%s: %v", want, err)
		}
		if got := permissionBits(v); got != bits {
			t.Errorf("%s read back as %d, want %d", want, got, bits)
		}
	}
}

// An integer past the range of an int is kept as a real, not refused: the
// object holding it used to be lost, on a 64-bit build past 2^63.
func TestIntegerPastTheRangeOfAnIntIsAReal(t *testing.T) {
	for raw, want := range map[string]float64{
		"99999999999999999999":  1e20,
		"-99999999999999999999": -1e20,
		"+99999999999999999999": 1e20,
	} {
		l := newLexer([]byte(raw + " "))
		v, err := parseValue(l)
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		if f, ok := v.(float64); !ok || f != want {
			t.Errorf("%s read as %v (%T), want the real %g", raw, v, v, want)
		}
	}
	l := newLexer([]byte("<< /P 99999999999999999999 /Q 7 >> "))
	v, err := parseValue(l)
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := v.(pdfDict); d["/Q"] != 7 || d["/P"] != 1e20 {
		t.Errorf("dictionary read as %v", v)
	}
}

// An encrypted file is opened whichever form its /P has.
func TestEncryptedFileOpensWithEitherFormOfP(t *testing.T) {
	for _, alg := range []EncryptionAlgorithm{EncryptionAlgRC4_128, EncryptionAlgAES128, EncryptionAlgAES256} {
		d := NewDocument(200, 200)
		if err := mustPage(t, d).AddText("hello", TextStyle{}, Rectangle{LLX: 10, LLY: 10, URX: 190, URY: 190}); err != nil {
			t.Fatal(err)
		}
		d.SetEncryption(EncryptionOptions{UserPassword: "u", OwnerPassword: "o", Algorithm: alg})
		var buf bytes.Buffer
		if _, err := d.WriteTo(&buf); err != nil {
			t.Fatal(err)
		}
		unsigned := buf.Bytes()
		if !bytes.Contains(unsigned, []byte("/P 4294967292")) {
			t.Fatalf("algorithm %v: /P is not written unsigned", alg)
		}
		// The same length, so that no offset moves.
		signed := bytes.Replace(unsigned, []byte("/P 4294967292"), []byte("/P -4        "), 1)
		for name, file := range map[string][]byte{"unsigned": unsigned, "signed": signed} {
			re, err := OpenStreamWithPassword(bytes.NewReader(file), "u")
			if err != nil {
				t.Errorf("algorithm %v, /P %s: %v", alg, name, err)
				continue
			}
			text, err := re.ExtractText()
			if err != nil || len(text) != 1 || text[0] != "hello" {
				t.Errorf("algorithm %v, /P %s: text %q, %v", alg, name, text, err)
			}
			if perm, ok := re.Permissions(); !ok || !perm.AllowPrint || !perm.AllowCopy {
				t.Errorf("algorithm %v, /P %s: permissions %+v, %v", alg, name, perm, ok)
			}
		}
	}
}
