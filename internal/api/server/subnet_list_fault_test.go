package server_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/rbacpolicies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func subnetListFaultControl(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/subnets/unavailable-list"
}

type subnetListFaultFixture struct {
	client               *gophercloud.ServiceClient
	projectID, networkID string
	subnets              []subnets.Subnet
}

func createSubnetListFaultFixture(t *testing.T, provider *gophercloud.ProviderClient) subnetListFaultFixture {
	t.Helper()
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	parent, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "subnet retry parent"}).Extract()
	require.NoError(t, err)
	f := subnetListFaultFixture{client: client, projectID: tokenProjectID(t, provider), networkID: parent.ID}
	disabled := false
	for index, name := range []string{"bravo", "alpha"} {
		value, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
			NetworkID: parent.ID, Name: name, Description: "retry%2F+ metadata",
			CIDR: fmt.Sprintf("10.218.95.%d/29", index*8), IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
		}).Extract()
		require.NoError(t, err)
		f.subnets = append(f.subnets, *value)
	}
	return f
}

func assertSDKSubnetListUnavailable(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	assertNetworkListUnavailable(t, response.Actual, response.ResponseHeader, response.Body)
	ids := response.ResponseHeader.Values("X-Openstack-Request-Id")
	require.Len(t, ids, 1)
	assert.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, ids[0])
}

