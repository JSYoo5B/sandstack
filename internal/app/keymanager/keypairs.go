package keymanager

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
)

var errUnsupportedKeyPair = errors.New("unsupported key pair")

// encodedKeyPair holds a PKCS #8 private key and an X.509 public key in DER.
type encodedKeyPair struct{ private, public []byte }

// generateKeyPair encodes the keys as Barbican's simple_crypto plugin does: in
// PEM, or in DER for DSA. A passphrase encrypts the private key.
//
// Go may ignore the random source for some algorithms, so the keys do not
// repeat for a repeated source.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/crypto/simple_crypto.py#L38-L85
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/crypto/simple_crypto.py#L201-L298
func generateKeyPair(random io.Reader, algorithm string, bits int, passphrase []byte) (encodedKeyPair, error) {
	pair, err := newKeyPair(random, algorithm, bits)
	if err != nil {
		return encodedKeyPair{}, err
	}
	privateLabel := "PRIVATE KEY"
	if len(passphrase) > 0 {
		pair.private, err = encryptPKCS8(random, pair.private, passphrase)
		if err != nil {
			return encodedKeyPair{}, err
		}
		privateLabel = "ENCRYPTED PRIVATE KEY"
	}
	if algorithm != "dsa" {
		pair.private = pem.EncodeToMemory(&pem.Block{Type: privateLabel, Bytes: pair.private})
		pair.public = pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pair.public})
	}
	return pair, nil
}

func newKeyPair(random io.Reader, algorithm string, bits int) (encodedKeyPair, error) {
	switch algorithm {
	case "rsa":
		if bits != 1024 && bits != 2048 && bits != 4096 {
			return encodedKeyPair{}, errUnsupportedKeyPair
		}
		key, err := rsa.GenerateKey(random, bits)
		if err != nil {
			return encodedKeyPair{}, err
		}
		return encodeKeyPair(key, &key.PublicKey)
	case "ec":
		curve := map[int]elliptic.Curve{256: elliptic.P256(), 384: elliptic.P384(), 521: elliptic.P521()}[bits]
		if curve == nil {
			return encodedKeyPair{}, errUnsupportedKeyPair
		}
		key, err := ecdsa.GenerateKey(curve, random)
		if err != nil {
			return encodedKeyPair{}, err
		}
		return encodeKeyPair(key, &key.PublicKey)
	case "dsa":
		return newDSAKeyPair(random, bits)
	case "mlkem":
		return newMLKEMKeyPair(random, bits)
	}
	// The Go version that go.mod names has no ML-DSA.
	return encodedKeyPair{}, errUnsupportedKeyPair
}

func encodeKeyPair(private, public any) (encodedKeyPair, error) {
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return encodedKeyPair{}, err
	}
	publicDER, err := x509.MarshalPKIXPublicKey(public)
	return encodedKeyPair{private: privateDER, public: publicDER}, err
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

func encodeRawKeyPair(algorithm pkix.AlgorithmIdentifier, private, public []byte) (encodedKeyPair, error) {
	privateDER, err := asn1.Marshal(privateKeyInfo{Algorithm: algorithm, PrivateKey: private})
	if err != nil {
		return encodedKeyPair{}, err
	}
	publicDER, err := asn1.Marshal(publicKeyInfo{
		Algorithm: algorithm, PublicKey: asn1.BitString{Bytes: public, BitLength: 8 * len(public)},
	})
	return encodedKeyPair{private: privateDER, public: publicDER}, err
}

// newMLKEMKeyPair stores the private key as its seed.
// https://github.com/pyca/cryptography/blob/8e03e30e3aae01632a697e903e3593c924f0139d/src/rust/cryptography-key-parsing/src/pkcs8.rs
func newMLKEMKeyPair(random io.Reader, bits int) (encodedKeyPair, error) {
	if bits != 768 && bits != 1024 {
		return encodedKeyPair{}, errUnsupportedKeyPair
	}
	seed := make([]byte, mlkem.SeedSize)
	if _, err := io.ReadFull(random, seed); err != nil {
		return encodedKeyPair{}, err
	}
	var oid asn1.ObjectIdentifier
	var public []byte
	if bits == 768 {
		key, err := mlkem.NewDecapsulationKey768(seed)
		if err != nil {
			return encodedKeyPair{}, err
		}
		oid, public = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 4, 2}, key.EncapsulationKey().Bytes()
	} else {
		key, err := mlkem.NewDecapsulationKey1024(seed)
		if err != nil {
			return encodedKeyPair{}, err
		}
		oid, public = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 4, 3}, key.EncapsulationKey().Bytes()
	}
	private, err := asn1.Marshal(asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, Bytes: seed})
	if err != nil {
		return encodedKeyPair{}, err
	}
	return encodeRawKeyPair(pkix.AlgorithmIdentifier{Algorithm: oid}, private, public)
}

type dsaParameters struct{ P, Q, G *big.Int }

// newDSAKeyPair generates new domain parameters for each key. crypto/dsa is
// deprecated and does not offer 4096 bits.
func newDSAKeyPair(random io.Reader, bits int) (encodedKeyPair, error) {
	orderBits, ok := map[int]int{1024: 160, 2048: 256, 4096: 256}[bits]
	if !ok {
		return encodedKeyPair{}, errUnsupportedKeyPair
	}
	parameters, err := newDSAParameters(random, bits, orderBits)
	if err != nil {
		return encodedKeyPair{}, err
	}
	one := big.NewInt(1)
	x, err := rand.Int(random, new(big.Int).Sub(parameters.Q, one))
	if err != nil {
		return encodedKeyPair{}, err
	}
	x.Add(x, one)
	encodedParameters, err := asn1.Marshal(parameters)
	if err != nil {
		return encodedKeyPair{}, err
	}
	private, err := asn1.Marshal(x)
	if err != nil {
		return encodedKeyPair{}, err
	}
	public, err := asn1.Marshal(new(big.Int).Exp(parameters.G, x, parameters.P))
	if err != nil {
		return encodedKeyPair{}, err
	}
	return encodeRawKeyPair(pkix.AlgorithmIdentifier{
		Algorithm:  asn1.ObjectIdentifier{1, 2, 840, 10040, 4, 1},
		Parameters: asn1.RawValue{FullBytes: encodedParameters},
	}, private, public)
}

// newDSAParameters finds primes p and q such that q divides p-1, and a
// generator of the subgroup of order q.
func newDSAParameters(random io.Reader, bits, orderBits int) (dsaParameters, error) {
	q, err := rand.Prime(random, orderBits)
	if err != nil {
		return dsaParameters{}, err
	}
	one := big.NewInt(1)
	step := new(big.Int).Lsh(q, 1)
	candidate := make([]byte, bits/8)
	p := new(big.Int)
	for {
		if _, err := io.ReadFull(random, candidate); err != nil {
			return dsaParameters{}, err
		}
		candidate[0] |= 0x80
		p.SetBytes(candidate)
		p.Sub(p, new(big.Int).Mod(p, step)).Add(p, one)
		if p.BitLen() == bits && p.ProbablyPrime(20) {
			break
		}
	}
	cofactor := new(big.Int).Div(new(big.Int).Sub(p, one), q)
	g := new(big.Int)
	for base := int64(2); g.Cmp(one) <= 0; base++ {
		g.Exp(big.NewInt(base), cofactor, p)
	}
	return dsaParameters{P: p, Q: q, G: g}, nil
}
