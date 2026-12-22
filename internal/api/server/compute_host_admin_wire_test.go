package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/extensions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hostAdminImage = "11111111-1111-4111-8111-111111111111"

func hostAdminCall(t *testing.T) func(method, path, version, body string) (int, []byte) {
	t.Helper()
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	return func(method, path, version, body string) (int, []byte) {
		t.Helper()
		headers := map[string]string{"X-Auth-Token": admin, "OpenStack-API-Version": "compute " + version}
		status, _, response := request(t, instance, method, computePath+path, body, headers)
		return status, response
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hosts.py
func TestNovaHosts(t *testing.T) {
	call := hostAdminCall(t)

	status, body := call(http.MethodGet, "/os-hosts", "2.42", "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"hosts":[{"host_name":"sandstack","service":"compute","zone":"nova"},`+
		`{"host_name":"sandstack","service":"scheduler","zone":"internal"},`+
		`{"host_name":"sandstack","service":"conductor","zone":"internal"}]}`, string(body))
	status, body = call(http.MethodGet, "/os-hosts?zone=nova", "2.1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"hosts":[{"host_name":"sandstack","service":"compute","zone":"nova"}]}`, string(body))

	status, body = call(http.MethodGet, "/os-hosts/sandstack", "2.1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Host []struct {
			Resource struct {
				Project string `json:"project"`
				CPU     int    `json:"cpu"`
			} `json:"resource"`
		} `json:"host"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	require.Len(t, shown.Host, 4)
	assert.Equal(t, "(total)", shown.Host[0].Resource.Project)
	assert.Equal(t, "(used_now)", shown.Host[1].Resource.Project)
	assert.Equal(t, "(used_max)", shown.Host[2].Resource.Project)
	assert.Equal(t, shown.Host[2].Resource.CPU, shown.Host[3].Resource.CPU)

	status, body = call(http.MethodPut, "/os-hosts/sandstack", "2.1",
		`{"status":"Disable","maintenance_mode":"enable"}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"host":"sandstack","status":"disabled","maintenance_mode":"on_maintenance"}`, string(body))
	status, body = call(http.MethodGet, "/os-hosts/sandstack/reboot", "2.1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"host":"sandstack","power_action":"reboot"}`, string(body))

	for _, path := range []string{"/os-hosts/other", "/os-hosts/other/startup"} {
		status, body = call(http.MethodGet, path, "2.1", "")
		require.Equal(t, http.StatusNotFound, status, "%s", body)
		assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Host 'other' is not mapped to any cell"}}`,
			string(body))
	}
	for _, invalid := range []string{`{}`, `{"status":"on"}`, `{"status":"enable","other":1}`, ""} {
		status, body = call(http.MethodPut, "/os-hosts/sandstack", "2.1", invalid)
		assert.Equal(t, http.StatusBadRequest, status, "%s %s", invalid, body)
	}
	for _, path := range []string{"/os-hosts", "/os-hosts/sandstack", "/os-hosts/sandstack/shutdown"} {
		status, body = call(http.MethodGet, path, "2.43", "")
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L242-L325
func TestNovaDeleteComputeServices(t *testing.T) {
	call := hostAdminCall(t)
	const computeService = "/os-services/8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3"
	status, body := call(http.MethodPost, "/os-aggregates", "2.1", `{"aggregate":{"name":"a"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, body = call(http.MethodPost, "/os-aggregates/1/action", "2.1", `{"add_host":{"host":"sandstack"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)

	status, body = call(http.MethodDelete, computeService, "2.53", "")
	require.Equal(t, http.StatusConflict, status, "%s", body)
	assert.Contains(t, string(body), "hosting instances")
	status, body = call(http.MethodDelete, "/os-services/abc", "2.53", "")
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, body = call(http.MethodDelete, "/os-services/abc", "2.52", "")
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, body = call(http.MethodDelete, "/os-services/9", "2.1", "")
	require.Equal(t, http.StatusNotFound, status, "%s", body)
	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Service 9 not found."}}`, string(body))
	status, body = call(http.MethodDelete, "/os-services/2", "2.1", "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	status, body = call(http.MethodDelete, "/servers/"+fixtureServerID, "2.1", "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, body = call(http.MethodDelete, computeService, "2.53", "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	status, body = call(http.MethodGet, "/os-services", "2.1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotContains(t, string(body), "nova-compute")
	assert.NotContains(t, string(body), "nova-scheduler")
	status, body = call(http.MethodGet, "/os-aggregates/1", "2.1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"hosts":[]`)
	status, body = call(http.MethodGet, "/os-hypervisors", "2.53", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"hypervisors":[]}`, string(body))
	status, body = call(http.MethodGet, "/os-hosts/sandstack", "2.1", "")
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	status, body = call(http.MethodDelete, computeService, "2.53", "")
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/aggregates.py#L293-L327
func TestNovaAggregateImageCaching(t *testing.T) {
	call := hostAdminCall(t)
	status, body := call(http.MethodPost, "/os-aggregates", "2.1", `{"aggregate":{"name":"a"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	valid := `{"cache":[{"id":"` + hostAdminImage + `"}]}`
	tests := []struct {
		path, version, body string
		status              int
	}{
		{"/os-aggregates/1/images", "2.81", valid, http.StatusAccepted},
		{"/os-aggregates/1/images", "2.80", valid, http.StatusNotFound},
		{"/os-aggregates/9/images", "2.81", valid, http.StatusNotFound},
		{"/os-aggregates/x/images", "2.81", valid, http.StatusBadRequest},
		{"/os-aggregates/1/images", "2.81", `{"cache":[]}`, http.StatusBadRequest},
		{"/os-aggregates/1/images", "2.81", `{"cache":[{"id":"x"}]}`, http.StatusBadRequest},
		{"/os-aggregates/1/images", "2.81",
			`{"cache":[{"id":"` + hostAdminImage + `"},{"id":"` + hostAdminImage + `"}]}`, http.StatusBadRequest},
	}
	for _, test := range tests {
		status, body = call(http.MethodPost, test.path, test.version, test.body)

		assert.Equal(t, test.status, status, "%s %s %s", test.path, test.body, body)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/versionsV21.py
func TestNovaExtensionsAndVersionByID(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	get := func(path string) (int, []byte) {
		t.Helper()
		status, _, body := computeCall(t, instance, member, http.MethodGet, path, "")
		return status, body
	}

	status, body := get("/extensions/os-hosts")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"alias":"os-hosts"`)
	status, body = get("/extensions/unknown")
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	for id, current := range map[string]string{"v2.1": "CURRENT", "v2.0": "DEPRECATED"} {
		status, body = get("/versions/" + id)
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Contains(t, string(body), `"status":"`+current+`"`)
		assert.Contains(t, string(body), computePath+`/"`)
	}
	status, body = get("/versions/v3")
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

func TestGophercloudListsComputeExtensions(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	provider, err := openstack.NewClient(instance.URL + identityPath)
	require.NoError(t, err)
	provider.SetToken(member)
	client := &gophercloud.ServiceClient{
		ProviderClient: provider, Endpoint: instance.URL + computePath + "/", Type: "compute",
	}

	pages, err := extensions.List(client).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := extensions.ExtractExtensions(pages)
	require.NoError(t, err)
	shown, err := extensions.Get(t.Context(), client, "NMN").Extract()

	require.NoError(t, err)
	assert.Len(t, listed, 99)
	assert.Equal(t, "Multinic", shown.Name)
}
