// SPDX-License-Identifier: MIT

package asposepdf

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"errors"
	"fmt"
	"strings"
)

// ErrEncrypted is returned by Open / OpenStream when the input PDF is
// encrypted and does not open with the empty user password: it needs a
// password, or a certificate. Callers should retry with OpenWithPassword or
// OpenStreamWithPassword to supply a user or owner password (OpenWithCertificate
// for certificate encryption).
var ErrEncrypted = errors.New("PDF is encrypted; use OpenWithPassword")

// ErrInvalidPassword is returned by OpenWithPassword / OpenStreamWithPassword
// when the supplied password matches neither the user nor the owner password
// of the file. Mirrors Aspose.PDF for .NET's InvalidPasswordException.
var ErrInvalidPassword = errors.New("invalid password")

// ErrInvalidEncryptedData is returned by the Open functions given
// OpenOptions.StrictDecryption when a string or stream of an encrypted file
// is not ciphertext of its algorithm: text in the clear, an AES value of a
// length that is no whole number of blocks after its IV, or one whose
// padding is wrong. The error names the object. Without the option such
// values are read as they are.
var ErrInvalidEncryptedData = errors.New("encrypted PDF holds data that is not encrypted")

// encryptionSetupError wraps a failure to set up decryption for a file whose
// /Encrypt dictionary was read — a wrong password, an unsupported handler, a
// tampered /Perms. openStreamCore treats it as final rather than retrying
// through xref reconstruction, which cannot make the password right and
// would only risk opening the ciphertext as a plain document.
type encryptionSetupError struct{ err error }

func (e *encryptionSetupError) Error() string { return e.err.Error() }
func (e *encryptionSetupError) Unwrap() error { return e.err }

// buildDecryptState parses an /Encrypt dict and returns the per-document
// encryption state for decryption. Dispatches by /V and /R: V=2 R=3 →
// RC4-128 Standard Security Handler; V=4 R=4 → AES-128 via /CFM /AESV2;
// V=5 R=5 or R=6 → AES-256 via /CFM /AESV3.
func buildDecryptState(encDict pdfDict, trailer pdfDict, cred *openCredentials) (*encryptState, error) {
	state, err := buildDecryptStateFor(encDict, trailer, cred)
	if err != nil {
		return nil, err
	}
	// Whichever handler produced it, record whether the /Metadata stream is
	// left in the clear so the decryption pass skips it.
	if !state.plainMetadata {
		state.plainMetadata = metadataLeftPlain(encDict)
	}
	return state, nil
}

// buildDecryptStateFor dispatches on the security handler and revision.
func buildDecryptStateFor(encDict pdfDict, trailer pdfDict, cred *openCredentials) (*encryptState, error) {
	filter := dictGetName(encDict, "/Filter")
	switch filter {
	case "/Standard":
		if cred.password == nil {
			return nil, fmt.Errorf("PDF is password-protected; use OpenWithPassword")
		}
	case "/Adobe.PubSec":
		return buildDecryptStatePubSec(encDict, cred.cert, cred.key)
	default:
		return nil, fmt.Errorf("unsupported /Filter %q (only /Standard and /Adobe.PubSec are implemented)", filter)
	}
	password := *cred.password
	v := dictGetInt(encDict, "/V")
	r := dictGetInt(encDict, "/R")
	switch {
	case (v == 1 || v == 0) && r == 2:
		// Original Standard Security Handler: 40-bit RC4 (5-byte key).
		return buildDecryptStateRC4(encDict, trailer, password, 2, 5, false)
	case v == 2 && r == 3:
		// RC4 with a key length given by /Length (default 128-bit).
		keyLen := dictGetInt(encDict, "/Length") / 8
		if keyLen <= 0 || keyLen > 16 {
			keyLen = 16
		}
		return buildDecryptStateRC4(encDict, trailer, password, 3, keyLen, false)
	case v == 4 && r == 4:
		return buildDecryptStateV4R4(encDict, trailer, password)
	case v == 5 && (r == 5 || r == 6):
		return buildDecryptStateV5(encDict, password, r) // trailer/ID not used for V=5
	default:
		return nil, fmt.Errorf("unsupported security handler V=%d R=%d", v, r)
	}
}

