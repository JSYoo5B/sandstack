package server_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/hypervisors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	hypervisorUUID        = "5f2e9a77-3c1d-4b8e-a0f4-6d7c8e9b1a2f"
	hypervisorServiceUUID = "8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3"
	hypervisorUsage       = `"hypervisor_type":"fake","hypervisor_version":1000,"host_ip":"127.0.0.1",` +
		`"vcpus":1000,"memory_mb":800000,"local_gb":600000,"vcpus_used":1,"memory_mb_used":1024,` +
		`"local_gb_used":1,"free_ram_mb":798976,"free_disk_gb":599999,"current_workload":0,` +
		`"running_vms":1,"disk_available_least":0`
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/fake.py#L507-L539
	hypervisorCPU = `{"arch":"x86_64","model":"Nehalem","vendor":"Intel","features":["pge","clflush"],` +
		`"topology":{"cores":1,"threads":1,"sockets":4}}`
	hypervisorCPUText = `"{\"arch\": \"x86_64\", \"model\": \"Nehalem\", \"vendor\": \"Intel\", ` +
		`\"features\": [\"pge\", \"clflush\"], \"topology\": {\"cores\": 1, \"threads\": 1, \"sockets\": 4}}"`
)

func hypervisorCall(t *testing.T, instance *httptest.Server, token, version, path string) (int, []byte) {
	t.Helper()
	status, headers, body := computeVersionCall(t, instance, token, version, http.MethodGet, path, "")
	requireJSON(t, headers)
	return status, body
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L51-L127
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L312-L388
func TestComputeHypervisorViewsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	listStatus, list := hypervisorCall(t, instance, admin, "2.1", "/os-hypervisors")
	showStatus, show := hypervisorCall(t, instance, admin, "2.27", "/os-hypervisors/1")
	cpuStatus, cpu := hypervisorCall(t, instance, admin, "2.28", "/os-hypervisors/detail")
	uuidStatus, uuid := hypervisorCall(t, instance, admin, "2.53", "/os-hypervisors/"+hypervisorUUID+"?with_servers=yes")
	plainStatus, plain := hypervisorCall(t, instance, admin, "2.82", "/os-hypervisors?with_servers=0")

	require.Equal(t, http.StatusOK, listStatus, "%s", list)
	assert.JSONEq(t,
		`{"hypervisors":[{"id":1,"hypervisor_hostname":"sandstack","state":"up","status":"enabled"}]}`,
		string(list))
	require.Equal(t, http.StatusOK, showStatus, "%s", show)
	assert.JSONEq(t, `{"hypervisor":{"id":1,"hypervisor_hostname":"sandstack","state":"up","status":"enabled",`+
		`"service":{"id":1,"host":"sandstack","disabled_reason":null},"cpu_info":`+hypervisorCPUText+`,`+hypervisorUsage+`}}`,
		string(show))
	require.Equal(t, http.StatusOK, cpuStatus, "%s", cpu)
	assert.JSONEq(t, `{"hypervisors":[{"id":1,"hypervisor_hostname":"sandstack","state":"up","status":"enabled",`+
		`"service":{"id":1,"host":"sandstack","disabled_reason":null},"cpu_info":`+hypervisorCPU+`,`+hypervisorUsage+`}]}`,
		string(cpu))
	require.Equal(t, http.StatusOK, uuidStatus, "%s", uuid)
	assert.JSONEq(t, `{"hypervisor":{"id":"`+hypervisorUUID+`","hypervisor_hostname":"sandstack",`+
		`"state":"up","status":"enabled","service":{"id":"`+hypervisorServiceUUID+`","host":"sandstack",`+
		`"disabled_reason":null},"cpu_info":`+hypervisorCPU+`,`+hypervisorUsage+`,`+
		`"servers":[{"name":"instance-00000001","uuid":"`+fixtureServerID+`"}]}}`,
		string(uuid))
	require.Equal(t, http.StatusOK, plainStatus, "%s", plain)
	assert.JSONEq(t, `{"hypervisors":[{"id":"`+hypervisorUUID+`","hypervisor_hostname":"sandstack",`+
		`"state":"up","status":"enabled"}]}`, string(plain))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L112-L124
func TestComputeHypervisorEmptyServersWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	status, _, body := computeVersionCall(t, instance, admin, "2.53", http.MethodDelete,
		"/servers/"+fixtureServerID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	omittedStatus, omitted := hypervisorCall(t, instance, admin, "2.74", "/os-hypervisors?with_servers=true")
	emptyStatus, empty := hypervisorCall(t, instance, admin, "2.75", "/os-hypervisors?with_servers=true")

	require.Equal(t, http.StatusOK, omittedStatus, "%s", omitted)
	assert.JSONEq(t, `{"hypervisors":[{"id":"`+hypervisorUUID+`","hypervisor_hostname":"sandstack",`+
		`"state":"up","status":"enabled"}]}`, string(omitted))
	require.Equal(t, http.StatusOK, emptyStatus, "%s", empty)
	assert.JSONEq(t, `{"hypervisors":[{"id":"`+hypervisorUUID+`","hypervisor_hostname":"sandstack",`+
		`"state":"up","status":"enabled","servers":[]}]}`, string(empty))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L138-L230
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L415-L445
func TestComputeHypervisorPagingWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	ignoredStatus, ignored := hypervisorCall(t, instance, admin, "2.32", "/os-hypervisors?limit=x&marker=x")
	pageStatus, page := hypervisorCall(t, instance, admin, "2.33", "/os-hypervisors?limit=1&limit=1")
	afterStatus, after := hypervisorCall(t, instance, admin, "2.33", "/os-hypervisors/detail?marker="+hypervisorUUID)
	zeroStatus, zero := hypervisorCall(t, instance, admin, "2.33", "/os-hypervisors?limit=0&other=1")
	missingStatus, missing := hypervisorCall(t, instance, admin, "2.53", "/os-hypervisors?marker=2")
	uuidPageStatus, uuidPage := hypervisorCall(t, instance, admin, "2.53", "/os-hypervisors/detail?limit=1")

	require.Equal(t, http.StatusOK, ignoredStatus, "%s", ignored)
	assert.NotContains(t, string(ignored), "hypervisors_links")
	require.Equal(t, http.StatusOK, pageStatus, "%s", page)
	assert.JSONEq(t, `{"hypervisors":[{"id":1,"hypervisor_hostname":"sandstack","state":"up",`+
		`"status":"enabled"}],"hypervisors_links":[{"rel":"next","href":"`+instance.URL+computePath+
		`/os-hypervisors?limit=1&marker=1"}]}`, string(page))
	require.Equal(t, http.StatusOK, afterStatus, "%s", after)
	assert.JSONEq(t, `{"hypervisors":[]}`, string(after))
	require.Equal(t, http.StatusOK, zeroStatus, "%s", zero)
	assert.JSONEq(t, `{"hypervisors":[]}`, string(zero))
	require.Equal(t, http.StatusBadRequest, missingStatus, "%s", missing)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"marker [2] not found"}}`, string(missing))
	require.Equal(t, http.StatusOK, uuidPageStatus, "%s", uuidPage)
	assert.Contains(t, string(uuidPage), `/os-hypervisors/detail?limit=1\u0026marker=`+hypervisorUUID)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/hypervisors.py#L19-L65
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L157-L180
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L281-L304
func TestComputeHypervisorQueryFaultsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for _, tc := range []struct {
		version, path string
		status        int
		message       string
	}{
		{"2.33", "/os-hypervisors?limit=-1", http.StatusBadRequest,
			"Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'"},
		{"2.53", "/os-hypervisors?limit=1&limit=2", http.StatusBadRequest,
			"Invalid input for query parameters limit. Value: ['1', '2']. ['1', '2'] is too long"},
		{"2.53", "/os-hypervisors?other=1&another=2", http.StatusBadRequest,
			"Additional properties are not allowed ('another', 'other' were unexpected)"},
		{"2.53", "/os-hypervisors?hypervisor_hostname_pattern=a%20b", http.StatusBadRequest,
			"Invalid input for query parameters hypervisor_hostname_pattern. Value: a b. " +
				"'a b' does not match '^[a-zA-Z0-9-._]*$'"},
		{"2.53", "/os-hypervisors/detail?hypervisor_hostname_pattern=sand&limit=1", http.StatusBadRequest,
			"Paging over hypervisors with the hypervisor_hostname_pattern query parameter is not supported."},
		{"2.53", "/os-hypervisors?hypervisor_hostname_pattern=nova", http.StatusNotFound,
			"No hypervisor matching 'nova' could be found."},
		{"2.53", "/os-hypervisors/1", http.StatusBadRequest, "Invalid uuid 1"},
		{"2.53", "/os-hypervisors/" + hypervisorUUID + "?limit=1", http.StatusBadRequest,
			"Additional properties are not allowed ('limit' was unexpected)"},
		{"2.52", "/os-hypervisors/" + hypervisorUUID, http.StatusNotFound,
			"Hypervisor with ID '" + hypervisorUUID + "' could not be found."},
		{"2.52", "/os-hypervisors/2", http.StatusNotFound, "Hypervisor with ID '2' could not be found."},
		{"2.53", "/os-hypervisors/sand/search", http.StatusNotFound, "The resource could not be found."},
		{"2.52", "/os-hypervisors/nova/servers", http.StatusNotFound,
			"No hypervisor matching 'nova' could be found."},
	} {
		status, body := hypervisorCall(t, instance, admin, tc.version, tc.path)

		require.Equal(t, tc.status, status, "%s %s", tc.path, body)
		kind := "badRequest"
		if tc.status == http.StatusNotFound {
			kind = "itemNotFound"
		}
		assert.JSONEq(t, `{"`+kind+`":{"code":`+strconv.Itoa(tc.status)+`,"message":"`+tc.message+`"}}`,
			string(body), tc.path)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L443-L553
func TestComputeHypervisorStatisticsAndSearchWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	statsStatus, stats := hypervisorCall(t, instance, admin, "2.82", "/os-hypervisors/statistics")
	searchStatus, search := hypervisorCall(t, instance, admin, "2.52", "/os-hypervisors/S_ND/search")
	serversStatus, servers := hypervisorCall(t, instance, admin, "2.1", "/os-hypervisors/stack/servers")

	require.Equal(t, http.StatusOK, statsStatus, "%s", stats)
	assert.JSONEq(t, `{"hypervisor_statistics":{"count":1,"vcpus":1000,"memory_mb":800000,"local_gb":600000,`+
		`"vcpus_used":1,"memory_mb_used":1024,"local_gb_used":1,"free_ram_mb":798976,"free_disk_gb":599999,`+
		`"current_workload":0,"running_vms":1,"disk_available_least":0}}`, string(stats))
	require.Equal(t, http.StatusOK, searchStatus, "%s", search)
	assert.JSONEq(t,
		`{"hypervisors":[{"id":1,"hypervisor_hostname":"sandstack","state":"up","status":"enabled"}]}`,
		string(search))
	require.Equal(t, http.StatusOK, serversStatus, "%s", servers)
	assert.JSONEq(t, `{"hypervisors":[{"id":1,"hypervisor_hostname":"sandstack","state":"up",`+
		`"status":"enabled","servers":[{"name":"instance-00000001","uuid":"`+fixtureServerID+`"}]}]}`,
		string(servers))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/hypervisors.py#L37-L124
func TestComputeHypervisorsRequireAdminWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	for path, rule := range map[string]string{
		"/os-hypervisors":                   "list",
		"/os-hypervisors/detail":            "list-detail",
		"/os-hypervisors/1":                 "show",
		"/os-hypervisors/statistics":        "statistics",
		"/os-hypervisors/sandstack/search":  "search",
		"/os-hypervisors/sandstack/servers": "servers",
	} {
		status, body := hypervisorCall(t, instance, member, "2.1", path)

		require.Equal(t, http.StatusForbidden, status, "%s %s", path, body)
		assert.JSONEq(t, `{"forbidden":{"code":403,"message":"Policy doesn't allow os_compute_api:os-hypervisors:`+
			rule+` to be performed."}}`, string(body), path)
	}
}

