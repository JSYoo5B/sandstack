package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type liveTokenWorld struct {
	instance                            *httptest.Server
	admin, domain, project, user, group string
}

func newLiveTokenWorld(t *testing.T) liveTokenWorld {
	t.Helper()
	return newLiveTokenWorldOn(t, startServer(t, ""))
}

func newLiveTokenWorldOn(t *testing.T, instance *httptest.Server) liveTokenWorld {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	domain := createGrantDomain(t, instance, admin, "live-domain")
	return liveTokenWorld{
		instance: instance, admin: admin, domain: domain,
		project: createGrantProject(t, instance, admin, "live-project", domain),
		user:    createGrantUser(t, instance, admin, "live-user", domain),
		group: createGrantResource(t, instance, admin, "group",
			fmt.Sprintf(`{"group":{"name":"live-group","domain_id":%q}}`, domain)),
	}
}

func (w liveTokenWorld) do(t *testing.T, method, path, body string) {
	t.Helper()
	status, data := keystoneRequest(t, w.instance, w.admin, method, path, body)
	require.Less(t, status, http.StatusMultipleChoices, "%s %s: %s", method, path, data)
}

func (w liveTokenWorld) grant(t *testing.T, actor, id string) string {
	t.Helper()
	path := "/projects/" + w.project + "/" + actor + "/" + id + "/roles/" + memberRoleID
	w.do(t, http.MethodPut, path, "")
	return path
}

func (w liveTokenWorld) token(t *testing.T) string {
	t.Helper()
	status, token, data := scopedUserToken(t, w.instance, w.user, fmt.Sprintf(`{"project":{"id":%q}}`, w.project))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	return token
}

