package loadbalancer_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

const (
	certificateID  = "00000000-0000-4000-8000-000000000001"
	keyID          = "00000000-0000-4000-8000-000000000002"
	passphraseID   = "00000000-0000-4000-8000-000000000003"
	intermediateID = "00000000-0000-4000-8000-000000000004"
	revocationID   = "00000000-0000-4000-8000-000000000005"
	containerID    = "00000000-0000-4000-8000-000000000006"

	secretsURL   = "https://keys.example/v1/secrets/"
	containerRef = "https://keys.example/v1/containers/" + containerID
)

// fakeCertificates lets every caller use the secrets and its one container.
type fakeCertificates struct {
	secrets   map[string][]byte
	container app.CertificateContainer
}

func (f *fakeCertificates) Secret(_ app.Credentials, id string) ([]byte, bool) {
	payload, found := f.secrets[id]
	return payload, found
}

func (f *fakeCertificates) CertificateContainer(_ app.Credentials, id string) (app.CertificateContainer, bool) {
	return f.container, id == containerID
}

func encodePEM(label string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: label, Bytes: der})
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return key
}

func privatePEM(t *testing.T, key crypto.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return encodePEM("PRIVATE KEY", der)
}

func selfSigned(t *testing.T, key crypto.Signer, name string) (*x509.Certificate, []byte) {
	t.Helper()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Unix(0, 0), NotAfter: time.Unix(1<<32, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCRLSign, SubjectKeyId: []byte{1},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	require.NoError(t, err)
	certificate, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return certificate, encodePEM("CERTIFICATE", der)
}

func newServiceWithCertificates(t *testing.T) (*app.Service, *fakeCertificates, *ecdsa.PrivateKey) {
	t.Helper()
	key := newKey(t)
	_, certificate := selfSigned(t, key, "www.example.com")
	certificates := &fakeCertificates{
		secrets:   map[string][]byte{certificateID: certificate, keyID: privatePEM(t, key)},
		container: app.CertificateContainer{Certificate: certificateID, PrivateKey: keyID},
	}
	service, _ := newServiceWith(t, certificates)
	return service, certificates, key
}

func tlsListener(balancerID string) app.ListenerCreate {
	return app.ListenerCreate{
		Settings: named("tls"), LoadBalancerID: balancerID, Protocol: domain.ProtocolTerminatedHTTPS,
		ProtocolPort: 443, DefaultTLSContainerRef: containerRef,
	}
}

const unretrievable = "Could not retrieve certificate: ['" + containerRef + "']"

func TestCertificateContainersMustBeUsable(t *testing.T) {
	for name, test := range map[string]struct {
		change  func(*testing.T, *fakeCertificates, *ecdsa.PrivateKey)
		refusal string
	}{
		"matching key": {change: func(*testing.T, *fakeCertificates, *ecdsa.PrivateKey) {}},
		"SEC 1 key": {change: func(t *testing.T, c *fakeCertificates, key *ecdsa.PrivateKey) {
			der, err := x509.MarshalECPrivateKey(key)
			require.NoError(t, err)
			c.secrets[keyID] = encodePEM("EC PRIVATE KEY", der)
		}},
		"PEM intermediates": {change: func(_ *testing.T, c *fakeCertificates, _ *ecdsa.PrivateKey) {
			c.secrets[intermediateID] = append(c.secrets[certificateID], c.secrets[certificateID]...)
			c.container.Intermediates = intermediateID
		}},
		"PKCS7 intermediates": {change: func(_ *testing.T, c *fakeCertificates, _ *ecdsa.PrivateKey) {
			c.secrets[intermediateID], c.container.Intermediates = []byte(pkcs7Bundle), intermediateID
		}},
		"another key": {refusal: unretrievable,
			change: func(t *testing.T, c *fakeCertificates, _ *ecdsa.PrivateKey) {
				c.secrets[keyID] = privatePEM(t, newKey(t))
			}},
		"unused passphrase": {refusal: unretrievable,
			change: func(_ *testing.T, c *fakeCertificates, _ *ecdsa.PrivateKey) {
				c.secrets[passphraseID], c.container.Passphrase = []byte("secret"), passphraseID
			}},
		"no key": {refusal: unretrievable,
			change: func(_ *testing.T, c *fakeCertificates, _ *ecdsa.PrivateKey) { c.container.PrivateKey = "" }},
		"deleted certificate": {refusal: unretrievable,
			change: func(_ *testing.T, c *fakeCertificates, _ *ecdsa.PrivateKey) { delete(c.secrets, certificateID) }},
		"broken intermediates": {refusal: unretrievable,
			change: func(_ *testing.T, c *fakeCertificates, _ *ecdsa.PrivateKey) {
				c.secrets[intermediateID], c.container.Intermediates = []byte("text"), intermediateID
			}},
		"Ed25519": {refusal: unretrievable,
			change: func(t *testing.T, c *fakeCertificates, _ *ecdsa.PrivateKey) {
				_, key, err := ed25519.GenerateKey(rand.Reader)
				require.NoError(t, err)
				_, c.secrets[certificateID] = selfSigned(t, key, "www.example.com")
				c.secrets[keyID] = privatePEM(t, key)
			}},
		"no host name": {
			refusal: "No CN or DNSName(s) found in certificate. The certificate is invalid.",
			change: func(t *testing.T, c *fakeCertificates, key *ecdsa.PrivateKey) {
				_, c.secrets[certificateID] = selfSigned(t, key, "")
			}},
	} {
		t.Run(name, func(t *testing.T) {
			service, certificates, key := newServiceWithCertificates(t)
			balancer := createBalancer(t, service)
			test.change(t, certificates, key)

			_, err := service.CreateListener(member, tlsListener(balancer.ID))

			if test.refusal == "" {
				assert.NoError(t, err)
				return
			}
			assertRefused(t, err, app.KindInvalid, test.refusal)
			listeners, err := service.ListListeners(member, "")
			require.NoError(t, err)
			assert.Empty(t, listeners)
		})
	}
}

// These keys were written by OpenSSL with the passphrase "sandstack".
func TestEncryptedPrivateKeysNeedTheirPassphrase(t *testing.T) {
	for name, key := range map[string]string{"PKCS8": encryptedPKCS8, "traditional": encryptedTraditional} {
		t.Run(name, func(t *testing.T) {
			service, certificates, _ := newServiceWithCertificates(t)
			balancer := createBalancer(t, service)
			certificates.secrets[certificateID] = []byte(encryptedKeyCertificate)
			certificates.secrets[keyID] = []byte(key)

			_, missing := service.CreateListener(member, tlsListener(balancer.ID))
			certificates.container.Passphrase = passphraseID
			certificates.secrets[passphraseID] = []byte("wrong")
			_, wrong := service.CreateListener(member, tlsListener(balancer.ID))
			certificates.secrets[passphraseID] = []byte("sandstack")
			_, err := service.CreateListener(member, tlsListener(balancer.ID))

			assertRefused(t, missing, app.KindInvalid, unretrievable)
			assertRefused(t, wrong, app.KindInvalid, unretrievable)
			assert.NoError(t, err)
		})
	}
}

func TestReferencesNameEveryUnusableCertificate(t *testing.T) {
	service, _, _ := newServiceWithCertificates(t)
	request := tlsListener(createBalancer(t, service).ID)
	request.SNIContainerRefs = []string{"nothing", containerRef, secretsURL + revocationID}
	request.DefaultTLSContainerRef = secretsURL + keyID + "/"

	_, err := service.CreateListener(member, request)

	assertRefused(t, err, app.KindInvalid,
		"Could not retrieve certificate: ['nothing', '"+secretsURL+revocationID+"']")
}

func TestClientCAsAndRevocationLists(t *testing.T) {
	service, certificates, key := newServiceWithCertificates(t)
	balancer := createBalancer(t, service)
	revocations := func(signer *ecdsa.PrivateKey) []byte {
		issuer, _ := selfSigned(t, signer, "www.example.com")
		der, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
			Number: big.NewInt(1), ThisUpdate: time.Unix(0, 0), NextUpdate: time.Unix(1<<32, 0),
		}, issuer, signer)
		require.NoError(t, err)
		return encodePEM("X509 CRL", der)
	}
	request := tlsListener(balancer.ID)
	request.ClientCAContainerRef = secretsURL + certificateID
	request.ClientCRLContainerRef = secretsURL + revocationID

	_, missing := service.CreateListener(member, request)
	certificates.secrets[revocationID] = revocations(newKey(t))
	_, foreign := service.CreateListener(member, request)
	certificates.secrets[revocationID] = revocations(key)
	listener, err := service.CreateListener(member, request)
	require.NoError(t, err)
	certificates.secrets[certificateID] = []byte("text")
	name := "renamed"
	_, broken := service.UpdateListener(member, listener.ID, app.ListenerUpdate{
		SettingsUpdate: app.SettingsUpdate{Name: &name},
	})
	_, container := service.CreatePool(member, app.PoolCreate{
		Settings: named("pool"), LoadBalancerID: balancer.ID, Protocol: domain.ProtocolHTTP,
		Algorithm: domain.AlgorithmRoundRobin, CAContainerRef: containerRef,
	})

	assertRefused(t, missing, app.KindInvalid,
		"Could not retrieve certificate: ['"+secretsURL+revocationID+"']")
	assertRefused(t, foreign, app.KindInvalid, "Validation failure: The CRL specified is not valid for "+
		"client certificate authority reference supplied.")
	assertRefused(t, broken, app.KindInvalid, "Validation failure: The client authentication CA certificate "+
		"is invalid. It must be a valid x509 PEM format certificate. "+
		"Error: the data holds no readable certificate")
	assertRefused(t, container, app.KindInvalid, unretrievable)
}
