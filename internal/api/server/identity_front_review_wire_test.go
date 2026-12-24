package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func credentialProof(id, secret string) string {
	return fmt.Sprintf(`{"auth":{"identity":{"methods":["application_credential"],`+
		`"application_credential":{"id":%q,"secret":%q}}}}`, id, secret)
}

// WSGI servers join a repeated header before auth_token reads it.
// https://github.com/openstack/keystonemiddleware/blob/284b2e41f076bba1c776de4cc86d79d223bca824/keystonemiddleware/auth_token/_request.py#L134-L139
func TestRepeatedStorageTokenNamesNoToken(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	for _, test := range []struct {
		tokens []string
		status int
	}{
		{[]string{token}, http.StatusOK},
		{[]string{token, token}, http.StatusUnauthorized},
	} {
		sent, err := http.NewRequestWithContext(t.Context(), http.MethodGet, instance.URL+networksPath, nil)
		require.NoError(t, err)
		for _, value := range test.tokens {
			sent.Header.Add("X-Storage-Token", value)
		}

		response, err := instance.Client().Do(sent)

		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		assert.Equal(t, test.status, response.StatusCode, "%d tokens", len(test.tokens))
	}
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/models/token_model.py#L430-L446
func TestApplicationCredentialTokenNamesRenamedRole(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	owner := issueDelegatedCredentialOwner(t, instance)
	roleID := createDescribedRole(t, instance, admin)
	status, data := keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+owner.projectID+"/users/"+owner.userID+"/roles/"+roleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	owner = issueDelegatedCredentialOwner(t, instance)
	status, data = keystoneRequest(t, instance, owner.token, http.MethodPost, owner.path(),
		`{"application_credential":{"name":"deploy","secret":"s","roles":[{"id":"`+roleID+`"}]}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Credential struct{ ID string } `json:"application_credential"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	status, data = keystoneRequest(t, instance, admin, http.MethodPatch, "/roles/"+roleID,
		`{"role":{"name":"releaser"}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)

	_, data = issueToken(t, instance, credentialProof(created.Credential.ID, "s"))

	var issued struct {
		Token struct {
			Roles []struct{ ID, Name string } `json:"roles"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(data, &issued))
	require.Len(t, issued.Token.Roles, 1)
	assert.Equal(t, roleID, issued.Token.Roles[0].ID)
	assert.Equal(t, "releaser", issued.Token.Roles[0].Name)
}

// Authentication reads the credential through the same role lookup as a GET.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/application_credential/core.py#L104-L123
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/core.py#L235-L285
func TestApplicationCredentialWithDeletedRoleCannotAuthenticate(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	owner := issueDelegatedCredentialOwner(t, instance)
	roleID := createDescribedRole(t, instance, admin)
	groupID := createGrantResource(t, instance, admin, "group", `{"group":{"name":"deployers"}}`)
	for _, path := range []string{
		"/groups/" + groupID + "/users/" + owner.userID,
		"/projects/" + owner.projectID + "/groups/" + groupID + "/roles/" + roleID,
	} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPut, path, "")
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}
	owner = issueDelegatedCredentialOwner(t, instance)
	status, data := keystoneRequest(t, instance, owner.token, http.MethodPost, owner.path(),
		`{"application_credential":{"name":"deploy","secret":"s","roles":[{"id":"`+roleID+`"},{"name":"member"}]}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Credential struct{ ID string } `json:"application_credential"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	proof := credentialProof(created.Credential.ID, "s")
	issueToken(t, instance, proof)

	status, data = keystoneRequest(t, instance, admin, http.MethodDelete, "/roles/"+roleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)

	assertAuthError(t, instance, proof, http.StatusNotFound, "Could not find role: "+roleID+".")
}

// Keystone looks up the domain before it indexes the user's name.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/core.py#L247-L270
func TestApplicationCredentialUserDomainPrecedesItsMissingName(t *testing.T) {
	instance := startServer(t, "")
	proof := func(domain string) string {
		return `{"auth":{"identity":{"methods":["application_credential"],"application_credential":` +
			`{"name":"absent","secret":"s","user":{"domain":{"id":"` + domain + `"}}}}}}`
	}

	assertAuthError(t, instance, proof("absent"), http.StatusUnauthorized,
		"The request you have made requires authentication.")
	assertAuthError(t, instance, proof("default"), http.StatusInternalServerError,
		"An unexpected error prevented the server from fulfilling your request.")
}
