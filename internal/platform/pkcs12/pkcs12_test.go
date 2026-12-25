package pkcs12

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncodeBundlesTheKeyAndCertificateUnderAnEmptyPassword(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	certificate := []byte("certificate")

	encoded, err := Encode(rand.Reader, key, certificate)
	require.NoError(t, err)

	var opened bundle
	unmarshal(t, encoded, &opened)
	var safes []byte
	unmarshal(t, opened.Safes.Content.Bytes, &safes)
	assert.Equal(t, 3, opened.Version)
	assert.Equal(t, authenticate(opened.MAC.Salt, safes), opened.MAC.MAC.Digest)

	var contents []contentInfo
	unmarshal(t, safes, &contents)
	require.Len(t, contents, 2)
	var certificates encryptedData
	unmarshal(t, contents[0].Content.Bytes, &certificates)
	var certificateBags []safeBag
	unmarshal(t, decrypt(t, certificates.Content.Algorithm, certificates.Content.Data), &certificateBags)
	require.Len(t, certificateBags, 1)
	var bagged contentInfo
	unmarshal(t, certificateBags[0].Value.Bytes, &bagged)
	var storedCertificate []byte
	unmarshal(t, bagged.Content.Bytes, &storedCertificate)
	assert.Equal(t, certificate, storedCertificate)

	var keyContent []byte
	unmarshal(t, contents[1].Content.Bytes, &keyContent)
	var keyBags []safeBag
	unmarshal(t, keyContent, &keyBags)
	require.Len(t, keyBags, 1)
	var shrouded encryptedKey
	unmarshal(t, keyBags[0].Value.Bytes, &shrouded)
	storedKey, err := x509.ParsePKCS8PrivateKey(decrypt(t, shrouded.Algorithm, shrouded.Data))
	require.NoError(t, err)
	assert.True(t, key.Equal(storedKey))
	assert.Equal(t, certificateBags[0].Attributes, keyBags[0].Attributes)
}

func TestEncodeReportsAnExhaustedRandomSource(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	_, err = Encode(strings.NewReader("short"), key, []byte("certificate"))

	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

func unmarshal(t *testing.T, data []byte, value any) {
	t.Helper()
	rest, err := asn1.Unmarshal(data, value)
	require.NoError(t, err)
	require.Empty(t, rest)
}

func decrypt(t *testing.T, identifier pkix.AlgorithmIdentifier, data []byte) []byte {
	t.Helper()
	var scheme encryptionScheme
	unmarshal(t, identifier.Parameters.FullBytes, &scheme)
	var derivation derivationParameters
	unmarshal(t, scheme.Derivation.Parameters.FullBytes, &derivation)
	var vector []byte
	unmarshal(t, scheme.Encryption.Parameters.FullBytes, &vector)
	key, err := pbkdf2.Key(sha256.New, "", derivation.Salt, derivation.Iterations, keySize)
	require.NoError(t, err)
	block, err := aes.NewCipher(key)
	require.NoError(t, err)
	plain := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, vector).CryptBlocks(plain, data)
	return plain[:len(plain)-int(plain[len(plain)-1])]
}