// buildDecryptStateV2R3 is retained for the AES-128 (V=4 R=4) password
// path, which reuses the RC4 R=3 / 16-byte-key Algorithms 2/5/7.
func buildDecryptStateV2R3(encDict pdfDict, trailer pdfDict, password string, plainMeta bool) (*encryptState, error) {
	return buildDecryptStateRC4(encDict, trailer, password, 3, 16, plainMeta)
}

// buildDecryptStateRC4 parses the /Encrypt dict and the trailer's /ID array,
// verifies the supplied password against /U (user) or /O (owner) using the
// revision-r algorithms with a keyLen-byte key, and returns an encryptState
// whose document key is ready to derive per-object keys for decryption.
// r is 2 (original 40-bit handler) or 3 (RC4 with /Length-bit key).
// rc4AlgorithmForRevision names the RC4 handler a parsed /Encrypt uses, so a
// document opened from such a file is written back with the same handler:
// revision 2 is the original 40-bit scheme, revision 3 the 128-bit one.
func rc4AlgorithmForRevision(r int) EncryptionAlgorithm {
	if r == 2 {
		return EncryptionAlgRC4_40
	}
	return EncryptionAlgRC4_128
}

// plainMeta is set for a revision-4 handler whose /EncryptMetadata is false,
// which changes the key (computeEncKeyRM).
func buildDecryptStateRC4(encDict pdfDict, trailer pdfDict, password string, r, keyLen int, pm bool) (*encryptState, error) {
	filter := dictGetName(encDict, "/Filter")
	if filter != "/Standard" {
		return nil, fmt.Errorf("unsupported /Filter %q (only /Standard is implemented)", filter)
	}

	oVal, ok := encDict["/O"]
	if !ok {
		return nil, fmt.Errorf("/Encrypt dict missing /O")
	}
	uVal, ok := encDict["/U"]
	if !ok {
		return nil, fmt.Errorf("/Encrypt dict missing /U")
	}
	pVal, ok := encDict["/P"]
	if !ok {
		return nil, fmt.Errorf("/Encrypt dict missing /P")
	}

	oBytes, err := pdfStringBytes(oVal)
	if err != nil {
		return nil, fmt.Errorf("/O: %w", err)
	}
	uBytes, err := pdfStringBytes(uVal)
	if err != nil {
		return nil, fmt.Errorf("/U: %w", err)
	}
	permissions := permissionBits(pVal)

	// The standard requires /ID with /Encrypt, but a file without one is
	// read with an empty identifier, as MuPDF and pdf.js read it: it was
	// refused (pdf-go-rb6d). A save goes on with it (incrementalID).
	fileID := []byte{}
	if idVal, ok := trailer["/ID"]; ok {
		idArr, ok := idVal.(pdfArray)
		if !ok || len(idArr) == 0 {
			return nil, fmt.Errorf("trailer /ID is not a non-empty array")
		}
		if fileID, err = pdfStringBytes(idArr[0]); err != nil {
			return nil, fmt.Errorf("/ID[0]: %w", err)
		}
	}

	// Try user password first; fall back to owner password.
	if verifyUserPasswordRM(password, oBytes, uBytes, fileID, permissions, r, keyLen, pm) {
		key := computeEncKeyRM(password, oBytes, permissions, fileID, r, keyLen, pm)
		return &encryptState{
			algorithm:    rc4AlgorithmForRevision(r),
			keyPlainMeta: pm,
			key:          key,
			fileID:       fileID,
			ownerEntry:   oBytes,
			userEntry:    uBytes,
			permissions:  permissions,
		}, nil
	}

	if userPwd, ok := recoverUserPasswordFromOwnerR(password, oBytes, r, keyLen); ok {
		if verifyUserPasswordRM(userPwd, oBytes, uBytes, fileID, permissions, r, keyLen, pm) {
			key := computeEncKeyRM(userPwd, oBytes, permissions, fileID, r, keyLen, pm)
			return &encryptState{
				algorithm:    rc4AlgorithmForRevision(r),
				keyPlainMeta: pm,
				key:          key,
				fileID:       fileID,
				ownerEntry:   oBytes,
				userEntry:    uBytes,
				permissions:  permissions,
			}, nil
		}
	}

	return nil, ErrInvalidPassword
}

