package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validateSubject(t *testing.T, instance *httptest.Server, admin, subject string) (int, string) {
	t.Helper()
	status, _, data := request(t, instance, http.MethodGet, tokensPath, "",
		map[string]string{"X-Auth-Token": admin, "X-Subject-Token": subject})
	var body struct {
		Error struct{ Message string } `json:"error"`
	}
	require.NoError(t, json.Unmarshal(data, &body))
	return status, body.Error.Message
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/application_credential/core.py
func TestDisablingAUserKeepsItsApplicationCredentials(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	provider := authenticate(t, instance)
	member := identityClient(t, provider, instance.URL)
	userID, issued := tokenUserID(t, provider), provider.Token()
	admin := domainAdminClient(t, instance, false)
	credential, err := applicationcredentials.Create(ctx, member, userID,
		applicationcredentials.CreateOpts{Name: "kept"}).Extract()
	require.NoError(t, err)
	login := func() (*gophercloud.ProviderClient, error) {
		return openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
			IdentityEndpoint:            instance.URL + identityPath,
			ApplicationCredentialID:     credential.ID,
			ApplicationCredentialSecret: credential.Secret,
		})
	}
	before, err := login()
	require.NoError(t, err)
	setEnabled := func(enabled bool) {
		t.Helper()
		_, err := users.Update(ctx, admin, userID, users.UpdateOpts{Enabled: &enabled}).Extract()
		require.NoError(t, err)
	}

	setEnabled(false)
	_, disabledErr := login()
	read, readErr := applicationcredentials.Get(ctx, admin, userID, credential.ID).Extract()
	setEnabled(true)
	_, enabledErr := login()
	passwordValid, passwordErr := tokens.Validate(ctx, admin, issued)
	credentialValid, credentialErr := tokens.Validate(ctx, admin, before.Token())

	assert.True(t, gophercloud.ResponseCodeIs(disabledErr, http.StatusUnauthorized), "%v", disabledErr)
	require.NoError(t, readErr)
	assert.Equal(t, "kept", read.Name)
	assert.NoError(t, enabledErr)
	require.NoError(t, passwordErr)
	require.NoError(t, credentialErr)
	assert.False(t, passwordValid)
	assert.False(t, credentialValid)
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/token_model.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/core.py
func TestDomainScopedTokenFollowsItsDomain(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	createWireDomain(t, instance, admin, `{"domain":{"name":"tenant","explicit_domain_id":"`+wireDomainID+`"}}`)
	userID := createWireUser(t, instance, admin, "domain-operator")
	status, data := keystoneRequest(t, instance, admin, http.MethodPut,
		"/domains/"+wireDomainID+"/users/"+userID+"/roles/"+memberRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	token, issued := issueToken(t, instance, fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],`+
		`"password":{"user":{"id":%q,"password":"domain-operator-password"}}},`+
		`"scope":{"domain":{"id":%q}}}}`, userID, wireDomainID))
	require.NotEmpty(t, token, "%s", issued)

	status, data = keystoneRequest(t, instance, admin, http.MethodPatch, "/domains/"+wireDomainID,
		`{"domain":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	disabled, _ := validateSubject(t, instance, admin, token)
	status, data = keystoneRequest(t, instance, admin, http.MethodDelete, "/domains/"+wireDomainID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	deleted, message := validateSubject(t, instance, admin, token)

	assert.Equal(t, http.StatusOK, disabled)
	assert.Equal(t, http.StatusNotFound, deleted)
	assert.Equal(t, "Could not find domain: "+wireDomainID+".", message)
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/token_model.py
func TestTrustTokenReportsADisabledTrusteeDomain(t *testing.T) {
	instance := startServer(t, "")
	parties := wireTrustSetup(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	createWireDomain(t, instance, admin, `{"domain":{"name":"tenant","explicit_domain_id":"`+wireDomainID+`"}}`)
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/users",
		`{"user":{"name":"outside","password":"outside-password","domain_id":"`+wireDomainID+`"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var user struct {
		User struct{ ID string } `json:"user"`
	}
	require.NoError(t, json.Unmarshal(data, &user))
	parties.trustee, parties.trusteePw = user.User.ID, "outside-password"
	status, data = keystoneRequest(t, instance, parties.member, http.MethodPost, trustsPath, parties.body(""))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Trust struct{ ID string } `json:"trust"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	token, issued := issueToken(t, instance, parties.tokenRequest(created.Trust.ID))
	require.NotEmpty(t, token, "%s", issued)

	status, data = keystoneRequest(t, instance, admin, http.MethodPatch, "/domains/"+wireDomainID,
		`{"domain":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	validated, message := validateSubject(t, instance, admin, token)

	assert.Equal(t, http.StatusNotFound, validated)
	assert.Equal(t, "Trustee domain is disabled.", message)
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/token_model.py
func TestTrustTokenIsForbiddenAfterItsRoleIsRemoved(t *testing.T) {
	instance := startServer(t, "")
	parties := wireTrustSetup(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, parties.member, http.MethodPost, trustsPath, parties.body(""))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Trust struct{ ID string } `json:"trust"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	token, issued := issueToken(t, instance, parties.tokenRequest(created.Trust.ID))
	require.NotEmpty(t, token, "%s", issued)

	status, data = keystoneRequest(t, instance, admin, http.MethodDelete,
		"/projects/"+parties.project+"/users/"+parties.trustor+"/roles/"+memberRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	validated, message := validateSubject(t, instance, admin, token)

	assert.Equal(t, http.StatusForbidden, validated)
	assert.Equal(t, "You are not authorized to perform the requested action.", message)
}
