package server_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const portListFaultTag = "retry%2F+"

func portListFaultControl(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/ports/unavailable-list"
}

type portListFaultFixture struct {
	client                         *gophercloud.ServiceClient
	projectID, networkID, subnetID string
	ports                          []ports.Port
}

func createPortListFaultFixture(t *testing.T, provider *gophercloud.ProviderClient) portListFaultFixture {
	t.Helper()
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	parent, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "port retry parent"}).Extract()
	require.NoError(t, err)
	disabled := false
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.94.0/29", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	f := portListFaultFixture{
		client: client, projectID: tokenProjectID(t, provider), networkID: parent.ID, subnetID: subnet.ID,
	}
	for _, name := range []string{"bravo", "alpha"} {
		created, err := ports.Create(t.Context(), client, ports.CreateOpts{
			NetworkID: parent.ID, Name: name, Description: "list%2F+ metadata",
		}).Extract()
		require.NoError(t, err)
		_, err = attributestags.ReplaceAll(t.Context(), client, "ports", created.ID,
			attributestags.ReplaceAllOpts{Tags: []string{portListFaultTag}}).Extract()
		require.NoError(t, err)
		current, err := ports.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		f.ports = append(f.ports, *current)
	}
	return f
}

func assertSDKPortListUnavailable(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	assertNetworkListUnavailable(t, response.Actual, response.ResponseHeader, response.Body)
	ids := response.ResponseHeader.Values("X-Openstack-Request-Id")
	require.Len(t, ids, 1)
	assert.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, ids[0])
}