// recoverUserPasswordFromOwnerR is the revision-aware form of
// recoverUserPasswordFromOwner. For r==2 the owner key is a single MD5 of
// the padded owner password (keyLen bytes) and the padded user password is
// recovered with a single RC4 pass; for r>=3 the owner key takes 50 extra
// MD5 rounds and the 20 XOR'd RC4 rounds are inverted.
func recoverUserPasswordFromOwnerR(ownerPwd string, oEntry []byte, r, keyLen int) (string, bool) {
	if len(oEntry) != 32 {
		return "", false
	}
	sum := md5.Sum(padPassword(ownerPwd))
	key := sum[:]
	if r >= 3 {
		for i := 0; i < 50; i++ {
			s := md5.Sum(key[:keyLen])
			key = s[:]
		}
	}
	ownerKey := key[:keyLen]

	result := make([]byte, len(oEntry))
	copy(result, oEntry)
	if r == 2 {
		applyRC4(result, ownerKey)
	} else {
		// Invert the 20 RC4 rounds applied to the padded user password.
		for i := 19; i >= 1; i-- {
			applyRC4(result, xorKey(ownerKey, byte(i)))
		}
		applyRC4(result, ownerKey)
	}
	// `result` is now the padded user password. Strip trailing pad bytes by
	// finding the first byte from the end of the password padding constant
	// that doesn't match — but since verifyUserPassword re-pads the input,
	// we need the original user password (or any prefix that re-pads to the
	// same 32 bytes). Returning `string(result)` after stripping pad works
	// for ASCII; for full fidelity we just return the 32-byte padded form
	// — verifyUserPassword's padPassword on a 32-byte string truncates to
	// the same 32 bytes, so the comparison succeeds.
	return string(result), true
}

// pdfStringBytes returns the raw bytes of a PDF string value parsed from
// the file. The parser stores both literal-string and hex-string forms as
// Go strings holding the decoded bytes verbatim.
func pdfStringBytes(v pdfValue) ([]byte, error) {
	switch s := v.(type) {
	case string:
		return []byte(s), nil
	case pdfHexString:
		return []byte(s), nil
	}
	return nil, fmt.Errorf("expected PDF string, got %T", v)
}

// decryptObject mutates obj's value tree in place: every string, those of a
// stream's dictionary included, and a stream's raw data are decrypted with
// the key of the object, and the data is then decoded via the /Filter chain.
// The /Encrypt dict the trailer names is skipped by callers; another
// encryption dictionary, which a producer that encrypted the file again with
// new settings may leave behind (13 of 388 encrypted files of the test
// corpus), is not encrypted either (ISO 32000-1 §7.6.1) and is left as it is.
func decryptObject(obj *pdfObject, state *encryptState) error {
	st, isStream := obj.Value.(*pdfStream)
	if isStream && streamExemptFromEncryption(st, state) {
		return nil
	}
	if d, ok := obj.Value.(pdfDict); ok && isSecurityHandlerDict(d) {
		return nil
	}
	c, err := state.cipherOf(obj.Num, obj.Gen)
	if err != nil {
		return err
	}
	c.strict = state.strict
	if !isStream {
		obj.Value = c.value(obj.Value, false)
		return c.invalid
	}
	c.value(st.Dict, true)
	c.stream(st)
	if c.invalid != nil {
		return c.invalid
	}
	// The decrypted data is decoded here, within the document's budget.
	state.eager.decode(st)
	return nil
}

// objectCipher decrypts what one object of an encrypted file holds.
//
// Something that is not ciphertext does not make the object unreadable: what
// can be told of it is kept, and the rest of the object is read. Files have
// strings left in the clear beside encrypted ones, the data of a signature or
// the dates in the dictionary of a form, and values cut short. That the key is
// right was verified with the password.
//
// Under strict (OpenOptions.StrictDecryption) every string and stream is
// taken for ciphertext, and the first that cannot be one is recorded in
// invalid; RC4 has no such value, so there it only means that a string is
// never taken for text in the clear.
type objectCipher struct {
	key     []byte
	aes     bool // AES in CBC mode with the IV in front, else RC4
	strict  bool
	invalid error // under strict, the first value that is no ciphertext
}

// fail records under strict that what is described is no ciphertext.
func (c *objectCipher) fail(what string, n int) {
	if c.invalid == nil {
		c.invalid = fmt.Errorf("%s of %d bytes: %w", what, n, ErrInvalidEncryptedData)
	}
}

