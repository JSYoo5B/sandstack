package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/migrations"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resizeFixtureServer(t *testing.T, instance *httptest.Server, token string) {
	t.Helper()
	status, _, body := computeVersionCall(t, instance, token, "2.1", http.MethodPost,
		"/servers/"+fixtureServerID+"/action", `{"resize":{"flavorRef":"2"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
}

func migrationFields(t *testing.T, instance *httptest.Server, token, version, path string) []map[string]any {
	t.Helper()
	status, headers, body := computeVersionCall(t, instance, token, version, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	var listed struct {
		Migrations []map[string]any `json:"migrations"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	return listed.Migrations
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L40-L106
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L211-L250
func TestComputeMigrationViewsWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	resizeFixtureServer(t, instance, member)

	base := migrationFields(t, instance, admin, "2.1", "/os-migrations")
	typed := migrationFields(t, instance, admin, "2.23", "/os-migrations")
	paged := migrationFields(t, instance, admin, "2.59", "/os-migrations")
	owned := migrationFields(t, instance, admin, "2.80", "/os-migrations?project_id="+projectID)

	require.Len(t, base, 1)
	assert.ElementsMatch(t, []string{"created_at", "dest_compute", "dest_host", "dest_node", "id",
		"instance_uuid", "new_instance_type_id", "old_instance_type_id", "source_compute", "source_node",
		"status", "updated_at"}, keys(base[0]))
	assert.Equal(t, map[string]any{
		"dest_compute": "sandstack", "dest_host": "127.0.0.1", "dest_node": "sandstack", "id": 1.0,
		"instance_uuid": fixtureServerID, "new_instance_type_id": 2.0, "old_instance_type_id": 1.0,
		"source_compute": "sandstack", "source_node": "sandstack", "status": "finished",
	}, without(base[0], "created_at", "updated_at"))
	assert.Regexp(t, `^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}$`, base[0]["created_at"])
	require.Len(t, typed, 1)
	assert.Equal(t, "resize", typed[0]["migration_type"])
	assert.NotContains(t, typed[0], "links")
	assert.NotContains(t, typed[0], "uuid")
	require.Len(t, paged, 1)
	assert.Regexp(t, `^[0-9a-f-]{36}$`, paged[0]["uuid"])
	assert.NotContains(t, paged[0], "project_id")
	require.Len(t, owned, 1)
	assert.Equal(t, projectID, owned[0]["project_id"])
	assert.NotEmpty(t, owned[0]["user_id"])
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L656
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L5628
func TestComputeMigrationStatusFollowsConfirmAndRevertWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	resizeFixtureServer(t, instance, member)
	status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost,
		"/servers/"+fixtureServerID+"/action", `{"revertResize":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	resizeFixtureServer(t, instance, member)
	status, _, body = computeVersionCall(t, instance, member, "2.1", http.MethodPost,
		"/servers/"+fixtureServerID+"/action", `{"confirmResize":null}`)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	oldest := migrationFields(t, instance, admin, "2.58", "/os-migrations")
	newest := migrationFields(t, instance, admin, "2.59", "/os-migrations")
	reverted := migrationFields(t, instance, admin, "2.1", "/os-migrations?status=reverted&status=confirmed")

	require.Len(t, oldest, 2)
	assert.Equal(t, []any{1.0, 2.0}, []any{oldest[0]["id"], oldest[1]["id"]})
	assert.Equal(t, []any{"reverted", "confirmed"}, []any{oldest[0]["status"], oldest[1]["status"]})
	require.Len(t, newest, 2)
	assert.Equal(t, []any{2.0, 1.0}, []any{newest[0]["id"], newest[1]["id"]})
	require.Len(t, reverted, 1)
	assert.Equal(t, "confirmed", reverted[0]["status"])
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L108-L250
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L415-L445
func TestComputeMigrationPagingWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	resizeFixtureServer(t, instance, member)
	uuid := migrationFields(t, instance, admin, "2.59", "/os-migrations")[0]["uuid"].(string)

	status, _, page := computeVersionCall(t, instance, admin, "2.59", http.MethodGet, "/os-migrations?limit=1", "")
	after := migrationFields(t, instance, admin, "2.59", "/os-migrations?marker="+uuid)
	since := migrationFields(t, instance, admin, "2.59", "/os-migrations?changes-since=2000-01-01T00:00:00Z")
	future := migrationFields(t, instance, admin, "2.66", "/os-migrations?changes-before=2000-01-01T00:00:00Z")
	ignored := migrationFields(t, instance, admin, "2.58", "/os-migrations?changes-since=x&limit=x")

	require.Equal(t, http.StatusOK, status, "%s", page)
	assert.Contains(t, string(page), `"migrations_links":[{"rel":"next","href":"`+instance.URL+computePath+
		`/os-migrations?limit=1\u0026marker=`+uuid+`"}]`)
	assert.Empty(t, after)
	assert.Len(t, since, 1)
	assert.Empty(t, future)
	assert.Len(t, ignored, 1)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/migrations.py#L20-L58
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L126-L172
func TestComputeMigrationQueryFaultsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for _, tc := range []struct{ version, path, message string }{
		{"2.59", "/os-migrations?limit=a", "Invalid input for query parameters limit. Value: a. 'a' does not match '^[0-9]*$'"},
		{"2.59", "/os-migrations?changes-since=x", "Invalid input for query parameters changes-since. Value: x. 'x' is not a 'date-time'"},
		{"2.59", "/os-migrations?changes-before=2000-01-01T00:00:00Z", "Additional properties are not allowed ('changes-before' was unexpected)"},
		{"2.79", "/os-migrations?project_id=p", "Additional properties are not allowed ('project_id' was unexpected)"},
		{"2.66", "/os-migrations?changes-since=2001-01-01T00:00:00Z&changes-before=2000-01-01T00:00:00Z",
			"The value of changes-since must be less than or equal to changes-before."},
		{"2.59", "/os-migrations?marker=missing", "Marker missing could not be found."},
		{"2.1", "/os-migrations?hidden=true", "The migration list supports only 0 and 1 as the hidden filter."},
	} {
		status, _, body := computeVersionCall(t, instance, admin, tc.version, http.MethodGet, tc.path, "")

		require.Equal(t, http.StatusBadRequest, status, "%s %s", tc.path, body)
		assert.JSONEq(t, `{"badRequest":{"code":400,"message":`+jsonString(t, tc.message)+`}}`, string(body), tc.path)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/migrations.py#L48-L90
func TestComputeMigrationPoliciesWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	manager := computeRoleToken(t, instance, projectID, "manager")
	resizeFixtureServer(t, instance, member)

	memberStatus, _, memberBody := computeVersionCall(t, instance, member, "2.80", http.MethodGet, "/os-migrations", "")
	allStatus, _, allBody := computeVersionCall(t, instance, manager, "2.80", http.MethodGet, "/os-migrations", "")
	own := migrationFields(t, instance, manager, "2.80", "/os-migrations?project_id="+projectID)

	require.Equal(t, http.StatusForbidden, memberStatus, "%s", memberBody)
	assert.Contains(t, string(memberBody), "os_compute_api:os-migrations:index to be performed")
	require.Equal(t, http.StatusForbidden, allStatus, "%s", allBody)
	assert.Contains(t, string(allBody), "os_compute_api:os-migrations:index:all_projects to be performed")
	require.Len(t, own, 1)
	for _, key := range []string{"dest_compute", "dest_host", "dest_node", "source_compute", "source_node"} {
		assert.Contains(t, own[0], key)
		assert.Nil(t, own[0][key], key)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L120-L191
func TestComputeServerMigrationsWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	manager := computeRoleToken(t, instance, projectID, "manager")
	admin := issueAdminToken(t, instance, "").ID
	resizeFixtureServer(t, instance, member)
	path := "/servers/" + fixtureServerID + "/migrations"

	for _, tc := range []struct {
		token, version, path string
		status               int
		body                 string
	}{
		{admin, "2.22", path, http.StatusNotFound,
			`{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`},
		{manager, "2.23", path, http.StatusOK, `{"migrations":[]}`},
		{member, "2.23", path, http.StatusForbidden, `{"forbidden":{"code":403,"message":` +
			`"Policy doesn't allow os_compute_api:servers:migrations:index to be performed."}}`},
		{admin, "2.23", "/servers/missing/migrations", http.StatusNotFound,
			`{"itemNotFound":{"code":404,"message":"Instance missing could not be found."}}`},
		{manager, "2.23", path + "/1", http.StatusForbidden, `{"forbidden":{"code":403,"message":` +
			`"Policy doesn't allow os_compute_api:servers:migrations:show to be performed."}}`},
		{admin, "2.23", path + "/1", http.StatusNotFound, `{"itemNotFound":{"code":404,"message":` +
			`"Migration 1 for server ` + fixtureServerID + ` is not live-migration."}}`},
		{admin, "2.23", path + "/2", http.StatusNotFound, `{"itemNotFound":{"code":404,"message":` +
			`"In-progress live migration 2 is not found for server ` + fixtureServerID + `."}}`},
	} {
		status, _, body := computeVersionCall(t, instance, tc.token, tc.version, http.MethodGet, tc.path, "")

		require.Equal(t, tc.status, status, "%s %s", tc.path, body)
		assert.JSONEq(t, tc.body, string(body), tc.path)
	}
}

func TestGophercloudListsMigrations(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	resizeFixtureServer(t, instance, member)
	client := adminComputeClient(t, instance, "2.80")
	kind := "resize"

	pages, err := migrations.List(client, migrations.ListOpts{MigrationType: &kind}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := migrations.ExtractMigrations(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, fixtureServerID, listed[0].InstanceID)
	assert.Equal(t, "finished", listed[0].Status)
	assert.Equal(t, int64(2), listed[0].NewInstanceTypeID)
	assert.False(t, listed[0].CreatedAt.IsZero())
}

func without(fields map[string]any, names ...string) map[string]any {
	kept := map[string]any{}
	for name, value := range fields {
		kept[name] = value
	}
	for _, name := range names {
		delete(kept, name)
	}
	return kept
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L278-L366
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1345-L1365
func TestNovaDeleteComputeServiceWithUnfinishedMigrationWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	resizeFixtureServer(t, instance, member)
	serverPath := "/servers/" + fixtureServerID
	for _, action := range []string{`{"os-resetState":{"state":"active"}}`, `{"shelve":null}`} {
		status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodPost, serverPath+"/action", action)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
	}
	_, _, shelved := computeVersionCall(t, instance, admin, "2.1", http.MethodGet, serverPath, "")
	require.Contains(t, string(shelved), `"status":"SHELVED_OFFLOADED"`)
	const servicePath = "/os-services/8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3"

	refused, _, refusal := computeVersionCall(t, instance, admin, "2.53", http.MethodDelete, servicePath, "")
	removed, _, removedBody := computeVersionCall(t, instance, member, "2.1", http.MethodDelete, serverPath, "")
	left := migrationFields(t, instance, admin, "2.59", "/os-migrations")
	deleted, _, deletedBody := computeVersionCall(t, instance, admin, "2.53", http.MethodDelete, servicePath, "")

	require.Equal(t, http.StatusConflict, refused, "%s", refusal)
	assert.JSONEq(t, `{"conflictingRequest":{"code":409,"message":"Unable to delete compute service that has `+
		`in-progress migrations. Complete the migrations or delete the instances first."}}`, string(refusal))
	require.Equal(t, http.StatusNoContent, removed, "%s", removedBody)
	assert.Empty(t, left)
	assert.Equal(t, http.StatusNoContent, deleted, "%s", deletedBody)
}
