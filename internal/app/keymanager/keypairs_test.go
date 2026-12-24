package keymanager_test

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/mlkem"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/keymanager"
	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

func newKeyPairService() *app.Service { return app.New(time.Now, rand.Text, rand.Reader) }

// orderKeyPair returns the private key, the public key and any passphrase.
func orderKeyPair(t *testing.T, service *app.Service, spec domain.KeySpec) []domain.Secret {
	t.Helper()
	order := service.CreateOrder(domain.Order{
		ProjectID: project, CreatorID: "creator", Type: domain.OrderAsymmetric, Spec: spec,
	})
	require.Equal(t, domain.StatusActive, order.Status, order.ErrorReason)
	assert.Empty(t, order.SecretID)
	container, err := service.Container(order.ContainerID)
	require.NoError(t, err)
	keys := make([]domain.Secret, len(container.Secrets))
	for i, reference := range container.Secrets {
		keys[i], err = service.Secret(reference.SecretID)
		require.NoError(t, err)
	}
	return keys
}

func pemBytes(t *testing.T, label string, data []byte) []byte {
	t.Helper()
	block, rest := pem.Decode(data)
	require.NotNil(t, block)
	assert.Equal(t, label, block.Type)
	assert.Empty(t, rest)
	return block.Bytes
}

func TestRSAKeyPairIsPEM(t *testing.T) {
	keys := orderKeyPair(t, newKeyPairService(), domain.KeySpec{Algorithm: "RSA", BitLength: 1024})
	require.Len(t, keys, 2)

	private, err := x509.ParsePKCS8PrivateKey(pemBytes(t, "PRIVATE KEY", keys[0].Payload))
	require.NoError(t, err)
	public, err := x509.ParsePKIXPublicKey(pemBytes(t, "PUBLIC KEY", keys[1].Payload))
	require.NoError(t, err)

	assert.Equal(t, 1024, private.(*rsa.PrivateKey).N.BitLen())
	assert.Equal(t, 65537, private.(*rsa.PrivateKey).E)
	assert.True(t, private.(*rsa.PrivateKey).PublicKey.Equal(public))
}

func TestECKeyPairUsesTheCurveOfItsLength(t *testing.T) {
	service := newKeyPairService()

	for _, bits := range []int{256, 384, 521} {
		keys := orderKeyPair(t, service, domain.KeySpec{Algorithm: "ec", BitLength: bits})
		private, err := x509.ParsePKCS8PrivateKey(pemBytes(t, "PRIVATE KEY", keys[0].Payload))
		require.NoError(t, err)
		public, err := x509.ParsePKIXPublicKey(pemBytes(t, "PUBLIC KEY", keys[1].Payload))
		require.NoError(t, err)

		assert.Equal(t, bits, private.(*ecdsa.PrivateKey).Curve.Params().BitSize)
		assert.True(t, private.(*ecdsa.PrivateKey).PublicKey.Equal(public))
	}
}

type privateKeyInfo struct {
	Version    int
	Algorithm  pkix.AlgorithmIdentifier
	PrivateKey []byte
}

type publicKeyInfo struct {
	Algorithm pkix.AlgorithmIdentifier
	PublicKey asn1.BitString
}

func unmarshal(t *testing.T, data []byte, value any) {
	t.Helper()
	rest, err := asn1.Unmarshal(data, value)
	require.NoError(t, err)
	require.Empty(t, rest)
}

func TestMLKEMPrivateKeyIsItsSeed(t *testing.T) {
	keys := orderKeyPair(t, newKeyPairService(), domain.KeySpec{Algorithm: "mlkem", BitLength: 768})
	var private privateKeyInfo
	unmarshal(t, pemBytes(t, "PRIVATE KEY", keys[0].Payload), &private)
	var public publicKeyInfo
	unmarshal(t, pemBytes(t, "PUBLIC KEY", keys[1].Payload), &public)

	require.Len(t, private.PrivateKey, 2+mlkem.SeedSize)
	assert.Equal(t, []byte{0x80, mlkem.SeedSize}, private.PrivateKey[:2])
	key, err := mlkem.NewDecapsulationKey768(private.PrivateKey[2:])
	require.NoError(t, err)
	assert.Equal(t, key.EncapsulationKey().Bytes(), public.PublicKey.Bytes)
	assert.Equal(t, "2.16.840.1.101.3.4.4.2", private.Algorithm.Algorithm.String())
}

