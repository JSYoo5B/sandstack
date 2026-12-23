package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servergroups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L175-L209
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_groups.py#L61-L72
func TestComputeServerGroupAllProjectsWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	otherAdmin := issueAdminToken(t, instance, "").ID
	create := func(token, name string) {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, "2.64", http.MethodPost, "/os-server-groups",
			`{"server_group":{"name":"`+name+`","policy":"affinity"}}`)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	names := func(token, query string) []string {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, "2.75", http.MethodGet,
			"/os-server-groups"+query, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed []string
		for _, group := range decodeComputeList(t, body, "server_groups") {
			listed = append(listed, string(group["name"]))
		}
		return listed
	}
	create(member, "mine")
	create(otherAdmin, "theirs")

	assert.Equal(t, []string{`"mine"`}, names(member, "?all_projects=True"))
	assert.Equal(t, []string{`"mine"`}, names(admin, ""))
	assert.Equal(t, []string{`"mine"`, `"theirs"`}, names(admin, "?all_projects=False"))
	assert.Equal(t, []string{`"theirs"`}, names(admin, "?all_projects&offset=1"))
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servergroups/requests.go#L9-L48
func TestGophercloudListsServerGroupsOfAllProjects(t *testing.T) {
	instance := startServer(t, "")
	client := adminComputeClient(t, instance, "2.64")
	_, projectID := primaryComputeToken(t, instance)
	_, err := servergroups.Create(t.Context(), client, servergroups.CreateOpts{
		Name: "theirs", Policy: "affinity",
	}).Extract()
	require.NoError(t, err)
	client.ProviderClient.TokenID = computeRoleToken(t, instance, projectID, "admin")
	count := func(opts servergroups.ListOpts) int {
		t.Helper()
		pages, err := servergroups.List(client, opts).AllPages(t.Context())
		require.NoError(t, err)
		groups, err := servergroups.ExtractServerGroups(pages)
		require.NoError(t, err)
		return len(groups)
	}

	assert.Zero(t, count(servergroups.ListOpts{}))
	assert.Equal(t, 1, count(servergroups.ListOpts{AllProjects: true}))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_groups.py
func TestComputeServerGroupListPagingFaultWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	for query, message := range map[string]string{
		"?limit=x":   "Invalid input for query parameters limit. Value: x. 'x' does not match '^[0-9]*$'",
		"?offset=-1": "Invalid input for query parameters offset. Value: -1. '-1' does not match '^[0-9]*$'",
		"?limit=":    "Invalid input for query parameters limit. Value: . '' should be non-empty",
	} {
		status, headers, body := computeVersionCall(t, instance, member, "2.64", http.MethodGet,
			"/os-server-groups"+query, "")

		requireNovaMessage(t, http.StatusBadRequest, "badRequest", message, status, headers, body)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance_group.py#L42-L50
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L816-L823
func TestComputeAdminBootsIntoServerGroupOfAnotherProject(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	otherAdmin := issueAdminToken(t, instance, "").ID
	status, _, body := computeVersionCall(t, instance, otherAdmin, "2.64", http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"theirs","policy":"anti-affinity"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var created struct {
		Group struct {
			ID string `json:"id"`
		} `json:"server_group"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	boot := func(token string) (int, []byte) {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, "2.100", http.MethodPost, "/servers",
			`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":"none"},`+
				`"os:scheduler_hints":{"group":"`+created.Group.ID+`"}}`)
		return status, body
	}
	type booted struct {
		Status string              `json:"status"`
		Groups []string            `json:"server_groups"`
		Hints  map[string][]string `json:"scheduler_hints"`
	}
	show := func(token, serverID string) booted {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, "2.100", http.MethodGet, "/servers/"+serverID, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var decoded struct {
			Server booted `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &decoded))
		return decoded.Server
	}
	bootedID := func(body []byte) string {
		t.Helper()
		var booted struct {
			Server struct {
				ID string `json:"id"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &booted))
		return booted.Server.ID
	}

	refused, refusal := boot(member)
	accepted, first := boot(admin)
	require.Equal(t, http.StatusAccepted, accepted, "%s", first)
	accepted, second := boot(admin)
	require.Equal(t, http.StatusAccepted, accepted, "%s", second)

	assert.Equal(t, http.StatusBadRequest, refused, "%s", refusal)
	assert.Equal(t, []string{created.Group.ID}, show(admin, bootedID(first)).Groups)
	assert.Equal(t, []string{created.Group.ID}, show(admin, bootedID(first)).Hints["group"])
	assert.Equal(t, "ERROR", show(admin, bootedID(second)).Status)
	assert.Empty(t, show(member, bootedID(first)).Groups)
	assert.NotContains(t, show(member, bootedID(first)).Hints, "group")
}
