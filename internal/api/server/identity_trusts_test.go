package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/trusts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const trustsPath = "/OS-TRUST/trusts"

type wireTrustParties struct {
	member    string
	trustor   string
	project   string
	trustee   string
	trusteePw string
}

func wireTrustSetup(t *testing.T, instance *httptest.Server) wireTrustParties {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	member, body := issueToken(t, instance, scopedPasswordRequest)
	var issued struct {
		Token struct {
			User    struct{ ID string } `json:"user"`
			Project struct{ ID string } `json:"project"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &issued))
	return wireTrustParties{
		member:    member,
		trustor:   issued.Token.User.ID,
		project:   issued.Token.Project.ID,
		trustee:   createWireUser(t, instance, admin, "wire-trustee"),
		trusteePw: "wire-trustee-password",
	}
}

func (p wireTrustParties) body(extra string) string {
	return fmt.Sprintf(`{"trust":{"trustor_user_id":%q,"trustee_user_id":%q,"project_id":%q,`+
		`"impersonation":false,"roles":[{"name":"member"}]%s}}`, p.trustor, p.trustee, p.project, extra)
}

func (p wireTrustParties) tokenRequest(trustID string) string {
	return fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":%q,"password":%q}}},`+
		`"scope":{"OS-TRUST:trust":{"id":%q}}}}`, p.trustee, p.trusteePw, trustID)
}

// Keystone OS-TRUST API and trust-scoped tokens.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/trusts.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/render_token.py
func TestGophercloudManagesTrustsAndTrustTokens(t *testing.T) {
	instance := startServer(t, "")
	parties := wireTrustParties{}
	provider := authenticate(t, instance)
	client := identityClient(t, provider, instance.URL)
	admin := issueAdminToken(t, instance, "").ID
	parties.trustor, parties.project = tokenUserID(t, provider), tokenProjectID(t, provider)
	parties.trustee = createWireUser(t, instance, admin, "sdk-trustee")
	expiresAt := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)

	created, createErr := trusts.Create(t.Context(), client, trusts.CreateOpts{
		TrustorUserID: parties.trustor, TrusteeUserID: parties.trustee, ProjectID: parties.project,
		Impersonation: true, ExpiresAt: &expiresAt, Roles: []trusts.Role{{Name: "member"}},
	}).Extract()
	require.NoError(t, createErr)
	tokenResult := tokens.Create(t.Context(), client, &tokens.AuthOptions{
		UserID: parties.trustee, Password: "sdk-trustee-password", Scope: tokens.Scope{TrustID: created.ID},
	})
	var trustToken trusts.TokenExt
	tokenErr := tokenResult.ExtractInto(&trustToken)
	tokenUser, userErr := tokenResult.ExtractUser()
	fetched, getErr := trusts.Get(t.Context(), client, created.ID).Extract()
	rolePages, rolesErr := trusts.ListRoles(client, created.ID).AllPages(t.Context())
	role, roleErr := trusts.GetRole(t.Context(), client, created.ID, created.Roles[0].ID).Extract()
	listed, listErr := trusts.List(client, trusts.ListOpts{TrustorUserID: parties.trustor}).AllPages(t.Context())
	deleteErr := trusts.Delete(t.Context(), client, created.ID).ExtractErr()
	missingErr := trusts.Get(t.Context(), client, created.ID).Err

	assert.Equal(t, parties.trustor, created.TrustorUserID)
	assert.True(t, created.Impersonation)
	assert.Equal(t, expiresAt, created.ExpiresAt)
	assert.Equal(t, []trusts.Role{{ID: created.Roles[0].ID, Name: "member"}}, created.Roles)
	require.NoError(t, tokenErr)
	assert.Equal(t, created.ID, trustToken.Trust.ID)
	assert.True(t, trustToken.Trust.Impersonation)
	require.NoError(t, userErr)
	assert.Equal(t, parties.trustor, tokenUser.ID)
	require.NoError(t, getErr)
	assert.Equal(t, parties.project, fetched.ProjectID)
	require.NoError(t, rolesErr)
	roles, err := trusts.ExtractRoles(rolePages)
	require.NoError(t, err)
	assert.Equal(t, []trusts.Role{{ID: created.Roles[0].ID, Name: "member"}}, roles)
	require.NoError(t, roleErr)
	assert.Equal(t, "member", role.Name)
	require.NoError(t, listErr)
	found, err := trusts.ExtractTrusts(listed)
	require.NoError(t, err)
	assert.Len(t, found, 1)
	assert.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound))
}

