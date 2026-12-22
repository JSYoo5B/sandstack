package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrate_server.py#L38-L175
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/evacuate.py#L87-L183
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L4017-L4024
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L94-L216
func TestComputeSingleHostMovesWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	server := "/servers/" + fixtureServerID
	act := func(version, body string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, admin, version, http.MethodPost, server+"/action", body)
	}
	refused := func(code int, message, version, body string) {
		t.Helper()
		status, _, response := act(version, body)
		require.Equal(t, code, status, "%s", response)
		assert.Contains(t, string(response), message)
	}
	accepted := func(version, body string) {
		t.Helper()
		status, _, response := act(version, body)
		require.Equal(t, http.StatusAccepted, status, "%s", response)
		assert.Empty(t, response)
	}
	live := func(host, extra string) string {
		return `{"os-migrateLive":{"host":` + host + `,"block_migration":"auto"` + extra + `}}`
	}

	status, headers, body := computeCall(t, instance, member, http.MethodPost, server+"/action", `{"migrate":null}`)
	requireNovaPolicyRefusal(t, "os_compute_api:os-migrate-server:migrate", status, headers, body)
	accepted("2.1", `{"migrate":{"anything":1}}`)
	accepted("2.56", `{"migrate":null}`)
	refused(http.StatusBadRequest, "Additional properties are not allowed", "2.56", `{"migrate":{"x":1}}`)
	refused(http.StatusBadRequest, "Cannot migrate to the host where the server exists.",
		"2.56", `{"migrate":{"host":"sandstack"}}`)
	refused(http.StatusBadRequest, "Compute host other could not be found.", "2.56", `{"migrate":{"host":"other"}}`)

	refused(http.StatusBadRequest, "No valid host was found. ", "2.1",
		`{"os-migrateLive":{"host":null,"block_migration":false,"disk_over_commit":"False"}}`)
	refused(http.StatusBadRequest, "Unable to migrate instance ("+fixtureServerID+") to current host (sandstack).",
		"2.1", `{"os-migrateLive":{"host":"sandstack","block_migration":false,"disk_over_commit":false}}`)
	refused(http.StatusBadRequest, "Can't force to a non-provided destination", "2.30", live("null", `,"force":true`))
	refused(http.StatusBadRequest, "Compute host other could not be found.", "2.34", live(`"other"`, ""))
	refused(http.StatusBadRequest, "'disk_over_commit' was unexpected", "2.25",
		live("null", `,"disk_over_commit":false`))
	accepted("2.34", live("null", ""))
	accepted("2.68", live(`"sandstack"`, ""))

	refused(http.StatusBadRequest, "Compute service of sandstack is still in use.", "2.14", `{"evacuate":{}}`)
	refused(http.StatusBadRequest, "The target host can't be the same one.", "2.14", `{"evacuate":{"host":"sandstack"}}`)
	refused(http.StatusNotFound, "Compute host other not found.", "2.14", `{"evacuate":{"host":"other"}}`)
	refused(http.StatusBadRequest, "'onSharedStorage' is a required property", "2.1", `{"evacuate":{}}`)
	refused(http.StatusBadRequest, "admin password can't be changed on existing disk", "2.1",
		`{"evacuate":{"onSharedStorage":true,"adminPass":"x"}}`)

	migrations := server + "/migrations/1"
	status, headers, body = computeVersionCall(t, instance, admin, "2.22", http.MethodPost, migrations+"/action",
		`{"force_complete":null}`)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Contains(t, string(body), "is in an invalid state for 'force_complete'")
	status, headers, body = computeVersionCall(t, instance, admin, "2.24", http.MethodDelete, migrations, "")
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Contains(t, string(body), "is in an invalid state for 'abort live migration'")
	status, headers, body = computeVersionCall(t, instance, admin, "2.23", http.MethodDelete, migrations, "")
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)

	status, _, body = computeVersionCall(t, instance, admin, "2.11", http.MethodPut, "/os-services/force-down",
		`{"host":"sandstack","binary":"nova-compute","forced_down":true}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	refused(http.StatusConflict, "Service is unavailable at this time.", "2.56", `{"migrate":null}`)
	refused(http.StatusBadRequest, "Compute service of sandstack is unavailable at this time.", "2.30",
		live("null", ""))
	status, _, body = act("2.1", `{"evacuate":{"onSharedStorage":"True"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"adminPass":null}`, string(body))
	status, _, body = act("2.68", `{"evacuate":{}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Empty(t, body)

	status, _, body = act("2.95", `{"evacuate":{}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Empty(t, body)

	status, _, body = computeVersionCall(t, instance, admin, "2.59", http.MethodGet, "/os-migrations", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	for _, fragment := range []string{
		`"migration_type":"migration"`, `"migration_type":"live-migration"`, `"migration_type":"evacuation"`,
		`"status":"error"`, `"dest_compute":null`, `"old_instance_type_id":null`,
	} {
		assert.Contains(t, string(body), fragment)
	}
	status, _, body = computeCall(t, instance, admin, http.MethodGet, server, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"status":"ACTIVE"`)
}

func TestGophercloudMigratesOnOneHost(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := newProjectClients(t, provider).compute
	admin := *provider
	admin.ReauthFunc = nil
	admin.SetToken(issueAdminToken(t, instance, "").ID)
	adminClient := *client
	adminClient.ProviderClient = &admin
	adminClient.Endpoint = instance.URL + computePath + "/"
	adminClient.ResourceBase = ""
	ctx := t.Context()

	require.NoError(t, servers.Migrate(ctx, &adminClient, fixtureServerID).ExtractErr())
	block := false
	overCommit := false
	err := servers.LiveMigrate(ctx, &adminClient, fixtureServerID,
		servers.LiveMigrateOpts{BlockMigration: &block, DiskOverCommit: &overCommit}).ExtractErr()
	assert.ErrorContains(t, err, "No valid host was found.")
}
