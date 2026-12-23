package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/driver_hints.py#L40-L69
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/sql/core.py#L474-L493
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L972-L1004
func TestKeystoneNegativeListLimitsFollowTheDrivers(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	for _, name := range []string{"alpha", "beta"} {
		for collection, body := range map[string]string{
			"/users":    `{"user":{"name":%q}}`,
			"/groups":   `{"group":{"name":%q}}`,
			"/policies": `{"policy":{"blob":%q,"type":"application/json"}}`,
		} {
			status, data := keystoneRequest(t, instance, admin, http.MethodPost, collection, fmt.Sprintf(body, name))
			require.Equal(t, http.StatusCreated, status, "%s", data)
		}
	}
	type page struct {
		Records []struct {
			ID string `json:"id"`
		}
		Next      *string
		Truncated bool
	}
	list := func(t *testing.T, path, key string) page {
		t.Helper()
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		var body map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(data, &body))
		var result page
		require.NoError(t, json.Unmarshal(body[key], &result.Records))
		var links struct{ Next *string }
		require.NoError(t, json.Unmarshal(body["links"], &links))
		result.Next = links.Next
		if truncated, ok := body["truncated"]; ok {
			require.NoError(t, json.Unmarshal(truncated, &result.Truncated))
		}
		return result
	}

	for _, key := range []string{"users", "groups", "policies"} {
		t.Run("drops the last of "+key, func(t *testing.T) {
			all := list(t, "/"+key, key)
			require.GreaterOrEqual(t, len(all.Records), 2)

			cut := list(t, "/"+key+"?limit=-1", key)

			assert.Len(t, cut.Records, len(all.Records)-1)
			assert.True(t, cut.Truncated)
			require.NotNil(t, cut.Next)
			assert.Contains(t, *cut.Next, "limit=-1")
			assert.Contains(t, *cut.Next, "marker="+cut.Records[len(cut.Records)-1].ID)
		})
	}

	for _, key := range []string{"services", "endpoints", "credentials", "registered_limits", "limits"} {
		t.Run("empties "+key, func(t *testing.T) {
			cut := list(t, "/"+key+"?limit=-1", key)

			assert.Empty(t, cut.Records)
			assert.True(t, cut.Truncated)
			assert.Nil(t, cut.Next)
		})
	}

	t.Run("database refusals stay errors", func(t *testing.T) {
		for _, path := range []string{
			"/users?limit=-2", "/users?limit=-1&name=alpha", "/groups?limit=-1&name=alpha",
			"/services?limit=-1&type=identity", "/services?limit=-2", "/endpoints?limit=-1&interface=public",
			"/credentials?limit=-1&type=cert", "/registered_limits?limit=-1&resource_name=x",
			"/limits?limit=-1&resource_name=x", "/roles?limit=-1",
		} {
			status, data := keystoneRequest(t, instance, admin, http.MethodGet, path, "")

			assert.Equal(t, http.StatusInternalServerError, status, "%s %s", path, data)
		}
	})

}