func TestGophercloudReadsHypervisors(t *testing.T) {
	instance := startServer(t, "")
	client := adminComputeClient(t, instance, "2.53")
	withServers := true

	pages, err := hypervisors.List(client, hypervisors.ListOpts{WithServers: &withServers}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := hypervisors.ExtractHypervisors(pages)
	require.NoError(t, err)
	shown, err := hypervisors.Get(t.Context(), client, hypervisorUUID).Extract()
	require.NoError(t, err)
	stats, err := hypervisors.GetStatistics(t.Context(), client).Extract()
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, hypervisorUUID, listed[0].ID)
	assert.Equal(t, "fake", listed[0].HypervisorType)
	assert.Equal(t, hypervisorServiceUUID, listed[0].Service.ID)
	require.NotNil(t, listed[0].Servers)
	assert.Equal(t, fixtureServerID, (*listed[0].Servers)[0].UUID)
	assert.Equal(t, 1, shown.RunningVMs)
	assert.Equal(t, 798976, shown.FreeRamMB)
	assert.Equal(t, 1, stats.Count)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L381-L442
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L491-L494
func TestComputeHypervisorUptimeWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member, _ := primaryComputeToken(t, instance)
	unsupported := `{"notImplemented":{"code":501,"message":"The requested functionality is not supported."}}`

	for _, tc := range []struct {
		token, version, path string
		status               int
		body                 string
	}{
		{admin, "2.1", "/os-hypervisors/1/uptime", http.StatusNotImplemented, unsupported},
		{admin, "2.83", "/os-hypervisors/" + hypervisorUUID + "/uptime", http.StatusNotImplemented, unsupported},
		{admin, "2.52", "/os-hypervisors/" + hypervisorUUID + "/uptime", http.StatusNotFound,
			`{"itemNotFound":{"code":404,"message":"Hypervisor with ID '` + hypervisorUUID + `' could not be found."}}`},
		{admin, "2.1", "/os-hypervisors/2/uptime", http.StatusNotFound,
			`{"itemNotFound":{"code":404,"message":"Hypervisor with ID '2' could not be found."}}`},
		{admin, "2.53", "/os-hypervisors/1/uptime", http.StatusBadRequest,
			`{"badRequest":{"code":400,"message":"Invalid uuid 1"}}`},
		{member, "2.53", "/os-hypervisors/1/uptime", http.StatusForbidden,
			`{"forbidden":{"code":403,"message":"Policy doesn't allow os_compute_api:os-hypervisors:uptime to be performed."}}`},
	} {
		status, body := hypervisorCall(t, instance, tc.token, tc.version, tc.path)

		require.Equal(t, tc.status, status, "%s %s", tc.path, body)
		assert.JSONEq(t, tc.body, string(body), tc.path)
	}
}

