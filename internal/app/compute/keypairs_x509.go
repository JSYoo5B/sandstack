package compute

import (
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"io"
	"math/big"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/pkcs12"
	"github.com/JSYoo5B/sandstack/internal/platform/sshkey"
)

const certificateLifetime = 3650 * 24 * time.Hour

var (
	oidSubjectAltName    = asn1.ObjectIdentifier{2, 5, 29, 17}
	oidUserPrincipalName = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 311, 20, 2, 3}
)

// GenerateX509 creates a client certificate for passwordless WinRM and returns
// its private key as a base64 PKCS #12 bundle with an empty password.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/crypto.py#L126-L168
func (k *KeyPairs) GenerateX509(userID, name string, quota int) (domain.KeyPair, string, error) {
	create := func() (privateKey, certificate, fingerprint string, err error) {
		bundle, certificate, err := winRMCertificate(k.random, userID, k.now())
		if err != nil {
			return "", "", "", err
		}
		fingerprint, err = x509Fingerprint(certificate)
		return base64.StdEncoding.EncodeToString(bundle), certificate, fingerprint, err
	}
	return k.generate(userID, name, domain.KeyPairTypeX509, quota, create)
}

func winRMCertificate(random io.Reader, userID string, now time.Time) (bundle []byte, certificate string, err error) {
	key, err := sshkey.GenerateRSA(random)
	if err != nil {
		return nil, "", err
	}
	serial, err := rand.Int(random, new(big.Int).Lsh(big.NewInt(1), 159))
	if err != nil {
		return nil, "", err
	}
	principal, err := principalNameExtension(userID + "@localhost")
	if err != nil {
		return nil, "", err
	}
	template := &x509.Certificate{
		SerialNumber:    serial,
		Subject:         pkix.Name{CommonName: userID},
		NotBefore:       now,
		NotAfter:        now.Add(certificateLifetime),
		ExtKeyUsage:     []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		ExtraExtensions: []pkix.Extension{principal},
	}
	der, err := x509.CreateCertificate(random, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, "", err
	}
	bundle, err = pkcs12.Encode(random, key, der)
	if err != nil {
		return nil, "", err
	}
	return bundle, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), nil
}

// principalNameExtension holds the Windows user principal name as an otherName,
// which crypto/x509 does not write.
func principalNameExtension(name string) (pkix.Extension, error) {
	otherName, err := asn1.MarshalWithParams(struct {
		Type  asn1.ObjectIdentifier
		Value string `asn1:"explicit,tag:0,utf8"`
	}{oidUserPrincipalName, name}, "tag:0")
	if err != nil {
		return pkix.Extension{}, err
	}
	names, err := asn1.Marshal([]asn1.RawValue{{FullBytes: otherName}})
	return pkix.Extension{Id: oidSubjectAltName, Value: names}, err
}