func TestDSAKeyPairIsDER(t *testing.T) {
	keys := orderKeyPair(t, newKeyPairService(), domain.KeySpec{Algorithm: "dsa", BitLength: 1024})
	var private privateKeyInfo
	unmarshal(t, keys[0].Payload, &private)
	var public publicKeyInfo
	unmarshal(t, keys[1].Payload, &public)
	var domainParameters struct{ P, Q, G *big.Int }
	unmarshal(t, private.Algorithm.Parameters.FullBytes, &domainParameters)
	var x, y *big.Int
	unmarshal(t, private.PrivateKey, &x)
	unmarshal(t, public.PublicKey.Bytes, &y)

	p, q, g := domainParameters.P, domainParameters.Q, domainParameters.G
	assert.Equal(t, 1024, p.BitLen())
	assert.Equal(t, 160, q.BitLen())
	assert.True(t, p.ProbablyPrime(20))
	assert.True(t, q.ProbablyPrime(20))
	assert.Equal(t, 1, g.Cmp(big.NewInt(1)))
	assert.Zero(t, new(big.Int).Exp(g, q, p).Cmp(big.NewInt(1)))
	assert.Zero(t, new(big.Int).Exp(g, x, p).Cmp(y))
	assert.Equal(t, "1.2.840.10040.4.1", public.Algorithm.Algorithm.String())
}

func TestPassphraseEncryptsThePrivateKey(t *testing.T) {
	keys := orderKeyPair(t, newKeyPairService(), domain.KeySpec{
		Algorithm: "ec", BitLength: 256, Passphrase: domain.Payload("made-up"),
	})
	require.Len(t, keys, 3)
	assert.Equal(t, domain.SecretTypePassphrase, keys[2].Type)
	assert.Equal(t, "made-up", string(keys[2].Payload))

	private, err := x509.ParsePKCS8PrivateKey(
		decryptPKCS8(t, pemBytes(t, "ENCRYPTED PRIVATE KEY", keys[0].Payload), "made-up"))
	require.NoError(t, err)
	public, err := x509.ParsePKIXPublicKey(pemBytes(t, "PUBLIC KEY", keys[1].Payload))
	require.NoError(t, err)
	assert.True(t, private.(*ecdsa.PrivateKey).PublicKey.Equal(public))
}

func decryptPKCS8(t *testing.T, data []byte, passphrase string) []byte {
	t.Helper()
	var info struct {
		Algorithm pkix.AlgorithmIdentifier
		Data      []byte
	}
	unmarshal(t, data, &info)
	var scheme struct{ KeyDerivation, Encryption pkix.AlgorithmIdentifier }
	unmarshal(t, info.Algorithm.Parameters.FullBytes, &scheme)
	var derivation struct {
		Salt       []byte
		Iterations int
		PRF        pkix.AlgorithmIdentifier
	}
	unmarshal(t, scheme.KeyDerivation.Parameters.FullBytes, &derivation)
	var iv []byte
	unmarshal(t, scheme.Encryption.Parameters.FullBytes, &iv)
	for oid, algorithm := range map[string]pkix.AlgorithmIdentifier{
		"1.2.840.113549.1.5.13":   info.Algorithm,
		"1.2.840.113549.1.5.12":   scheme.KeyDerivation,
		"1.2.840.113549.2.9":      derivation.PRF,
		"2.16.840.1.101.3.4.1.42": scheme.Encryption,
	} {
		assert.Equal(t, oid, algorithm.Algorithm.String())
	}
	assert.Equal(t, 2048, derivation.Iterations)

	key, err := pbkdf2.Key(sha256.New, passphrase, derivation.Salt, derivation.Iterations, 32)
	require.NoError(t, err)
	block, err := aes.NewCipher(key)
	require.NoError(t, err)
	plain := make([]byte, len(info.Data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, info.Data)
	return plain[:len(plain)-int(plain[len(plain)-1])]
}
