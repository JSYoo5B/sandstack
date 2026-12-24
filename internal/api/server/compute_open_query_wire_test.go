package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/schemas/migrations.py#L20-L32
func TestComputeMigrationListDropsUnknownFiltersWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	resizeFixtureServer(t, instance, member)

	for _, version := range []string{"2.1", "2.58"} {
		for _, name := range []string{"user_id", "project_id", "node", "uuid"} {
			dropped := migrationFields(t, instance, admin, version, "/os-migrations?"+name+"=missing")

			assert.Len(t, dropped, 1, "%s %s", version, name)
		}
		filtered := migrationFields(t, instance, admin, version, "/os-migrations?instance_uuid=missing")

		assert.Empty(t, filtered, version)
	}
	kept := migrationFields(t, instance, admin, "2.80", "/os-migrations?project_id=missing")

	assert.Empty(t, kept)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/migrations.py#L113-L126
func TestComputeMigrationListIgnoresOwnProjectBeforeItsMicroversionWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	manager := computeRoleToken(t, instance, projectID, "manager")
	path := "/os-migrations?project_id=" + projectID

	refused, headers, refusal := computeVersionCall(t, instance, manager, "2.58", http.MethodGet, path, "")
	allowed, _, listed := computeVersionCall(t, instance, manager, "2.80", http.MethodGet, path, "")

	requireNovaPolicyRefusal(t, "os_compute_api:os-migrations:index:all_projects", refused, headers, refusal)
	assert.Equal(t, http.StatusOK, allowed, "%s", listed)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/common.py#L388-L396
func TestComputeNextLinksKeepOnlySchemaParametersWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	status, _, created := computeCall(t, instance, admin, http.MethodPost, "/os-keypairs", `{"keypair":{"name":"first"}}`)
	require.Equal(t, http.StatusOK, status, "%s", created)
	status, _, body := computeCall(t, instance, member, http.MethodGet, "/images?limit=1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var images proxyImageList
	require.NoError(t, json.Unmarshal(body, &images))
	require.Len(t, images.Images, 1)
	imageID := images.Images[0].ID

	for _, tc := range []struct{ token, version, path, collection, next string }{
		{admin, "2.35", "/os-keypairs?limit=1&extra=1", "keypairs_links", "/os-keypairs?limit=1&marker=first"},
		{admin, "2.74", "/os-keypairs?limit=1&extra=1", "keypairs_links", "/os-keypairs?limit=1&marker=first"},
		{admin, "2.33", "/os-hypervisors?limit=1&extra=1", "hypervisors_links", "/os-hypervisors?limit=1&marker=1"},
		{admin, "2.52", "/os-hypervisors/detail?limit=1&with_servers=1", "hypervisors_links",
			"/os-hypervisors/detail?limit=1&marker=1"},
		{admin, "2.33", "/os-hypervisors?limit=2&limit=1", "hypervisors_links", "/os-hypervisors?limit=2&marker=1"},
		{member, "2.35", "/images?limit=1&extra=1", "images_links", "/images?limit=1&marker=" + imageID},
	} {
		status, _, body := computeVersionCall(t, instance, tc.token, tc.version, http.MethodGet, tc.path, "")

		require.Equal(t, http.StatusOK, status, "%s: %s", tc.path, body)
		var page map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &page), tc.path)
		assert.JSONEq(t, `[{"rel":"next","href":`+jsonString(t, instance.URL+computePath+tc.next)+`}]`,
			string(page[tc.collection]), "%s %s", tc.version, tc.path)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/schemas/images.py#L27-L55
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/schemas/security_groups.py#L81-L95
func TestComputeProxyListPagingFaultsWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	for path, message := range map[string]string{
		"/images?limit=0":             "Invalid input for query parameters limit. Value: 0. 0 is less than the minimum of 1",
		"/images/detail?offset=0":     "Invalid input for query parameters offset. Value: 0. 0 is less than the minimum of 1",
		"/images?page_size=":          "Invalid input for query parameters page_size. Value: . '' should be non-empty",
		"/images?limit=x":             "Invalid input for query parameters limit. Value: x. 'x' does not match '^[0-9]*$'",
		"/os-security-groups?limit=":  "Invalid input for query parameters limit. Value: . '' should be non-empty",
		"/os-security-groups?offset=": "Invalid input for query parameters offset. Value: . '' should be non-empty",
	} {
		status, _, body := computeCall(t, instance, member, http.MethodGet, path, "")

		require.Equal(t, http.StatusBadRequest, status, "%s: %s", path, body)
		assert.JSONEq(t, `{"badRequest":{"code":400,"message":`+jsonString(t, message)+`}}`, string(body), path)
	}
}
