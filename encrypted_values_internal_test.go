// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"encoding/hex"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"testing"
)

var encryptionAlgorithms = []EncryptionAlgorithm{EncryptionAlgRC4_40, EncryptionAlgRC4_128, EncryptionAlgAES128, EncryptionAlgAES256}

func streamDecrypted(t *testing.T, state *encryptState, num, gen int, data []byte) []byte {
	t.Helper()
	c, err := state.cipherOf(num, gen)
	mustT(t, err)
	st := &pdfStream{Data: data}
	c.stream(st)
	return st.Data
}

// specKey is the key of an object by ISO 32000-1 Algorithm 1 and 1.A, and
// specCrypt runs the cipher of the document with it, written here apart from
// the library: in encrypts for AES, whose padding the caller adds.
func specKey(state *encryptState, num, gen int) []byte {
	if state.algorithm == EncryptionAlgAES256 {
		return state.key
	}
	in := append(bytes.Clone(state.key), byte(num), byte(num>>8), byte(num>>16), byte(gen), byte(gen>>8))
	if state.algorithm == EncryptionAlgAES128 {
		in = append(in, "sAlT"...)
	}
	sum := md5.Sum(in)
	return sum[:min(len(state.key)+5, 16)]
}

var specIV = []byte("\x9a\x01\xf3\x44\x80\x12\xee\x07\xc5\x61\x0b\xd8\x33\x90\xaf\x5e")

func specEncrypt(state *encryptState, num, gen int, plain string) string {
	out := []byte(plain)
	if state.algorithm == EncryptionAlgRC4_128 || state.algorithm == EncryptionAlgRC4_40 {
		c, _ := rc4.NewCipher(specKey(state, num, gen))
		c.XORKeyStream(out, out)
		return string(out)
	}
	block, _ := aes.NewCipher(specKey(state, num, gen))
	cipher.NewCBCEncrypter(block, specIV).CryptBlocks(out, out)
	return string(specIV) + string(out)
}

func specDecrypt(state *encryptState, num, gen int, data string) string {
	out := []byte(data)
	if state.algorithm == EncryptionAlgRC4_128 || state.algorithm == EncryptionAlgRC4_40 {
		return specEncrypt(state, num, gen, data)
	}
	if len(out) < 32 || len(out)%16 != 0 {
		return "not ciphertext: " + data
	}
	block, _ := aes.NewCipher(specKey(state, num, gen))
	cipher.NewCBCDecrypter(block, out[:16]).CryptBlocks(out[16:], out[16:])
	return string(out[16 : len(out)-int(out[len(out)-1])])
}

// stringOf returns the bytes of a string in either of its forms.
func stringOf(v pdfValue) string {
	b, _ := pdfStringBytes(v)
	return string(b)
}

func pkcs(s string) string {
	n := 16 - len(s)%16
	return s + strings.Repeat(string(rune(n)), n)
}

const palette = "\x00\x00\x00\xff\x00\x00\x00\xff\x00\x00\x00\xff\xff\xff\x00\xff" // 16 bytes

