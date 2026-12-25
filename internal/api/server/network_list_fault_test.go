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
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkListFaultControl(projectID string) string {
	return "/_sandstack/network/projects/" + projectID + "/unavailable-list"
}

func assertNetworkListUnavailable(t *testing.T, status int, headers http.Header, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	requireJSON(t, headers)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Empty(t, headers.Get("Retry-After"))
	assert.Empty(t, headers.Get("WWW-Authenticate"))
	assert.JSONEq(t, `{"NeutronError":{"type":"ServiceUnavailable",`+
		`"message":"The service is unavailable.","detail":""}}`, string(body))
}

// The one-shot control is SandStack-specific; its public error follows the native fault mapping.
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L85-L87
// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/api_common.py#L486-L503
func TestGophercloudRetriesFilteredNetworkPagesAfterOneProjectListFailure(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewNetworkV2(primary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	other, err := openstack.NewNetworkV2(secondary, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := tokenProjectID(t, primary)
	const literalTag = "retry%2F+"
	var created []networks.Network
	for range 2 {
		value, err := networks.Create(t.Context(), client, networks.CreateOpts{
			Name: "list retry", Description: "list%2F+ metadata",
		}).Extract()
		require.NoError(t, err)
		_, err = attributestags.ReplaceAll(t.Context(), client, "networks", value.ID,
			attributestags.ReplaceAllOpts{Tags: []string{literalTag}}).Extract()
		require.NoError(t, err)
		current, err := networks.Get(t.Context(), client, value.ID).Extract()
		require.NoError(t, err)
		created = append(created, *current)
	}
	up := true
	opts := networks.ListOpts{
		ProjectID: projectID, Name: "list retry", Description: "list%2F+ metadata",
		AdminStateUp: &up, Status: "ACTIVE", Tags: literalTag, Limit: 1,
	}
	pages, err := networks.List(client, opts).AllPages(t.Context())
	require.NoError(t, err)
	baseline, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	require.Len(t, baseline, 2)
	assert.ElementsMatch(t, created, baseline)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for range 2 {
		status, _, body := request(t, instance, http.MethodPut, networkListFaultControl(projectID), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	metadata, err := networks.Get(t.Context(), client, created[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &created[0], metadata)
	_, err = quotas.GetDetail(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	otherPages, err := networks.List(other, opts).AllPages(t.Context())
	require.NoError(t, err)
	foreign, err := networks.ExtractNetworks(otherPages)
	require.NoError(t, err)
	assert.Empty(t, foreign)
	_, err = networks.List(client, opts).AllPages(t.Context())
	require.Error(t, err)
	var failure gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &failure)
	assertNetworkListUnavailable(t, failure.Actual, failure.ResponseHeader, failure.Body)
	// Explicitly retry with a fresh pager and the same filters and page size.
	pages, err = networks.List(client, opts).AllPages(t.Context())
	require.NoError(t, err)
	recovered, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
	pages, err = networks.List(client, opts).AllPages(t.Context())
	require.NoError(t, err)
	repeated, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	assert.Equal(t, baseline, repeated, "two arms retain exactly one pending failure")
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+created[0].ID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = networks.List(client, opts).AllPages(t.Context())
	require.NoError(t, err)
	_, err = networks.Get(t.Context(), client, created[0].ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	metadata, err = networks.Get(t.Context(), client, created[0].ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &created[0], metadata)
}

func TestNetworkListFaultControlsPreserveValidationCancellationAndReset(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	secondaryID := tokenProjectID(t, secondary)
	encodedID := fmt.Sprintf("%%%02X%s", secondaryID[0], secondaryID[1:])
	encoded := networkListFaultControl(encodedID)
	doubled := networkListFaultControl(fmt.Sprintf("%%25%02X%s", secondaryID[0], secondaryID[1:]))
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
		status, headers, body := request(t, instance, http.MethodGet, networksPath+query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
	}
	unavailable := func(query string) {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, networksPath+query, "", auth)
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
		body, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.Equal(t, http.StatusUnauthorized, response.StatusCode, "%s", body)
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
		for _, path := range []string{doubled, networkListFaultControl("unknown-project")} {
			status, _, body := request(t, instance, method, path, "", admin)
			require.Equal(t, http.StatusNotFound, status, "%s", body)
			assert.Equal(t, "Project not found\n", string(body))
		}
	}
	for _, test := range []struct {
		query, token string
		status       int
	}{
		{"", "", http.StatusUnauthorized},
		{"", "invalid-token", http.StatusUnauthorized},
		{"?name=%88", secondary.Token(), http.StatusInternalServerError},
		{"?unknown_filter=x", secondary.Token(), http.StatusBadRequest},
		{"?sort_key=subnets&sort_dir=asc", secondary.Token(), http.StatusBadRequest},
		{"?shared=maybe", secondary.Token(), http.StatusBadRequest},
		{"?limit=-1", secondary.Token(), http.StatusBadRequest},
		{"?limit=1&marker=" + missingNetworkMarker, secondary.Token(), http.StatusNotFound},
		{"?limit=1&marker=" + fixtureNetworkID, secondary.Token(), http.StatusNotFound},
	} {
		status, _, body := request(t, instance, http.MethodGet, networksPath+test.query, "",
			map[string]string{"X-Auth-Token": test.token})
		require.Equal(t, test.status, status, "%s", body)
	}
	// Unscoped network discovery remains allowed for the external network and
	// does not consume a configured project's pending failure.
	unscoped := unscopedNetworkClient(t, instance.URL)
	pages, err := networks.List(unscoped, networks.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	visible, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	require.Len(t, visible, 1)
	assert.Equal(t, externalNetworkID, visible[0].ID)
	unavailable("?limit=0&marker=" + fixtureNetworkID)
	healthy("?limit=0&marker=" + fixtureNetworkID)
	control(http.MethodPut, encoded)
	emptyQuery := "?project_id=" + tokenProjectID(t, primary)
	unavailable(emptyQuery)
	status, _, body := request(t, instance, http.MethodGet, networksPath+emptyQuery, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"networks":[]}`, string(body))
	control(http.MethodPut, encoded)
	for range 2 {
		control(http.MethodDelete, encoded)
	}
	healthy("")
	control(http.MethodPut, encoded)
	control(http.MethodPut, networkListFaultControl(tokenProjectID(t, primary)))
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, old := range []string{primary.Token(), secondary.Token()} {
		status, _, body = request(t, instance, http.MethodGet, networksPath, "", map[string]string{"X-Auth-Token": old})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	createControlFixture(t, instance, secondFixtureBody)
	for _, provider := range []*gophercloud.ProviderClient{authenticate(t, instance), authenticateSecond(t, instance)} {
		client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
		require.NoError(t, err)
		_, err = networks.List(client, networks.ListOpts{}).AllPages(t.Context())
		require.NoError(t, err)
	}
}

func TestNetworkListFaultJournalCorrelatesPrivateResponseIDs(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := networkListFaultControl(tokenProjectID(t, provider))
	status, _, body := request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	type observation struct {
		id     string
		status int
	}
	var observed []observation
	for _, expected := range []int{http.StatusServiceUnavailable, http.StatusOK} {
		status, headers, body := request(t, instance, http.MethodGet,
			networksPath+"?name=private-list-query-sentinel", "", map[string]string{"X-Auth-Token": provider.Token()})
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
		assert.NotContains(t, string(body), "private-list-query-sentinel")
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
		assert.Equal(t, networksPath, matches[0].Route)
		assert.Equal(t, expected.status, matches[0].Status)
		assert.Greater(t, matches[0].Sequence, previous)
		previous = matches[0].Sequence
	}
	assert.Equal(t, entries, journal(), "admin reads do not record themselves")
}
