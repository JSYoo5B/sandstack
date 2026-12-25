package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The cases follow Keystone's own tests of redelegation.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/tests/unit/test_v3_auth.py#L4741-L5073
func TestTrustRedelegationOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	parties := wireTrustSetup(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	last := createWireUser(t, instance, admin, "wire-last")
	create := func(t *testing.T, token, trustee, attributes string) (int, map[string]any) {
		t.Helper()
		status, data := keystoneRequest(t, instance, token, http.MethodPost, trustsPath, fmt.Sprintf(
			`{"trust":{"trustor_user_id":%q,"trustee_user_id":%q,"project_id":%q,"roles":[{"name":"member"}],%s}}`,
			parties.trustor, trustee, parties.project, attributes))
		var answer struct{ Trust, Error map[string]any }
		require.NoError(t, json.Unmarshal(data, &answer))
		if answer.Trust == nil {
			return status, answer.Error
		}
		return status, answer.Trust
	}
	enter := func(t *testing.T, user, password, trustID string) (int, string, map[string]any) {
		t.Helper()
		status, headers, data := request(t, instance, http.MethodPost, tokensPath, fmt.Sprintf(
			`{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":%q,"password":%q}}},`+
				`"scope":{"OS-TRUST:trust":{"id":%q}}}}`, user, password, trustID), nil)
		var answer struct{ Token map[string]any }
		require.NoError(t, json.Unmarshal(data, &answer))
		return status, headers.Get("X-Subject-Token"), answer.Token
	}
	const renewable = `"impersonation":true,"allow_redelegation":true`
	created, parent := create(t, parties.member, parties.trustee, renewable+`,"expires_at":"2099-01-01T00:00:00.000000Z"`)
	require.Equal(t, http.StatusCreated, created, "%v", parent)
	parentID := parent["id"].(string)
	entered, token, _ := enter(t, parties.trustee, parties.trusteePw, parentID)
	require.Equal(t, http.StatusCreated, entered)

	for name, attributes := range map[string]string{
		"another count":  renewable + `,"redelegation_count":1`,
		"too many steps": renewable + `,"redelegation_count":4`,
		"longer life":    `"impersonation":true,"expires_at":"2100-01-01T00:00:00.000000Z"`,
		"counted uses":   `"impersonation":true,"remaining_uses":5`,
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := create(t, token, last, attributes)

			assert.Equal(t, http.StatusForbidden, status)
			assert.Equal(t, "You are not authorized to perform the requested action.", answer["message"])
		})
	}

	childStatus, child := create(t, token, last, `"impersonation":true,"redelegation_count":1`)
	require.Equal(t, http.StatusCreated, childStatus, "%v", child)
	childID := child["id"].(string)
	childEntered, childToken, body := enter(t, last, "wire-last-password", childID)
	require.Equal(t, http.StatusCreated, childEntered)
	terminated, _ := create(t, childToken, last, `"impersonation":true`)
	deleted, _ := keystoneRequest(t, instance, parties.member, http.MethodDelete, trustsPath+"/"+parentID, "")
	gone, _ := keystoneRequest(t, instance, parties.member, http.MethodGet, trustsPath+"/"+childID, "")
	reused, _, _ := enter(t, last, "wire-last-password", childID)

	assert.Equal(t, parentID, child["redelegated_trust_id"])
	assert.Equal(t, 0.0, child["redelegation_count"])
	assert.Equal(t, "2099-01-01T00:00:00.000000Z", child["expires_at"])
	assert.NotContains(t, child, "allow_redelegation")
	assert.Equal(t, map[string]any{
		"id": childID, "impersonation": true,
		"trustor_user": map[string]any{"id": parties.trustor}, "trustee_user": map[string]any{"id": last},
	}, body["OS-TRUST:trust"])
	assert.Equal(t, parties.trustor, body["user"].(map[string]any)["id"])
	assert.Equal(t, http.StatusForbidden, terminated)
	assert.Equal(t, http.StatusNoContent, deleted)
	assert.Equal(t, http.StatusNotFound, gone)
	assert.Equal(t, http.StatusUnauthorized, reused)
}
