package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/credentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Keystone generic credentials, access rules, and access-rule tokens.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/credentials.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/token/provider.py#L256-L274
func TestGophercloudManagesCredentials(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	provider := authenticate(t, instance)
	client := identityClient(t, provider, instance.URL)
	userID, projectID := tokenUserID(t, provider), tokenProjectID(t, provider)

	cert, certErr := credentials.Create(ctx, client, credentials.CreateOpts{
		UserID: userID, Type: "cert", Blob: "certificate",
	}).Extract()
	require.NoError(t, certErr)
	ec2, ec2Err := credentials.Create(ctx, client, credentials.CreateOpts{
		UserID: userID, ProjectID: projectID, Type: "ec2", Blob: `{"access":"sdk-access","secret":"sdk-secret"}`,
	}).Extract()
	require.NoError(t, ec2Err)
	updated, updateErr := credentials.Update(ctx, client, cert.ID, credentials.UpdateOpts{Blob: "rotated"}).Extract()
	pages, listErr := credentials.List(client, credentials.ListOpts{Type: "ec2"}).AllPages(ctx)
	read, readErr := credentials.Get(ctx, client, ec2.ID).Extract()
	deleteErr := credentials.Delete(ctx, client, cert.ID).ExtractErr()
	missingErr := credentials.Get(ctx, client, cert.ID).Err

	assert.Equal(t, "certificate", cert.Blob)
	assert.Len(t, ec2.ID, 64)
	assert.Equal(t, `{"access": "sdk-access", "secret": "sdk-secret"}`, ec2.Blob)
	require.NoError(t, updateErr)
	assert.Equal(t, "rotated", updated.Blob)
	require.NoError(t, listErr)
	listed, err := credentials.ExtractCredentials(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, ec2.ID, listed[0].ID)
	require.NoError(t, readErr)
	assert.Equal(t, projectID, read.ProjectID)
	require.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusForbidden), "%v", missingErr)
}

