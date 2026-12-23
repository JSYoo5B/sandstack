package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

// https://github.com/openstack/keystonemiddleware/blob/eb759f0972cd82615e28f65370a339b364096461/keystonemiddleware/auth_token/__init__.py#L521-L608
// https://github.com/openstack/keystonemiddleware/blob/eb759f0972cd82615e28f65370a339b364096461/keystonemiddleware/auth_token/_opts.py#L222-L243
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/auth.py#L293-L314
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/conf/token.py#L135-L145
func TestExpiredUserTokenWithAServiceToken(t *testing.T) {
	var elapsed atomic.Int64
	start := time.Now()
	handler, err := server.NewWithClock(testConfig(""), func() time.Time {
		return start.Add(time.Duration(elapsed.Load()))
	})
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)

	owner := authenticate(t, instance)
	expired := owner.Token()
	projectID := tokenProjectID(t, owner)
	admin := issueAdminToken(t, instance, "").ID
	login := func(name string, roleNames ...string) func() string {
		userID := createWireUser(t, instance, admin, name)
		for _, roleName := range roleNames {
			status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/roles?name="+roleName, "")
			require.Equal(t, http.StatusOK, status, "%s", data)
			var roles struct {
				Roles []struct{ ID string } `json:"roles"`
			}
			require.NoError(t, json.Unmarshal(data, &roles))
			require.Len(t, roles.Roles, 1)
			status, data = keystoneRequest(t, instance, admin, http.MethodPut,
				"/projects/"+projectID+"/users/"+userID+"/roles/"+roles.Roles[0].ID, "")
			require.Equal(t, http.StatusNoContent, status, "%s", data)
		}
		return func() string {
			token, body := issueToken(t, instance, `{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":"`+
				userID+`","password":"`+name+`-password"}}},"scope":{"project":{"id":"`+projectID+`"}}}}`)
			require.NotEmpty(t, token, "%s", body)
			return token
		}
	}
	serviceLogin := login("nova", "member", "service")
	memberLogin := login("member-only", "member")
	stale := serviceLogin()

	elapsed.Store(int64(2 * time.Hour))
	service, member := serviceLogin(), memberLogin()

	paths := []string{
		"/compute/v2.1/flavors", "/network/v2.0/ports", "/image/v2/images",
		"/volume/v3/" + projectID + "/volumes",
	}
	call := func(method, path, userToken, serviceToken string) int {
		headers := map[string]string{"X-Auth-Token": userToken}
		if serviceToken != "" {
			headers["X-Service-Token"] = serviceToken
		}
		status, _, _ := request(t, instance, method, path, "", headers)
		return status
	}
	for _, path := range paths {
		assert.Equal(t, http.StatusOK, call(http.MethodGet, path, expired, service), path)
		assert.Equal(t, http.StatusUnauthorized, call(http.MethodGet, path, expired, ""), path)
		assert.Equal(t, http.StatusUnauthorized, call(http.MethodGet, path, expired, member), path)
		assert.Equal(t, http.StatusUnauthorized, call(http.MethodGet, path, expired, stale), path)
		assert.Equal(t, http.StatusUnauthorized, call(http.MethodGet, path, expired+"x", service), path)
	}

	tokens := identityPath + "/auth/tokens"
	validate := func(method, query, caller, serviceToken string) int {
		status, _, _ := request(t, instance, method, tokens+query, "", map[string]string{
			"X-Auth-Token": caller, "X-Subject-Token": expired, "X-Service-Token": serviceToken,
		})
		return status
	}
	fresh := issueAdminToken(t, instance, "").ID
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		assert.Equal(t, http.StatusOK, validate(method, "?allow_expired=1", fresh, ""), method)
		assert.Equal(t, http.StatusNotFound, validate(method, "", fresh, ""), method)
		assert.Equal(t, http.StatusNotFound, validate(method, "?allow_expired=0", fresh, ""), method)
		assert.Equal(t, http.StatusUnauthorized, validate(method, "?allow_expired=1", expired, service), method)
	}
	assert.Equal(t, http.StatusOK, validate(http.MethodGet, "?allow_expired=1", service, ""))

	elapsed.Store(int64(49*time.Hour + time.Minute))
	service = serviceLogin()
	for _, path := range paths {
		assert.Equal(t, http.StatusUnauthorized, call(http.MethodGet, path, expired, service), path)
	}
	assert.Equal(t, http.StatusNotFound, validate(http.MethodGet, "?allow_expired=1", service, ""))
}
