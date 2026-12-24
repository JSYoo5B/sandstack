package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Flask reads one environ value, which the WSGI server joined with commas.
// https://github.com/pallets/werkzeug/blob/6604c3b8784ecc7cf5ac0b7412d916989b4c7d45/src/werkzeug/serving.py
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/rbac_enforcer/enforcer.py#L254-L283
func TestRepeatedSubjectTokenNamesNoToken(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	for _, test := range []struct{ method, path string }{
		{http.MethodGet, tokensPath},
		{http.MethodDelete, tokensPath},
		{http.MethodGet, identityPath + "/regions"},
	} {
		sent, err := http.NewRequestWithContext(t.Context(), test.method, instance.URL+test.path, nil)
		require.NoError(t, err)
		sent.Header.Set("X-Auth-Token", token)
		sent.Header.Add("X-Subject-Token", token)
		sent.Header.Add("X-Subject-Token", token)

		response, err := instance.Client().Do(sent)

		require.NoError(t, err)
		var body struct {
			Error struct{ Message string } `json:"error"`
		}
		require.NoError(t, json.NewDecoder(response.Body).Decode(&body))
		require.NoError(t, response.Body.Close())
		assert.Equal(t, http.StatusNotFound, response.StatusCode, "%s %s", test.method, test.path)
		assert.Equal(t, "Could not recognize Fernet token", body.Error.Message, "%s %s", test.method, test.path)
	}
	status, _, _ := request(t, instance, http.MethodGet, tokensPath, "",
		map[string]string{"X-Auth-Token": token, "X-Subject-Token": token})
	assert.Equal(t, http.StatusOK, status)
}

// The tag table's primary key refuses the second row, and the manager renames
// the conflict.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/core.py#L437-L453
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/backends/sql_model.py#L118-L131
func TestProjectTagsEqualAfterStrippingConflict(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	project := createGrantProject(t, instance, admin, "tagged", "default")
	path := "/projects/" + project + "/tags"
	status, data := keystoneRequest(t, instance, admin, http.MethodPut, path, `{"tags":["kept"]}`)
	require.Equal(t, http.StatusOK, status, "%s", data)

	refused, refusedBody := keystoneRequest(t, instance, admin, http.MethodPut, path, `{"tags":["one"," one"]}`)
	_, tags := keystoneRequest(t, instance, admin, http.MethodGet, path, "")

	assert.Equal(t, http.StatusConflict, refused)
	assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":409,"title":"Conflict","message":"Conflict occurred attempting `+
		`to store project - it is not permitted to have two projects with either the same name or same id in the `+
		`same domain: name is , project id %s."}}`, project), string(refusedBody))
	assert.Contains(t, string(tags), `["kept"]`)
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/endpoints.py#L42-L68
func TestEmptyEndpointRegionCreatesARegion(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	service := createGrantResource(t, instance, admin, "service", `{"service":{"type":"empty-region"}}`)
	create := func(field string) (int, map[string]any) {
		status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/endpoints", fmt.Sprintf(
			`{"endpoint":{"interface":"public","service_id":%q,"url":"http://service.example"%s}}`, service, field))
		var body struct {
			Endpoint map[string]any `json:"endpoint"`
		}
		require.NoError(t, json.Unmarshal(data, &body))
		return status, body.Endpoint
	}

	missing, _ := create(`,"region_id":""`)
	named, empty := create(`,"region":""`)
	plain, none := create("")
	_, listed := keystoneRequest(t, instance, admin, http.MethodGet, "/regions", "")

	assert.Equal(t, http.StatusBadRequest, missing)
	require.Equal(t, http.StatusCreated, named)
	assert.Equal(t, "", empty["region_id"])
	assert.Equal(t, "", empty["region"])
	require.Equal(t, http.StatusCreated, plain)
	assert.Nil(t, none["region_id"])
	var regions struct {
		Regions []struct{ ID string } `json:"regions"`
	}
	require.NoError(t, json.Unmarshal(listed, &regions))
	assert.Contains(t, regions.Regions, struct{ ID string }{ID: ""})
}

// Keystone stores the field and still scopes the credential to the project.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/application_credential/schema.py#L184
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/application_credential/backends/sql.py#L27-L46
func TestApplicationCredentialStoresSystem(t *testing.T) {
	instance := startServer(t, "")
	owner := issueDelegatedCredentialOwner(t, instance)
	system := func(data []byte) any {
		var body map[string]map[string]any
		require.NoError(t, json.Unmarshal(data, &body))
		return body["application_credential"]["system"]
	}

	status, created := keystoneRequest(t, instance, owner.token, http.MethodPost, owner.path(),
		`{"application_credential":{"name":"deploy","secret":"s","system":"all"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", created)
	id := decodeID(t, created, "application_credential")
	_, read := keystoneRequest(t, instance, owner.token, http.MethodGet, owner.path()+"/"+id, "")
	_, issued := issueToken(t, instance, credentialProof(id, "s"))

	assert.Equal(t, "all", system(created))
	assert.Equal(t, "all", system(read))
	var token struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issued, &token))
	assert.Contains(t, token.Token, "project")
	assert.NotContains(t, token.Token, "system")
}