// The one-shot control is SandStack-specific; public failures use the common native body.
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L85-L87
// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/api_common.py#L486-L503
func TestGophercloudRetriesSubnetSelectionBeforeAllocatingPort(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	f := createSubnetListFaultFixture(t, primary)
	other, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	disabled := false
	opts := subnets.ListOpts{
		NetworkID: f.networkID, ProjectID: f.projectID, Description: "retry%2F+ metadata",
		IPVersion: 4, EnableDHCP: &disabled, SortKey: "name", SortDir: "asc", Limit: 1,
	}
	pages, err := subnets.List(f.client, opts).AllPages(t.Context())
	require.NoError(t, err)
	baseline, err := subnets.ExtractSubnets(pages)
	require.NoError(t, err)
	require.Len(t, baseline, 2)
	assert.Equal(t, []subnets.Subnet{f.subnets[1], f.subnets[0]}, baseline)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	arm := func(path string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	for range 2 {
		arm(subnetListFaultControl(f.projectID))
	}
	arm(networkListFaultControl(f.projectID))
	arm(portListFaultControl(f.projectID))
	_, err = networks.List(f.client, networks.ListOpts{}).AllPages(t.Context())
	assertSDKSubnetListUnavailable(t, err)
	_, err = ports.List(f.client, ports.ListOpts{}).AllPages(t.Context())
	assertSDKSubnetListUnavailable(t, err)
	_, err = networks.List(f.client, networks.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	_, err = ports.List(f.client, ports.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	metadata, err := subnets.Get(t.Context(), f.client, f.subnets[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.subnets[0], metadata)
	_, err = quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	foreignPages, err := subnets.List(other, opts).AllPages(t.Context())
	require.NoError(t, err)
	foreign, err := subnets.ExtractSubnets(foreignPages)
	require.NoError(t, err)
	assert.Empty(t, foreign)
	_, err = subnets.List(f.client, opts).AllPages(t.Context())
	assertSDKSubnetListUnavailable(t, err)
	// Retry explicitly with a fresh pager before using the selected subnet.
	pages, err = subnets.List(f.client, opts).AllPages(t.Context())
	require.NoError(t, err)
	recovered, err := subnets.ExtractSubnets(pages)
	require.NoError(t, err)
	require.Equal(t, baseline, recovered)
	selected := recovered[0]
	arm(subnetListFaultControl(f.projectID))
	created, err := ports.Create(t.Context(), f.client, ports.CreateOpts{
		NetworkID: f.networkID, FixedIPs: []ports.IP{{SubnetID: selected.ID}}, Name: "selected after retry",
	}).Extract()
	require.NoError(t, err)
	require.Len(t, created.FixedIPs, 1)
	assert.Equal(t, selected.ID, created.FixedIPs[0].SubnetID)
	require.NotEmpty(t, created.FixedIPs[0].IPAddress)
	prefix, err := netip.ParsePrefix(selected.CIDR)
	require.NoError(t, err)
	address, err := netip.ParseAddr(created.FixedIPs[0].IPAddress)
	require.NoError(t, err)
	assert.True(t, prefix.Contains(address))
	selectedRead, err := subnets.Get(t.Context(), f.client, selected.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &selected, selectedRead)
	portRead, err := ports.Get(t.Context(), f.client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created, portRead)
	_, err = quotas.GetDetail(t.Context(), f.client, f.projectID).Extract()
	require.NoError(t, err)
	_, err = subnets.List(f.client, opts).AllPages(t.Context())
	assertSDKSubnetListUnavailable(t, err)
	pages, err = subnets.List(f.client, opts).AllPages(t.Context())
	require.NoError(t, err)
	final, err := subnets.ExtractSubnets(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, final)
}

func TestSubnetListFaultControlsPreserveIgnoredAndSharedMarkerSemantics(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	private := createSubnetListFaultFixture(t, primary)
	target, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, secondary)
	sharedNetwork, err := networks.Create(t.Context(), private.client, networks.CreateOpts{Name: "shared subnet anchor"}).Extract()
	require.NoError(t, err)
	disabled := false
	shared, err := subnets.Create(t.Context(), private.client, subnets.CreateOpts{
		NetworkID: sharedNetwork.ID, CIDR: "10.218.96.0/29", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	_, err = rbacpolicies.Create(t.Context(), private.client, rbacpolicies.CreateOpts{
		ObjectType: "network", ObjectID: sharedNetwork.ID,
		TargetTenant: projectID, Action: rbacpolicies.ActionAccessShared,
	}).Extract()
	require.NoError(t, err)
	sharedRead, err := subnets.Get(t.Context(), target, shared.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, shared, sharedRead)
	_, err = subnets.Get(t.Context(), target, private.subnets[0].ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	encodedID := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	encoded := subnetListFaultControl(encodedID)
	doubled := subnetListFaultControl(fmt.Sprintf("%%25%02X%s", projectID[0], projectID[1:]))
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	auth := map[string]string{"X-Auth-Token": secondary.Token()}
	control := func(method, path string) {
		t.Helper()
		status, _, body := request(t, instance, method, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	healthy := func(query string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, subnetsPath+query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	unavailable := func(query string) {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, subnetsPath+query, "", auth)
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
		for _, path := range []string{doubled, subnetListFaultControl("unknown-project")} {
			status, _, body := request(t, instance, method, path, "", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
			assert.Equal(t, "Project not found\n", string(body))
		}
	}
	for _, test := range []struct {
		query, token string
		status       int
	}{
		{"", "", http.StatusUnauthorized}, {"", "invalid-token", http.StatusUnauthorized},
		{"?name=%88", secondary.Token(), http.StatusInternalServerError},
		{"?unknown_filter=x", secondary.Token(), http.StatusBadRequest},
		{"?ip_version=not-an-integer", secondary.Token(), http.StatusBadRequest},
		{"?enable_dhcp=maybe", secondary.Token(), http.StatusBadRequest},
		{"?sort_key=subnets&sort_dir=asc", secondary.Token(), http.StatusBadRequest},
		{"?limit=-1", secondary.Token(), http.StatusBadRequest},
	} {
		status, _, body := request(t, instance, http.MethodGet, subnetsPath+test.query, "",
			map[string]string{"X-Auth-Token": test.token})
		require.Equal(t, test.status, status, "%s", body)
	}
	// Missing or inaccessible subnet markers restart the page instead of failing.
	missing := "?limit=1&marker=" + missingNetworkMarker
	unavailable(missing)
	healthy(missing)
	for _, query := range []string{
		"?limit=1&marker=" + private.subnets[0].ID,
		"?limit=1&marker=" + shared.ID + "&name=filter-excludes-anchor",
		"?limit=0&marker=" + private.subnets[0].ID,
	} {
		control(http.MethodPut, encoded)
		unavailable(query)
		healthy(query)
	}
	control(http.MethodPut, encoded)
	emptyQuery := "?project_id=" + private.projectID + "&network_id=" + private.networkID
	unavailable(emptyQuery)
	status, _, body := request(t, instance, http.MethodGet, subnetsPath+emptyQuery, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"subnets":[]}`, string(body))
	control(http.MethodPut, encoded)
	for range 2 {
		control(http.MethodDelete, encoded)
	}
	healthy("")
	control(http.MethodPut, encoded)
	control(http.MethodPut, subnetListFaultControl(private.projectID))
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, old := range []string{primary.Token(), secondary.Token()} {
		status, _, body = request(t, instance, http.MethodGet, subnetsPath, "", map[string]string{"X-Auth-Token": old})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	createControlFixture(t, instance, secondFixtureBody)
	for _, provider := range []*gophercloud.ProviderClient{authenticate(t, instance), authenticateSecond(t, instance)} {
		client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
		require.NoError(t, err)
		_, err = subnets.List(client, subnets.ListOpts{}).AllPages(t.Context())
		require.NoError(t, err)
	}
}

func TestSubnetListFaultJournalCorrelatesPrivateResponseIDs(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, subnetListFaultControl(tokenProjectID(t, provider)), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	type observation struct {
		id     string
		status int
	}
	var observed []observation
	for _, expected := range []int{http.StatusServiceUnavailable, http.StatusOK} {
		status, headers, body := request(t, instance, http.MethodGet,
			subnetsPath+"?name=private-subnet-query-sentinel", "", map[string]string{"X-Auth-Token": provider.Token()})
		require.Equal(t, expected, status, "%s", body)
		ids := headers.Values("X-Openstack-Request-Id")
		require.Len(t, ids, 1)
		assert.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, ids[0])
		observed = append(observed, observation{ids[0], status})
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
		assert.NotContains(t, string(body), "private-subnet-query-sentinel")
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
		assert.Equal(t, subnetsPath, matches[0].Route)
		assert.Equal(t, expected.status, matches[0].Status)
		assert.Greater(t, matches[0].Sequence, previous)
		previous = matches[0].Sequence
	}
	assert.Equal(t, entries, journal(), "admin reads do not record themselves")
}
