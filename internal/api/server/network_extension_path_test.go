package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/pecan_wsgi/controllers/extensions.py#L22-L59
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/extensions.py#L116-L124
func TestGophercloudDiscoversExtensionsWithEscapedAlias(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	pages, err := extensions.List(client).AllPages(ctx)
	require.NoError(t, err)
	listed, err := extensions.ExtractExtensions(pages)
	require.NoError(t, err)
	require.NotEmpty(t, listed)
	tagSupport := false
	for _, advertised := range listed {
		t.Run(advertised.Alias, func(t *testing.T) {
			canonical, err := extensions.Get(ctx, client, advertised.Alias).Extract()
			require.NoError(t, err)
			assert.Equal(t, advertised.Extension, *canonical)
			escaped := fmt.Sprintf("%%%02X%s", advertised.Alias[0], advertised.Alias[1:])

			read, err := extensions.Get(ctx, client, escaped).Extract()

			require.NoError(t, err)
			assert.Equal(t, canonical, read)
			assert.NotEmpty(t, read.Name)
			assert.NotEmpty(t, read.Description)
			assert.NotEmpty(t, read.Updated)
			assert.Empty(t, read.Links)
			if read.Alias == "standard-attr-tag" {
				tagSupport = true
			}
		})
	}
	require.True(t, tagSupport)

	require.NoError(t, attributestags.Add(ctx, client, "networks", resources.networkID, "discovered").ExtractErr())
	present, err := attributestags.Confirm(ctx, client, "networks", resources.networkID, "discovered").Extract()
	require.NoError(t, err)
	assert.True(t, present)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/pecan_wsgi/controllers/extensions.py#L22-L59
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/tagging.py#L323-L341
func TestNeutronExtensionRoutesDecodeAliasOnce(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	unscoped := unscopedNetworkClient(t, instance.URL)
	const alias = "standard-attr-tag"
	const escaped = "%73tandard-attr-tag"
	canonical := networkExtensionsPath + "/" + alias
	encoded := networkExtensionsPath + "/" + escaped
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	expected := `{"extension":{"name":"Tag support for resources with standard attribute: ` +
		`network, subnet, subnetpool, port, router, security_group, floatingip, trunk, policy","alias":"standard-attr-tag",` +
		`"description":"Enables to set tag on resources with standard attribute.",` +
		`"updated":"2017-01-01T00:00:00-00:00","links":[]}}`
	for _, token := range []string{"", "invalid-token"} {
		status, _, body := request(t, instance, http.MethodGet, encoded, "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	for _, missing := range []struct{ path, decoded string }{
		{networkExtensionsPath + "/%2573tandard-attr-tag", escaped},
		{networkExtensionsPath + "/missing%2Dextension", "missing-extension"},
	} {
		status, headers, body := request(t, instance, http.MethodGet, missing.path, "", auth)
		require.Equal(t, http.StatusNotFound, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"HTTPNotFound","message":%q,"detail":""}}`,
			"Extension with alias "+missing.decoded+" does not exist"), string(body))
	}
	status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", baseline)
	assert.JSONEq(t, expected, string(baseline))

	status, headers, body := request(t, instance, http.MethodGet, encoded, "", auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.JSONEq(t, expected, string(body))
	for _, token := range []string{provider.Token(), second.Token(), unscoped.ProviderClient.Token()} {
		status, headers, body := request(t, instance, http.MethodGet, encoded+"?fields=alias", "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		assert.JSONEq(t, expected, string(body))
	}
}
