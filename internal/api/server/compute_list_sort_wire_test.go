package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L192-L330
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L596-L733
func TestNovaServerListParameterWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	call := func(token, version, query string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, version, http.MethodGet, "/servers?"+query, "")
	}

	for _, query := range []string{
		"unknown=1&deleted=False", "deleted=true&host=elsewhere&_private=1&metadata=x",
		"sort_key=memory_mb&sort_dir=sideways",
		"sort_key=display_name&sort_key=created_at&sort_dir=asc", "status=SHUTOFF&status=ACTIVE&status=bogus",
	} {
		status, _, body := call(member, "2.1", query)

		require.Equal(t, http.StatusOK, status, "%s: %s", query, body)
		assert.Len(t, decodeComputeList(t, body, "servers"), 1, query)
	}

	for _, test := range []struct {
		token, version, query string
		code                  int
		kind, message         string
	}{
		{admin, "2.1", "_private=1", 400, "badRequest", "Invalid filter field: _private."},
		{admin, "2.75", "metadata=x", 400, "badRequest", "Invalid filter field: metadata."},
		{member, "2.75", "unknown=1", 400, "badRequest",
			"Additional properties are not allowed ('unknown' was unexpected)"},
		{admin, "2.1", "reservation_id=r-x", 400, "badRequest", "The server list filter reservation_id is not supported."},
		{member, "2.1", "status=bogus&limit=x", 400, "badRequest",
			"Invalid input for query parameters limit. Value: x. 'x' does not match '^[0-9]*$'"},
		{member, "2.1", "status=DELETED", 403, "forbidden", "Only administrators may list deleted instances"},
		{member, "2.1", "sort_key=host", 403, "forbidden", "Only administrators can sort servers by host"},
		{member, "2.1", "sort_key=uuid&sort_dir=up", 400, "badRequest",
			"Invalid input received: Unknown sort direction, must be 'desc' or 'asc'"},
		{member, "2.1", "sort_dir=asc&sort_dir=asc", 400, "badRequest",
			"Invalid input received: Sort direction size exceeds sort key size"},
	} {
		status, headers, body := call(test.token, test.version, test.query)

		requireNovaMessage(t, test.code, test.kind, test.message, status, headers, body)
	}

	status, headers, body := call(member, "2.75", "sort_key=memory_mb")
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L143-L173
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L13-L80
func TestGophercloudSortsServers(t *testing.T) {
	instance := startServer(t, "")
	client := adminComputeClient(t, instance, "2.37")
	client.ProviderClient.TokenID, _ = primaryComputeToken(t, instance)
	ctx := t.Context()
	fixture, err := servers.Get(ctx, client, fixtureServerID).Extract()
	require.NoError(t, err)
	for _, name := range []string{"aaa", "zzz"} {
		_, err := servers.Create(ctx, client, servers.CreateOpts{
			Name: name, FlavorRef: "1", ImageRef: fixtureImageID, Networks: "none",
		}, nil).Extract()
		require.NoError(t, err)
	}
	names := func(query url.Values) []string {
		t.Helper()
		pages, err := servers.List(client, sortQuery(query.Encode())).AllPages(ctx)
		require.NoError(t, err)
		listed, err := servers.ExtractServers(pages)
		require.NoError(t, err)
		result := make([]string, len(listed))
		for i, server := range listed {
			result[i] = server.Name
		}
		return result
	}

	ascending := names(url.Values{"sort_key": {"display_name"}, "sort_dir": {"asc"}, "limit": {"2"}})
	descending := names(url.Values{"sort_key": {"display_name"}})

	assert.Equal(t, []string{"aaa", fixture.Name, "zzz"}, ascending)
	assert.Equal(t, []string{"zzz", fixture.Name, "aaa"}, descending)
}

type sortQuery string

func (q sortQuery) ToServerListQuery() (string, error) {
	return "?" + string(q), nil
}
