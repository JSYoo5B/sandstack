package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py
func TestNeutronQuotaProjectLookupWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	result, ok := provider.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	project, err := result.ExtractProject()
	require.NoError(t, err)
	projectID := project.ID
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	tests := []struct{ path, body string }{
		{"/tenant", `{"tenant":{"tenant_id":"` + projectID + `"}}`},
		{"/tenant.json", `{"tenant":{"tenant_id":"` + projectID + `"}}`},
		{"/project", `{"project":{"project_id":"` + projectID + `"}}`},
		{"/project.json", `{"project":{"project_id":"` + projectID + `"}}`},
	}
	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, quotasPath+test.path, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, test.body, string(body))
		})
	}

	anonymous, _, _ := request(t, instance, http.MethodGet, quotasPath+"/tenant", "", nil)

	unscoped := unscopedNetworkClient(t, instance.URL)
	refused, _, body := request(t, instance, http.MethodGet, quotasPath+"/tenant", "",
		map[string]string{"X-Auth-Token": unscoped.Token()})

	assert.Equal(t, http.StatusUnauthorized, anonymous)
	assert.Equal(t, http.StatusBadRequest, refused)
	assert.JSONEq(t, `{"NeutronError":{"type":"QuotaMissingTenant",`+
		`"message":"Tenant-id was missing from quota request.","detail":""}}`, string(body))
}

func TestGophercloudDiscoversNeutronQuotaExtensions(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	tests := []struct{ alias, name string }{
		{"quotas", "Quota management support"},
		{"quota_details", "Quota details management support"},
		{"quota-check-limit", "Quota engine limit check"},
		{"quota-check-limit-default", "Quota engine limit check by default"},
	}
	for _, test := range tests {
		t.Run(test.alias, func(t *testing.T) {
			extension, err := extensions.Get(t.Context(), client, test.alias).Extract()

			require.NoError(t, err)
			assert.Equal(t, test.name, extension.Name)
		})
	}
}
