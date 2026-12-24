package loadbalancer

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/pbkdf2"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"hash"
	"strings"
)

// The errors here never repeat any of the data.
var (
	errNoCertificate    = errors.New("the data holds no readable certificate")
	errNoRevocationList = errors.New("the data holds no readable revocation list")
	errUnreadableKey    = errors.New("the private key cannot be read")
	// errUnknownKeyFormat marks a key that Octavia may read and Go cannot.
	errUnknownKeyFormat = errors.New("the private key has an unknown format")
)

// findPEM returns the first block whose type ends with the label.
func findPEM(data []byte, label string) *pem.Block {
	for {
		block, rest := pem.Decode(data)
		if block == nil || strings.HasSuffix(block.Type, label) {
			return block
		}
		data = rest
	}
}

func parseCertificate(data []byte) (*x509.Certificate, error) {
	block := findPEM(data, "CERTIFICATE")
	if block == nil {
		return nil, errNoCertificate
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, errNoCertificate
	}
	return certificate, nil
}

// signedRevocationList reports whether the authority signed a revocation list.
func signedRevocationList(authority *x509.Certificate, data []byte) (bool, error) {
	block := findPEM(data, "X509 CRL")
	if block == nil {
		return false, errNoRevocationList
	}
	if list, err := x509.ParseRevocationList(block.Bytes); err == nil {
		return authority.CheckSignature(list.SignatureAlgorithm, list.RawTBSRevocationList, list.Signature) == nil, nil
	}
	// OpenSSL writes version 1 by default, which only these older functions read.
	list, err := x509.ParseDERCRL(block.Bytes) //nolint:staticcheck // no replacement reads version 1
	if err != nil || list.TBSCertList.Version != 0 {
		return false, errNoRevocationList
	}
	return authority.CheckCRLSignature(list) == nil, nil //nolint:staticcheck // no replacement reads version 1
}

const (
	certificateBegin = "-----BEGIN CERTIFICATE-----"
	certificateEnd   = "-----END CERTIFICATE-----"
)

// readableIntermediates checks concatenated PEM certificates or a PKCS7 bundle.
// Like Octavia it skips a certificate whose markers do not fill their lines.
func readableIntermediates(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	if !bytes.Contains(data, []byte(certificateBegin)) {
		return readablePKCS7(data)
	}
	var block []string
	for line := range strings.SplitSeq(strings.ReplaceAll(string(data), "\r", ""), "\n") {
		if len(block) == 0 && line != certificateBegin {
			continue
		}
		block = append(block, line)
		if line == certificateEnd {
			if _, err := parseCertificate([]byte(strings.Join(block, "\n"))); err != nil {
				return false
			}
			block = nil
		}
	}
	return true
}

func readablePKCS7(data []byte) bool {
	if block := findPEM(data, "PKCS7"); block != nil {
		data = block.Bytes
	}
	var bundle struct {
		Type    asn1.ObjectIdentifier
		Content struct {
			Version      int
			Digests      asn1.RawValue
			Content      asn1.RawValue
			Certificates asn1.RawValue `asn1:"optional,tag:0"`
			Lists        asn1.RawValue `asn1:"optional,tag:1"`
			Signers      asn1.RawValue
		} `asn1:"explicit,tag:0"`
	}
	signedData := asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	if _, err := asn1.Unmarshal(data, &bundle); err != nil || !bundle.Type.Equal(signedData) {
		return false
	}
	_, err := x509.ParseCertificates(bundle.Content.Certificates.Bytes)
	return err == nil
}

// keyMatches reports whether a key belongs to a certificate. Octavia compares
// numbers that Ed25519 and Ed448 keys do not have, so it refuses those. Deriving
// a key from the passphrase takes from the rounds that are left.
func keyMatches(certificate *x509.Certificate, data, passphrase []byte, rounds *int) bool {
	key, err := parsePrivateKey(data, passphrase, rounds)
	if errors.Is(err, errUnknownKeyFormat) {
		return true
	}
	if err != nil {
		return false
	}
	switch private := key.(type) {
	case *rsa.PrivateKey:
		return private.PublicKey.Equal(certificate.PublicKey)
	case *ecdsa.PrivateKey:
		return private.PublicKey.Equal(certificate.PublicKey)
	default:
		return false
	}
}

