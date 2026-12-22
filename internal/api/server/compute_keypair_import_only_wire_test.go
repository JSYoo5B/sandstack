package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/keypairs.py#L87-L90
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L310-L320
func TestComputeKeyPairImportOnlyWire(t *testing.T) {
	instance := startServer(t, "")
	token, _ := primaryComputeToken(t, instance)
	create := func(version, body string) (int, []byte) {
		status, _, response := computeVersionCall(t, instance, token, version, http.MethodPost, "/os-keypairs", body)
		return status, response
	}
	status, generated := create("2.91", `{"keypair":{"name":"generated"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", generated)
	publicKey := string(decodeComputeObject(t, generated, "keypair")["public_key"])

	generateStatus, generate := create("2.92", `{"keypair":{"name":"refused"}}`)
	olderStatus, older := create("2.91", `{"keypair":{"name":"me@host.example","public_key":`+publicKey+`}}`)
	importStatus, imported := create("2.92", `{"keypair":{"name":"me@host.example","public_key":`+publicKey+`}}`)

	assert.Equal(t, http.StatusBadRequest, generateStatus, "%s", generate)
	assert.Equal(t, http.StatusBadRequest, olderStatus, "%s", older)
	require.Equal(t, http.StatusCreated, importStatus, "%s", imported)
	assert.NotContains(t, decodeComputeObject(t, imported, "keypair"), "private_key")
	shownStatus, _, shown := computeVersionCall(t, instance, token, "2.92", http.MethodGet,
		"/os-keypairs/me@host.example", "")
	assert.Equal(t, http.StatusOK, shownStatus, "%s", shown)
}
