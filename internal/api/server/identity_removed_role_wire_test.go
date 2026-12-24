package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// credentialToken creates a credential with the given roles and returns its
// proof, its path, and a token issued from it.
func (w liveTokenWorld) credentialToken(t *testing.T, roles string) (proof, path, token string) {
	t.Helper()
	path = "/users/" + w.user + "/application_credentials"
	status, data := keystoneRequest(t, w.instance, w.token(t), http.MethodPost, path,
		`{"application_credential":{"name":"live-credential","secret":"s","roles":`+roles+`}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	id := decodeID(t, data, "application_credential")
	proof = credentialProof(id, "s")
	token, _ = issueToken(t, w.instance, proof)
	return proof, path + "/" + id, token
}

func (w liveTokenWorld) inspect(t *testing.T, subject string) (int, []byte) {
	t.Helper()
	status, _, data := request(t, w.instance, http.MethodGet, tokensPath, "",
		map[string]string{"X-Auth-Token": w.admin, "X-Subject-Token": subject})
	return status, data
}

// Keystone neither deletes the credential nor records an event here. It reads
// the user's roles again whenever it validates the token.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/models/token_model.py#L430-L446
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/assignment/core.py#L386-L445
func TestApplicationCredentialTokenFollowsRemovedRole(t *testing.T) {
	for name, assign := range map[string]func(*testing.T, liveTokenWorld) string{
		"user grant": func(t *testing.T, w liveTokenWorld) string { return w.grant(t, "users", w.user) },
		"user grant beside another role": func(t *testing.T, w liveTokenWorld) string {
			extra := createGrantResource(t, w.instance, w.admin, "role", `{"role":{"name":"live-extra"}}`)
			w.do(t, http.MethodPut, "/projects/"+w.project+"/users/"+w.user+"/roles/"+extra, "")
			return w.grant(t, "users", w.user)
		},
		"group grant": func(t *testing.T, w liveTokenWorld) string {
			w.do(t, http.MethodPut, "/groups/"+w.group+"/users/"+w.user, "")
			return w.grant(t, "groups", w.group)
		},
		"inherited grant": func(t *testing.T, w liveTokenWorld) string {
			path := "/OS-INHERIT/domains/" + w.domain + "/users/" + w.user + "/roles/" + memberRoleID +
				"/inherited_to_projects"
			w.do(t, http.MethodPut, path, "")
			return path
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLiveTokenWorld(t)
			granted := assign(t, w)
			proof, path, token := w.credentialToken(t, `[{"id":"`+memberRoleID+`"}]`)
			require.Equal(t, []int{200, 200, 200, 200, 200}, w.serviceStatuses(t, token))

			w.do(t, http.MethodDelete, granted, "")

			assert.Equal(t, []int{401, 401, 401, 401, 401}, w.serviceStatuses(t, token))
			status, data := w.inspect(t, token)
			assert.Equal(t, http.StatusNotFound, status)
			assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":404,"title":"Not Found",`+
				`"message":"Could not find token: %s."}}`, token), string(data))
			assertAuthError(t, w.instance, proof, http.StatusUnauthorized,
				"The request you have made requires authentication.")
			status, data = keystoneRequest(t, w.instance, w.admin, http.MethodGet, path, "")
			assert.Equal(t, http.StatusOK, status, "%s", data)

			w.do(t, http.MethodPut, granted, "")
			assert.Equal(t, []int{200, 200, 200, 200, 200}, w.serviceStatuses(t, token))
		})
	}
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/models/token_model.py#L430-L446
func TestApplicationCredentialTokenKeepsItsOtherRole(t *testing.T) {
	w := newLiveTokenWorld(t)
	extra := createGrantResource(t, w.instance, w.admin, "role", `{"role":{"name":"live-extra"}}`)
	member := w.grant(t, "users", w.user)
	w.do(t, http.MethodPut, "/projects/"+w.project+"/users/"+w.user+"/roles/"+extra, "")
	_, _, token := w.credentialToken(t, `[{"id":"`+memberRoleID+`"},{"id":"`+extra+`"}]`)

	w.do(t, http.MethodDelete, member, "")
	status, data := w.inspect(t, token)

	require.Equal(t, http.StatusOK, status, "%s", data)
	var inspected struct {
		Token struct {
			Roles []struct{ ID string } `json:"roles"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(data, &inspected))
	assert.Equal(t, []struct{ ID string }{{ID: extra}}, inspected.Token.Roles)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/assignment/core.py#L97-L112
func TestDeletedRoleRemovesItsApplicationCredentials(t *testing.T) {
	w := newLiveTokenWorld(t)
	extra := createGrantResource(t, w.instance, w.admin, "role", `{"role":{"name":"live-extra"}}`)
	w.grant(t, "users", w.user)
	w.do(t, http.MethodPut, "/projects/"+w.project+"/users/"+w.user+"/roles/"+extra, "")
	_, path, token := w.credentialToken(t, `[{"id":"`+memberRoleID+`"}]`)

	w.do(t, http.MethodDelete, "/roles/"+extra, "")

	status, _ := keystoneRequest(t, w.instance, w.admin, http.MethodGet, path, "")
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, []int{404, 401, 401, 401, 401}, w.serviceStatuses(t, token))
}
