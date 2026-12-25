package server_test

import (
	"crypto/sha1"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/crypto.py#L126-L168
func TestX509KeyPairIsGeneratedWithoutPublicKeyWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token := provider.TokenID
	userID := tokenUserID(t, provider)
	type keyPair struct {
		Name        string `json:"name"`
		Type        string `json:"type"`
		UserID      string `json:"user_id"`
		Fingerprint string `json:"fingerprint"`
		Certificate string `json:"public_key"`
		PrivateKey  string `json:"private_key"`
	}

	status, _, body := computeVersionCall(t, instance, token, "2.2", http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"windows","type":"x509"}}`)

	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		KeyPair keyPair `json:"keypair"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	pair := created.KeyPair
	assert.Equal(t, "windows", pair.Name)
	assert.Equal(t, "x509", pair.Type)
	assert.Equal(t, userID, pair.UserID)

	block, rest := pem.Decode([]byte(pair.Certificate))
	require.NotNil(t, block)
	assert.Empty(t, rest)
	certificate, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	assert.Equal(t, "CN="+userID, certificate.Subject.String())
	assert.Equal(t, "CN="+userID, certificate.Issuer.String())
	assert.Equal(t, 3650*24*time.Hour, certificate.NotAfter.Sub(certificate.NotBefore))
	assert.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, certificate.ExtKeyUsage)
	assert.NoError(t, certificate.CheckSignature(
		certificate.SignatureAlgorithm, certificate.RawTBSCertificate, certificate.Signature,
	))
	digest := sha1.Sum(block.Bytes)
	assert.Equal(t, hex.EncodeToString(digest[:]), strings.ReplaceAll(pair.Fingerprint, ":", ""))

	var alternativeNames []byte
	for _, extension := range certificate.Extensions {
		if extension.Id.Equal(asn1.ObjectIdentifier{2, 5, 29, 17}) {
			alternativeNames = extension.Value
		}
	}
	assert.Contains(t, string(alternativeNames), userID+"@localhost")

	bundle, err := base64.StdEncoding.DecodeString(pair.PrivateKey)
	require.NoError(t, err)
	var pfx struct {
		Version    int
		Safes, MAC asn1.RawValue
	}
	rest, err = asn1.Unmarshal(bundle, &pfx)
	require.NoError(t, err)
	assert.Empty(t, rest)
	assert.Equal(t, 3, pfx.Version)

	status, _, body = computeVersionCall(t, instance, token, "2.2", http.MethodGet, "/os-keypairs/windows", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotContains(t, string(body), "private_key")
	assert.Contains(t, string(body), pair.Fingerprint)
	status, headers, body := computeVersionCall(t, instance, token, "2.92", http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"import-only","type":"x509"}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
}
