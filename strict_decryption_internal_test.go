// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// strictState is a state of the algorithm that decrypts strictly, with a key
// of its own: what text in the clear decrypts to is then the same on every
// run, and none of it is padded by chance.
func strictState(t *testing.T, alg EncryptionAlgorithm) *encryptState {
	state := newTestEncryptState(t, alg)
	state.key = []byte(strings.Repeat("strict key", 4))[:len(state.key)]
	state.strict = true
	return state
}

// Under OpenOptions.StrictDecryption an AES string is ciphertext, whole and
// padded, or the object is refused; an empty value, written as nothing or as
// an IV alone, carries nothing and is taken. Each refused value is read as it
// was without the option.
func TestStrictDecryptionOfStrings(t *testing.T) {
	for _, alg := range []EncryptionAlgorithm{EncryptionAlgAES128, EncryptionAlgAES256} {
		state := strictState(t, alg)
		enc := func(s string) string { return specEncrypt(state, 7, 3, s) }
		for name, c := range map[string]struct {
			in, want string // want "" with refused
			refused  bool
		}{
			"ciphertext":                     {in: enc(pkcs("a word")), want: "a word"},
			"ciphertext of bytes":            {in: enc(pkcs(palette + palette)), want: palette + palette},
			"an empty string":                {in: enc(pkcs("")), want: ""},
			"nothing":                        {in: "", want: ""},
			"an IV alone":                    {in: string(specIV), want: ""},
			"shorter than an IV":             {in: "\xfe\xff", refused: true},
			"plain text of no whole block":   {in: "D:20220511191004+01'00'", refused: true},
			"plain text of whole blocks":     {in: "forty-eight letters of plain text, that is all..", refused: true},
			"plain bytes of whole blocks":    {in: strings.Repeat(palette, 3), refused: true},
			"a block more than an IV":        {in: string(specIV) + "sixteen letters.", refused: true},
			"padded with zeros":              {in: enc("a word" + strings.Repeat("\x00", 10)), refused: true},
			"a whole block with no padding":  {in: enc("sixteen letters."), refused: true},
			"bytes with nothing for padding": {in: enc(palette), refused: true},
			"one byte cut off":               {in: enc(pkcs("a word"))[:31], refused: true},
		} {
			for _, v := range []pdfValue{c.in, pdfHexString(c.in)} {
				obj := &pdfObject{Num: 7, Gen: 3, Value: pdfDict{"/B": pdfArray{enc(pkcs("beside"))}, "/A": v}}
				err := decryptObject(obj, state)
				if c.refused != errors.Is(err, ErrInvalidEncryptedData) {
					t.Errorf("algorithm %v, %s: %v, want refused %v", alg, name, err, c.refused)
				}
				if got := obj.Value.(pdfDict)["/A"]; !c.refused && stringOf(got) != c.want {
					t.Errorf("algorithm %v, %s: %q, want %q", alg, name, got, c.want)
				}
				lenient := *state
				lenient.strict = false
				if err := decryptObject(&pdfObject{Num: 7, Gen: 3, Value: pdfDict{"/A": v}}, &lenient); err != nil {
					t.Errorf("algorithm %v, %s: refused without the option: %v", alg, name, err)
				}
			}
		}
	}
}

// What the standard leaves unencrypted is taken under strict as well: the
// contents of a signature, and an encryption dictionary, which a producer
// encrypting a file again may leave behind; read as it is in either mode.
func TestStrictDecryptionTakesWhatIsNotEncrypted(t *testing.T) {
	for _, alg := range encryptionAlgorithms {
		state := strictState(t, alg)
		sig := pdfDict{"/Type": pdfName("/Sig"), "/ByteRange": pdfArray{0, 1, 2, 3}, "/Contents": pdfHexString("signed bytes in the clear")}
		if err := decryptObject(&pdfObject{Num: 7, Value: sig}, state); err != nil || stringOf(sig["/Contents"]) != "signed bytes in the clear" {
			t.Errorf("algorithm %v: a signature: %v, %q", alg, err, sig["/Contents"])
		}
		for _, strict := range []bool{true, false} {
			state.strict = strict
			old := strings.Repeat("\x83", 32)
			standard := pdfDict{"/Filter": pdfName("/Standard"), "/V": 4, "/R": 4, "/O": old, "/U": old, "/P": -4}
			pubSec := pdfDict{"/Filter": pdfName("/Adobe.PubSec"), "/V": 4, "/Recipients": pdfArray{old}}
			for _, dict := range []pdfDict{standard, pubSec} {
				if err := decryptObject(&pdfObject{Num: 7, Value: dict}, state); err != nil {
					t.Errorf("algorithm %v, strict %v: an encryption dictionary: %v", alg, strict, err)
				}
			}
			if stringOf(standard["/O"]) != old || stringOf(pubSec["/Recipients"].(pdfArray)[0]) != old {
				t.Errorf("algorithm %v, strict %v: encryption dictionaries decrypted: %q %q", alg, strict, standard, pubSec)
			}
		}
	}
}