// A value that is not ciphertext is read for what it is, and never takes the
// rest of its object with it.
func TestStringsOfAnEncryptedObject(t *testing.T) {
	for _, alg := range []EncryptionAlgorithm{EncryptionAlgAES128, EncryptionAlgAES256} {
		state := newTestEncryptState(t, alg)
		enc := func(s string) string { return specEncrypt(state, 7, 3, s) }
		for name, c := range map[string]struct{ in, want string }{
			"ciphertext":                     {enc(pkcs("a word")), "a word"},
			"ciphertext of bytes":            {enc(pkcs(palette + palette)), palette + palette},
			"an empty string":                {enc(pkcs("")), ""},
			"nothing":                        {"", ""},
			"an IV alone":                    {string(specIV), ""},
			"shorter than an IV":             {"\xfe\xff", "\xfe\xff"},
			"plain text of no whole block":   {"D:20220511191004+01'00'", "D:20220511191004+01'00'"},
			"plain bytes of no whole block":  {palette + "\xfe", palette + "\xfe"},
			"plain text of one block":        {"sixteen letters.", "sixteen letters."},
			"plain text of whole blocks":     {"thirty-two letters, that is all.", "thirty-two letters, that is all."},
			"plain bytes of whole blocks":    {strings.Repeat(palette, 3), strings.Repeat(palette, 3)},
			"padded with zeros":              {enc("a word" + strings.Repeat("\x00", 10)), "a word"},
			"zeros alone":                    {enc(strings.Repeat("\x00", 16)), ""},
			"bytes padded with zeros":        {enc("\x01\x02" + strings.Repeat("\x00", 14)), enc("\x01\x02" + strings.Repeat("\x00", 14))},
			"a whole block with no padding":  {enc("sixteen letters."), "sixteen letters."},
			"bytes with nothing for padding": {enc(palette), enc(palette)},
		} {
			for _, v := range []pdfValue{c.in, pdfHexString(c.in)} {
				obj := &pdfObject{Num: 7, Gen: 3, Value: pdfDict{"/A": v, "/B": pdfArray{enc(pkcs("beside"))}}}
				mustT(t, decryptObject(obj, state))
				got := obj.Value.(pdfDict)
				if fmt.Sprintf("%T", got["/A"]) != fmt.Sprintf("%T", v) || stringOf(got["/A"]) != c.want || got["/B"].(pdfArray)[0] != "beside" {
					t.Errorf("algorithm %v, %s: %q beside %q, want %q", alg, name, got["/A"], got["/B"], c.want)
				}
			}
		}
	}
}

// Stream data cut short gives the blocks it has.
func TestDataOfAnEncryptedStream(t *testing.T) {
	const text = "BT /F1 12 Tf (two blocks and a bit) Tj ET"
	for _, alg := range []EncryptionAlgorithm{EncryptionAlgAES128, EncryptionAlgAES256} {
		state := newTestEncryptState(t, alg)
		whole := specEncrypt(state, 7, 3, pkcs(text))
		for name, c := range map[string]struct{ in, want string }{
			"whole":                   {whole, text},
			"an end of line too many": {whole + "\r\n", text},
			"the last byte missing":   {whole[:len(whole)-1], text[:32]},
			"no padding":              {specEncrypt(state, 7, 3, text[:32]), text[:32]},
			"an IV alone":             {string(specIV), ""},
			"nothing":                 {"", ""},
			"shorter than an IV":      {"q Q", "q Q"},
		} {
			if got := streamDecrypted(t, state, 7, 3, []byte(c.in)); string(got) != c.want {
				t.Errorf("algorithm %v, %s: %q, want %q", alg, name, got, c.want)
			}
		}
	}
}

// The key of an object takes its generation in, for RC4 as for AES-128.
func TestDecryptionTakesTheGenerationIn(t *testing.T) {
	for _, alg := range encryptionAlgorithms {
		state := newTestEncryptState(t, alg)
		word := "a word"
		if alg == EncryptionAlgAES128 || alg == EncryptionAlgAES256 {
			word = pkcs(word)
		}
		for _, gen := range []int{0, 3, 258} {
			obj := &pdfObject{Num: 70000, Gen: gen, Value: pdfArray{specEncrypt(state, 70000, gen, word)}}
			mustT(t, decryptObject(obj, state))
			if got := obj.Value.(pdfArray)[0]; got != "a word" {
				t.Errorf("algorithm %v, generation %d: %q", alg, gen, got)
			}
			ct, err := state.encryptBytes(70000, gen, []byte("a word"))
			mustT(t, err)
			if got := specDecrypt(state, 70000, gen, string(ct)); got != "a word" {
				t.Errorf("algorithm %v, generation %d: encrypted as %q", alg, gen, got)
			}
		}
	}
}