func (s *encryptState) cipherOf(num, gen int) (objectCipher, error) {
	switch s.algorithm {
	case EncryptionAlgRC4_128, EncryptionAlgRC4_40:
		return objectCipher{key: s.objectKey(num, gen)}, nil
	case EncryptionAlgAES128:
		return objectCipher{key: objectKeyAES128(s.key, num, gen), aes: true}, nil
	case EncryptionAlgAES256:
		if len(s.key) != 32 {
			return objectCipher{}, fmt.Errorf("AES-256 key of %d bytes", len(s.key))
		}
		return objectCipher{key: s.key, aes: true}, nil // one key for every object
	}
	return objectCipher{}, fmt.Errorf("decryptObject: unknown algorithm %d", s.algorithm)
}

// value decrypts the strings of v, in place where v is a container. ofStream
// is for the dictionary of a stream.
func (c *objectCipher) value(v pdfValue, ofStream bool) pdfValue {
	switch val := v.(type) {
	case string:
		return c.text(val, ofStream)
	case pdfHexString:
		return pdfHexString(c.text(string(val), ofStream))
	case pdfDict:
		sig := isSignatureDict(val)
		for k, vv := range val {
			if sig && k == "/Contents" {
				continue // signature /Contents is never encrypted (ISO 32000-1 §7.6.2)
			}
			val[k] = c.value(vv, ofStream)
		}
	case pdfArray:
		for i, vv := range val {
			val[i] = c.value(vv, ofStream)
		}
	}
	return v
}

// minPlainText is how long readable text has to be to pass for text left in
// the clear: of 12 random bytes all are printable once in 150,000 times.
const minPlainText = 12

// text decrypts a string, and returns one that is not ciphertext as it is.
//
// In RC4 any bytes may be ciphertext. This library wrote the strings of stream
// dictionaries in the clear up to v0.19.6, as others have, so there a string
// that reads as text, and would not once decrypted, is taken for one of those.
func (c *objectCipher) text(s string, ofStream bool) string {
	if !c.aes {
		plain := string(rc4Decrypted([]byte(s), c.key))
		if !c.strict && ofStream && len(s) >= minPlainText && readable(s) && !readable(plain) {
			return s
		}
		return plain
	}
	if c.strict {
		text, ok := c.whole([]byte(s))
		if !ok {
			c.fail("a string", len(s))
			return s
		}
		return string(text)
	}
	if len(s)%aes.BlockSize != 0 || readable(s) {
		return s
	}
	plain := c.blocks([]byte(s))
	if len(plain) == 0 {
		return "" // an IV alone, as some write an empty string
	}
	if text, err := stripPKCS7(plain); err == nil {
		return string(text)
	}
	// Padded with zeros by a producer that does not know the padding, or no
	// ciphertext: a palette left in the clear has the length of one.
	if text := strings.TrimRight(string(plain), "\x00"); readable(text) {
		return text
	}
	return s
}

// readable reports whether s is all printable ASCII and white space.
func readable(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < ' ' || c > '~') && c != '\n' && c != '\r' && c != '\t' {
			return false
		}
	}
	return true
}

// blocks decrypts the whole blocks of AES ciphertext, the padding included.
// nil when there is nothing after the IV.
func (c *objectCipher) blocks(in []byte) []byte {
	n := len(in) / aes.BlockSize * aes.BlockSize
	if n <= aes.BlockSize {
		return nil
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return nil // not with the 16 and 32 bytes of cipherOf
	}
	plain := make([]byte, n-aes.BlockSize)
	cipher.NewCBCDecrypter(block, in[:aes.BlockSize]).CryptBlocks(plain, in[aes.BlockSize:n])
	return plain
}

// whole decrypts AES ciphertext that is whole: an IV, then blocks ending in
// PKCS#7 padding, as ISO 32000-1 §7.6.2 has it. An empty value is one block
// of padding after its IV; nothing at all, or an IV alone, as producers
// write one (19 of 388 encrypted files of the test corpus), is taken for one
// too, since it can carry nothing.
func (c *objectCipher) whole(in []byte) ([]byte, bool) {
	if len(in) == 0 || len(in) == aes.BlockSize {
		return nil, true
	}
	if len(in)%aes.BlockSize != 0 {
		return nil, false
	}
	text, err := stripPKCS7(c.blocks(in))
	return text, err == nil
}