// AES stream data is whole and padded under strict, or the object is refused.
func TestStrictDecryptionOfStreams(t *testing.T) {
	const text = "BT /F1 12 Tf (two blocks and a bit) Tj ET"
	for _, alg := range []EncryptionAlgorithm{EncryptionAlgAES128, EncryptionAlgAES256} {
		state := strictState(t, alg)
		whole := specEncrypt(state, 7, 3, pkcs(text))
		for name, c := range map[string]struct {
			in, want string
			refused  bool
		}{
			"whole":                   {in: whole, want: text},
			"an IV alone":             {in: string(specIV), want: ""},
			"nothing":                 {in: "", want: ""},
			"an end of line too many": {in: whole + "\r\n", refused: true},
			"the last byte missing":   {in: whole[:len(whole)-1], refused: true},
			"no padding":              {in: specEncrypt(state, 7, 3, text[:32]), refused: true},
			"shorter than an IV":      {in: "q Q", refused: true},
		} {
			st := &pdfStream{Dict: pdfDict{"/Length": len(c.in)}, Data: []byte(c.in)}
			err := decryptObject(&pdfObject{Num: 7, Gen: 3, Value: st}, state)
			if c.refused != errors.Is(err, ErrInvalidEncryptedData) || !c.refused && string(st.Data) != c.want {
				t.Errorf("algorithm %v, %s: %v, %q", alg, name, err, st.Data)
			}
		}
	}
}

// RC4 has no value that is no ciphertext: strict decrypts every string, a
// readable one in a stream's dictionary too, which the lenient reading
// takes for text left in the clear.
func TestStrictDecryptionOfRC4(t *testing.T) {
	const date = "D:20261216120000Z"
	for _, alg := range []EncryptionAlgorithm{EncryptionAlgRC4_40, EncryptionAlgRC4_128} {
		for _, strict := range []bool{true, false} {
			state := newTestEncryptState(t, alg)
			state.strict = strict
			dict := pdfDict{"/ModDate": date}
			if err := decryptObject(&pdfObject{Num: 7, Value: &pdfStream{Dict: dict}}, state); err != nil {
				t.Fatal(err)
			}
			if want := map[bool]string{true: specDecrypt(state, 7, 0, date), false: date}[strict]; dict["/ModDate"] != want {
				t.Errorf("algorithm %v, strict %v: %q, want %q", alg, strict, dict["/ModDate"], want)
			}
		}
	}
}

var reNote = regexp.MustCompile(`/ZQnote ?<([0-9a-fA-F]+)>`)

// The hint streams of a linearized file, which producers write in the clear,
// are read as they are, strictly or not; a stream like them elsewhere is not.
func TestHintStreamsAreNotDecrypted(t *testing.T) {
	hint := "1234567890"
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	lin := b.Len()
	b.WriteString("1 0 obj\n<< /Linearized 1 /L 1000 /H [HINT 30 OVER 30] /O 3 /E 0 /N 1 /T 0 >>\nendobj\n")
	at := b.Len()
	b.WriteString("2 0 obj\n<< /Length 10 /S 4 >>\nstream\n" + hint + "\nendstream\nendobj\n")
	over := b.Len()
	b.WriteString("4 0 obj\n<< /Length 10 >>\nstream\n" + hint + "\nendstream\nendobj\n")
	other := b.Len()
	b.WriteString("3 0 obj\n<< /Length 10 /S 4 >>\nstream\n" + hint + "\nendstream\nendobj\n")
	data := []byte(strings.NewReplacer("HINT", fmt.Sprintf("%-4d", at), "OVER", fmt.Sprintf("%-4d", over)).Replace(b.String()))
	xref := newXrefTable()
	for num, off := range map[int]int{1: lin, 2: at, 3: other, 4: over} {
		xref.entries[num] = xrefEntry{Offset: int64(off)}
	}
	if got := hintStreams(data); len(got) != 2 || !got[int64(at)] || !got[int64(over)] {
		t.Fatalf("hint streams at %v, want %d and %d", got, at, over)
	}
	for _, strict := range []bool{true, false} {
		raw := newRawDocumentBudget(data, xref, pdfDict{}, newOpenBudget(len(data)))
		state := newTestEncryptState(t, EncryptionAlgAES128)
		state.strict = strict
		raw.decryptWith(state, 1)
		for _, num := range []int{2, 4} {
			obj, err := raw.getObject(num)
			if err != nil || string(obj.Value.(*pdfStream).Data) != hint {
				t.Errorf("strict %v: the hint stream %d: %v, %q", strict, num, err, obj)
			}
		}
		if _, err := raw.getObject(3); strict != errors.Is(err, ErrInvalidEncryptedData) {
			t.Errorf("strict %v: a stream like it elsewhere: %v", strict, err)
		}
	}
}

