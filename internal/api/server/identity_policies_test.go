package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/policies"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const computeServiceID = "f1746a2a9de3473aa728b42dd5da3c7d"

func TestGophercloudManagesPolicies(t *testing.T) {
	instance := startServer(t, "")
	client, ctx := domainAdminClient(t, instance, false), t.Context()

	created, err := policies.Create(ctx, client, policies.CreateOpts{
		Type: "application/json", Blob: []byte(`{"default": ""}`), Extra: map[string]any{"description": "rules"},
	}).Extract()
	require.NoError(t, err)
	other, err := policies.Create(ctx, client, policies.CreateOpts{Type: "text/plain", Blob: []byte("x")}).Extract()
	require.NoError(t, err)
	pages, err := policies.List(client, policies.ListOpts{Type: "application/json"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := policies.ExtractPolicies(pages)
	require.NoError(t, err)
	updated, err := policies.Update(ctx, client, created.ID, policies.UpdateOpts{Blob: []byte("{}")}).Extract()
	require.NoError(t, err)
	read, err := policies.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	deleteErr := policies.Delete(ctx, client, other.ID).ExtractErr()
	_, missingErr := policies.Get(ctx, client, other.ID).Extract()

	assert.Equal(t, "application/json", created.Type)
	assert.Equal(t, `{"default": ""}`, created.Blob)
	assert.Equal(t, map[string]any{"description": "rules"}, created.Extra)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
	assert.Equal(t, "{}", updated.Blob)
	assert.Equal(t, *updated, *read)
	assert.NoError(t, deleteErr)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "%v", missingErr)
}

func TestEndpointPolicyWireBodies(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/policies",
		`{"policy":{"type":"application/json","blob":"{}"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Policy struct {
			ID string `json:"id"`
		} `json:"policy"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	associations := "/policies/" + created.Policy.ID + "/OS-ENDPOINT-POLICY"

	missingStatus, missing := keystoneRequest(t, instance, admin, http.MethodGet,
		"/endpoints/"+computeEndpointID+"/OS-ENDPOINT-POLICY/policy", "")
	putStatus, _ := keystoneRequest(t, instance, admin, http.MethodPut,
		associations+"/services/"+computeServiceID+"/regions/RegionOne", "")
	checkStatus, _ := keystoneRequest(t, instance, admin, http.MethodHead,
		associations+"/services/"+computeServiceID+"/regions/RegionOne", "")
	serviceStatus, _ := keystoneRequest(t, instance, admin, http.MethodGet,
		associations+"/services/"+computeServiceID, "")
	_, endpoints := keystoneRequest(t, instance, admin, http.MethodGet, associations+"/endpoints", "")
	_, policy := keystoneRequest(t, instance, admin, http.MethodGet,
		"/endpoints/"+computeEndpointID+"/OS-ENDPOINT-POLICY/policy", "")
	deleteStatus, _ := keystoneRequest(t, instance, admin, http.MethodDelete,
		associations+"/services/"+computeServiceID+"/regions/RegionOne", "")
	repeatStatus, _ := keystoneRequest(t, instance, admin, http.MethodDelete,
		associations+"/services/"+computeServiceID+"/regions/RegionOne", "")

	assert.Equal(t, http.StatusNotFound, missingStatus)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":`+
		`"No policy is associated with endpoint `+computeEndpointID+`."}}`, string(missing))
	assert.Equal(t, http.StatusNoContent, putStatus)
	assert.Equal(t, http.StatusNoContent, checkStatus)
	assert.Equal(t, http.StatusNotFound, serviceStatus)
	assert.JSONEq(t, `{"endpoints":[{"id":"`+computeEndpointID+`","interface":"public","region_id":"RegionOne",`+
		`"service_id":"`+computeServiceID+`","url":"`+instance.URL+`/compute/v2.1/$(project_id)s",`+
		`"enabled":true,"links":{"self":"`+instance.URL+`/identity/v3/endpoints/`+computeEndpointID+`"}}],`+
		`"links":{"self":"`+instance.URL+`/identity/v3`+associations+`/endpoints","previous":null,"next":null}}`,
		string(endpoints))
	assert.JSONEq(t, `{"policy":{"id":"`+created.Policy.ID+`","type":"application/json","blob":"{}",`+
		`"links":{"self":"`+instance.URL+`/identity/v3/endpoints/`+created.Policy.ID+`"}}}`, string(policy))
	assert.Equal(t, http.StatusNoContent, deleteStatus)
	assert.Equal(t, http.StatusNoContent, repeatStatus)
}

