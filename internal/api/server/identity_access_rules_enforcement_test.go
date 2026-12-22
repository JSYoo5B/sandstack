package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ruledCredentialProvider(
	t *testing.T, instance *httptest.Server, rules ...applicationcredentials.AccessRule,
) *gophercloud.ProviderClient {
	t.Helper()
	member := authenticate(t, instance)
	credential, err := applicationcredentials.Create(t.Context(), identityClient(t, member, instance.URL),
		tokenUserID(t, member), applicationcredentials.CreateOpts{Name: "ruled", AccessRules: rules}).Extract()
	require.NoError(t, err)
	provider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint:            instance.URL + identityPath,
		ApplicationCredentialID:     credential.ID,
		ApplicationCredentialSecret: credential.Secret,
	})
	require.NoError(t, err)
	return provider
}

// https://github.com/openstack/keystonemiddleware/blob/eb759f0972cd82615e28f65370a339b364096461/keystonemiddleware/auth_token/__init__.py
func TestGophercloudIsLimitedByAccessRules(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	provider := ruledCredentialProvider(t, instance,
		applicationcredentials.AccessRule{Service: "compute", Method: "GET", Path: "/compute/v2.1/*/servers/detail"})
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	_, allowedErr := servers.List(compute, servers.ListOpts{}).AllPages(ctx)
	_, deniedErr := flavors.ListDetail(compute, flavors.ListOpts{}).AllPages(ctx)
	_, createErr := servers.Create(ctx, compute, servers.CreateOpts{Name: "denied"}, nil).Extract()

	assert.NoError(t, allowedErr)
	assert.True(t, gophercloud.ResponseCodeIs(deniedErr, http.StatusUnauthorized), "%v", deniedErr)
	assert.True(t, gophercloud.ResponseCodeIs(createErr, http.StatusUnauthorized), "%v", createErr)
}

func TestAccessRulesGuardEveryService(t *testing.T) {
	instance := startServer(t, "")
	ruled := ruledCredentialProvider(t, instance,
		applicationcredentials.AccessRule{Service: "compute", Method: "GET", Path: "/compute/v2.1/flavors"},
		applicationcredentials.AccessRule{Service: "network", Method: "GET", Path: "/network/v2.0/ports.json"},
		applicationcredentials.AccessRule{Service: "image", Method: "GET", Path: "/image/v2/images"},
		applicationcredentials.AccessRule{Service: "block-storage", Method: "GET", Path: "/volume/v3/*/volumes"},
		applicationcredentials.AccessRule{Service: "identity", Method: "GET", Path: "/identity/v3/auth/projects"},
	)
	admin := issueAdminToken(t, instance, "").ID
	projectID := tokenProjectID(t, ruled)
	token := ruled.Token()
	get := func(method, path string, headers map[string]string) (int, http.Header, string) {
		t.Helper()
		sent := map[string]string{"X-Auth-Token": token}
		for name, value := range headers {
			sent[name] = value
		}
		status, header, data := request(t, instance, method, path, "", sent)
		return status, header, string(data)
	}
	challenge := `Keystone uri="` + instance.URL + `/identity"`
	refusal := `{"error":{"code":401,"title":"Unauthorized",` +
		`"message":"The request you have made requires authentication."}}`

	for _, path := range []string{
		"/compute/v2.1/flavors", "/network/v2.0/ports.json", "/image/v2/images",
		"/volume/v3/" + projectID + "/volumes", "/identity/v3/auth/projects",
		"/compute", "/network", "/volume",
	} {
		status, _, body := get(http.MethodGet, path, nil)
		assert.Less(t, status, http.StatusBadRequest, "%s %s", path, body)
	}
	for _, denied := range []struct{ method, path string }{
		{http.MethodGet, "/compute/v2.1/flavors/detail"},
		{http.MethodHead, "/compute/v2.1/flavors"},
		{http.MethodGet, "/compute/v2.1/absent"},
		{http.MethodGet, "/network/v2.0/ports"},
		{http.MethodGet, "/volume/v3/volumes"},
		{http.MethodGet, "/identity/v3/projects"},
		{http.MethodGet, "/identity/v3"},
	} {
		status, header, body := get(denied.method, denied.path, nil)
		assert.Equal(t, http.StatusUnauthorized, status, "%s %s", denied.method, denied.path)
		assert.Equal(t, challenge, header.Get("WWW-Authenticate"), denied.path)
		if denied.method != http.MethodHead {
			assert.JSONEq(t, refusal, body, denied.path)
		}
	}
	imageStatus, imageHeader, imageBody := get(http.MethodGet, "/image/v2/schemas/image", nil)
	assert.Equal(t, http.StatusUnauthorized, imageStatus)
	assert.Equal(t, challenge, imageHeader.Get("WWW-Authenticate"))
	assert.Contains(t, imageBody, "This server could not verify that you are authorized")

	validated, _, data := request(t, instance, http.MethodGet, tokensPath, "", map[string]string{
		"X-Auth-Token": token, "X-Subject-Token": admin,
	})
	assert.NotEqual(t, http.StatusUnauthorized, validated, "%s", data)
}

func TestAccessRulesYieldToAServiceToken(t *testing.T) {
	instance := startServer(t, "")
	ruled := ruledCredentialProvider(t, instance,
		applicationcredentials.AccessRule{Service: "compute", Method: "GET", Path: "/compute/v2.1/flavors"})
	token := ruled.Token()
	admin := issueAdminToken(t, instance, "").ID
	userID := createWireUser(t, instance, admin, "nova")
	projectID := tokenProjectID(t, ruled)
	status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/roles?name=service", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var roles struct {
		Roles []struct{ ID string } `json:"roles"`
	}
	require.NoError(t, json.Unmarshal(data, &roles))
	require.Len(t, roles.Roles, 1)
	grant := func(roleID string) {
		t.Helper()
		status, data := keystoneRequest(t, instance, admin, http.MethodPut,
			"/projects/"+projectID+"/users/"+userID+"/roles/"+roleID, "")
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}
	grant(memberRoleID)
	login := `{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":"` + userID +
		`","password":"nova-password"}}},"scope":{"project":{"id":"` + projectID + `"}}}}`
	plain, issued := issueToken(t, instance, login)
	require.NotEmpty(t, plain, "%s", issued)
	grant(roles.Roles[0].ID)
	service, issued := issueToken(t, instance, login)
	require.NotEmpty(t, service, "%s", issued)
	call := func(path, subject, serviceToken string) int {
		status, _, _ := request(t, instance, http.MethodGet, path, "",
			map[string]string{"X-Auth-Token": subject, "X-Service-Token": serviceToken})
		return status
	}
	ordinary := authenticate(t, instance).Token()

	assert.Equal(t, http.StatusOK, call("/compute/v2.1/flavors/detail", token, service))
	assert.Equal(t, http.StatusOK, call("/network/v2.0/ports", token, service))
	assert.Equal(t, http.StatusUnauthorized, call("/identity/v3/projects", token, service))
	assert.Equal(t, http.StatusUnauthorized, call("/compute/v2.1/flavors", ordinary, "unknown"))
	assert.Equal(t, http.StatusOK, call("/image/v2/images", ordinary, "unknown"))
	assert.Equal(t, http.StatusOK, call("/identity/v3/auth/projects", ordinary, "unknown"))
}