func TestCredentialWireShapesAndErrors(t *testing.T) {
	instance := startServer(t, "")
	member, body := issueToken(t, instance, scopedPasswordRequest)
	var issued struct {
		Token struct {
			User struct{ ID string } `json:"user"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &issued))
	userID := issued.Token.User.ID

	status, data := keystoneRequest(t, instance, member, http.MethodPost, "/credentials",
		fmt.Sprintf(`{"credential":{"user_id":%q,"type":"totp","blob":"seed","project_id":null,"x-note":1}}`, userID))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created map[string]map[string]any
	require.NoError(t, json.Unmarshal(data, &created))
	id, _ := created["credential"]["id"].(string)
	assert.Equal(t, map[string]any{
		"id": id, "user_id": userID, "project_id": nil, "type": "totp", "blob": "seed", "x_note": float64(1),
		"links": map[string]any{"self": instance.URL + identityPath + "/credentials/" + id},
	}, created["credential"])

	for name, test := range map[string]struct {
		method, path, body string
		status             int
		message            string
	}{
		"missing type": {http.MethodPost, "/credentials", fmt.Sprintf(`{"credential":{"user_id":%q,"blob":"x"}}`, userID),
			http.StatusBadRequest, "Invalid input for field/attribute credential. Value: {'user_id': '" + userID +
				"', 'blob': 'x'}. 'type' is a required property"},
		"ec2 without project": {http.MethodPost, "/credentials",
			fmt.Sprintf(`{"credential":{"user_id":%q,"type":"ec2","blob":"{}"}}`, userID), http.StatusBadRequest,
			"Invalid input for field/attribute credential. Value: {'user_id': '" + userID +
				"', 'type': 'ec2', 'blob': '{}'}. 'project_id' is a required property"},
		"invalid ec2 blob": {http.MethodPost, "/credentials",
			fmt.Sprintf(`{"credential":{"user_id":%q,"type":"ec2","project_id":null,"blob":"nope"}}`, userID),
			http.StatusBadRequest, "Invalid blob in credential"},
		"another owner": {http.MethodPost, "/credentials", `{"credential":{"user_id":"x","type":"cert","blob":"x"}}`,
			http.StatusForbidden, "You are not authorized to perform the requested action: identity:create_credential."},
		"patch type": {http.MethodPatch, "/credentials/" + id, `{"credential":{"blob":"x","type":"cert"}}`,
			http.StatusBadRequest, "Additional properties are not allowed ('type' was unexpected)"},
		"patch missing": {http.MethodPatch, "/credentials/missing", `{"credential":{"blob":"x"}}`,
			http.StatusForbidden, "You are not authorized to perform the requested action: identity:update_credential."},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, member, test.method, test.path, test.body)

			require.Equal(t, test.status, status, "%s", data)
			assert.Contains(t, string(data), test.message)
		})
	}
}

func TestGophercloudManagesAccessRules(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	provider := authenticate(t, instance)
	client := identityClient(t, provider, instance.URL)
	userID := tokenUserID(t, provider)
	rule := applicationcredentials.AccessRule{Service: "compute", Path: "/v2.1/servers", Method: "GET"}

	created, createErr := applicationcredentials.Create(ctx, client, userID, applicationcredentials.CreateOpts{
		Name: "ruled", AccessRules: []applicationcredentials.AccessRule{rule},
	}).Extract()
	require.NoError(t, createErr)
	require.Len(t, created.AccessRules, 1)
	ruleID := created.AccessRules[0].ID
	pages, listErr := applicationcredentials.ListAccessRules(client, userID).AllPages(ctx)
	read, readErr := applicationcredentials.GetAccessRule(ctx, client, userID, ruleID).Extract()
	inUseErr := applicationcredentials.DeleteAccessRule(ctx, client, userID, ruleID).ExtractErr()
	require.NoError(t, applicationcredentials.Delete(ctx, client, userID, created.ID).ExtractErr())
	deleteErr := applicationcredentials.DeleteAccessRule(ctx, client, userID, ruleID).ExtractErr()

	rule.ID = ruleID
	assert.Equal(t, []applicationcredentials.AccessRule{rule}, created.AccessRules)
	require.NoError(t, listErr)
	listed, err := applicationcredentials.ExtractAccessRules(pages)
	require.NoError(t, err)
	assert.Equal(t, []applicationcredentials.AccessRule{rule}, listed)
	require.NoError(t, readErr)
	assert.Equal(t, rule, *read)
	assert.True(t, gophercloud.ResponseCodeIs(inUseErr, http.StatusForbidden), "%v", inUseErr)
	require.NoError(t, deleteErr)
}

func TestAccessRuleTokensOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	member, body := issueToken(t, instance, scopedPasswordRequest)
	var issued struct {
		Token struct {
			User struct{ ID string } `json:"user"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &issued))
	path := "/users/" + issued.Token.User.ID
	status, data := keystoneRequest(t, instance, member, http.MethodPost, path+"/application_credentials",
		`{"application_credential":{"name":"ruled","secret":"ruled-secret",`+
			`"access_rules":[{"service":"compute","path":"/v2.1/servers","method":"GET"}]}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var credential struct {
		ApplicationCredential struct {
			ID          string           `json:"id"`
			AccessRules []map[string]any `json:"access_rules"`
		} `json:"application_credential"`
	}
	require.NoError(t, json.Unmarshal(data, &credential))
	ruleID := credential.ApplicationCredential.AccessRules[0]["id"]
	ruled, _ := issueToken(t, instance, fmt.Sprintf(`{"auth":{"identity":{"methods":["application_credential"],`+
		`"application_credential":{"id":%q,"secret":"ruled-secret"}}}}`, credential.ApplicationCredential.ID))

	withoutHeader, _, withoutBody := request(t, instance, http.MethodGet, identityPath+"/auth/tokens", "",
		map[string]string{"X-Auth-Token": member, "X-Subject-Token": ruled})
	withHeader, _, withBody := request(t, instance, http.MethodGet, identityPath+"/auth/tokens", "",
		map[string]string{"X-Auth-Token": member, "X-Subject-Token": ruled, "OpenStack-Identity-Access-Rules": "1.0"})
	listStatus, listBody := keystoneRequest(t, instance, member, http.MethodGet, path+"/access_rules?method=GET", "")
	inUse, inUseBody := keystoneRequest(t, instance, member, http.MethodDelete, path+"/access_rules/"+ruleID.(string), "")
	foreign, foreignBody := keystoneRequest(t, instance, member, http.MethodGet, "/users/other/access_rules", "")

	assert.Equal(t, http.StatusNotFound, withoutHeader, "%s", withoutBody)
	assert.Contains(t, string(withoutBody), "Failed to validate token")
	require.Equal(t, http.StatusOK, withHeader, "%s", withBody)
	var token struct {
		Token struct {
			ApplicationCredential struct {
				AccessRules []map[string]any `json:"access_rules"`
			} `json:"application_credential"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(withBody, &token))
	assert.Equal(t, []map[string]any{{"id": ruleID, "service": "compute", "path": "/v2.1/servers", "method": "GET"}},
		token.Token.ApplicationCredential.AccessRules)
	require.Equal(t, http.StatusOK, listStatus, "%s", listBody)
	assert.JSONEq(t, fmt.Sprintf(`{"access_rules":[{"id":%q,"service":"compute","path":"/v2.1/servers","method":"GET",`+
		`"links":{"self":%q}}],"links":{"self":%q,"previous":null,"next":null}}`, ruleID,
		instance.URL+identityPath+"/access_rules/"+ruleID.(string),
		instance.URL+identityPath+path+"/access_rules?method=GET"), string(listBody))
	assert.Equal(t, http.StatusForbidden, inUse)
	assert.Contains(t, string(inUseBody), "May not delete access rule in use")
	assert.Equal(t, http.StatusForbidden, foreign)
	assert.Contains(t, string(foreignBody), "identity:list_access_rules")
}
