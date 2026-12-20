package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var novaServiceTimePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{6}$`)

func listComputeServices(t *testing.T, token, version, query string, instance *httptest.Server) (int, http.Header, []byte) {
	t.Helper()
	return request(t, instance, http.MethodGet, computePath+"/os-services"+query, "",
		map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "compute " + version})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L54-L125
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/services.py#L84-L116
func TestNovaComputeServicesListByMicroversion(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	tests := []struct {
		version string
		ids     []any
		forced  bool
	}{
		{"2.1", []any{1.0, 2.0, 3.0}, false},
		{"2.11", []any{1.0, 2.0, 3.0}, true},
		{"2.53", []any{
			"8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3",
			"1f0b9a3c-6c1e-4f43-9b1e-6a1c0b6f3a02",
			"1f0b9a3c-6c1e-4f43-9b1e-6a1c0b6f3a03",
		}, true},
	}
	for _, test := range tests {
		t.Run(test.version, func(t *testing.T) {
			status, headers, body := listComputeServices(t, admin, test.version, "", instance)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var listed struct {
				Services []map[string]any `json:"services"`
			}
			require.NoError(t, json.Unmarshal(body, &listed))
			require.Len(t, listed.Services, 3)
			binaries := []string{"nova-compute", "nova-scheduler", "nova-conductor"}
			zones := []string{"nova", "internal", "internal"}
			for i, service := range listed.Services {
				assert.Regexp(t, novaServiceTimePattern, service["updated_at"])
				delete(service, "updated_at")
				want := map[string]any{
					"binary": binaries[i], "host": "sandstack", "id": test.ids[i], "zone": zones[i],
					"status": "enabled", "state": "up", "disabled_reason": nil,
				}
				if test.forced {
					want["forced_down"] = false
				}
				assert.Equal(t, want, service)
			}
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L54-L78
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/services.py#L71-L82
func TestNovaComputeServicesFilterAndValidateQuery(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	binaries := func(query, version string) []string {
		t.Helper()
		status, _, body := listComputeServices(t, admin, version, query, instance)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Services []struct {
				Binary string `json:"binary"`
			} `json:"services"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		names := make([]string, len(listed.Services))
		for i, service := range listed.Services {
			names[i] = service.Binary
		}
		return names
	}

	assert.Equal(t, []string{"nova-compute"}, binaries("?binary=nova-compute", "2.1"))
	assert.Equal(t, []string{"nova-conductor"}, binaries("?binary=nova-compute&binary=nova-conductor", "2.75"))
	assert.Equal(t, []string{}, binaries("?host=other", "2.1"))
	assert.Equal(t, []string{"nova-compute", "nova-scheduler", "nova-conductor"},
		binaries("?host=&binary=&other=1", "2.74"))
	status, headers, body := listComputeServices(t, admin, "2.75", "?other=1", instance)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":`+
		`"Additional properties are not allowed ('other' was unexpected)"}}`, string(body))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/services.py#L38-L49
func TestNovaComputeServicesListRequiresAdmin(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	status, headers, body := listComputeServices(t, member, "2.1", "", instance)
	strictStatus, strictHeaders, strictBody := listComputeServices(t, member, "2.75", "?other=1", instance)

	requireNovaPolicyRefusal(t, "os_compute_api:os-services:list", status, headers, body)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", strictStatus, strictHeaders, strictBody)
}

func TestGophercloudListsComputeServices(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	provider, err := openstack.NewClient(instance.URL + identityPath)
	require.NoError(t, err)
	provider.SetToken(computeRoleToken(t, instance, projectID, "admin"))
	client := &gophercloud.ServiceClient{
		ProviderClient: provider, Endpoint: instance.URL + computePath + "/", Type: "compute", Microversion: "2.53",
	}

	pages, err := services.List(client, services.ListOpts{Binary: "nova-compute"}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := services.ExtractServices(pages)

	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3", listed[0].ID)
	assert.Equal(t, "nova-compute", listed[0].Binary)
	assert.Equal(t, "sandstack", listed[0].Host)
	assert.Equal(t, "nova", listed[0].Zone)
	assert.Equal(t, "up", listed[0].State)
	assert.Equal(t, "enabled", listed[0].Status)
	assert.False(t, listed[0].UpdatedAt.IsZero())
}

func TestNovaComputeServiceChangesAreNotServed(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := map[string]string{"X-Auth-Token": computeRoleToken(t, instance, projectID, "admin")}

	disable, _, disabled := request(t, instance, http.MethodPut, computePath+"/os-services/disable",
		`{"host":"sandstack","binary":"nova-compute"}`, admin)
	update, _, updated := request(t, instance, http.MethodPut,
		computePath+"/os-services/8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3", `{"status":"disabled"}`, admin)
	remove, _, removed := request(t, instance, http.MethodDelete, computePath+"/os-services/1", "", admin)

	assert.Equal(t, http.StatusNotFound, disable, "%s", disabled)
	assert.Equal(t, http.StatusNotFound, update, "%s", updated)
	assert.Equal(t, http.StatusNotFound, remove, "%s", removed)
}
