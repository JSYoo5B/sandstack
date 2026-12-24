package loadbalancer_test

import (
	"encoding/pem"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
)

// FuzzStoredCertificates stores data as one of the secrets that a listener
// names, both as it is and in PEM. Reading it must neither panic nor take long.
func FuzzStoredCertificates(f *testing.F) {
	for part, text := range []string{
		encryptedKeyCertificate, encryptedPKCS8, encryptedTraditional, pkcs7Bundle, encryptedKeyCertificate,
	} {
		block, _ := pem.Decode([]byte(text))
		f.Add(uint8(part), block.Bytes)
		f.Add(uint8(part), []byte(text))
	}
	var service *app.Service
	var certificates *fakeCertificates
	var balancerID string
	f.Fuzz(func(t *testing.T, part uint8, data []byte) {
		if service == nil {
			service, certificates, _ = newServiceWithCertificates(t)
			certificates.secrets[certificateID] = []byte(encryptedKeyCertificate)
			certificates.secrets[keyID] = []byte(encryptedPKCS8)
			certificates.secrets[passphraseID] = []byte("sandstack")
			certificates.container.Passphrase = passphraseID
			certificates.container.Intermediates = intermediateID
			balancerID = createBalancer(t, service).ID
		}
		parts := []struct{ id, label string }{
			{certificateID, "CERTIFICATE"}, {keyID, "ENCRYPTED PRIVATE KEY"}, {keyID, "EC PRIVATE KEY"},
			{intermediateID, "PKCS7"}, {revocationID, "X509 CRL"},
		}
		changed := parts[int(part)%len(parts)]
		valid := certificates.secrets[changed.id]
		defer func() { certificates.secrets[changed.id] = valid }()
		request := tlsListener(balancerID)
		if changed.id == revocationID {
			request.ClientCAContainerRef = secretsURL + certificateID
			request.ClientCRLContainerRef = secretsURL + revocationID
		}

		for _, payload := range [][]byte{data, encodePEM(changed.label, data)} {
			certificates.secrets[changed.id] = payload
			if changed.id != intermediateID {
				certificates.secrets[intermediateID] = []byte(pkcs7Bundle)
			}
			started := time.Now()
			listener, err := service.CreateListener(member, request)
			assert.Less(t, time.Since(started), 5*time.Second)
			if err == nil {
				require.NoError(t, service.DeleteListener(member, listener.ID))
				continue
			}
			var refusal *app.Error
			require.ErrorAs(t, err, &refusal)
			assert.Equal(t, app.KindInvalid, refusal.Kind)
		}
	})
}