// The strings of a stream's dictionary are decrypted. This library used to
// write them in the clear, and what can be told of those is read as well.
func TestStringsOfAnEncryptedStreamsDictionary(t *testing.T) {
	const date = "D:20261216120000Z"
	for _, alg := range encryptionAlgorithms {
		state := newTestEncryptState(t, alg)
		isAES := alg == EncryptionAlgAES128 || alg == EncryptionAlgAES256
		enc := func(s string) string {
			if isAES {
				s = pkcs(s)
			}
			return specEncrypt(state, 7, 0, s)
		}
		dict := pdfDict{"/ColorSpace": pdfArray{pdfName("/Indexed"), pdfName("/DeviceRGB"), 15, enc(strings.Repeat(palette, 3))},
			"/Params": pdfDict{"/ModDate": enc(date), "/Note": pdfHexString(enc("n"))}, "/Old": date, "/Olds": pdfArray{date}}
		st := &pdfStream{Dict: dict, Data: []byte(enc("data"))}
		mustT(t, decryptObject(&pdfObject{Num: 7, Value: st}, state))
		params := dict["/Params"].(pdfDict)
		if dict["/ColorSpace"].(pdfArray)[3] != strings.Repeat(palette, 3) || params["/ModDate"] != date || stringOf(params["/Note"]) != "n" || dict["/Old"] != date || dict["/Olds"].(pdfArray)[0] != date || string(st.Data) != "data" {
			t.Errorf("algorithm %v: %q %q", alg, dict, st.Data)
		}
		// Elsewhere nothing is taken for plain text in an RC4 file, where any
		// bytes may be ciphertext, nor are a few letters.
		if !isAES {
			outside := &pdfObject{Num: 7, Value: pdfArray{date}}
			mustT(t, decryptObject(outside, state))
			if outside.Value.(pdfArray)[0] == date {
				t.Errorf("algorithm %v: a string outside a stream was left as it is", alg)
			}
			for letter := 'a'; letter <= 'z'; letter++ {
				short := pdfDict{"/CA": string(letter)}
				mustT(t, decryptObject(&pdfObject{Num: 7, Value: &pdfStream{Dict: short}}, state))
				if short["/CA"] == string(letter) {
					t.Errorf("algorithm %v: the letter %c was left as it is", alg, letter)
				}
			}
			num, text, coded := bothReadable(state)
			both := pdfDict{"/CA": coded}
			mustT(t, decryptObject(&pdfObject{Num: num, Value: &pdfStream{Dict: both}}, state))
			if both["/CA"] != text {
				t.Errorf("algorithm %v: ciphertext that reads as text gives %q, want %q", alg, both["/CA"], text)
			}
		}
	}
	if _, err := (&encryptState{algorithm: EncryptionAlgAES256, key: make([]byte, 16)}).cipherOf(1, 0); err == nil {
		t.Error("an AES-256 key of 16 bytes is taken")
	}
}

// bothReadable finds a text whose RC4 ciphertext is readable as well, for some
// object.
func bothReadable(state *encryptState) (num int, text, coded string) {
next:
	for num = 1; ; num++ {
		text, coded = "", ""
		for _, k := range []byte(specEncrypt(state, num, 0, strings.Repeat("\x00", minPlainText))) {
			c := byte('a')
			for ; c <= 'z' && !readable(string(rune(c^k))); c++ {
			}
			if c > 'z' || k >= 0x80 {
				continue next
			}
			text, coded = text+string(rune(c)), coded+string(rune(c^k))
		}
		return num, text, coded
	}
}

const (
	dictMark = "ZQdictmark of a stream"
	signMark = "ZQsigned bytes of a signature"
)

// encryptedPage is a document with strings in the dictionary of a stream, one
// beside them in a page, and a signature.
func encryptedPage(t *testing.T, alg EncryptionAlgorithm) *Document {
	t.Helper()
	d, p := contentPage(t, "/Im0 Do", func(d *Document) pdfDict {
		return pdfDict{"/XObject": pdfDict{"/Im0": asObject(d, &pdfStream{Dict: pdfDict{"/Subtype": pdfName("/Image"), "/Width": 1, "/Height": 1, "/BitsPerComponent": 8,
			"/ColorSpace": pdfArray{pdfName("/Indexed"), pdfName("/DeviceRGB"), 15, strings.Repeat(palette, 3)},
			"/PieceInfo":  pdfDict{"/Note": dictMark}}, Data: []byte{3}, Decoded: true})}}
	})
	p.pageDict()["/ZQ"] = asObject(d, pdfDict{"/Type": pdfName("/Sig"), "/ByteRange": pdfArray{0, 1, 2, 3}, "/Contents": pdfHexString(signMark), "/Reason": "ZQreason"})
	d.SetEncryption(EncryptionOptions{UserPassword: "u", OwnerPassword: "o", Algorithm: alg})
	return d
}