func TestPolicyWireErrors(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member, _ := issueToken(t, instance, scopedPasswordRequest)
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/policies",
		`{"policy":{"type":"t","blob":"b"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Policy struct {
			ID string `json:"id"`
		} `json:"policy"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	createSchema := "{'type': 'object',\n     'properties': {'blob': {'type': 'string'},\n" +
		"                    'type': {'type': 'string', 'maxLength': 255}},\n     'required': ['blob', 'type'],\n" +
		"     'additionalProperties': True}"
	updateSchema := "{'type': 'object',\n     'properties': {'blob': {'type': 'string'},\n" +
		"                    'type': {'type': 'string', 'maxLength': 255}},\n     'minProperties': 1,\n" +
		"     'additionalProperties': True}"

	for name, test := range map[string]struct {
		token, method, path, body string
		status                    int
		message                   string
	}{
		"member lists policies": {
			member, http.MethodGet, "/policies", "", http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:list_policies.",
		},
		"member creates before validation": {
			member, http.MethodPost, "/policies", `{"policy":{}}`, http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:create_policy.",
		},
		"missing blob": {
			admin, http.MethodPost, "/policies", `{"policy":{"type":"t"}}`, http.StatusBadRequest,
			"'blob' is a required property\n\nFailed validating 'required' in schema:\n    " + createSchema +
				"\n\nOn instance:\n    {'type': 't'}",
		},
		"missing policy": {
			admin, http.MethodPost, "/policies", `{}`, http.StatusBadRequest,
			"'blob' is a required property\n\nFailed validating 'required' in schema:\n    " + createSchema +
				"\n\nOn instance:\n    {}",
		},
		"numeric blob": {
			admin, http.MethodPost, "/policies", `{"policy":{"type":"t","blob":1}}`, http.StatusBadRequest,
			"Invalid input for field 'blob': 1 is not of type 'string'\n\nFailed validating 'type' in " +
				"schema['properties']['blob']:\n    {'type': 'string'}\n\nOn instance['blob']:\n    1",
		},
		"policy list": {
			admin, http.MethodPost, "/policies", `{"policy":[]}`, http.StatusBadRequest,
			"[] is not of type 'object'\n\nFailed validating 'type' in schema:\n    " + createSchema +
				"\n\nOn instance:\n    []",
		},
		"empty update": {
			admin, http.MethodPatch, "/policies/" + created.Policy.ID, `{"policy":{}}`, http.StatusBadRequest,
			"{} should be non-empty\n\nFailed validating 'minProperties' in schema:\n    " + updateSchema +
				"\n\nOn instance:\n    {}",
		},
		"changed ID": {
			admin, http.MethodPatch, "/policies/" + created.Policy.ID, `{"policy":{"id":"other"}}`,
			http.StatusBadRequest, "Cannot change policy ID",
		},
		"unknown policy": {
			admin, http.MethodPatch, "/policies/missing", `{"policy":{"blob":"x"}}`, http.StatusNotFound,
			"Could not find policy: missing.",
		},
		"association policy first": {
			admin, http.MethodPut, "/policies/missing/OS-ENDPOINT-POLICY/endpoints/missing", "",
			http.StatusNotFound, "Could not find policy: missing.",
		},
		"association endpoint": {
			admin, http.MethodPut, "/policies/" + created.Policy.ID + "/OS-ENDPOINT-POLICY/endpoints/missing", "",
			http.StatusNotFound, "Could not find endpoint: missing.",
		},
		"association region": {
			admin, http.MethodGet, "/policies/" + created.Policy.ID + "/OS-ENDPOINT-POLICY/services/" +
				computeServiceID + "/regions/missing", "",
			http.StatusNotFound, "Could not find region: missing.",
		},
		"absent association": {
			admin, http.MethodGet, "/policies/" + created.Policy.ID + "/OS-ENDPOINT-POLICY/endpoints/" +
				computeEndpointID, "",
			http.StatusNotFound, "Could not find policy association.",
		},
		"member endpoint policy": {
			member, http.MethodGet, "/endpoints/missing/OS-ENDPOINT-POLICY/policy", "", http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:get_policy_for_endpoint.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, test.token, test.method, test.path, test.body)

			assert.Equal(t, test.status, status, "%s", data)
			var body struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(data, &body))
			assert.Equal(t, test.message, body.Error.Message)
		})
	}
}