func TestGophercloudReportsUnsupportedHypervisorUptime(t *testing.T) {
	instance := startServer(t, "")
	client := adminComputeClient(t, instance, "2.53")

	_, err := hypervisors.GetUptime(t.Context(), client, hypervisorUUID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotImplemented), "%v", err)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L86-L112
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L381-L385
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L661-L667
func TestComputeHypervisorMicroversion288Wire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	detailKeys := []string{
		"id", "hypervisor_hostname", "state", "status", "hypervisor_type", "hypervisor_version", "host_ip",
		"service", "uptime",
	}

	status, body := hypervisorCall(t, instance, admin, "2.88", "/os-hypervisors/"+hypervisorUUID)

	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Hypervisor map[string]any `json:"hypervisor"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	assert.ElementsMatch(t, detailKeys, slices.Collect(maps.Keys(shown.Hypervisor)))
	assert.Nil(t, shown.Hypervisor["uptime"])

	status, body = hypervisorCall(t, instance, admin, "2.88", "/os-hypervisors/detail")

	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Hypervisors []map[string]any `json:"hypervisors"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Hypervisors, 1)
	assert.ElementsMatch(t, detailKeys, slices.Collect(maps.Keys(listed.Hypervisors[0])))

	for _, path := range []string{"/os-hypervisors/statistics", "/os-hypervisors/" + hypervisorUUID + "/uptime"} {
		status, body = hypervisorCall(t, instance, admin, "2.88", path)

		require.Equal(t, http.StatusNotFound, status, "%s %s", path, body)
		assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`,
			string(body), path)
	}
}

func TestGophercloudReadsHypervisorsAtMicroversion288(t *testing.T) {
	instance := startServer(t, "")
	client := adminComputeClient(t, instance, "2.88")

	shown, err := hypervisors.Get(t.Context(), client, hypervisorUUID).Extract()

	require.NoError(t, err)
	assert.Equal(t, hypervisorUUID, shown.ID)
	assert.Zero(t, shown.VCPUs)
}