// checkEncryptedPage reads the file with the ciphers of this test alone.
func checkEncryptedPage(t *testing.T, what string, file []byte, reason string) {
	t.Helper()
	if fileHolds(file, dictMark) || fileHolds(file, reason) {
		t.Errorf("%s: a string is in the file in the clear", what)
	}
	if !fileHolds(file, signMark) {
		t.Errorf("%s: the contents of the signature are encrypted", what)
	}
	back, err := OpenStreamWithPassword(bytes.NewReader(file), "u")
	mustT(t, err)
	if back.NeedsRepair() {
		t.Errorf("%s: the file needs repair", what)
	}
	found := 0
	for _, m := range regexp.MustCompile(`(?s)(\d+) (\d+) obj\n(.*?)\nendobj`).FindAllSubmatch(file, -1) {
		var num, gen int
		_, _ = fmt.Sscan(string(m[1])+" "+string(m[2]), &num, &gen)
		for key, want := range map[string]string{"Note": dictMark, "Lookup": strings.Repeat(palette, 3), "Reason": reason} {
			pattern := `/` + key + ` <([0-9a-f]+)>`
			if key == "Lookup" {
				pattern = `/Indexed /DeviceRGB 15 <([0-9a-f]+)>`
			}
			if s := regexp.MustCompile(pattern).FindSubmatch(m[3]); s != nil {
				raw, err := hex.DecodeString(string(s[1]))
				mustT(t, err)
				if got := specDecrypt(back.preserved, num, gen, string(raw)); got != want {
					t.Errorf("%s: object %d has %q for %s, want %q", what, num, got, key, want)
				}
				found++
			}
		}
	}
	if found < 3 && !strings.Contains(what, "object streams") || found < 2 {
		t.Errorf("%s: %d strings found", what, found)
	}
	im := onlyImage(t, back)
	note, _ := im.Dict["/PieceInfo"].(pdfDict)
	if stringOf(note["/Note"]) != dictMark || stringOf(im.Dict["/ColorSpace"].(pdfArray)[3]) != strings.Repeat(palette, 3) {
		t.Errorf("%s: the dictionary reads %q", what, im.Dict)
	}
	sig, _ := resolveRefToDict(back.objects, pageOf(t, back, 1).pageDict()["/ZQ"])
	if stringOf(sig["/Contents"]) != signMark || stringOf(sig["/Reason"]) != reason {
		t.Errorf("%s: the signature reads %q", what, sig)
	}
}

func TestEncryptedSaveCoversTheDictionariesOfStreams(t *testing.T) {
	for _, alg := range encryptionAlgorithms {
		name := func(how string) string { return fmt.Sprintf("algorithm %v, %s", alg, how) }
		file := savedFile(t, encryptedPage(t, alg))
		checkEncryptedPage(t, name("saved"), file, "ZQreason")

		reopen := func() *Document {
			d, err := OpenStreamWithPassword(bytes.NewReader(file), "u")
			mustT(t, err)
			return d
		}
		checkEncryptedPage(t, name("saved again"), savedFile(t, reopen()), "ZQreason")

		d := encryptedPage(t, alg)
		d.compressObjects = true
		checkEncryptedPage(t, name("object streams"), savedFile(t, d), "ZQreason")

		var b bytes.Buffer
		d = reopen()
		_, err := d.WriteIncremental(&b)
		mustT(t, err)
		if !bytes.Equal(b.Bytes(), file) {
			t.Errorf("%s: an incremental save of nothing changed the file", name("incremental"))
		}
		im := onlyImage(t, d)
		info := maps.Clone(im.Dict["/PieceInfo"].(pdfDict))
		info["/Note"] = "ZQchanged afterwards"
		im.Dict["/PieceInfo"] = info
		b.Reset()
		_, err = d.WriteIncremental(&b)
		mustT(t, err)
		if fileHolds(b.Bytes(), "ZQchanged afterwards") || !bytes.HasPrefix(b.Bytes(), file) {
			t.Errorf("%s: the revision has the string in the clear", name("incremental"))
		}
		back, err := OpenStreamWithPassword(&b, "u")
		mustT(t, err)
		if got := onlyImage(t, back).Dict["/PieceInfo"].(pdfDict)["/Note"]; stringOf(got) != "ZQchanged afterwards" {
			t.Errorf("%s: the revision reads %q", name("incremental"), got)
		}
	}
}