// Through the Open functions: a file this library writes opens strictly,
// whatever the algorithm and whether a password or none is needed; a file
// with a string in the clear among its AES strings opens only without the
// option, and the error names the object.
func TestOpenStrictly(t *testing.T) {
	strict := OpenOptions{StrictDecryption: true}
	for _, alg := range encryptionAlgorithms {
		for _, user := range []string{"", "u"} {
			d := NewDocument(100, 100)
			mustT(t, pageOf(t, d, 1).AddText("Strictly read", TextStyle{Font: FontHelvetica, Size: 10}, Rectangle{LLX: 10, LLY: 10, URX: 90, URY: 90}))
			pageOf(t, d, 1).pageDict()["/ZQnote"] = "a note in the page, thirty-one."
			d.SetEncryption(EncryptionOptions{UserPassword: user, OwnerPassword: "o", Algorithm: alg})
			file := saved(t, d)
			what := fmt.Sprintf("algorithm %v, user password %q", alg, user)
			opened, err := OpenStreamWithPassword(bytes.NewReader(file), user, strict)
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if text, _ := opened.ExtractText(); !strings.Contains(text[0], "Strictly read") {
				t.Errorf("%s: the text reads %q", what, text)
			}
			if user == "" {
				if _, err := OpenStream(bytes.NewReader(file), strict); err != nil {
					t.Errorf("%s, no password given: %v", what, err)
				}
			}
			if alg != EncryptionAlgAES128 && alg != EncryptionAlgAES256 {
				continue
			}
			// The note in the clear.
			m := reNote.FindSubmatchIndex(file)
			if m == nil {
				t.Fatalf("%s: no encrypted note in the file", what)
			}
			clear := bytes.Clone(file)
			inTheClear(clear, m)
			if _, err := OpenStreamWithPassword(bytes.NewReader(clear), user); err != nil {
				t.Errorf("%s: the note in the clear, without the option: %v", what, err)
			}
			_, err = OpenStreamWithPassword(bytes.NewReader(clear), user, strict)
			head := regexp.MustCompile(`(\d+) 0 obj`).FindAllSubmatch(file[:m[0]], -1)
			if !errors.Is(err, ErrInvalidEncryptedData) || !strings.Contains(err.Error(), fmt.Sprintf("object %s:", head[len(head)-1][1])) {
				t.Errorf("%s: the note in the clear: %v, want ErrInvalidEncryptedData naming the page", what, err)
			}
			if user == "" {
				if _, err := OpenStream(bytes.NewReader(clear), strict); !errors.Is(err, ErrInvalidEncryptedData) {
					t.Errorf("%s: the note in the clear, no password given: %v", what, err)
				}
			}
		}
	}
}

// withHintStream makes a file of this library's look linearized: a
// linearization dictionary first, then a hint stream in the clear, both
// listed in the cross-reference table.
func withHintStream(t *testing.T, file []byte) []byte {
	t.Helper()
	first := bytes.Index(file, []byte("1 0 obj"))
	table := bytes.LastIndex(file, []byte("\nxref\n")) + 1
	size := regexp.MustCompile(`/Size (\d+)`).FindSubmatch(file[table:])
	if first < 0 || table < 1 || size == nil {
		t.Fatal("no table in the file")
	}
	n, _ := strconv.Atoi(string(size[1]))
	lin := fmt.Sprintf("%d 0 obj\n<< /Linearized 1 /L 0 /H [%-10d 30] /O 1 /E 0 /N 1 /T 0 >>\nendobj\n", n, 0)
	lin = fmt.Sprintf("%d 0 obj\n<< /Linearized 1 /L 0 /H [%-10d 30] /O 1 /E 0 /N 1 /T 0 >>\nendobj\n", n, first+len(lin))
	hint := fmt.Sprintf("%d 0 obj\n<< /Length 10 /S 4 >>\nstream\n1234567890\nendstream\nendobj\n", n+1)
	delta := len(lin) + len(hint)
	var out bytes.Buffer
	out.Write(file[:first])
	out.WriteString(lin + hint)
	out.Write(file[first:table])
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", n+2)
	entries := regexp.MustCompile(`(\d{10}) (\d{5}) ([nf]) ?\r?\n`).FindAllSubmatch(file[table:], -1)
	for i, e := range entries[:n] {
		off, _ := strconv.Atoi(string(e[1]))
		if i > 0 && string(e[3]) == "n" {
			off += delta
		}
		fmt.Fprintf(&out, "%010d %s %s \n", off, e[2], e[3])
	}
	fmt.Fprintf(&out, "%010d 00000 n \n%010d 00000 n \n", first, first+len(lin))
	trailer := file[bytes.Index(file[table:], []byte("trailer"))+table : bytes.LastIndex(file, []byte("startxref"))]
	out.Write(bytes.Replace(trailer, size[0], []byte(fmt.Sprintf("/Size %d", n+2)), 1))
	fmt.Fprintf(&out, "startxref\n%d\n%%%%EOF\n", start)
	return out.Bytes()
}

