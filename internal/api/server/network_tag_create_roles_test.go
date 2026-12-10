package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each role gets a distinct actual user; call once per role per server instance.
func newTagCreateRoleClient(
	t *testing.T, instance *httptest.Server, projectID, roleName string,
) *gophercloud.ServiceClient {
	t.Helper()
	admin := domainAdminClient(t, instance, false)
	user, err := users.Create(t.Context(), admin, users.CreateOpts{
		Name: "tag-create-" + roleName, DomainID: "default", Password: grantUserPassword,
	}).Extract()
	require.NoError(t, err)
	pages, err := roles.List(admin, roles.ListOpts{Name: roleName}).AllPages(t.Context())
	require.NoError(t, err)
	matching, err := roles.ExtractRoles(pages)
	require.NoError(t, err)
	if len(matching) == 0 && roleName == "advsvc" {
		created, err := roles.Create(t.Context(), admin, roles.CreateOpts{Name: roleName}).Extract()
		require.NoError(t, err)
		matching = append(matching, *created)
	}
	require.Len(t, matching, 1)
	require.NoError(t, roles.Assign(t.Context(), admin, matching[0].ID, roles.AssignOpts{
		UserID: user.ID, ProjectID: projectID,
	}).ExtractErr())
	provider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, UserID: user.ID, Password: grantUserPassword,
		Scope: &gophercloud.AuthScope{ProjectID: projectID},
	})
	require.NoError(t, err)
	auth, ok := provider.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	granted, err := auth.ExtractRoles()
	require.NoError(t, err)
	names := make([]string, len(granted))
	for index, role := range granted {
		names[index] = role.Name
	}
	require.Contains(t, names, roleName)
	if roleName == "reader" || roleName == "service" || roleName == "advsvc" {
		require.NotContains(t, names, "member")
	}
	if roleName == "manager" || roleName == "admin" {
		require.Contains(t, names, "member", "the granted role must supply the effective member permission")
	}
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	return client
}

type tagCreateRoleParent struct {
	collection, member, id string
	get                    func(*gophercloud.ServiceClient) (any, error)
}

func createTagRoleParents(t *testing.T, owner *gophercloud.ProviderClient) (*gophercloud.ServiceClient, []tagCreateRoleParent) {
	t.Helper()
	resources := createFloatingIPResources(t, owner)
	client := resources.service
	floating, err := floatingips.Create(t.Context(), client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	group, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: "tag role parent"}).Extract()
	require.NoError(t, err)
	parents := []tagCreateRoleParent{
		{"networks", "network", resources.networkID, func(c *gophercloud.ServiceClient) (any, error) {
			return networks.Get(t.Context(), c, resources.networkID).Extract()
		}},
		{"subnets", "subnet", resources.subnetID, func(c *gophercloud.ServiceClient) (any, error) {
			return subnets.Get(t.Context(), c, resources.subnetID).Extract()
		}},
		{"ports", "port", resources.portID, func(c *gophercloud.ServiceClient) (any, error) {
			return ports.Get(t.Context(), c, resources.portID).Extract()
		}},
		{"routers", "router", resources.routerID, func(c *gophercloud.ServiceClient) (any, error) {
			return routers.Get(t.Context(), c, resources.routerID).Extract()
		}},
		{"security-groups", "security_group", group.ID, func(c *gophercloud.ServiceClient) (any, error) {
			return groups.Get(t.Context(), c, group.ID).Extract()
		}},
		{"floatingips", "floatingip", floating.ID, func(c *gophercloud.ServiceClient) (any, error) {
			return floatingips.Get(t.Context(), c, floating.ID).Extract()
		}},
	}
	for _, parent := range parents {
		_, err := attributestags.ReplaceAll(t.Context(), client, parent.collection, parent.id,
			attributestags.ReplaceAllOpts{Tags: []string{"base%2F+"}}).Extract()
		require.NoError(t, err)
	}
	return client, parents
}

func assertTagCreateRoleDenied(t *testing.T, err error, member string) {
	t.Helper()
	require.Error(t, err)
	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	require.Equal(t, http.StatusForbidden, response.Actual)
	requireJSON(t, response.ResponseHeader)
	assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"PolicyNotAuthorized","message":%q,"detail":""}}`,
		"rule:create_"+member+":tags is disallowed by policy"), string(response.Body))
}

func TestGophercloudReaderCannotCreateTagsOnOwnedNeutronResources(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	owner, parents := createTagRoleParents(t, provider)
	reader := newTagCreateRoleClient(t, instance, tokenProjectID(t, provider), "reader")
	for _, parent := range parents {
		t.Run(parent.collection, func(t *testing.T) {
			baseline, err := parent.get(owner)
			require.NoError(t, err)
			for _, tags := range [][]string{{"reader-new"}, {}, {"base%2F+"}} {
				_, err := reader.Post(t.Context(), reader.ServiceURL(parent.collection, parent.id, "tags"),
					map[string]any{"tags": tags}, nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusCreated}})
				assertTagCreateRoleDenied(t, err, parent.member)
				read, err := parent.get(reader)
				require.NoError(t, err)
				assert.Equal(t, baseline, read, "denied new, empty and redundant requests preserve the full parent")
				listed, err := attributestags.List(t.Context(), reader, parent.collection, parent.id).Extract()
				require.NoError(t, err)
				assert.Equal(t, []string{"base%2F+"}, listed)
			}
		})
	}
}

func TestGophercloudTagCreateRolesUseEffectiveMemberAndPortLegacyService(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	owner, parents := createTagRoleParents(t, provider)
	for _, roleName := range []string{"member", "manager", "service", "advsvc"} {
		client := newTagCreateRoleClient(t, instance, tokenProjectID(t, provider), roleName)
		for _, parent := range parents {
			t.Run(roleName+"/"+parent.collection, func(t *testing.T) {
				baseline, err := parent.get(owner)
				require.NoError(t, err)
				beforeTags, err := attributestags.List(t.Context(), owner, parent.collection, parent.id).Extract()
				require.NoError(t, err)
				addedTag := roleName + "%2F+"
				var created struct {
					Tags []string `json:"tags"`
				}
				response, err := client.Post(t.Context(), client.ServiceURL(parent.collection, parent.id, "tags"),
					map[string]any{"tags": []string{addedTag}}, &created,
					&gophercloud.RequestOpts{OkCodes: []int{http.StatusCreated}})
				allowed := roleName == "member" || roleName == "manager" || roleName == "advsvc" && parent.member == "port"
				if !allowed {
					assertTagCreateRoleDenied(t, err, parent.member)
					read, err := parent.get(owner)
					require.NoError(t, err)
					assert.Equal(t, baseline, read)
					actual, err := attributestags.List(t.Context(), owner, parent.collection, parent.id).Extract()
					require.NoError(t, err)
					assert.Equal(t, beforeTags, actual)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, http.StatusCreated, response.StatusCode)
				assert.Equal(t, []string{addedTag}, created.Tags)
				actual, err := attributestags.List(t.Context(), owner, parent.collection, parent.id).Extract()
				require.NoError(t, err)
				assert.ElementsMatch(t, append(beforeTags, addedTag), actual)
			})
		}
	}
}
