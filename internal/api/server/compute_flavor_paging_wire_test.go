package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L212-L262
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py#L117-L139
func TestComputeFlavorPagingWire(t *testing.T) {
	instance := startServer(t, "")
	keepTwoFlavors(t, instance)
	member, projectID := primaryComputeToken(t, instance)
	list := func(version, path string) ([]string, []map[string]string) {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, member, version, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s: %s", path, body)
		var page struct {
			Flavors []struct {
				ID string `json:"id"`
			} `json:"flavors"`
			Links []map[string]string `json:"flavors_links"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		var ids []string
		for _, flavor := range page.Flavors {
			ids = append(ids, flavor.ID)
		}
		return ids, page.Links
	}

	for query, want := range map[string][]string{
		"sort_dir=desc":                         {"2", "1"},
		"sort_key=memory_mb&sort_dir=desc":      {"2", "1"},
		"sort_key=vcpus":                        {"1", "2"},
		"sort_key=vcpus&sort_dir=desc":          {"2", "1"},
		"sort_key=name&sort_key=memory_mb":      {"1", "2"},
		"marker=1":                              {"2"},
		"marker=2":                              nil,
		"limit=0":                               nil,
		"marker=1&minRam=4096":                  nil,
		"minRam=4096&minRam=%201_000%20":        {"2"},
		"is_public=bogus&unknown=1&name=absent": {"1", "2"},
	} {
		ids, _ := list("2.74", "/flavors?"+query)

		assert.Equal(t, want, ids, query)
	}

	ids, links := list("2.1", "/"+projectID+"/flavors/detail?limit=1&sort_dir=desc&unknown=1")
	assert.Equal(t, []string{"2"}, ids)
	assert.Equal(t, []map[string]string{{"rel": "next", "href": instance.URL + computePath + "/" + projectID +
		"/flavors/detail?limit=1&marker=2&sort_dir=desc"}}, links)

	for _, test := range []struct{ version, query, message string }{
		{"2.1", "marker=missing", "marker [missing] not found"},
		{"2.1", "marker=", "marker [] not found"},
		{"2.1", "minRam=much", "Invalid minRam filter [much]"},
		{"2.1", "minDisk=1.5", "Invalid minDisk filter [1.5]"},
		{"2.1", "limit=x", "Invalid input for query parameters limit. Value: x. 'x' does not match '^[0-9]*$'"},
		{"2.1", "sort_dir=up", "Invalid input for query parameters sort_dir. Value: up. 'up' is not one of " +
			"['asc', 'desc']"},
		{"2.75", "name=m1", "Additional properties are not allowed ('name' was unexpected)"},
	} {
		status, headers, body := computeVersionCall(t, instance, member, test.version, http.MethodGet,
			"/flavors?"+test.query, "")

		requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/flavors/requests.go#L18-L60
func TestGophercloudPagesFlavors(t *testing.T) {
	instance := startServer(t, "")
	keepTwoFlavors(t, instance)
	clients := newBootClients(t, instance)

	pages, err := flavors.ListDetail(clients.compute, flavors.ListOpts{
		Limit: 1, SortKey: "memory_mb", SortDir: "desc",
	}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := flavors.ExtractFlavors(pages)
	require.NoError(t, err)

	require.Len(t, listed, 2)
	assert.Equal(t, []string{"2", "1"}, []string{listed[0].ID, listed[1].ID})
}
