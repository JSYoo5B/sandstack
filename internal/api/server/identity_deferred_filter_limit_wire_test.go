package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/driver_hints.py#L25-L66
func TestKeystoneExactlyFullGroupPageHasNoSuccessor(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	for _, name := range []string{"alpha", "beta"} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/groups", `{"group":{"name":"`+name+`"}}`)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}
	list := func(query string) limitedCollection {
		t.Helper()
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/groups?"+query, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		return readLimitedCollection(t, data, "groups")
	}

	first := list("limit=1")
	require.Len(t, first.records, 1)
	last := list("limit=1&marker=" + first.records[0].ID)
	whole := list("limit=2")
	filtered := list("limit=2&domain_id=default")

	assert.True(t, first.truncated)
	assert.NotNil(t, first.next)
	for _, page := range []limitedCollection{last, whole} {
		assert.NotEmpty(t, page.records)
		assert.False(t, page.truncated)
		assert.Nil(t, page.next)
	}
	assert.Len(t, filtered.records, 2)
	assert.True(t, filtered.truncated)
	assert.NotNil(t, filtered.next)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/sql/core.py#L530-L564
func TestKeystoneLimitsAfterCaseSensitiveFilters(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	caller := tokenUserID(t, provider)
	admin := issueAdminToken(t, instance, "").ID
	create := func(token, path, body string) string {
		t.Helper()
		status, data := keystoneRequest(t, instance, token, http.MethodPost, path, body)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var created map[string]struct{ ID string }
		require.NoError(t, json.Unmarshal(data, &created))
		for _, resource := range created {
			return resource.ID
		}
		return ""
	}
	join := func(groupID, userID string) {
		t.Helper()
		status, data := keystoneRequest(t, instance, admin, http.MethodPut, "/groups/"+groupID+"/users/"+userID, "")
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}
	crowd := create(admin, "/groups", `{"group":{"name":"crowd"}}`)
	join(crowd, create(admin, "/users", `{"user":{"name":"other"}}`))
	for _, name := range []string{"wanted-one", "wanted-two"} {
		join(crowd, create(admin, "/users", `{"user":{"name":"`+name+`"}}`))
		join(create(admin, "/groups", `{"group":{"name":"`+name+`"}}`), caller)
	}
	for _, kind := range []string{"other", "wanted-one", "wanted-two"} {
		create(admin, "/credentials", `{"credential":{"user_id":"`+caller+`","type":"`+kind+`","blob":"x"}}`)
		create(provider.Token(), "/users/"+caller+"/application_credentials",
			`{"application_credential":{"name":"`+kind+`"}}`)
	}

	for _, tc := range []struct {
		token, path, key string
	}{
		{admin, "/groups/" + crowd + "/users?limit=1&name__startswith=wanted", "users"},
		{admin, "/credentials?limit=1&type__startswith=wanted", "credentials"},
		{provider.Token(), "/users/" + caller + "/application_credentials?limit=1&name__startswith=wanted",
			"application_credentials"},
	} {
		status, data := keystoneRequest(t, instance, tc.token, http.MethodGet, tc.path, "")

		require.Equal(t, http.StatusOK, status, "%s: %s", tc.path, data)
		page := readLimitedCollection(t, data, tc.key)
		assert.Len(t, page.records, 1, tc.path)
		assert.True(t, page.truncated, tc.path)
		assert.NotNil(t, page.next, tc.path)
	}

	status, data := keystoneRequest(t, instance, admin, http.MethodGet,
		"/users/"+caller+"/groups?limit=1&name__startswith=wanted", "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	memberships := readLimitedCollection(t, data, "groups")
	assert.Len(t, memberships.records, 1)
	assert.False(t, memberships.truncated)
	assert.Nil(t, memberships.next)
}

func TestKeystoneZeroLimitGroupListWithADomainToken(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/groups", `{"group":{"name":"operators"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	status, data = keystoneRequest(t, instance, admin, http.MethodGet, "/roles?name=reader", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	readers := readLimitedCollection(t, data, "roles").records
	require.Len(t, readers, 1)
	caller := tokenUserID(t, authenticate(t, instance))
	status, data = keystoneRequest(t, instance, admin, http.MethodPut,
		"/domains/default/users/"+caller+"/roles/"+readers[0].ID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	domainToken, _ := issueToken(t, instance, scopedRequest(`{"domain":{"id":"default"}}`))

	status, data = keystoneRequest(t, instance, domainToken, http.MethodGet, "/groups?limit=0", "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	page := readLimitedCollection(t, data, "groups")
	assert.Empty(t, page.records)
	assert.True(t, page.truncated)
}