// parsePrivateKey reads a PEM key. A passphrase for a key that is not encrypted
// is an error, as it is in Python's cryptography package.
func parsePrivateKey(data, passphrase []byte, rounds *int) (crypto.PrivateKey, error) {
	block := findPEM(data, "PRIVATE KEY")
	if block == nil {
		return nil, errUnreadableKey
	}
	der := block.Bytes
	encrypted := block.Type == "ENCRYPTED PRIVATE KEY" || block.Headers["DEK-Info"] != ""
	if block.Type == "OPENSSH PRIVATE KEY" || block.Type == "DSA PRIVATE KEY" {
		return nil, errUnknownKeyFormat
	}
	if encrypted != (len(passphrase) > 0) {
		return nil, errUnreadableKey
	}
	if encrypted {
		var err error
		if block.Type == "ENCRYPTED PRIVATE KEY" {
			der, err = decryptPKCS8(der, passphrase, rounds)
		} else {
			// Only this function reads the older encryption that OpenSSL still writes.
			der, err = x509.DecryptPEMBlock(block, passphrase) //nolint:staticcheck // no replacement exists
		}
		if err != nil {
			return nil, err
		}
	}
	if key, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return key, nil
	}
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return key, nil
	}
	if key, err := x509.ParseECPrivateKey(der); err == nil {
		return key, nil
	}
	return nil, errUnreadableKey
}

var (
	oidPBES2  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}
	oidPBKDF2 = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}

	derivationHashes = map[string]func() hash.Hash{
		"":                    sha1.New,
		"1.2.840.113549.2.7":  sha1.New,
		"1.2.840.113549.2.9":  sha256.New,
		"1.2.840.113549.2.10": sha512.New384,
		"1.2.840.113549.2.11": sha512.New,
	}
	cipherKeySizes = map[string]int{
		"2.16.840.1.101.3.4.1.2": 16, "2.16.840.1.101.3.4.1.22": 24, "2.16.840.1.101.3.4.1.42": 32,
	}
)

// decryptPKCS8 reads PBES2 with PBKDF2 and AES-CBC, which OpenSSL and Barbican
// write by default.
func decryptPKCS8(der, passphrase []byte, rounds *int) ([]byte, error) {
	var info struct {
		Scheme struct {
			Algorithm  asn1.ObjectIdentifier
			Parameters asn1.RawValue `asn1:"optional"`
		}
		Data []byte
	}
	if _, err := asn1.Unmarshal(der, &info); err != nil {
		return nil, errUnreadableKey
	}
	if !info.Scheme.Algorithm.Equal(oidPBES2) {
		return nil, errUnknownKeyFormat
	}
	var scheme struct{ Derivation, Encryption pkix.AlgorithmIdentifier }
	if _, err := asn1.Unmarshal(info.Scheme.Parameters.FullBytes, &scheme); err != nil {
		return nil, errUnreadableKey
	}
	size, known := cipherKeySizes[scheme.Encryption.Algorithm.String()]
	if !known || !scheme.Derivation.Algorithm.Equal(oidPBKDF2) {
		return nil, errUnknownKeyFormat
	}
	var derivation struct {
		Salt      []byte
		Rounds    int
		KeyLength int                      `asn1:"optional"`
		PRF       pkix.AlgorithmIdentifier `asn1:"optional"`
	}
	var vector []byte
	if _, err := asn1.Unmarshal(scheme.Derivation.Parameters.FullBytes, &derivation); err != nil {
		return nil, errUnreadableKey
	}
	if _, err := asn1.Unmarshal(scheme.Encryption.Parameters.FullBytes, &vector); err != nil {
		return nil, errUnreadableKey
	}
	digest, known := derivationHashes[derivation.PRF.Algorithm.String()]
	if !known || derivation.Rounds > *rounds {
		return nil, errUnknownKeyFormat
	}
	if derivation.Rounds < 1 || len(vector) != aes.BlockSize ||
		len(info.Data) == 0 || len(info.Data)%aes.BlockSize != 0 {
		return nil, errUnreadableKey
	}
	*rounds -= derivation.Rounds
	key, err := pbkdf2.Key(digest, string(passphrase), derivation.Salt, derivation.Rounds, size)
	if err != nil {
		return nil, errUnreadableKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errUnreadableKey
	}
	plain := make([]byte, len(info.Data))
	cipher.NewCBCDecrypter(block, vector).CryptBlocks(plain, info.Data)
	padding := int(plain[len(plain)-1])
	if padding < 1 || padding > aes.BlockSize {
		return nil, errUnreadableKey
	}
	return plain[:len(plain)-padding], nil
}