// The one-shot controls are SandStack-specific. Ports retain the common native fault body.
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L85-L87
// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/api_common.py#L486-L503
func TestGophercloudRetriesNameSortedPortPagesAfterIndependentListFailure(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	f := createPortListFaultFixture(t, primary)
	other, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	compute, err := openstack.NewComputeV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	interfaces := listInterfaces(t, compute, fixtureServerID)
	up := true
	opts := ports.ListOpts{
		NetworkID: f.networkID, ProjectID: f.projectID, Description: "list%2F+ metadata",
		Status: "DOWN", AdminStateUp: &up, Tags: portListFaultTag,
		FixedIPs: []ports.FixedIPOpts{{SubnetID: f.subnetID}}, SortKey: "name", SortDir: "asc", Limit: 1,
	}
	pages, err := ports.List(f.client, opts).AllPages(t.Context())
	require.NoError(t, err)
	baseline, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	require.Len(t, baseline, 2)
	assert.Equal(t, []ports.Port{f.ports[1], f.ports[0]}, baseline)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	arm := func(path string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	for range 2 {
		arm(portListFaultControl(f.projectID))
	}
	arm(networkListFaultControl(f.projectID))
	_, err = networks.List(f.client, networks.ListOpts{}).AllPages(t.Context())
	assertSDKPortListUnavailable(t, err)
	_, err = networks.List(f.client, networks.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	metadata, err := ports.Get(t.Context(), f.client, f.ports[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.ports[0], metadata)
	_, err = quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	assert.Equal(t, interfaces, listInterfaces(t, compute, fixtureServerID))
	otherPages, err := ports.List(other, opts).AllPages(t.Context())
	require.NoError(t, err)
	foreign, err := ports.ExtractPorts(otherPages)
	require.NoError(t, err)
	assert.Empty(t, foreign)
	_, err = ports.List(f.client, opts).AllPages(t.Context())
	assertSDKPortListUnavailable(t, err)
	// Retry explicitly using a new pager, preserving the complete fixed-IP models.
	pages, err = ports.List(f.client, opts).AllPages(t.Context())
	require.NoError(t, err)
	recovered, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
	pages, err = ports.List(f.client, opts).AllPages(t.Context())
	require.NoError(t, err)
	repeated, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, repeated)
	arm(networkListFaultControl(f.projectID))
	_, err = ports.List(f.client, opts).AllPages(t.Context())
	require.NoError(t, err)
	_, err = networks.List(f.client, networks.ListOpts{}).AllPages(t.Context())
	assertSDKPortListUnavailable(t, err)
	_, err = networks.List(f.client, networks.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
}

func TestPortListFaultControlsPreserveOwnerMarkerValidationAndReset(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	foreign, own := createPortListFaultFixture(t, primary), createPortListFaultFixture(t, secondary)
	_, err := rbacpolicies.Create(t.Context(), foreign.client, rbacpolicies.CreateOpts{
		ObjectType: "network", ObjectID: foreign.networkID,
		TargetTenant: own.projectID, Action: rbacpolicies.ActionAccessShared,
	}).Extract()
	require.NoError(t, err)
	shared, err := networks.Get(t.Context(), own.client, foreign.networkID).Extract()
	require.NoError(t, err)
	require.True(t, shared.Shared)
	encodedID := fmt.Sprintf("%%%02X%s", own.projectID[0], own.projectID[1:])
	encoded := portListFaultControl(encodedID)
	doubled := portListFaultControl(fmt.Sprintf("%%25%02X%s", own.projectID[0], own.projectID[1:]))
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	auth := map[string]string{"X-Auth-Token": secondary.Token()}
	control := func(method, path string) {
		t.Helper()
		status, _, body := request(t, instance, method, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	healthy := func(query string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, portsPath+query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	unavailable := func(query string) {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, portsPath+query, "", auth)
		assertNetworkListUnavailable(t, status, headers, body)
	}
	unauthorized := func(method, mode string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, instance.URL+encoded, nil)
		require.NoError(t, err)
		if mode == "wrong" {
			req.Header.Set("X-SandStack-Admin-Token", primary.Token())
		}
		if mode == "duplicate" {
			req.Header.Add("X-SandStack-Admin-Token", adminToken)
			req.Header.Add("X-SandStack-Admin-Token", adminToken)
		}
		response, err := instance.Client().Do(req)
		require.NoError(t, err)
		data, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.Equal(t, http.StatusUnauthorized, response.StatusCode, "%s", data)
	}
	for _, mode := range []string{"missing", "wrong", "duplicate"} {
		unauthorized(http.MethodPut, mode)
	}
	healthy("")
	for range 2 {
		control(http.MethodPut, encoded)
	}
	for _, mode := range []string{"missing", "wrong", "duplicate"} {
		unauthorized(http.MethodDelete, mode)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, path := range []string{doubled, portListFaultControl("unknown-project")} {
			status, _, body := request(t, instance, method, path, "", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
			assert.Equal(t, "Project not found\n", string(body))
		}
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, test := range []struct {
		query, token string
		status       int
	}{
		{"", "", http.StatusUnauthorized}, {"", "invalid-token", http.StatusUnauthorized},
		{"", unscoped.Token(), http.StatusForbidden},
		{"?name=%zz", secondary.Token(), http.StatusBadRequest},
		{"?unknown_filter=x", secondary.Token(), http.StatusBadRequest},
		{"?fixed_ips=unknown_key=bad", secondary.Token(), http.StatusBadRequest},
		{"?sort_key=subnets&sort_dir=asc", secondary.Token(), http.StatusBadRequest},
		{"?admin_state_up=maybe", secondary.Token(), http.StatusBadRequest},
		{"?limit=-1", secondary.Token(), http.StatusBadRequest},
		{"?limit=1&marker=" + missingNetworkMarker, secondary.Token(), http.StatusNotFound},
		{"?limit=1&marker=" + foreign.ports[0].ID, secondary.Token(), http.StatusNotFound},
	} {
		status, _, body := request(t, instance, http.MethodGet, portsPath+test.query, "",
			map[string]string{"X-Auth-Token": test.token})
		require.Equal(t, test.status, status, "%s", body)
	}
	// A visible network does not make the other project's port a valid marker.
	// An owned marker remains valid even when excluded by the name filter.
	ownedAnchor := "?limit=1&marker=" + own.ports[0].ID + "&name=filter-excludes-anchor"
	unavailable(ownedAnchor)
	healthy(ownedAnchor)
	control(http.MethodPut, encoded)
	ignoredMarker := "?limit=0&marker=" + foreign.ports[0].ID + "&page_reverse=anything"
	unavailable(ignoredMarker)
	healthy(ignoredMarker)
	control(http.MethodPut, encoded)
	emptyQuery := "?project_id=" + foreign.projectID
	unavailable(emptyQuery)
	status, _, body := request(t, instance, http.MethodGet, portsPath+emptyQuery, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"ports":[]}`, string(body))
	control(http.MethodPut, encoded)
	for range 2 {
		control(http.MethodDelete, encoded)
	}
	healthy("")
	control(http.MethodPut, encoded)
	control(http.MethodPut, portListFaultControl(foreign.projectID))
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, old := range []string{primary.Token(), secondary.Token()} {
		status, _, body = request(t, instance, http.MethodGet, portsPath, "", map[string]string{"X-Auth-Token": old})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	createControlFixture(t, instance, secondFixtureBody)
	for _, provider := range []*gophercloud.ProviderClient{authenticate(t, instance), authenticateSecond(t, instance)} {
		client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
		require.NoError(t, err)
		_, err = ports.List(client, ports.ListOpts{}).AllPages(t.Context())
		require.NoError(t, err)
	}
}

func TestPortListFaultJournalCorrelatesPrivateResponseIDs(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, portListFaultControl(tokenProjectID(t, provider)), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	type observation struct {
		id     string
		status int
	}
	var observed []observation
	for _, expected := range []int{http.StatusServiceUnavailable, http.StatusOK} {
		status, headers, body := request(t, instance, http.MethodGet,
			portsPath+"?name=private-port-query-sentinel", "", map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, expected, status, "%s", body)
		values := headers.Values("X-Openstack-Request-Id")
		require.Len(t, values, 1)
		assert.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, values[0])
		observed = append(observed, observation{values[0], status})
	}
	assert.NotEqual(t, observed[0].id, observed[1].id)
	type entry struct {
		Sequence  uint64 `json:"sequence"`
		Method    string `json:"method"`
		Route     string `json:"route"`
		Status    int    `json:"status"`
		RequestID string `json:"request_id"`
	}
	journal := func() []entry {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, "/_sandstack/requests", "", admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.NotContains(t, string(body), "private-port-query-sentinel")
		assert.NotContains(t, string(body), provider.Token())
		assert.NotContains(t, string(body), "/_sandstack/")
		var response struct {
			Requests []entry `json:"requests"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.Requests
	}
	entries := journal()
	var previous uint64
	for _, expected := range observed {
		var matches []entry
		for _, actual := range entries {
			if actual.RequestID == expected.id {
				matches = append(matches, actual)
			}
		}
		require.Len(t, matches, 1)
		assert.Equal(t, http.MethodGet, matches[0].Method)
		assert.Equal(t, portsPath, matches[0].Route)
		assert.Equal(t, expected.status, matches[0].Status)
		assert.Greater(t, matches[0].Sequence, previous)
		previous = matches[0].Sequence
	}
	assert.Equal(t, entries, journal(), "admin reads do not record themselves")
}
