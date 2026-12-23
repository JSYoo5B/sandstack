package server_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type limitedCollection struct {
	records   []struct{ ID string }
	truncated bool
	next      *string
}

func readLimitedCollection(t *testing.T, data []byte, key string) limitedCollection {
	t.Helper()
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &body))
	var page limitedCollection
	require.NoError(t, json.Unmarshal(body[key], &page.records))
	var links struct{ Next *string }
	require.NoError(t, json.Unmarshal(body["links"], &links))
	page.next = links.Next
	_, page.truncated = body["truncated"]
	return page
}

func TestKeystoneListLimitOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	for _, request := range []struct{ path, body string }{
		{"/services", `{"service":{"type":"one"}}`},
		{"/policies", `{"policy":{"blob":"{}","type":"application/json"}}`},
		{"/policies", `{"policy":{"blob":"{}","type":"application/json"}}`},
		{"/credentials", `{"credential":{"user_id":"first","type":"cert","blob":"a"}}`},
		{"/credentials", `{"credential":{"user_id":"second","type":"cert","blob":"b"}}`},
	} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPost, request.path, request.body)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}
	get := func(t *testing.T, path, key string) limitedCollection {
		t.Helper()
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		return readLimitedCollection(t, data, key)
	}

	for _, key := range []string{"services", "endpoints", "roles", "policies", "credentials"} {
		t.Run(key, func(t *testing.T) {
			path := "/" + key
			all := get(t, path, key)
			require.GreaterOrEqual(t, len(all.records), 2)

			cut := get(t, path+"?limit=1&marker=missing", key)
			whole := get(t, path+"?limit=1000", key)
			zero := get(t, path+"?limit=0", key)

			assert.False(t, all.truncated)
			assert.Equal(t, all.records[:1], cut.records)
			assert.True(t, cut.truncated)
			require.NotNil(t, cut.next)
			assert.Equal(t,
				instance.URL+identityPath+path+"?limit=1&marker="+cut.records[0].ID, *cut.next)
			assert.Equal(t, all.records, whole.records)
			assert.False(t, whole.truncated)
			assert.Nil(t, whole.next)
			assert.Empty(t, zero.records)
			assert.True(t, zero.truncated)
			assert.Nil(t, zero.next)

			status, _ := keystoneRequest(t, instance, admin, http.MethodGet, path+"?limit=many", "")
			assert.Equal(t, http.StatusInternalServerError, status)
		})
	}

	t.Run("endpoint groups reject a limit", func(t *testing.T) {
		status, _ := keystoneRequest(t, instance, admin, http.MethodGet, "/OS-EP-FILTER/endpoint_groups?limit=1", "")

		assert.Equal(t, http.StatusBadRequest, status)
	})
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L736-L757
func TestKeystoneNextLinksKeepTheQueryOrder(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	for _, id := range []string{"first", "second"} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPut,
			"/OS-FEDERATION/identity_providers/"+id, `{"identity_provider":{}}`)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}

	status, data := keystoneRequest(t, instance, admin, http.MethodGet,
		"/OS-FEDERATION/identity_providers?unused=a+b&limit=1", "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	page := readLimitedCollection(t, data, "identity_providers")
	require.NotNil(t, page.next)
	assert.Equal(t, instance.URL+identityPath+
		"/OS-FEDERATION/identity_providers?unused=a+b&limit=1&marker=first", *page.next)
}

func TestGophercloudSeesTruncatedRoleList(t *testing.T) {
	instance := startServer(t, "")
	client := adminIdentityClient(t, instance)

	page, err := roles.List(client, limitedRoles("limit=1000")).AllPages(t.Context())

	require.NoError(t, err)
	listed, err := roles.ExtractRoles(page)
	require.NoError(t, err)
	assert.NotEmpty(t, listed)
}

type limitedRoles string

func (q limitedRoles) ToRoleListQuery() (string, error) { return "?" + string(q), nil }

func TestKeystoneGroupListPaginationOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	userID := tokenUserID(t, provider)
	ids := []string{}
	for _, name := range []string{"alpha", "beta", "gamma"} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/groups",
			`{"group":{"name":"`+name+`"}}`)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var created struct{ Group struct{ ID string } }
		require.NoError(t, json.Unmarshal(data, &created))
		ids = append(ids, created.Group.ID)
		status, data = keystoneRequest(t, instance, admin, http.MethodPut,
			"/groups/"+created.Group.ID+"/users/"+userID, "")
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}
	slices.Sort(ids)
	get := func(t *testing.T, path, key string) limitedCollection {
		t.Helper()
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		return readLimitedCollection(t, data, key)
	}

	first := get(t, "/groups?limit=2", "groups")
	rest := get(t, "/groups?limit=2&marker="+ids[1], "groups")
	missing, _ := keystoneRequest(t, instance, admin, http.MethodGet, "/groups?marker=missing", "")

	require.Len(t, first.records, 2)
	assert.Equal(t, ids[:2], []string{first.records[0].ID, first.records[1].ID})
	assert.True(t, first.truncated)
	require.NotNil(t, first.next)
	assert.Equal(t, instance.URL+identityPath+"/groups?limit=2&marker="+ids[1], *first.next)
	require.Len(t, rest.records, 1)
	assert.Equal(t, ids[2], rest.records[0].ID)
	assert.False(t, rest.truncated)
	assert.Equal(t, http.StatusNotFound, missing)

	memberships := get(t, "/users/"+userID+"/groups?limit=1", "groups")
	assert.Len(t, memberships.records, 1)
	assert.True(t, memberships.truncated)
	assert.NotNil(t, memberships.next)

	members := get(t, "/groups/"+ids[0]+"/users?limit=1", "users")
	assert.Len(t, members.records, 1)
	assert.False(t, members.truncated)

	none := get(t, "/groups/"+ids[0]+"/users?limit=0", "users")
	assert.Empty(t, none.records)
	assert.True(t, none.truncated)
	assert.Nil(t, none.next)
}
