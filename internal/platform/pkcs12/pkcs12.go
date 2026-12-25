// Package pkcs12 writes the PKCS #12 bundles that `openssl pkcs12 -export` does
// with an empty password.
package pkcs12

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"io"
	"slices"
)

const (
	iterations = 2048
	saltSize   = 16
	keySize    = 32
)

var (
	oidData            = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidEncryptedData   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 6}
	oidShroudedKeyBag  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 2}
	oidCertBag         = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 3}
	oidX509Certificate = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 22, 1}
	oidLocalKeyID      = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 21}
	oidPBES2           = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}
	oidPBKDF2          = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}
	oidHMACWithSHA256  = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 9}
	oidAES256CBC       = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}
	oidSHA256          = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
)

// The types follow https://www.rfc-editor.org/rfc/rfc7292#appendix-D and
// https://www.rfc-editor.org/rfc/rfc8018#appendix-A.
type (
	bundle struct {
		Version int
		Safes   contentInfo
		MAC     macData
	}
	contentInfo struct {
		Type    asn1.ObjectIdentifier
		Content asn1.RawValue
	}
	macData struct {
		MAC        digestInfo
		Salt       []byte
		Iterations int
	}
	digestInfo struct {
		Algorithm pkix.AlgorithmIdentifier
		Digest    []byte
	}
	encryptedData struct {
		Version int
		Content encryptedContent
	}
	encryptedContent struct {
		Type      asn1.ObjectIdentifier
		Algorithm pkix.AlgorithmIdentifier
		Data      []byte `asn1:"tag:0"`
	}
	encryptedKey struct {
		Algorithm pkix.AlgorithmIdentifier
		Data      []byte
	}
	safeBag struct {
		Type       asn1.ObjectIdentifier
		Value      asn1.RawValue
		Attributes []attribute `asn1:"set"`
	}
	attribute struct {
		Type   asn1.ObjectIdentifier
		Values [][]byte `asn1:"set"`
	}
	encryptionScheme struct {
		Derivation, Encryption pkix.AlgorithmIdentifier
	}
	derivationParameters struct {
		Salt       []byte
		Iterations int
		PRF        pkix.AlgorithmIdentifier
	}
)

// Encode bundles a private key with its DER certificate.
func Encode(random io.Reader, key *rsa.PrivateKey, certificate []byte) ([]byte, error) {
	keyID := sha1.Sum(certificate)
	attributes := []attribute{{Type: oidLocalKeyID, Values: [][]byte{keyID[:]}}}

	e := encoder{random: random}
	certificateBag := safeBag{
		Type:       oidCertBag,
		Value:      e.explicit(contentInfo{oidX509Certificate, e.explicit(certificate)}),
		Attributes: attributes,
	}
	certificates := encryptedData{Content: encryptedContent{Type: oidData}}
	certificates.Content.Algorithm, certificates.Content.Data = e.encrypt(e.marshal([]safeBag{certificateBag}))

	privateKey, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	var shrouded encryptedKey
	shrouded.Algorithm, shrouded.Data = e.encrypt(privateKey)
	keyBag := safeBag{Type: oidShroudedKeyBag, Value: e.explicit(shrouded), Attributes: attributes}

	safes := e.marshal([]contentInfo{
		{oidEncryptedData, e.explicit(certificates)},
		{oidData, e.explicit(e.marshal([]safeBag{keyBag}))},
	})
	salt := e.read(saltSize)
	encoded := e.marshal(bundle{
		Version: 3,
		Safes:   contentInfo{oidData, e.explicit(safes)},
		MAC: macData{
			MAC:        digestInfo{Algorithm: algorithm(oidSHA256, asn1.NullRawValue), Digest: authenticate(salt, safes)},
			Salt:       salt,
			Iterations: iterations,
		},
	})
	return encoded, e.err
}

// encoder keeps the first error, after which its results are not used.
type encoder struct {
	random io.Reader
	err    error
}

func (e *encoder) read(size int) []byte {
	data := make([]byte, size)
	if e.err == nil {
		_, e.err = io.ReadFull(e.random, data)
	}
	return data
}

func (e *encoder) marshal(value any) []byte {
	encoded, err := asn1.Marshal(value)
	if e.err == nil {
		e.err = err
	}
	return encoded
}

func (e *encoder) explicit(value any) asn1.RawValue {
	return asn1.RawValue{Class: asn1.ClassContextSpecific, IsCompound: true, Bytes: e.marshal(value)}
}

// encrypt applies PBES2 with PBKDF2 and AES-256-CBC, the OpenSSL default.
func (e *encoder) encrypt(plain []byte) (pkix.AlgorithmIdentifier, []byte) {
	salt, vector := e.read(saltSize), e.read(aes.BlockSize)
	key, err := pbkdf2.Key(sha256.New, "", salt, iterations, keySize)
	if err != nil {
		e.err = err
		return pkix.AlgorithmIdentifier{}, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		e.err = err
		return pkix.AlgorithmIdentifier{}, nil
	}
	padding := aes.BlockSize - len(plain)%aes.BlockSize
	data := append(slices.Clone(plain), slices.Repeat([]byte{byte(padding)}, padding)...)
	cipher.NewCBCEncrypter(block, vector).CryptBlocks(data, data)

	derivation := derivationParameters{salt, iterations, algorithm(oidHMACWithSHA256, asn1.NullRawValue)}
	scheme := encryptionScheme{
		Derivation: algorithm(oidPBKDF2, asn1.RawValue{FullBytes: e.marshal(derivation)}),
		Encryption: algorithm(oidAES256CBC, asn1.RawValue{FullBytes: e.marshal(vector)}),
	}
	return algorithm(oidPBES2, asn1.RawValue{FullBytes: e.marshal(scheme)}), data
}

func algorithm(id asn1.ObjectIdentifier, parameters asn1.RawValue) pkix.AlgorithmIdentifier {
	return pkix.AlgorithmIdentifier{Algorithm: id, Parameters: parameters}
}

// authenticate returns the HMAC of the safes. Its key comes from the PKCS #12
// derivation, which hashes a block of the purpose (3 for a MAC), of the salt and
// of the password. An empty password fills its block with the zero bytes of its
// terminator, and one SHA-256 digest is as long as the key.
//
// https://www.rfc-editor.org/rfc/rfc7292#appendix-B
func authenticate(salt, safes []byte) []byte {
	input := slices.Repeat([]byte{3}, sha256.BlockSize)
	input = append(input, slices.Repeat(salt, sha256.BlockSize/len(salt))...)
	input = append(input, make([]byte, sha256.BlockSize)...)
	key := sha256.Sum256(input)
	for range iterations - 1 {
		key = sha256.Sum256(key[:])
	}
	mac := hmac.New(sha256.New, key[:])
	mac.Write(safes)
	return mac.Sum(nil)
}
