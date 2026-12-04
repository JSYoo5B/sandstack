package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	novaIsoTimePattern   = `^"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z"$`
	novaUsageTimePattern = `^"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{6}"$`
	novaFaultMediaType   = "application/json; charset=UTF-8"
	sandstackComputeHost = "sandstack"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/views/servers.py#L263-L359
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/utils.py#L678-L689
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/utils.py#L857-L871
func TestNovaServerViewWireFields(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	projectID := routerProjectID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	read := func(path string) map[string]json.RawMessage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		require.Equal(t, "application/json", headers.Get("Content-Type"))
		var view struct {
			Server map[string]json.RawMessage `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &view))
		require.NotNil(t, view.Server)
		return view.Server
	}
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/compute/hold-builds", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "view-fields", ImageRef: fixtureImageID, FlavorRef: "1",
	}, nil).Extract()
	require.NoError(t, err)
	path := computePath + "/servers/" + created.ID

	building := read(path)

	assert.JSONEq(t, `"BUILD"`, string(building["status"]))
	assert.JSONEq(t, `""`, string(building["hostId"]))
	assert.JSONEq(t, `null`, string(building["OS-SRV-USG:launched_at"]))
	assert.JSONEq(t, `null`, string(building["OS-SRV-USG:terminated_at"]))
	assert.JSONEq(t, `0`, string(building["progress"]))

	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+created.ID+"/complete-create", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	sum := sha256.Sum224([]byte(projectID + sandstackComputeHost))
	wantHostID, err := json.Marshal(hex.EncodeToString(sum[:]))
	require.NoError(t, err)

	active := read(path)
	status, headers, body := request(t, instance, http.MethodGet, computePath+"/servers/detail", "", auth)

	assert.JSONEq(t, `"ACTIVE"`, string(active["status"]))
	for _, field := range []string{"accessIPv4", "accessIPv6", "config_drive"} {
		assert.JSONEq(t, `""`, string(active[field]), "%s", field)
	}
	assert.JSONEq(t, string(wantHostID), string(active["hostId"]))
	assert.JSONEq(t, `0`, string(active["progress"]))
	assert.JSONEq(t, `null`, string(active["OS-SRV-USG:terminated_at"]))
	assert.Regexp(t, novaUsageTimePattern, string(active["OS-SRV-USG:launched_at"]))
	assert.Regexp(t, novaIsoTimePattern, string(active["created"]))
	assert.Regexp(t, novaIsoTimePattern, string(active["updated"]))
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, "application/json", headers.Get("Content-Type"))
	var listed struct {
		Servers []map[string]json.RawMessage `json:"servers"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.NotEmpty(t, listed.Servers)
	assert.Equal(t, active, listed.Servers[0])

	status, _, body = request(t, instance, http.MethodPost, path+"/action", `{"os-stop":null}`, auth)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	stopped := read(path)

	assert.JSONEq(t, `"SHUTOFF"`, string(stopped["status"]))
	assert.NotContains(t, stopped, "progress")
	assert.JSONEq(t, string(wantHostID), string(stopped["hostId"]))
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/wsgi.py#L303-L331
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/wsgi.py#L900-L934
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L463-L471
func TestNovaServerDeleteAndNotFoundWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	id := bootImageServer(t, clients.compute, "deleted-view", fixtureImageID)
	path := computePath + "/servers/" + id

	status, headers, body := request(t, instance, http.MethodDelete, path, "", auth)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	assert.Equal(t, "application/json", headers.Get("Content-Type"))

	for _, probe := range []struct{ method, path, body string }{
		{http.MethodGet, path, ""},
		{http.MethodDelete, path, ""},
		{http.MethodPut, path, `{"server":{"name":"renamed"}}`},
		{http.MethodPost, path + "/action", `{"os-start":null}`},
		{http.MethodGet, path + "/metadata", ""},
	} {
		status, headers, body := request(t, instance, probe.method, probe.path, probe.body, auth)

		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
		assert.Equal(t, novaFaultMediaType, headers.Get("Content-Type"), "%s %s", probe.method, probe.path)
		assert.JSONEq(t,
			`{"itemNotFound":{"code":404,"message":"Instance `+id+` could not be found."}}`,
			string(body), "%s %s", probe.method, probe.path)
	}
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L1055-L1056
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L1203-L1204
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/server_metadata.py#L133-L146
func TestNovaComputeNotFoundMessagesWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	userID := tokenUserID(t, provider)

	for _, probe := range []struct{ path, kind, message string }{
		{computePath + "/flavors/missing-flavor", "itemNotFound", "Flavor missing-flavor could not be found."},
		{computePath + "/os-keypairs/missing-key", "itemNotFound",
			"Keypair missing-key not found for user " + userID},
		{computePath + "/servers/" + fixtureServerID + "/metadata/missing", "itemNotFound",
			"Metadata item was not found"},
	} {
		status, headers, body := request(t, instance, http.MethodGet, probe.path, "", auth)

		requireNovaFault(t, http.StatusNotFound, probe.kind, status, headers, body)
		assert.Equal(t, novaFaultMediaType, headers.Get("Content-Type"), "%s", probe.path)
		assert.JSONEq(t, `{"`+probe.kind+`":{"code":404,"message":"`+probe.message+`"}}`, string(body), "%s", probe.path)
	}
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L330-L346
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L1524-L1539
func TestNovaPowerActionConflictAndMappingWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	deletedID := bootImageServer(t, clients.compute, "deleted-power", fixtureImageID)
	require.NoError(t, servers.Delete(t.Context(), clients.compute, deletedID).ExtractErr())
	action := func(serverID, body string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPost, computePath+"/servers/"+serverID+"/action", body, auth)
	}
	require.NoError(t, servers.Stop(t.Context(), clients.compute, fixtureServerID).ExtractErr())

	for _, probe := range []struct{ body, message string }{
		{`{"os-stop":null}`, "Cannot 'stop' instance " + fixtureServerID + " while it is in vm_state stopped"},
		{`{"reboot":{"type":"SOFT"}}`, "Cannot 'reboot' instance " + fixtureServerID + " while it is in vm_state stopped"},
		{`{"pause":null}`, "Cannot 'pause' instance " + fixtureServerID + " while it is in vm_state stopped"},
	} {
		status, headers, body := action(fixtureServerID, probe.body)

		requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
		assert.JSONEq(t, `{"conflictingRequest":{"code":409,"message":"`+probe.message+`"}}`, string(body), probe.body)
	}

	const neverCreated = "00000000-0000-4000-8000-000000000000"
	for _, probe := range []struct{ id, body, message string }{
		{neverCreated, `{"os-stop":null}`, "Instance " + neverCreated + " has no mapping to a cell."},
		{neverCreated, `{"os-start":null}`, "Instance " + neverCreated + " has no mapping to a cell."},
		{neverCreated, `{"pause":null}`, "Instance " + neverCreated + " could not be found."},
		{deletedID, `{"os-stop":null}`, "Instance " + deletedID + " could not be found."},
	} {
		status, headers, body := action(probe.id, probe.body)

		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
		assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"`+probe.message+`"}}`, string(body), probe.body)
	}
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L1255-L1256
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/views/flavors.py#L55
func TestNovaKeyPairConflictAndFlavorFactorWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	create := `{"keypair":{"name":"dup","public_key":"` + novaImportedKey + `"}}`
	status, _, body := request(t, instance, http.MethodPost, computePath+"/os-keypairs", create, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)

	status, headers, body := request(t, instance, http.MethodPost, computePath+"/os-keypairs", create, auth)
	flavorStatus, _, flavorBody := request(t, instance, http.MethodGet, computePath+"/flavors/1", "", auth)

	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.JSONEq(t, `{"conflictingRequest":{"code":409,"message":"Key pair 'dup' already exists."}}`, string(body))
	require.Equal(t, http.StatusOK, flavorStatus, "%s", flavorBody)
	assert.Contains(t, string(flavorBody), `"rxtx_factor":1.0`)
}
