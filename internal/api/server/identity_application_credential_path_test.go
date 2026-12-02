package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L747-L867
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/application_credential.py#L47-L86
func TestGophercloudManagesApplicationCredentialWithEscapedIDs(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, ctx := identityClient(t, provider, instance.URL), t.Context()
	userID := tokenUserID(t, provider)
	escapedUser := fmt.Sprintf("%%%02X%s", userID[0], userID[1:])
	const name, secret = "literal%2F+credential", "secret%2F+value"

	created, err := applicationcredentials.Create(ctx, client, escapedUser,
		applicationcredentials.CreateOpts{Name: name, Secret: secret}).Extract()

	require.NoError(t, err)
	assert.Equal(t, name, created.Name)
	assert.Equal(t, secret, created.Secret)
	escapedCredential := fmt.Sprintf("%%%02X%s", created.ID[0], created.ID[1:])
	stored := *created
	stored.Secret = ""
	read, err := applicationcredentials.Get(ctx, client, escapedUser, escapedCredential).Extract()
	require.NoError(t, err)
	assert.Equal(t, &stored, read)
	assert.Equal(t, instance.URL+identityPath+"/users/"+userID+"/application_credentials/"+created.ID, read.Links["self"])
	list := func(identity *gophercloud.ServiceClient, filter string) []applicationcredentials.ApplicationCredential {
		t.Helper()
		pages, err := applicationcredentials.List(identity, escapedUser, applicationcredentials.ListOpts{Name: filter}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := applicationcredentials.ExtractApplicationCredentials(pages)
		require.NoError(t, err)
		return listed
	}
	assert.Equal(t, []applicationcredentials.ApplicationCredential{stored}, list(client, name))
	assert.Empty(t, list(client, "literal/+credential"))
	assert.Empty(t, list(client, "literal%2F credential"))
	options := gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, ApplicationCredentialID: created.ID, ApplicationCredentialSecret: secret,
	}
	delegated, err := openstack.AuthenticatedClient(ctx, options)
	require.NoError(t, err)
	options.ApplicationCredentialSecret = "secret/+value"
	_, err = openstack.AuthenticatedClient(ctx, options)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	restricted := identityClient(t, delegated, instance.URL)
	read, err = applicationcredentials.Get(ctx, restricted, escapedUser, escapedCredential).Extract()
	require.NoError(t, err)
	assert.Equal(t, &stored, read)
	assert.Equal(t, []applicationcredentials.ApplicationCredential{stored}, list(restricted, name))
	_, err = applicationcredentials.Create(ctx, restricted, escapedUser, applicationcredentials.CreateOpts{Name: "denied"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = applicationcredentials.Delete(ctx, restricted, escapedUser, escapedCredential).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	require.NoError(t, applicationcredentials.Delete(ctx, client, escapedUser, escapedCredential).ExtractErr())

	_, err = users.Get(ctx, restricted, userID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
	_, err = applicationcredentials.Get(ctx, client, escapedUser, escapedCredential).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	assert.Empty(t, list(client, name))
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L747-L867
func TestKeystoneApplicationCredentialRoutesDecodeIDsOnce(t *testing.T) {
	for _, operation := range []struct{ name, method string }{
		{"create parent", http.MethodPost}, {"list parent", http.MethodGet}, {"list parent HEAD", http.MethodHead},
		{"get child", http.MethodGet}, {"get child HEAD", http.MethodHead}, {"delete child", http.MethodDelete},
	} {
		t.Run(operation.name, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			client, ctx := identityClient(t, provider, instance.URL), t.Context()
			userID := tokenUserID(t, provider)
			const name = "wire%2F+name"
			created, err := applicationcredentials.Create(ctx, client, userID,
				applicationcredentials.CreateOpts{Name: name, Secret: "stored-secret"}).Extract()
			require.NoError(t, err)
			collection := identityPath + "/users/" + userID + "/application_credentials"
			escapedUser := fmt.Sprintf("%%%02X%s", userID[0], userID[1:])
			escapedCredential := fmt.Sprintf("%%%02X%s", created.ID[0], created.ID[1:])
			path := collection + "/" + escapedCredential
			payload := ""
			if operation.name == "create parent" || operation.name == "list parent" || operation.name == "list parent HEAD" {
				path = identityPath + "/users/" + escapedUser + "/application_credentials"
				if operation.method == http.MethodPost {
					payload = `{"application_credential":{"name":"created%2F+name","secret":"created%2F+secret"}}`
				} else {
					path += "?name=" + url.QueryEscape(name)
				}
			}
			for _, rejected := range []struct {
				token  string
				status int
			}{
				{"", http.StatusUnauthorized}, {"invalid-token", http.StatusUnauthorized}, {second.Token(), http.StatusForbidden},
			} {
				status, headers, body := request(t, instance, operation.method, path, payload,
					map[string]string{"X-Auth-Token": rejected.token})
				require.Equal(t, rejected.status, status, "%s", body)
				requireJSON(t, headers)
				if operation.method == http.MethodHead {
					assert.Empty(t, body)
				}
			}
			status, _, missing := request(t, instance, http.MethodGet, collection+"/missing%2Dcredential", "",
				map[string]string{"X-Auth-Token": provider.Token()})
			require.Equal(t, http.StatusNotFound, status, "%s", missing)
			assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find Application Credential: missing-credential."}}`, string(missing))

			status, headers, body := request(t, instance, operation.method, path, payload,
				map[string]string{"X-Auth-Token": provider.Token()})

			if operation.method == http.MethodDelete {
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
				_, err = applicationcredentials.Get(ctx, client, userID, created.ID).Extract()
				assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
				return
			}
			code := http.StatusOK
			if operation.method == http.MethodPost {
				code = http.StatusCreated
			}
			require.Equal(t, code, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if operation.method == http.MethodHead {
				assert.Empty(t, body)
				return
			}
			var wrapper map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &wrapper))
			var credential map[string]json.RawMessage
			if operation.name == "list parent" {
				var listed []map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(wrapper["application_credentials"], &listed))
				require.Len(t, listed, 1)
				credential = listed[0]
				assert.JSONEq(t, fmt.Sprintf(`{"self":%q,"previous":null,"next":null}`, instance.URL+collection), string(wrapper["links"]))
			} else {
				require.NoError(t, json.Unmarshal(wrapper["application_credential"], &credential))
			}
			id, expectedName := created.ID, name
			if operation.method == http.MethodPost {
				require.NoError(t, json.Unmarshal(credential["id"], &id))
				expectedName = "created%2F+name"
				assert.JSONEq(t, `"created%2F+secret"`, string(credential["secret"]))
				assert.NotContains(t, credential, "user_id")
			} else {
				assert.NotContains(t, credential, "secret")
				assert.JSONEq(t, fmt.Sprintf("%q", userID), string(credential["user_id"]))
				assert.JSONEq(t, "null", string(credential["system"]))
			}
			assert.JSONEq(t, fmt.Sprintf("%q", id), string(credential["id"]))
			assert.JSONEq(t, fmt.Sprintf("%q", expectedName), string(credential["name"]))
			assert.JSONEq(t, fmt.Sprintf("%q", tokenProjectID(t, provider)), string(credential["project_id"]))
			assert.JSONEq(t, fmt.Sprintf(`{"self":%q}`, instance.URL+collection+"/"+id), string(credential["links"]))
		})
	}
}

// Keystone loads persisted ownership before enforcing detail/delete policy.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L182-L214
func TestKeystoneCredentialPathsKeepPersistedOwnershipPolicy(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, ctx := identityClient(t, provider, instance.URL), t.Context()
	userID, foreignID := tokenUserID(t, provider), tokenUserID(t, second)
	escapedUser := fmt.Sprintf("%%%02X%s", userID[0], userID[1:])
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, parent := range []string{foreignID, "%25" + escapedUser[1:]} {
		created, err := applicationcredentials.Create(ctx, client, userID,
			applicationcredentials.CreateOpts{Name: "owner-" + parent}).Extract()
		require.NoError(t, err)
		path := identityPath + "/users/" + parent + "/application_credentials/" + created.ID
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			status, headers, body := request(t, instance, method, path, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			if method == http.MethodHead {
				assert.Empty(t, body)
			}
		}
		status, _, body := request(t, instance, http.MethodDelete, path, "", auth)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	created, err := applicationcredentials.Create(ctx, client, userID,
		applicationcredentials.CreateOpts{Name: "double credential"}).Extract()
	require.NoError(t, err)
	baseline, err := applicationcredentials.Get(ctx, client, userID, created.ID).Extract()
	require.NoError(t, err)
	escapedCredential := fmt.Sprintf("%%%02X%s", created.ID[0], created.ID[1:])
	doubled := identityPath + "/users/" + userID + "/application_credentials/%25" + escapedCredential[1:]
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodDelete} {
		status, headers, body := request(t, instance, method, doubled, "", auth)
		require.Equal(t, http.StatusNotFound, status, "%s", body)
		requireJSON(t, headers)
		if method == http.MethodHead {
			assert.Empty(t, body)
		} else {
			assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":404,"title":"Not Found","message":%q}}`,
				"Could not find Application Credential: "+escapedCredential+"."), string(body))
		}
		retained, err := applicationcredentials.Get(ctx, client, userID, created.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, baseline, retained)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodDelete} {
		for _, parent := range []struct {
			id     string
			status int
		}{
			{escapedUser, http.StatusNotFound}, {foreignID, http.StatusForbidden}, {"%25" + escapedUser[1:], http.StatusForbidden},
		} {
			status, headers, body := request(t, instance, method,
				identityPath+"/users/"+parent.id+"/application_credentials/missing%2Dcredential", "", auth)
			assert.Equal(t, parent.status, status, "%s", body)
			requireJSON(t, headers)
			if method == http.MethodHead {
				assert.Empty(t, body)
			}
		}
	}
}
