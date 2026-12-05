package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	readerRoleID = "8a8ab9a8e9d04a6a9f2c38e1b7d0c5f4"
	adminRoleID  = "5e2a9c7b3d1f4e8a0b6c4d2e9f7a1b3c"
)

func createRoleOverWire(t *testing.T, instance *httptest.Server, admin, body string) map[string]any {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/roles", body)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Role map[string]any `json:"role"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.Role
}

func adminIdentityClient(t *testing.T, instance *httptest.Server) *gophercloud.ServiceClient {
	t.Helper()
	provider := &gophercloud.ProviderClient{HTTPClient: *instance.Client()}
	provider.SetToken(issueAdminToken(t, instance, "").ID)
	return &gophercloud.ServiceClient{ProviderClient: provider, Endpoint: instance.URL + identityPath + "/"}
}

func TestRoleCreateReadUpdateDeleteOverWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	created := createRoleOverWire(t, instance, admin, `{"role":{"name":"observer","domain_id":"default"}}`)
	id := created["id"].(string)
	self := instance.URL + identityPath + "/roles/" + id
	getStatus, got := keystoneRequest(t, instance, admin, http.MethodGet, "/roles/"+id, "")
	headStatus, headBody := keystoneRequest(t, instance, admin, http.MethodHead, "/roles/"+id, "")
	patchStatus, patched := keystoneRequest(t, instance, admin, http.MethodPatch, "/roles/"+id,
		`{"role":{"description":"watches","options":{"immutable":true}}}`)
	deleteStatus, refused := keystoneRequest(t, instance, admin, http.MethodDelete, "/roles/"+id, "")

	assert.Regexp(t, keystoneID, id)
	expected := `{"role":{"id":"` + id + `","name":"observer","domain_id":"default","description":null,` +
		`"options":{},"links":{"self":"` + self + `"}}}`
	assert.Equal(t, http.StatusOK, getStatus)
	assert.JSONEq(t, expected, string(got))
	assert.Equal(t, http.StatusOK, headStatus)
	assert.Empty(t, headBody)
	assert.Equal(t, http.StatusOK, patchStatus, "%s", patched)
	assert.JSONEq(t, `{"role":{"id":"`+id+`","name":"observer","domain_id":"default","description":"watches",`+
		`"options":{"immutable":true},"links":{"self":"`+self+`"}}}`, string(patched))
	assert.Equal(t, http.StatusForbidden, deleteStatus)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":`+
		`"Unable to delete immutable role resource: `+"`"+id+`. Set resource option \"immutable\" to false first."}}`,
		string(refused))
}

func TestRoleListFiltersOverWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	createRoleOverWire(t, instance, admin, `{"role":{"name":"observer","domain_id":"default"}}`)

	names := func(query string) []string {
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/roles"+query, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		var listed struct {
			Roles []struct {
				Name string `json:"name"`
			} `json:"roles"`
			Links map[string]any `json:"links"`
		}
		require.NoError(t, json.Unmarshal(data, &listed))
		assert.Equal(t, map[string]any{
			"self": instance.URL + identityPath + "/roles" + query, "previous": nil, "next": nil,
		}, listed.Links)
		result := []string{}
		for _, role := range listed.Roles {
			result = append(result, role.Name)
		}
		return result
	}

	assert.Equal(t, []string{"reader", "member", "manager", "admin", "service"}, names(""))
	assert.Equal(t, []string{"observer"}, names("?domain_id=default"))
	assert.Equal(t, []string{"manager"}, names("?name=manager"))
	assert.Equal(t, []string{"member", "manager"}, names("?name__istartswith=M"))
	assert.Empty(t, names("?name=observer"))
}

func TestRoleRequestValidationOverWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for name, test := range map[string]struct{ method, path, body, message string }{
		"empty query name": {http.MethodGet, "/roles?name=", "",
			"Invalid input for field/attribute name. Value: . '' should be non-empty"},
		"bad query domain": {http.MethodGet, "/roles?domain_id=a%2Fb", "",
			"Invalid input for field/attribute domain_id. Value: a/b. 'a/b' does not match '^[a-zA-Z0-9-]+$'"},
		"missing name": {http.MethodPost, "/roles", `{"role":{}}`,
			"Invalid input for field/attribute role. Value: {}. 'name' is a required property"},
		"string immutable": {http.MethodPost, "/roles", `{"role":{"name":"x","options":{"immutable":"true"}}}`,
			"Invalid input for field/attribute immutable. Value: true. 'true' is not of type 'boolean', 'null'"},
		"empty patch": {http.MethodPatch, "/roles/" + readerRoleID, `{"role":{}}`,
			"Invalid input for field/attribute role. Value: {}. {} should be non-empty"},
		"changed id": {http.MethodPatch, "/roles/" + readerRoleID, `{"role":{"id":"other"}}`,
			"Cannot change ID"},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, test.method, test.path, test.body)

			assert.Equal(t, http.StatusBadRequest, status, "%s", data)
			assert.JSONEq(t, badRequestBody(test.message), string(data))
		})
	}

	status, _, data := request(t, instance, http.MethodPost, identityPath+"/roles", `{"role":{}}`, nil)
	assert.Equal(t, http.StatusBadRequest, status, "%s", data)
	status, _, data = request(t, instance, http.MethodPost, identityPath+"/roles", `{"role":{"name":"x"}}`, nil)
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.JSONEq(t, unauthorizedBody, string(data))
}

func TestImpliedRolesOverWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	observer := createRoleOverWire(t, instance, admin, `{"role":{"name":"observer"}}`)
	id := observer["id"].(string)
	base := instance.URL + identityPath + "/roles/"
	implication := "/roles/" + id + "/implies/" + readerRoleID

	putStatus, put := keystoneRequest(t, instance, admin, http.MethodPut, implication, "")
	getStatus, got := keystoneRequest(t, instance, admin, http.MethodGet, implication, "")
	headStatus, head := keystoneRequest(t, instance, admin, http.MethodHead, implication, "")
	listStatus, listed := keystoneRequest(t, instance, admin, http.MethodGet, "/roles/"+id+"/implies", "")
	adminStatus, prohibited := keystoneRequest(t, instance, admin, http.MethodPut,
		"/roles/"+id+"/implies/"+adminRoleID, "")
	deleteStatus, _ := keystoneRequest(t, instance, admin, http.MethodDelete, implication, "")
	goneStatus, gone := keystoneRequest(t, instance, admin, http.MethodGet, implication, "")

	inference := `{"role_inference":{` +
		`"prior_role":{"id":"` + id + `","name":"observer","links":{"self":"` + base + id + `"}},` +
		`"implies":{"id":"` + readerRoleID + `","name":"reader","links":{"self":"` + base + readerRoleID + `"}}},` +
		`"links":{"self":"` + base + id + "/implies/" + readerRoleID + `"}}`
	assert.Equal(t, http.StatusCreated, putStatus, "%s", put)
	assert.JSONEq(t, inference, string(put))
	assert.Equal(t, http.StatusOK, getStatus)
	assert.JSONEq(t, inference, string(got))
	assert.Equal(t, http.StatusNoContent, headStatus)
	assert.Empty(t, head)
	assert.Equal(t, http.StatusOK, listStatus)
	assert.JSONEq(t, `{"role_inference":{`+
		`"prior_role":{"id":"`+id+`","name":"observer","links":{"self":"`+base+id+`"}},`+
		`"implies":[{"id":"`+readerRoleID+`","name":"reader","links":{"self":"`+base+readerRoleID+`"}}]},`+
		`"links":{"self":"`+base+id+`/implies"}}`, string(listed))
	assert.Equal(t, http.StatusForbidden, adminStatus)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":"`+adminRoleID+
		` cannot be an implied roles."}}`, string(prohibited))
	assert.Equal(t, http.StatusNoContent, deleteStatus)
	assert.Equal(t, http.StatusNotFound, goneStatus)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"`+id+` does not imply `+
		readerRoleID+`."}}`, string(gone))
}