func (w liveTokenWorld) serviceStatuses(t *testing.T, token string) []int {
	t.Helper()
	headers := map[string]string{"X-Auth-Token": token}
	var statuses []int
	for _, path := range []string{
		identityPath + "/auth/projects",
		computePath + "/" + w.project + "/servers",
		networkPath + "/v2.0/networks",
		imagePath + "/v2/images",
		volumePath + "/" + w.project + "/volumes",
	} {
		status, _, _ := request(t, w.instance, http.MethodGet, path, "", headers)
		statuses = append(statuses, status)
	}
	return statuses
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/middleware/auth_context.py
func (w liveTokenWorld) assertCallerGone(t *testing.T, token, message string) {
	t.Helper()
	headers := map[string]string{"X-Auth-Token": token}
	for _, path := range []string{"/auth/projects", "/users/" + w.user, "/no-such-route"} {
		status, _, body := request(t, w.instance, http.MethodGet, identityPath+path, "", headers)
		assert.Equal(t, http.StatusNotFound, status, path)
		assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":404,"title":"Not Found","message":%q}}`, message),
			string(body), path)
	}
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/token_model.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/revoke/backends/sql.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/core.py
func TestChangesAnswerEveryServiceFromLiveState(t *testing.T) {
	direct := func(t *testing.T, w liveTokenWorld) string { return w.grant(t, "users", w.user) }
	viaGroup := func(t *testing.T, w liveTokenWorld) string {
		w.do(t, http.MethodPut, "/groups/"+w.group+"/users/"+w.user, "")
		return w.grant(t, "groups", w.group)
	}
	inherited := func(t *testing.T, w liveTokenWorld) string {
		path := "/OS-INHERIT/domains/" + w.domain + "/users/" + w.user + "/roles/" + memberRoleID +
			"/inherited_to_projects"
		w.do(t, http.MethodPut, path, "")
		return path
	}
	patch := func(kind string, id func(liveTokenWorld) string, body string) func(*testing.T, liveTokenWorld, string) {
		return func(t *testing.T, w liveTokenWorld, _ string) {
			w.do(t, http.MethodPatch, "/"+kind+"/"+id(w), body)
		}
	}
	remove := func(path func(liveTokenWorld, string) string) func(*testing.T, liveTokenWorld, string) {
		return func(t *testing.T, w liveTokenWorld, granted string) {
			w.do(t, http.MethodDelete, path(w, granted), "")
		}
	}
	userID := func(w liveTokenWorld) string { return w.user }
	projectID := func(w liveTokenWorld) string { return w.project }
	domainID := func(w liveTokenWorld) string { return w.domain }
	grantPath := func(_ liveTokenWorld, granted string) string { return granted }
	cases := []struct {
		name            string
		assign          func(*testing.T, liveTokenWorld) string
		change, restore func(*testing.T, liveTokenWorld, string)
		survivesRestore bool
		gone            string
	}{
		{name: "user disabled", assign: direct,
			change:  patch("users", userID, `{"user":{"enabled":false}}`),
			restore: patch("users", userID, `{"user":{"enabled":true}}`)},
		{name: "password set", assign: direct,
			change: patch("users", userID, fmt.Sprintf(`{"user":{"password":%q}}`, grantUserPassword))},
		{name: "project disabled", assign: direct, survivesRestore: true,
			gone:    "Unable to validate token because project PROJECT is disabled",
			change:  patch("projects", projectID, `{"project":{"enabled":false}}`),
			restore: patch("projects", projectID, `{"project":{"enabled":true}}`)},
		{name: "domain disabled", assign: direct, survivesRestore: true,
			gone:    "Unable to validate token because domain DOMAIN is disabled",
			change:  patch("domains", domainID, `{"domain":{"enabled":false}}`),
			restore: patch("domains", domainID, `{"domain":{"enabled":true}}`)},
		{name: "user deleted", assign: direct, gone: "Could not find user: USER.",
			change: remove(func(w liveTokenWorld, _ string) string { return "/users/" + w.user })},
		{name: "project deleted", assign: direct, gone: "Could not find project: PROJECT.",
			change: remove(func(w liveTokenWorld, _ string) string { return "/projects/" + w.project })},
		{name: "grant removed", assign: direct, change: remove(grantPath)},
		{name: "inherited grant removed", assign: inherited, change: remove(grantPath)},
		{name: "group grant removed", assign: viaGroup, change: remove(grantPath)},
		{name: "membership removed", assign: viaGroup,
			change: remove(func(w liveTokenWorld, _ string) string { return "/groups/" + w.group + "/users/" + w.user })},
		{name: "group deleted", assign: viaGroup,
			change: remove(func(w liveTokenWorld, _ string) string { return "/groups/" + w.group })},
		{name: "user tokens revoked", assign: direct,
			change: remove(func(w liveTokenWorld, _ string) string { return "/users/" + w.user + "/tokens" })},
	}
	allowed := []int{http.StatusOK, http.StatusOK, http.StatusOK, http.StatusOK, http.StatusOK}
	refused := []int{
		http.StatusUnauthorized, http.StatusUnauthorized, http.StatusUnauthorized,
		http.StatusUnauthorized, http.StatusUnauthorized,
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newLiveTokenWorld(t)
			granted := tc.assign(t, w)
			token := w.token(t)
			require.Equal(t, allowed, w.serviceStatuses(t, token))

			tc.change(t, w, granted)

			want := refused
			if tc.gone != "" {
				want = append([]int{http.StatusNotFound}, refused[1:]...)
				message := strings.NewReplacer("PROJECT", w.project, "DOMAIN", w.domain, "USER", w.user).Replace(tc.gone)
				w.assertCallerGone(t, token, message)
			}
			assert.Equal(t, want, w.serviceStatuses(t, token))
			if tc.restore != nil {
				tc.restore(t, w, granted)
				want = refused
				if tc.survivesRestore {
					want = allowed
				}
				assert.Equal(t, want, w.serviceStatuses(t, token))
			}
		})
	}
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/core.py
func TestRoleDeletionLeavesTokensThatKeepAnotherRole(t *testing.T) {
	w := newLiveTokenWorld(t)
	implying := createGrantResource(t, w.instance, w.admin, "role", `{"role":{"name":"live-implying"}}`)
	extra := createGrantResource(t, w.instance, w.admin, "role", `{"role":{"name":"live-extra"}}`)
	w.do(t, http.MethodPut, "/roles/"+implying+"/implies/"+memberRoleID, "")
	for _, role := range []string{implying, extra} {
		w.do(t, http.MethodPut, "/projects/"+w.project+"/users/"+w.user+"/roles/"+role, "")
	}
	token := w.token(t)
	require.Equal(t, []int{200, 200, 200, 200, 200}, w.serviceStatuses(t, token))

	w.do(t, http.MethodDelete, "/roles/"+extra, "")
	kept := w.serviceStatuses(t, token)
	w.do(t, http.MethodDelete, "/roles/"+implying, "")

	assert.Equal(t, []int{200, 200, 200, 200, 200}, kept)
	assert.Equal(t, []int{401, 401, 401, 401, 401}, w.serviceStatuses(t, token))
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/revoke/backends/sql.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/application_credential/core.py
func TestDelegatedTokensFollowTheirOwnerAndDelegation(t *testing.T) {
	ownPassword := func(w liveTokenWorld) string {
		return fmt.Sprintf(`{"user":{"password":%q}}`, grantUserPassword)
	}
	delegations := map[string]func(*testing.T, liveTokenWorld, string) (string, string){
		"trust": func(t *testing.T, w liveTokenWorld, owner string) (string, string) {
			trustee := createGrantUser(t, w.instance, w.admin, "live-trustee", w.domain)
			status, data := keystoneRequest(t, w.instance, owner, http.MethodPost, trustsPath,
				fmt.Sprintf(`{"trust":{"trustor_user_id":%q,"trustee_user_id":%q,"project_id":%q,`+
					`"impersonation":false,"roles":[{"id":%q}]}}`, w.user, trustee, w.project, memberRoleID))
			require.Equal(t, http.StatusCreated, status, "%s", data)
			id := decodeID(t, data, "trust")
			status, token, data := scopedUserToken(t, w.instance, trustee, fmt.Sprintf(`{"OS-TRUST:trust":{"id":%q}}`, id))
			require.Equal(t, http.StatusCreated, status, "%s", data)
			return token, "/OS-TRUST/trusts/" + id
		},
		"application credential": func(t *testing.T, w liveTokenWorld, owner string) (string, string) {
			path := "/users/" + w.user + "/application_credentials"
			status, data := keystoneRequest(t, w.instance, owner, http.MethodPost, path,
				`{"application_credential":{"name":"live-credential","secret":"live-secret"}}`)
			require.Equal(t, http.StatusCreated, status, "%s", data)
			id := decodeID(t, data, "application_credential")
			token, _ := issueToken(t, w.instance, fmt.Sprintf(`{"auth":{"identity":{`+
				`"methods":["application_credential"],`+
				`"application_credential":{"id":%q,"secret":"live-secret"}}}}`, id))
			return token, path + "/" + id
		},
	}
	for name, delegate := range delegations {
		for _, change := range []string{"owner password set", "delegation deleted"} {
			t.Run(name+" "+change, func(t *testing.T) {
				w := newLiveTokenWorld(t)
				w.grant(t, "users", w.user)
				owner := w.token(t)
				token, path := delegate(t, w, owner)
				require.Equal(t, []int{200, 200, 200, 200, 200}, w.serviceStatuses(t, token))

				want := []int{401, 401, 401, 401, 401}
				if change == "delegation deleted" {
					want[0] = http.StatusNotFound
				}
				if change == "owner password set" {
					w.do(t, http.MethodPatch, "/users/"+w.user, ownPassword(w))
				} else {
					status, data := keystoneRequest(t, w.instance, w.token(t), http.MethodDelete, path, "")
					require.Equal(t, http.StatusNoContent, status, "%s", data)
				}

				assert.Equal(t, want, w.serviceStatuses(t, token))
			})
		}
	}
}

func TestDependencyErrorsKeepTheirAnswerWhenAuthenticating(t *testing.T) {
	w := newLiveTokenWorld(t)
	w.grant(t, "users", w.user)
	owner := w.token(t)
	status, data := keystoneRequest(t, w.instance, owner, http.MethodPost,
		"/users/"+w.user+"/application_credentials",
		`{"application_credential":{"name":"live","secret":"fixture-secret"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	credential := decodeID(t, data, "application_credential")
	trustee := createGrantUser(t, w.instance, w.admin, "live-trustee", w.domain)
	status, data = keystoneRequest(t, w.instance, owner, http.MethodPost, trustsPath,
		fmt.Sprintf(`{"trust":{"trustor_user_id":%q,"trustee_user_id":%q,"project_id":%q,`+
			`"impersonation":false,"roles":[{"id":%q}]}}`, w.user, trustee, w.project, memberRoleID))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	trust := decodeID(t, data, "trust")
	status, trustToken, data := scopedUserToken(t, w.instance, trustee, fmt.Sprintf(`{"OS-TRUST:trust":{"id":%q}}`, trust))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	status, data = keystoneRequest(t, w.instance, owner, http.MethodDelete, trustsPath+"/"+trust, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)

	rescoped, _, rescopedBody := request(t, w.instance, http.MethodPost, tokensPath,
		fmt.Sprintf(`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}}}}`, trustToken), nil)
	w.do(t, http.MethodPatch, "/projects/"+w.project, `{"project":{"enabled":false}}`)
	refused, _, refusedBody := request(t, w.instance, http.MethodPost, tokensPath,
		fmt.Sprintf(`{"auth":{"identity":{"methods":["application_credential"],`+
			`"application_credential":{"id":%q,"secret":"fixture-secret"}}}}`, credential), nil)

	assert.Equal(t, http.StatusUnauthorized, rescoped, "%s", rescopedBody)
	assert.Equal(t, http.StatusNotFound, refused)
	assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":404,"title":"Not Found",`+
		`"message":"Unable to validate token because project %s is disabled"}}`, w.project), string(refusedBody))
}

func decodeID(t *testing.T, data []byte, key string) string {
	t.Helper()
	var body map[string]map[string]any
	require.NoError(t, json.Unmarshal(data, &body))
	id, ok := body[key]["id"].(string)
	require.True(t, ok, "%s", data)
	return id
}