func TestTrustWireShapes(t *testing.T) {
	instance := startServer(t, "")
	parties := wireTrustSetup(t, instance)

	status, data := keystoneRequest(t, instance, parties.member, http.MethodPost, trustsPath,
		parties.body(`,"remaining_uses":2,"note":"kept"`))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Trust map[string]any `json:"trust"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	trustID := created.Trust["id"].(string)
	tokenStatus, headers, tokenBody := request(t, instance, http.MethodPost, tokensPath,
		parties.tokenRequest(trustID), nil)
	listStatus, listBody := keystoneRequest(t, instance, parties.member, http.MethodGet, trustsPath+"?trustor_user_id="+
		parties.trustor, "")
	rolesStatus, rolesBody := keystoneRequest(t, instance, parties.member, http.MethodGet,
		trustsPath+"/"+trustID+"/roles", "")

	assert.Regexp(t, keystoneID, trustID)
	assert.Equal(t, map[string]any{
		"id": trustID, "trustor_user_id": parties.trustor, "trustee_user_id": parties.trustee,
		"project_id": parties.project, "impersonation": false, "expires_at": nil, "remaining_uses": float64(2),
		"deleted_at": nil, "redelegated_trust_id": nil, "redelegation_count": float64(0), "note": "kept",
		"links":       map[string]any{"self": instance.URL + identityPath + trustsPath + "/" + trustID},
		"roles_links": map[string]any{"self": instance.URL + identityPath + "/" + trustID + "/roles", "next": nil, "previous": nil},
		"roles": []any{map[string]any{
			"id": memberRoleID, "name": "member", "domain_id": nil, "description": nil,
			"options": map[string]any{"immutable": true},
			"links":   map[string]any{"self": instance.URL + identityPath + "/roles/" + memberRoleID},
		}},
	}, created.Trust)
	require.Equal(t, http.StatusCreated, tokenStatus, "%s", tokenBody)
	assert.NotEmpty(t, headers.Get("X-Subject-Token"))
	var token struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(t, json.Unmarshal(tokenBody, &token))
	assert.Equal(t, map[string]any{
		"id": trustID, "impersonation": false,
		"trustor_user": map[string]any{"id": parties.trustor}, "trustee_user": map[string]any{"id": parties.trustee},
	}, token.Token["OS-TRUST:trust"])
	assert.NotContains(t, token.Token, "is_domain")
	assert.Equal(t, parties.trustee, token.Token["user"].(map[string]any)["id"])
	assert.Equal(t, parties.project, token.Token["project"].(map[string]any)["id"])
	assert.Len(t, token.Token["roles"], 2)
	assert.Contains(t, token.Token, "catalog")
	assert.Equal(t, http.StatusOK, listStatus, "%s", listBody)
	assert.Contains(t, string(listBody), `"remaining_uses":1`)
	assert.NotContains(t, string(listBody), `"roles"`)
	assert.Equal(t, http.StatusOK, rolesStatus)
	var roles struct {
		Links map[string]any `json:"links"`
		Roles []any          `json:"roles"`
	}
	require.NoError(t, json.Unmarshal(rolesBody, &roles))
	assert.Equal(t, created.Trust["roles_links"], roles.Links)
	assert.Equal(t, created.Trust["roles"], roles.Roles)
}

func TestTrustWireErrors(t *testing.T) {
	instance := startServer(t, "")
	parties := wireTrustSetup(t, instance)
	admin := issueAdminToken(t, instance, "").ID

	for name, test := range map[string]struct {
		token, method, path, body string
		status                    int
		message                   string
	}{
		"zero remaining uses": {
			token: parties.member, method: http.MethodPost, path: trustsPath, body: parties.body(`,"remaining_uses":0`),
			status:  http.StatusBadRequest,
			message: "Invalid input for field/attribute remaining_uses. Value: 0. 0 is less than the minimum of 1",
		},
		"role with id and name": {
			token: parties.member, method: http.MethodPost, path: trustsPath, body: fmt.Sprintf(
				`{"trust":{"trustor_user_id":%q,"trustee_user_id":%q,"impersonation":false,`+
					`"roles":[{"id":"a","name":"b"}]}}`, parties.trustor, parties.trustee),
			status: http.StatusBadRequest,
			message: "Invalid input for field/attribute 0. Value: {'id': 'a', 'name': 'b'}. " +
				"{'id': 'a', 'name': 'b'} has too many properties",
		},
		"missing impersonation": {
			token: parties.member, method: http.MethodPost, path: trustsPath,
			body: `{"trust":{"trustor_user_id":"a","trustee_user_id":"b"}}`, status: http.StatusBadRequest,
			message: "Invalid input for field/attribute trust. Value: {'trustor_user_id': 'a', 'trustee_user_id': " +
				"'b'}. 'impersonation' is a required property",
		},
		"another trustor": {
			token: parties.member, method: http.MethodPost, path: trustsPath, body: fmt.Sprintf(
				`{"trust":{"trustor_user_id":%q,"trustee_user_id":%q,"impersonation":false}}`,
				parties.trustee, parties.trustor),
			status:  http.StatusForbidden,
			message: "You are not authorized to perform the requested action: identity:create_trust.",
		},
		"undefined role name": {
			token: parties.member, method: http.MethodPost, path: trustsPath,
			body:   parties.body(`,"roles":[{"name":"undefined"}]`),
			status: http.StatusNotFound, message: "Role undefined is not defined",
		},
		"unheld role": {
			token: parties.member, method: http.MethodPost, path: trustsPath,
			body:   parties.body(`,"roles":[{"name":"admin"}]`),
			status: http.StatusNotFound, message: "Could not find role: " + adminRoleID + ".",
		},
		"no roles for a project": {
			token: parties.member, method: http.MethodPost, path: trustsPath, body: parties.body(`,"roles":[]`),
			status:  http.StatusForbidden,
			message: "You are not authorized to perform the requested action: At least one role should be specified.",
		},
		"past expiry": {
			token: parties.member, method: http.MethodPost, path: trustsPath,
			body:   parties.body(`,"expires_at":"2000-01-01T00:00:00Z"`),
			status: http.StatusBadRequest, message: "The 'expires_at' must not be before now. The server could not " +
				"comply with the request since it is either malformed or otherwise incorrect. " +
				"The client is assumed to be in error.",
		},
		"redelegation with uses": {
			token: parties.member, method: http.MethodPost, path: trustsPath,
			body:   parties.body(`,"allow_redelegation":true,"remaining_uses":1`),
			status: http.StatusBadRequest, message: "remaining_uses must not be set if redelegation is allowed",
		},
		"member lists all trusts": {
			token: parties.member, method: http.MethodGet, path: trustsPath, status: http.StatusForbidden,
			message: "You are not authorized to perform the requested action: identity:list_trusts.",
		},
		"missing trust for a member": {
			token: parties.member, method: http.MethodGet, path: trustsPath + "/missing", status: http.StatusNotFound,
			message: "Could not find trust: missing.",
		},
		"missing trust for an admin": {
			token: admin, method: http.MethodDelete, path: trustsPath + "/missing", status: http.StatusNotFound,
			message: "Could not find trust: missing.",
		},
		"unknown trust scope": {
			method: http.MethodPost, path: "/auth/tokens", body: parties.tokenRequest("missing"),
			status: http.StatusUnauthorized, message: "The request you have made requires authentication.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, test.token, test.method, test.path, test.body)

			assert.Equal(t, test.status, status, "%s", data)
			assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%q}}`,
				test.status, http.StatusText(test.status), test.message), string(data))
		})
	}
}

func TestTrustTokenLifecycleOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	parties := wireTrustSetup(t, instance)
	status, data := keystoneRequest(t, instance, parties.member, http.MethodPost, trustsPath, parties.body(""))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Trust struct{ ID string } `json:"trust"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	trustToken, _ := issueToken(t, instance, parties.tokenRequest(created.Trust.ID))

	rescope, _, rescopeBody := request(t, instance, http.MethodPost, tokensPath, fmt.Sprintf(
		`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}}}}`, trustToken), nil)
	trusteeRead, trusteeReadBody := keystoneRequest(t, instance, trustToken, http.MethodGet, trustsPath+"/"+created.Trust.ID, "")
	deleted, _ := keystoneRequest(t, instance, parties.member, http.MethodDelete, trustsPath+"/"+created.Trust.ID, "")
	validated, _ := keystoneRequest(t, instance, trustToken, http.MethodGet, "/auth/catalog", "")

	assert.Equal(t, http.StatusForbidden, rescope)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":"You are not authorized to perform `+
		`the requested action: Using trust-scoped token to create another token. Create a new trust-scoped `+
		`token instead."}}`, string(rescopeBody))
	assert.Equal(t, http.StatusOK, trusteeRead, "%s", trusteeReadBody)
	assert.Equal(t, http.StatusNoContent, deleted)
	assert.Equal(t, http.StatusUnauthorized, validated)
}
