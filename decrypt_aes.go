// SPDX-License-Identifier: MIT

package asposepdf

import (
	"crypto/aes"
	"fmt"
)

// stripPKCS7 removes PKCS#7 padding from data and returns the unpadded
// bytes. data must be a positive multiple of aes.BlockSize. The final
// byte indicates the pad length (1..16); all pad bytes must equal that
// value or an error is returned.
func stripPKCS7(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("PKCS#7: bad length %d", len(data))
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > aes.BlockSize {
		return nil, fmt.Errorf("PKCS#7: invalid pad byte %d", pad)
	}
	for i := len(data) - pad; i < len(data); i++ {
		if data[i] != byte(pad) {
			return nil, fmt.Errorf("PKCS#7: malformed padding at offset %d", i)
		}
	}
	return data[:len(data)-pad], nil
}

// buildDecryptStateV4R4 parses a /V=4 /R=4 /Encrypt dict and validates
// that the crypt filter referenced by /StmF and /StrF uses /CFM /AESV2.
// Per ISO 32000-1 §7.6.3.2 / §7.6.5. Passwords are verified via the
// same Algorithms 2/5/7 as V=2 R=3 (delegated to buildDecryptStateV2R3
// after we swap V to 2 for the recursion — see implementation note).
func buildDecryptStateV4R4(encDict pdfDict, trailer pdfDict, password string) (*encryptState, error) {
	cfRaw, ok := encDict["/CF"].(pdfDict)
	if !ok {
		return nil, fmt.Errorf("V=4 R=4: /CF dict missing")
	}
	stmName, _ := encDict["/StmF"].(pdfName)
	if stmName == "" {
		return nil, fmt.Errorf("V=4 R=4: /StmF missing")
	}
	if strName, _ := encDict["/StrF"].(pdfName); strName != "" && strName != stmName {
		return nil, fmt.Errorf("V=4 R=4: /StmF and /StrF differ — unsupported")
	}
	cfEntry, ok := cfRaw[string(stmName)].(pdfDict)
	if !ok {
		return nil, fmt.Errorf("V=4 R=4: /CF/%s entry missing or wrong type", stmName)
	}
	cfm, _ := cfEntry["/CFM"].(pdfName)
	if cfm == "/V2" {
		return buildDecryptStateV4RC4(encDict, cfEntry, trailer, password)
	}
	if cfm != "/AESV2" {
		return nil, fmt.Errorf("V=4 R=4: unsupported /CFM %q (want /AESV2 or /V2)", cfm)
	}

	// Algorithms 2/5/7 are identical between V=2 R=3 and V=4 R=4.
	// Make a shallow copy of encDict with /V=2 /R=3 so the existing
	// V2R3 implementation can verify the password without rejecting V=4.
	fake := make(pdfDict, len(encDict))
	for k, v := range encDict {
		fake[k] = v
	}
	fake["/V"] = 2
	fake["/R"] = 3
	state, err := buildDecryptStateV2R3(fake, trailer, password, metadataLeftPlain(encDict))
	if err != nil {
		return nil, err
	}
	state.algorithm = EncryptionAlgAES128
	return state, nil
}

// buildDecryptStateV4RC4 is the V=4 R=4 handler with an RC4 crypt filter
// (/CFM /V2, ISO 32000-1 Table 25, pdf-go-r140): passwords and keys follow
// the RC4 revision-3 algorithms and objects are decrypted with Algorithm 1,
// as for V=2. The key length is the crypt filter's /Length — in bytes, as
// Acrobat writes it, or in bits when larger than 16 — else the dictionary's
// /Length in bits, else 128 bits. The document is written back as V=2 R=3,
// the equivalent handler, unless /EncryptMetadata is false: that changes the
// key and only revision 4 can say so, so it is written back as it came
// (buildEncryptDict).
func buildDecryptStateV4RC4(encDict, cfEntry, trailer pdfDict, password string) (*encryptState, error) {
	keyLen := dictGetInt(cfEntry, "/Length")
	if keyLen > 16 {
		keyLen /= 8
	}
	if keyLen <= 0 {
		keyLen = dictGetInt(encDict, "/Length") / 8
	}
	if keyLen < 5 || keyLen > 16 {
		keyLen = 16
	}
	fake := make(pdfDict, len(encDict))
	for k, v := range encDict {
		fake[k] = v
	}
	fake["/V"] = 2
	fake["/R"] = 3
	return buildDecryptStateRC4(fake, trailer, password, 3, keyLen, metadataLeftPlain(encDict))
}