// A file whose hint stream is in the clear opens strictly, and an
// incremental save with nothing changed gives it back byte for byte: the
// source is read again with the hint stream left as it is.
func TestEncryptedFileWithAHintStream(t *testing.T) {
	for _, alg := range encryptionAlgorithms {
		d := NewDocument(100, 100)
		mustT(t, pageOf(t, d, 1).AddText("Hinted", TextStyle{Font: FontHelvetica, Size: 10}, Rectangle{LLX: 10, LLY: 10, URX: 90, URY: 90}))
		d.SetEncryption(EncryptionOptions{OwnerPassword: "o", Algorithm: alg})
		file := withHintStream(t, saved(t, d))
		for _, strict := range []bool{true, false} {
			opened, err := OpenStream(bytes.NewReader(file), OpenOptions{StrictDecryption: strict})
			if err != nil {
				t.Fatalf("algorithm %v, strict %v: %v", alg, strict, err)
			}
			if opened.NeedsRepair() {
				t.Errorf("algorithm %v, strict %v: the file was repaired", alg, strict)
			}
			if text, _ := opened.ExtractText(); !strings.Contains(text[0], "Hinted") {
				t.Errorf("algorithm %v, strict %v: the text reads %q", alg, strict, text)
			}
			var again bytes.Buffer
			_, err = opened.WriteIncremental(&again)
			mustT(t, err)
			if !bytes.Equal(again.Bytes(), file) {
				t.Errorf("algorithm %v, strict %v: an incremental save with nothing changed added %d bytes", alg, strict, again.Len()-len(file))
			}
		}
	}
}

// inTheClear writes a literal string in place of the hex string m holds
// (the submatch of its digits), as long as the hex string with a space after
// it, so no offset moves: a string of whole AES blocks cannot be told from
// ciphertext (decrypted, about one in 256 ends in valid padding), and one as
// long as the hex digits is, so the tests failed now and then (pdf-go-pja7).
func inTheClear(file []byte, m []int) {
	copy(file[m[2]-1:m[3]+1], "("+strings.Repeat("x", m[3]-m[2]-1)+") ")
}

// The functions that read a file by its path take the option as well; of
// several options the last counts.
func TestOpenStrictlyFromAPath(t *testing.T) {
	d := NewDocument(100, 100)
	pageOf(t, d, 1).pageDict()["/ZQnote"] = "a note in the page, thirty-one."
	d.SetEncryption(EncryptionOptions{UserPassword: "u", OwnerPassword: "o", Algorithm: EncryptionAlgAES256})
	file := saved(t, d)
	m := reNote.FindSubmatchIndex(file)
	inTheClear(file, m)
	path := t.TempDir() + "/clear.pdf"
	mustT(t, os.WriteFile(path, file, 0o600))
	strict := OpenOptions{StrictDecryption: true}
	if _, err := OpenWithPassword(path, "u"); err != nil {
		t.Errorf("without the option: %v", err)
	}
	if _, err := OpenWithPassword(path, "u", strict); !errors.Is(err, ErrInvalidEncryptedData) {
		t.Errorf("OpenWithPassword: %v", err)
	}
	d.SetEncryption(EncryptionOptions{OwnerPassword: "o", Algorithm: EncryptionAlgAES256})
	file = saved(t, d)
	m = reNote.FindSubmatchIndex(file)
	inTheClear(file, m)
	mustT(t, os.WriteFile(path, file, 0o600))
	if _, err := Open(path, OpenOptions{}, strict); !errors.Is(err, ErrInvalidEncryptedData) {
		t.Errorf("Open, the last of two options strict: %v", err)
	}
}
