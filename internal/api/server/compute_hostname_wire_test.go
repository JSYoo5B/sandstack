package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L358-L461
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L454-L460
func TestComputeServerHostnameWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	create := func(version, extra string) (int, []byte) {
		status, _, body := computeVersionCall(t, instance, token, version, http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+`","networks":"auto",`+extra+`}}`)
		return status, body
	}
	hostname := func(body []byte) string {
		return string(decodeComputeObject(t, body, "server")["OS-EXT-SRV-ATTR:hostname"])
	}

	olderStatus, older := create("2.89", `"hostname":"db-1"`)
	invalidStatus, invalid := create("2.90", `"hostname":"-db"`)
	manyStatus, many := create("2.90", `"hostname":"db-1","max_count":2`)
	status, created := create("2.90", `"hostname":"DB-1"`)

	assert.Equal(t, http.StatusBadRequest, olderStatus, "%s", older)
	assert.Equal(t, http.StatusBadRequest, invalidStatus, "%s", invalid)
	assert.Contains(t, string(invalid), "Invalid input for field/attribute hostname. Value: -db. "+
		"'-db' does not match '^[a-zA-Z0-9]+[a-zA-Z0-9-]*[a-zA-Z0-9]+$'")
	assert.Equal(t, http.StatusBadRequest, manyStatus, "%s", many)
	assert.Contains(t, string(many), "Unable to allocate a single hostname to multiple instances")
	require.Equal(t, http.StatusAccepted, status, "%s", created)
	var response struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(created, &response))
	path := "/servers/" + response.Server.ID

	_, _, shown := computeVersionCall(t, instance, token, "2.90", http.MethodGet, path, "")
	_, _, olderShown := computeVersionCall(t, instance, token, "2.89", http.MethodGet, path, "")
	_, _, filtered := computeVersionCall(t, instance, token, "2.90", http.MethodGet, "/servers?hostname=^DB", "")
	_, _, unmatched := computeVersionCall(t, instance, token, "2.90", http.MethodGet, "/servers?hostname=^web", "")
	_, _, ignored := computeVersionCall(t, instance, token, "2.89", http.MethodGet, "/servers?hostname=^web", "")

	assert.Equal(t, `"DB-1"`, hostname(shown))
	assert.NotContains(t, decodeComputeObject(t, olderShown, "server"), "OS-EXT-SRV-ATTR:hostname")
	assert.Len(t, decodeComputeList(t, filtered, "servers"), 1)
	assert.Empty(t, decodeComputeList(t, unmatched, "servers"))
	assert.NotEmpty(t, decodeComputeList(t, ignored, "servers"))

	status, _, updated := computeVersionCall(t, instance, token, "2.90", http.MethodPut, path,
		`{"server":{"name":"renamed","hostname":"db-2"}}`)

	require.Equal(t, http.StatusOK, status, "%s", updated)
	assert.Equal(t, `"db-2"`, hostname(updated))

	status, _, rebuilt := computeVersionCall(t, instance, token, "2.90", http.MethodPost, path+"/action",
		`{"rebuild":{"imageRef":"`+fixtureImageID+`","hostname":"db-3"}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", rebuilt)
	assert.Equal(t, `"db-3"`, hostname(rebuilt))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L268-L279
func TestComputeServerFQDNHostnameWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	create := func(version, hostname string) (int, []byte) {
		status, _, body := computeVersionCall(t, instance, token, version, http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+
				`","networks":"auto","hostname":"`+hostname+`"}}`)
		return status, body
	}

	olderStatus, older := create("2.93", "db.example.com")
	longStatus, long := create("2.94", strings.Repeat("a", 256))
	invalidStatus, invalid := create("2.94", "db/1")
	status, created := create("2.94", "db_1.example.com")

	assert.Equal(t, http.StatusBadRequest, olderStatus, "%s", older)
	assert.Equal(t, http.StatusBadRequest, longStatus, "%s", long)
	assert.Equal(t, http.StatusBadRequest, invalidStatus, "%s", invalid)
	assert.Contains(t, string(invalid), "'db/1' does not match '^[a-zA-Z0-9-._]*$'")
	require.Equal(t, http.StatusAccepted, status, "%s", created)
	var response struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(created, &response))
	path := "/servers/" + response.Server.ID

	_, _, shown := computeVersionCall(t, instance, token, "2.94", http.MethodGet, path, "")
	updateStatus, _, updated := computeVersionCall(t, instance, token, "2.94", http.MethodPut, path,
		`{"server":{"hostname":"db-2.example.com"}}`)
	rebuildStatus, _, rebuilt := computeVersionCall(t, instance, token, "2.94", http.MethodPost, path+"/action",
		`{"rebuild":{"imageRef":"`+fixtureImageID+`","hostname":"db-3.example.com"}}`)

	assert.Equal(t, `"db_1.example.com"`,
		string(decodeComputeObject(t, shown, "server")["OS-EXT-SRV-ATTR:hostname"]))
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	assert.Equal(t, `"db-2.example.com"`,
		string(decodeComputeObject(t, updated, "server")["OS-EXT-SRV-ATTR:hostname"]))
	require.Equal(t, http.StatusAccepted, rebuildStatus, "%s", rebuilt)
	assert.Equal(t, `"db-3.example.com"`,
		string(decodeComputeObject(t, rebuilt, "server")["OS-EXT-SRV-ATTR:hostname"]))
}
