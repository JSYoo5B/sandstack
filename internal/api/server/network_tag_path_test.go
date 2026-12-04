package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/tagging.py#L206-L320
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/services/tag/tag_plugin.py#L65-L145
func TestGophercloudTagsNetworkWithEscapedParentID(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	id := resources.networkID
	escaped := strings.Replace(id, "-", "%2D", 1)
	baseline, err := networks.Get(ctx, client, id).Extract()
	require.NoError(t, err)
	listed, err := attributestags.List(ctx, client, "networks", escaped).Extract()
	require.NoError(t, err)
	assert.Empty(t, listed)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for _, control := range []string{"stale-detail", "unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut,
			"/_sandstack/network/networks/"+id+"/"+control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	tags := []string{"percent%2F", "has/slash", "a+b", "space tag"}
	replaced, err := attributestags.ReplaceAll(ctx, client, "networks", escaped,
		attributestags.ReplaceAllOpts{Tags: tags}).Extract()
	require.NoError(t, err)
	assert.Equal(t, tags, replaced)
	for _, tag := range tags {
		// Gophercloud passes tag URL segments through unchanged.
		segment := url.PathEscape(tag)
		require.NoError(t, attributestags.Add(ctx, client, "networks", escaped, segment).ExtractErr())
		present, err := attributestags.Confirm(ctx, client, "networks", escaped, segment).Extract()
		require.NoError(t, err)
		assert.True(t, present, "%q", tag)
	}
	absent, err := attributestags.Confirm(ctx, client, "networks", escaped, url.PathEscape("percent/")).Extract()
	require.NoError(t, err)
	assert.False(t, absent)
	var added struct {
		Tags []string `json:"tags"`
	}
	response, err := client.Post(ctx, client.ServiceURL("networks", escaped, "tags"),
		map[string]any{"tags": []string{"union", "percent%2F"}}, &added,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusCreated}})
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, response.StatusCode)
	assert.Equal(t, []string{"union", "percent%2F"}, added.Tags)
	require.NoError(t, attributestags.Delete(ctx, client, "networks", escaped, url.PathEscape("has/slash")).ExtractErr())
	listed, err = attributestags.List(ctx, client, "networks", escaped).Extract()
	require.NoError(t, err)
	want := []string{"a+b", "percent%2F", "space tag", "union"}
	assert.Equal(t, want, listed)
	canonical, err := attributestags.List(ctx, client, "networks", id).Extract()
	require.NoError(t, err)
	assert.Equal(t, listed, canonical)

	_, err = networks.Get(ctx, client, id).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	stale, err := networks.Get(ctx, client, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, stale)
	status, _, body := request(t, instance, http.MethodDelete,
		"/_sandstack/network/networks/"+id+"/stale-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	current, err := networks.Get(ctx, client, id).Extract()
	require.NoError(t, err)
	wantNetwork := *baseline
	wantNetwork.Tags = want
	assert.Equal(t, withoutRevisionState(&wantNetwork), withoutRevisionState(current))

	require.NoError(t, attributestags.DeleteAll(ctx, client, "networks", escaped).ExtractErr())
	cleared, err := attributestags.List(ctx, client, "networks", id).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{}, cleared)
	current, err = networks.Get(ctx, client, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(baseline), withoutRevisionState(current))
}

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/tagging.py#L144-L320
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/tagging.py#L346-L365
func TestNeutronTagRoutesDecodeParentIDOnce(t *testing.T) {
	for _, operation := range []struct {
		name, method, suffix, body string
		status                     int
		response                   string
		want                       []string
	}{
		{"list", http.MethodGet, "", "", http.StatusOK, `{"tags":["base","percent%2F"]}`, []string{"base", "percent%2F"}},
		{"union", http.MethodPost, "", `{"tags":["union","percent%2F"]}`, http.StatusCreated, `{"tags":["union","percent%2F"]}`, []string{"base", "percent%2F", "union"}},
		{"replace", http.MethodPut, "", `{"tags":["replace%2F"]}`, http.StatusOK, `{"tags":["replace%2F"]}`, []string{"replace%2F"}},
		{"clear", http.MethodDelete, "", "", http.StatusNoContent, "", []string{}},
		{"check", http.MethodGet, "/percent%252F", "", http.StatusNoContent, "", []string{"base", "percent%2F"}},
		{"add", http.MethodPut, "/a+b", "", http.StatusCreated, "null", []string{"a+b", "base", "percent%2F"}},
		{"remove", http.MethodDelete, "/percent%252F", "", http.StatusNoContent, "", []string{"base"}},
	} {
		t.Run(operation.name, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			resources := createRouterInterfaceResources(t, provider)
			client, ctx := resources.service, t.Context()
			baseline := []string{"base", "percent%2F"}
			_, err := attributestags.ReplaceAll(ctx, client, "networks", resources.networkID,
				attributestags.ReplaceAllOpts{Tags: baseline}).Extract()
			require.NoError(t, err)
			escaped := strings.Replace(resources.networkID, "-", "%2D", 1)
			canonical := networksPath + "/" + resources.networkID + "/tags"
			encoded := networksPath + "/" + escaped + "/tags"
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			unscoped := unscopedNetworkClient(t, instance.URL)
			for _, denied := range []struct {
				path, token string
				status      int
			}{
				{encoded, "", http.StatusUnauthorized},
				{encoded, "invalid-token", http.StatusUnauthorized},
				{canonical, second.Token(), http.StatusForbidden},
				{networksPath + "/" + strings.Replace(resources.networkID, "-", "%252D", 1) + "/tags", provider.Token(), http.StatusInternalServerError},
			} {
				status, _, body := request(t, instance, operation.method, denied.path+operation.suffix,
					operation.body, map[string]string{"X-Auth-Token": denied.token})
				require.Equal(t, denied.status, status, "%s", body)
			}
			if operation.method == http.MethodDelete {
				status, _, body := request(t, instance, operation.method, encoded+operation.suffix, `{}`, auth)
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				assertPortNeutronError(t, body, "HTTPBadRequest")
			}

			status, headers, body := request(t, instance, operation.method, encoded+operation.suffix, operation.body, auth)

			require.Equal(t, operation.status, status, "%s", body)
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if operation.status == http.StatusNoContent {
				assert.Empty(t, body)
			} else {
				requireJSON(t, headers)
				assert.JSONEq(t, operation.response, string(body))
			}
			retained, err := attributestags.List(ctx, client, "networks", resources.networkID).Extract()
			require.NoError(t, err)
			assert.Equal(t, operation.want, retained)
			for _, token := range []string{second.Token(), unscoped.ProviderClient.Token()} {
				status, _, body = request(t, instance, operation.method, encoded+operation.suffix,
					operation.body, map[string]string{"X-Auth-Token": token})
				require.Equal(t, http.StatusForbidden, status, "%s", body)
			}
		})
	}
}

