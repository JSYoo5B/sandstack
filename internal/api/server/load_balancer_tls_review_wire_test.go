package server_test

import (
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// "openssl ca -gencrl" wrote this list. Its default configuration leaves out
// the extensions that would make it version 2.
const (
	revocationAuthority = `-----BEGIN CERTIFICATE-----
MIIBUDCB9qADAgECAhQ+uc38kHVIYrIH4UvFaioDkYrzdDAKBggqhkjOPQQDAjAN
MQswCQYDVQQDDAJjYTAgFw0yNjEyMjQyMjI3NTJaGA8yMTI2MTEzMDIyMjc1Mlow
DTELMAkGA1UEAwwCY2EwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAQcKGnuu/MN
wkTtwIESUecPdX0Cmiual7GrEY19HtKtMkOEOuJbd6SgXKMayYhp1LimQOvzoqhQ
csH9RIqk+0FNozIwMDAdBgNVHQ4EFgQUM63ldbBJB99AGmAwwjAL6ytvS24wDwYD
VR0TAQH/BAUwAwEB/zAKBggqhkjOPQQDAgNJADBGAiEA6rod2o+iPUJNyZyNFumN
16OD4joBeUruQ9uvB7RuVpkCIQC+skY63Sf+8VWrhOZQd+eLSTkrGaV+5WH2wjc4
ctOB0A==
-----END CERTIFICATE-----
`
	revocationListV1 = `-----BEGIN X509 CRL-----
MIGTMDswCgYIKoZIzj0EAwIwDTELMAkGA1UEAwwCY2EXDTI2MTIyNDIyMjc1MloY
DzIxMjYxMTMwMjIyNzUyWjAKBggqhkjOPQQDAgNIADBFAiBu/VteQk+IeKQZn8B0
6Pc4nJ6kErUcLpNMmpQpF0UyNQIhAKuEXueC1vCZh84vcUxHQL6GKupJQdhteewB
PHAE1eWG
-----END X509 CRL-----
`
)

// Octavia reads lists with Python's cryptography package, which takes version 1.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/base.py#L302-L320
func TestLoadBalancerAcceptsVersion1RevocationLists(t *testing.T) {
	instance := startLoadBalancerServerWithKeys(t)
	caller := newLoadBalancerCaller(t, instance)
	balancerID := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	otherAuthority, _ := keyPair(t)
	list := caller.secret(t, revocationListV1)
	create := func(authority string) (int, any) {
		status, answer := caller.send(t, http.MethodPost, loadBalancerPath+"/pools", fmt.Sprintf(
			`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN",`+
				`"ca_tls_container_ref":%q,"crl_container_ref":%q}}`,
			balancerID, caller.secret(t, authority), list))
		return status, answer["faultstring"]
	}

	status, fault := create(revocationAuthority)
	otherStatus, otherFault := create(otherAuthority)

	assert.Equal(t, http.StatusCreated, status, "%v", fault)
	assert.Equal(t, http.StatusBadRequest, otherStatus)
	assert.Equal(t, "Validation failure: The CRL specified is not valid for client certificate "+
		"authority reference supplied.", otherFault)
}

// unreadableKey is a private key that claims to need many rounds of PBKDF2 with
// SHA-256 and decrypts to nothing readable.
func unreadableKey(t *testing.T, rounds int) string {
	t.Helper()
	marshal := func(value any) []byte {
		der, err := asn1.Marshal(value)
		require.NoError(t, err)
		return der
	}
	algorithm := func(id asn1.ObjectIdentifier, parameters any) pkix.AlgorithmIdentifier {
		return pkix.AlgorithmIdentifier{
			Algorithm: id, Parameters: asn1.RawValue{FullBytes: marshal(parameters)},
		}
	}
	derivation := struct {
		Salt   []byte
		Rounds int
		PRF    pkix.AlgorithmIdentifier
	}{make([]byte, 16), rounds, algorithm(asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 9}, asn1.NullRawValue)}
	scheme := struct{ Derivation, Encryption pkix.AlgorithmIdentifier }{
		algorithm(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}, derivation),
		algorithm(asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}, make([]byte, 16)),
	}
	der := marshal(struct {
		Scheme pkix.AlgorithmIdentifier
		Data   []byte
	}{algorithm(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}, scheme), make([]byte, 64)})
	return string(pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: der}))
}

// Every other Load Balancer request waits for the check, so one request derives
// a key once and only a limited number of rounds in all.
func TestLoadBalancerLimitsTheWorkOnEncryptedKeys(t *testing.T) {
	const rounds = 2_500_000
	instance := startLoadBalancerServerWithKeys(t)
	caller := newLoadBalancerCaller(t, instance)
	subnetID := caller.subnet(t)
	certificate, _ := keyPair(t)
	first := caller.encryptedContainer(t, certificate, unreadableKey(t, rounds))
	second := caller.encryptedContainer(t, certificate, unreadableKey(t, rounds))

	status, answer := caller.send(t, http.MethodPost, loadBalancerPath+"/loadbalancers", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"listeners":[{"protocol":"TERMINATED_HTTPS","protocol_port":443,`+
			`"sni_container_refs":[%q,%q,%q]}]}}`, subnetID, first, first, second))
	_, listed := caller.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers", "")

	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "Could not retrieve certificate: ['"+first+"', '"+first+"']", answer["faultstring"])
	assert.Empty(t, listed["loadbalancers"])
}

func (c loadBalancerCaller) encryptedContainer(t *testing.T, certificate, key string) string {
	t.Helper()
	status, answer := c.send(t, http.MethodPost, "/key-manager/v1/containers", fmt.Sprintf(
		`{"type":"certificate","secret_refs":[{"name":"certificate","secret_ref":%q},`+
			`{"name":"private_key","secret_ref":%q},{"name":"private_key_passphrase","secret_ref":%q}]}`,
		c.secret(t, certificate), c.secret(t, key), c.secret(t, "passphrase")))
	require.Equal(t, http.StatusCreated, status, "%v", answer)
	return answer["container_ref"].(string)
}
