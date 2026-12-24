package server_test

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/containers"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/orders"
	"github.com/gophercloud/gophercloud/v2/openstack/keymanager/v1/secrets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/resources.py#L203-L261
func TestAsymmetricOrderCreatesAContainerWire(t *testing.T) {
	k := newKeyManagerWire(t)
	order := k.read(t, k.create(t, "/orders", `{"type":"asymmetric","meta":{"name":"tls","algorithm":"RSA",
		"bit_length":1024,"passphrase":"made-up","payload_content_type":"text/plain"}}`))
	require.Equal(t, "ACTIVE", order["status"], order["error_reason"])
	assert.NotContains(t, order, "secret_ref")
	local := func(ref any) string { return strings.TrimPrefix(ref.(string), k.instance.URL+keyManagerPath) }
	containerPath := local(order["container_ref"])

	container := k.read(t, containerPath)
	assert.Equal(t, "tls", container["name"])
	assert.Equal(t, "rsa", container["type"])
	assert.Equal(t, order["creator_id"], container["creator_id"])
	paths := map[string]string{}
	for _, item := range container["secret_refs"].([]any) {
		reference := item.(map[string]any)
		paths[reference["name"].(string)] = local(reference["secret_ref"])
	}
	require.Len(t, paths, 3)

	for name, kind := range map[string]string{
		"private_key": "private", "public_key": "public", "private_key_passphrase": "passphrase",
	} {
		secret := k.read(t, paths[name])
		assert.Equal(t, kind, secret["secret_type"])
		assert.Equal(t, "tls", secret["name"])
		assert.Equal(t, "RSA", secret["algorithm"])
		assert.Equal(t, float64(1024), secret["bit_length"])
		assert.Equal(t, order["creator_id"], secret["creator_id"])
		assert.Equal(t, map[string]any{"default": "text/plain"}, secret["content_types"])
	}
	for name, start := range map[string]string{
		"private_key":            "-----BEGIN ENCRYPTED PRIVATE KEY-----\n",
		"public_key":             "-----BEGIN PUBLIC KEY-----\n",
		"private_key_passphrase": "made-up",
	} {
		_, payload := k.send(t, http.MethodGet, paths[name]+"/payload", "", http.StatusOK,
			map[string]string{"Accept": "text/plain"})
		assert.True(t, strings.HasPrefix(string(payload), start), name)
	}

	createControlFixture(t, k.instance, secondFixtureBody)
	other := k.as(authenticateSecond(t, k.instance).Token())
	other.refuse(t, http.MethodGet, containerPath, "", http.StatusForbidden,
		"Container retrieval attempt not allowed - please review your user/project privileges")
	other.refuse(t, http.MethodGet, paths["private_key"]+"/payload", "", http.StatusForbidden,
		"Secret payload retrieval attempt not allowed - please review your user/project privileges")
}

func TestAsymmetricOrderFailuresWire(t *testing.T) {
	k := newKeyManagerWire(t)
	const failure = "Process TypeOrder failure seen - please contact site administrator."

	for meta, want := range map[string][2]string{
		`{"algorithm":"rsa","bit_length":1536}`:                 {"500", failure},
		`{"algorithm":"mldsa","bit_length":44}`:                 {"500", failure},
		`{"algorithm":"ec","bit_length":256,"passphrase":1234}`: {"500", failure},
		`{"algorithm":"diffie_hellman","bit_length":1024}`: {
			"400", "Process TypeOrder issue seen - Requested algorithm is not supported.",
		},
	} {
		order := k.read(t, k.create(t, "/orders", `{"type":"asymmetric","meta":`+meta+`}`))
		assert.Equal(t, "ERROR", order["status"], meta)
		assert.Equal(t, want[0], order["error_status_code"], meta)
		assert.Equal(t, want[1], order["error_reason"], meta)
		assert.NotContains(t, order, "container_ref", meta)
	}
	k.refuse(t, http.MethodPost, "/orders", `{"type":"asymmetric","meta":{"algorithm":"ec","bit_length":512}}`,
		http.StatusBadRequest, "Provided field value is not supported")
	assert.Equal(t, float64(0), k.read(t, "/secrets")["total"])
	assert.Equal(t, float64(0), k.read(t, "/containers")["total"])
}

func TestHeldAsymmetricOrderWire(t *testing.T) {
	k := newKeyManagerWire(t)
	control(t, k.instance, http.MethodPut, "/key-manager/hold-orders", http.StatusNoContent)
	order := k.create(t, "/orders", `{"type":"asymmetric","meta":{"algorithm":"ec","bit_length":256}}`)
	require.NotContains(t, k.read(t, order), "container_ref")

	control(t, k.instance, http.MethodPut, "/key-manager"+order+"/complete-create", http.StatusNoContent)

	assert.Contains(t, k.read(t, order), "container_ref")
	control(t, k.instance, http.MethodPut, "/key-manager"+order+"/complete-create", http.StatusConflict)
}

func TestGophercloudOrdersAKeyPair(t *testing.T) {
	client := keyManagerClient(t, authenticate(t, startKeyManager(t, time.Now)))

	created, err := orders.Create(t.Context(), client, orders.CreateOpts{
		Type: orders.AsymmetricOrder,
		Meta: orders.MetaOpts{Name: "signing", Algorithm: "ec", BitLength: 256},
	}).Extract()
	require.NoError(t, err)
	order, err := orders.Get(t.Context(), client, path.Base(created.OrderRef)).Extract()
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", order.Status)
	container, err := containers.Get(t.Context(), client, path.Base(order.ContainerRef)).Extract()
	require.NoError(t, err)
	require.Len(t, container.SecretRefs, 2)
	require.Equal(t, "private_key", container.SecretRefs[0].Name)
	data, err := secrets.GetPayload(t.Context(), client, path.Base(container.SecretRefs[0].SecretRef), nil).Extract()
	require.NoError(t, err)

	block, _ := pem.Decode(data)
	require.NotNil(t, block)
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	require.NoError(t, err)
	assert.IsType(t, &ecdsa.PrivateKey{}, key)
}