func TestGophercloudTagPathsDecodeParentIDsForEveryResource(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "tag paths"}).Extract()
	require.NoError(t, err)
	floatingIP, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	for _, resource := range []struct{ kind, id, member string }{
		{"networks", resources.networkID, "network"},
		{"subnets", resources.subnetID, "subnet"},
		{"ports", resources.portID, "port"},
		{"routers", resources.routerID, "router"},
		{"security-groups", group.ID, "security_group"},
		{"floatingips", floatingIP.ID, "floatingip"},
	} {
		t.Run(resource.kind, func(t *testing.T) {
			escaped := strings.Replace(resource.id, "-", "%2D", 1)
			require.NoError(t, attributestags.Add(ctx, client, resource.kind, escaped, "literal%252F").ExtractErr())
			tags, err := attributestags.List(ctx, client, resource.kind, escaped).Extract()
			require.NoError(t, err)
			assert.Equal(t, []string{"literal%2F"}, tags)
			var shown map[string]struct {
				ID   string   `json:"id"`
				Tags []string `json:"tags"`
			}
			_, err = client.Get(ctx, client.ServiceURL(resource.kind, resource.id), &shown,
				&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
			require.NoError(t, err)
			assert.Equal(t, resource.id, shown[resource.member].ID)
			assert.Equal(t, tags, shown[resource.member].Tags)
		})
	}
}