// stream decrypts a stream's data. The parser tries to decode at parse time;
// on encrypted data this almost always fails (RC4 output is not a valid
// zlib/ASCIIHex/ASCII85 stream) and the parser preserves raw bytes with
// Decoded=false. We rely on that path: decrypt the raw bytes, then decode.
// When the ciphertext did decode at parse time (see pdfStream.raw), the file
// bytes kept there are decrypted instead.
//
// Of AES data cut short the whole blocks are decrypted, as MuPDF does.
func (c *objectCipher) stream(s *pdfStream) {
	src, ok := encryptedStreamBytes(s)
	if !ok {
		return
	}
	plain := src
	switch {
	case !c.aes:
		plain = rc4Decrypted(src, c.key)
	case c.strict:
		if data, ok := c.whole(src); ok {
			plain = data
		} else {
			c.fail("a stream", len(src))
		}
	case len(src) >= aes.BlockSize:
		plain = c.blocks(src)
		if data, err := stripPKCS7(plain); err == nil {
			plain = data
		}
	}
	s.Data, s.Decoded, s.raw = plain, false, nil
	// Decoded by the caller, within the document's budget (eagerBudget).
}

// isSignatureDict reports whether d is a signature (or document-timestamp)
// dictionary, whose /Contents value is exempt from encryption per ISO
// 32000-1 §7.6.2: one with a /ByteRange and /Contents. An annotation has a
// /Subtype and a /Rect, a field a /T, /Kids or /Parent, or an /FT, and a
// signature dictionary none of them (Table 252), so a comment or a field
// carrying a stray /ByteRange is encrypted as any other (GHSA-wgqr-r96r-69vj,
// GHSA-v53f-qf8p-f9r4). An /FT of /Sig is the exception: some signers write
// one into the signature dictionary (32 of the 612 signatures of the test
// corpus). A /Type, where there is one, is /Sig or /DocTimeStamp.
func isSignatureDict(d pdfDict) bool {
	for _, key := range []string{"/ByteRange", "/Contents"} {
		if _, ok := d[key]; !ok {
			return false
		}
	}
	for _, key := range []string{"/Subtype", "/Rect", "/T", "/Kids", "/Parent"} {
		if _, ok := d[key]; ok {
			return false
		}
	}
	if ft, ok := d["/FT"]; ok && ft != pdfName("/Sig") {
		return false
	}
	switch d["/Type"] {
	case nil, pdfName("/Sig"), pdfName("/DocTimeStamp"):
		return true
	}
	return false
}

func rc4Decrypted(in, key []byte) []byte {
	out := make([]byte, len(in))
	copy(out, in)
	applyRC4(out, key)
	return out
}

// encryptedStreamBytes returns the bytes to decrypt for one stream, and
// whether there is anything to do. Normally the parser leaves an encrypted
// stream undecoded (its ciphertext does not survive the declared filter) and
// Data is the ciphertext. When the ciphertext happened to look like a valid
// zlib stream, Data holds the garbage that came out of it and pdfStream.raw
// still holds the file bytes — those are the ones to decrypt. A stream that
// was decoded with no raw bytes recorded was built in memory, so it is left
// alone.
func encryptedStreamBytes(s *pdfStream) ([]byte, bool) {
	if !s.Decoded {
		return s.Data, true
	}
	if s.raw != nil {
		return s.raw, true
	}
	return nil, false
}

// metadataLeftPlain reports whether the /Encrypt dict declares
// /EncryptMetadata false, meaning the /Metadata stream is not encrypted.
func metadataLeftPlain(encDict pdfDict) bool {
	if b, ok := encDict["/EncryptMetadata"].(bool); ok {
		return !b
	}
	return false
}

// streamExemptFromEncryption reports whether a stream is stored in the clear
// even inside an encrypted document: cross-reference streams are never
// encrypted (ISO 32000-1 §7.5.8.2), and the document metadata stream is left
// unencrypted when /EncryptMetadata is false (§7.6.3.1).
func streamExemptFromEncryption(s *pdfStream, state *encryptState) bool {
	switch dictGetName(s.Dict, "/Type") {
	case "/XRef":
		return true
	case "/Metadata":
		return state.plainMetadata
	}
	return false
}
