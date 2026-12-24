package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql.py#L209-L248
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql.py#L496-L534
func TestKeystoneZeroLimitUserAndGroupLists(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	list := func(path string) (int, *bool, *string) {
		t.Helper()
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		var body struct {
			Users     []json.RawMessage `json:"users"`
			Groups    []json.RawMessage `json:"groups"`
			Truncated *bool             `json:"truncated"`
			Links     struct {
				Next *string `json:"next"`
			} `json:"links"`
		}
		require.NoError(t, json.Unmarshal(data, &body))
		return len(body.Users) + len(body.Groups), body.Truncated, body.Links.Next
	}
	truncated := true
	everyUser, _, _ := list("/users")
	require.Positive(t, everyUser)

	for _, tc := range []struct {
		path      string
		count     int
		truncated *bool
		next      bool
	}{
		{"/users?limit=0", 0, &truncated, false},
		{"/users?limit=0&enabled=true", everyUser, &truncated, true},
		{"/users?limit=0&enabled=false", 0, &truncated, false},
		{"/users?limit=0&name=admin", 1, &truncated, true},
		{"/groups?limit=0", 0, nil, false},
		{"/groups?limit=0&name=absent", 0, &truncated, false},
	} {
		count, flag, next := list(tc.path)

		assert.Equal(t, tc.count, count, tc.path)
		assert.Equal(t, tc.truncated, flag, tc.path)
		assert.Equal(t, tc.next, next != nil, tc.path)
	}

	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/groups", `{"group":{"name":"operators"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)

	count, flag, next := list("/groups?limit=0")

	assert.Zero(t, count)
	assert.Equal(t, &truncated, flag)
	assert.Nil(t, next)

	count, flag, next = list("/groups?limit=0&name=operators")

	assert.Equal(t, 1, count)
	assert.Equal(t, &truncated, flag)
	assert.NotNil(t, next)
}
