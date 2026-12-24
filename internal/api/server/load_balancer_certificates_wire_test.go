package server_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

func startLoadBalancerServerWithKeys(t *testing.T) *httptest.Server {
	t.Helper()
	config := testConfig("")
	config.LoadBalancer, config.KeyManager = true, true
	handler, err := server.New(config)
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	return instance
}

// keyPair returns a certificate and its private key in PEM.
func keyPair(t *testing.T) (certificate, key string) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "www.example.com"},
		NotBefore: time.Unix(0, 0), NotAfter: time.Unix(1<<32, 0),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, private.Public(), private)
	require.NoError(t, err)
	encoded, err := x509.MarshalPKCS8PrivateKey(private)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}))
}

func (c loadBalancerCaller) secret(t *testing.T, payload string) string {
	t.Helper()
	encoded, err := json.Marshal(map[string]string{"payload": payload, "payload_content_type": "text/plain"})
	require.NoError(t, err)
	status, answer := c.send(t, http.MethodPost, "/key-manager/v1/secrets", string(encoded))
	require.Equal(t, http.StatusCreated, status, "%v", answer)
	return answer["secret_ref"].(string)
}

func (c loadBalancerCaller) certificateContainer(t *testing.T, certificate, key string) string {
	t.Helper()
	status, answer := c.send(t, http.MethodPost, "/key-manager/v1/containers", fmt.Sprintf(
		`{"type":"certificate","secret_refs":[{"name":"certificate","secret_ref":%q},`+
			`{"name":"private_key","secret_ref":%q}]}`, c.secret(t, certificate), c.secret(t, key)))
	require.Equal(t, http.StatusCreated, status, "%v", answer)
	return answer["container_ref"].(string)
}

func TestLoadBalancerReadsCertificatesFromTheKeyManager(t *testing.T) {
	instance := startLoadBalancerServerWithKeys(t)
	caller := newLoadBalancerCaller(t, instance)
	admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
	balancerID := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	certificate, key := keyPair(t)
	_, otherKey := keyPair(t)
	port := 0
	create := func(reference string) (int, any) {
		port++
		status, answer := caller.send(t, http.MethodPost, loadBalancerPath+"/listeners", fmt.Sprintf(
			`{"listener":{"loadbalancer_id":%q,"protocol":"TERMINATED_HTTPS","protocol_port":%d,`+
				`"default_tls_container_ref":%q}}`, balancerID, port, reference))
		return status, answer["faultstring"]
	}

	for name, reference := range map[string]string{
		"container": caller.certificateContainer(t, certificate, key), "secret": caller.secret(t, "bundle"),
	} {
		status, fault := create(reference)
		assert.Equal(t, http.StatusCreated, status, "%s: %v", name, fault)
	}
	for name, reference := range map[string]string{
		"mismatch":        caller.certificateContainer(t, certificate, otherKey),
		"unknown":         instance.URL + "/key-manager/v1/secrets/00000000-0000-4000-8000-000000000001",
		"another project": admin.certificateContainer(t, certificate, key),
	} {
		status, fault := create(reference)
		assert.Equal(t, http.StatusBadRequest, status, name)
		assert.Equal(t, "Could not retrieve certificate: ['"+reference+"']", fault, name)
	}
}