func TestRoleReadsRefuseMembersOverWire(t *testing.T) {
	instance := startServer(t, "")
	token, _ := issueToken(t, instance, scopedPasswordRequest)

	for _, test := range []struct{ method, path, action string }{
		{http.MethodGet, "/roles?domain_id=default", "identity:list_domain_roles"},
		{http.MethodGet, "/roles/" + readerRoleID + "/implies", "identity:list_implied_roles"},
		{http.MethodHead, "/roles/" + adminRoleID + "/implies/" + readerRoleID, "identity:check_implied_role"},
		{http.MethodPatch, "/roles/" + readerRoleID, "identity:update_role"},
		{http.MethodDelete, "/roles/" + readerRoleID, "identity:delete_role"},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			body := ""
			if test.method == http.MethodPatch {
				body = `{"role":{"name":"x"}}`
			}
			status, data := keystoneRequest(t, instance, token, test.method, test.path, body)

			assert.Equal(t, http.StatusForbidden, status, "%s", data)
			if test.method != http.MethodHead {
				assert.JSONEq(t, forbiddenBody(test.action), string(data))
			}
		})
	}

	status, data := keystoneRequest(t, instance, token, http.MethodGet, "/roles/missing/implies", "")
	assert.Equal(t, http.StatusNotFound, status)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find role: missing."}}`,
		string(data))
}

func TestGophercloudManagesRolesAndInferenceRules(t *testing.T) {
	instance := startServer(t, "")
	client := adminIdentityClient(t, instance)
	ctx := t.Context()

	created, err := roles.Create(ctx, client, roles.CreateOpts{
		Name: "observer", Description: "watches", Extra: map[string]any{"team": "qa"},
	}).Extract()
	require.NoError(t, err)
	description := "observes"
	updated, updateErr := roles.Update(ctx, client, created.ID, roles.UpdateOpts{Description: &description}).Extract()
	pages, listErr := roles.List(client, roles.ListOpts{Name: "observer"}).AllPages(ctx)
	rule, ruleErr := roles.CreateRoleInferenceRule(ctx, client, created.ID, readerRoleID).Extract()
	fetched, fetchErr := roles.GetRoleInferenceRule(ctx, client, created.ID, readerRoleID).Extract()
	inferences, inferencesErr := roles.ListRoleInferenceRules(ctx, client).Extract()
	ruleDeleteErr := roles.DeleteRoleInferenceRule(ctx, client, created.ID, readerRoleID).ExtractErr()
	deleteErr := roles.Delete(ctx, client, created.ID).ExtractErr()
	_, missingErr := roles.Get(ctx, client, created.ID).Extract()

	assert.Equal(t, "watches", created.Description)
	assert.Equal(t, "qa", created.Extra["team"])
	require.NoError(t, updateErr)
	assert.Equal(t, "observes", updated.Description)
	require.NoError(t, listErr)
	listed, err := roles.ExtractRoles(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
	require.NoError(t, ruleErr)
	assert.Equal(t, created.ID, rule.RoleInference.PriorRole.ID)
	assert.Equal(t, "reader", rule.RoleInference.ImpliedRole.Name)
	require.NoError(t, fetchErr)
	assert.Equal(t, rule, fetched)
	require.NoError(t, inferencesErr)
	priors := map[string][]string{}
	for _, inference := range inferences.RoleInferenceRuleList {
		for _, implied := range inference.ImpliedRoles {
			priors[inference.PriorRole.Name] = append(priors[inference.PriorRole.Name], implied.Name)
		}
	}
	assert.Equal(t, map[string][]string{
		"member": {"reader"}, "manager": {"member"}, "admin": {"manager"}, "observer": {"reader"},
	}, priors)
	assert.NoError(t, ruleDeleteErr)
	assert.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "%v", missingErr)
}
