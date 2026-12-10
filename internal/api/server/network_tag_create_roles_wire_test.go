package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tagCreateRoleWireError(t *testing.T, body []byte, kind, message string) {
	t.Helper()
	want, err := json.Marshal(map[string]any{"NeutronError": map[string]string{
		"type": kind, "message": message, "detail": "",
	}})
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(body))
}

func tagCreateRoleWireBatch(t *testing.T, count int) string {
	t.Helper()
	tags := make([]string, count)
	for i := range tags {
		tags[i] = fmt.Sprintf("role-tag-%02d", i)
	}
	body, err := json.Marshal(map[string]any{"tags": tags})
	require.NoError(t, err)
	return string(body)
}

// Empty and already-existing batches still enforce the project-member rule.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L228-L246
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/network.py#L183
func TestTagCreateOwnedReaderAndServiceDeniedWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	reader := newTagCreateRoleClient(t, f.instance, f.ownerProject, "reader")
	service := newTagCreateRoleClient(t, f.instance, f.ownerProject, "service")
	path := networksPath + "/" + f.networkID
	tagsPath := path + "/tags"
	f.send(t, http.MethodPut, tagsPath, `{"tags":["existing"]}`, f.owner, http.StatusOK)
	baseline := f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)
	tags := f.send(t, http.MethodGet, tagsPath, "", f.owner, http.StatusOK)
	for _, test := range []struct {
		name, payload, token string
	}{
		{"reader new tag", `{"tags":["new"]}`, reader.TokenID},
		{"reader empty batch", `{"tags":[]}`, reader.TokenID},
		{"reader existing tag", `{"tags":["existing"]}`, reader.TokenID},
		{"reader over-limit batch", tagCreateRoleWireBatch(t, 51), reader.TokenID},
		{"service is not a member", `{"tags":["new"]}`, service.TokenID},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodPost, tagsPath, test.payload,
				map[string]string{"X-Auth-Token": test.token}, http.StatusForbidden)

			tagCreateRoleWireError(t, body, "PolicyNotAuthorized", "rule:create_network:tags is disallowed by policy")
			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
			assert.JSONEq(t, string(tags), string(f.send(t, http.MethodGet, tagsPath, "", f.owner, http.StatusOK)))
		})
	}
	body := f.send(t, http.MethodPost, tagsPath, tagCreateRoleWireBatch(t, 51), f.owner, http.StatusBadRequest)
	tagCreateRoleWireError(t, body, "BadRequest", "Bad networks request: The number of tags exceed the per-resource limit of 50.")
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
}

// Body/list validation precedes parent lookup and authorization.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L144-L204
func TestTagCreateValidationBeforeReaderPolicyAndParentWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	reader := newTagCreateRoleClient(t, f.instance, f.ownerProject, "reader")
	auth := map[string]string{"X-Auth-Token": reader.TokenID}
	path := networksPath + "/" + f.networkID
	baseline := f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)
	longTag := strings.Repeat("x", 256)
	for _, test := range []struct{ name, payload, message string }{
		{"missing tags", `{}`, "Invalid tags body"},
		{"non-list", `{"tags":null}`, "'None' is not a list"},
		{"duplicate tags", `{"tags":["duplicate","duplicate"]}`, "Duplicate items in the list: 'duplicate'"},
		{"non-string", `{"tags":[3]}`, "'3' is not a valid string"},
		{"overlong tag", fmt.Sprintf(`{"tags":[%q]}`, longTag), "'" + longTag + "' exceeds maximum length of 255"},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, id := range []string{f.networkID, unknownTagResourceID} {
				body := f.send(t, http.MethodPost, networksPath+"/"+id+"/tags", test.payload, auth, http.StatusBadRequest)
				tagCreateRoleWireError(t, body, "InvalidInput", "Invalid input for operation: "+test.message+".")
			}
			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
		})
	}
}

// Unknown parent metadata fails before role enforcement; known foreign parents
// retain the sandbox's owner-only mutation boundary even after sharing.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L144-L204
func TestTagCreateParentLookupBeforeReaderPolicyWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	reader := newTagCreateRoleClient(t, f.instance, f.ownerProject, "reader")
	auth := map[string]string{"X-Auth-Token": reader.TokenID}
	body := f.send(t, http.MethodPost, networksPath+"/"+unknownTagResourceID+"/tags", `{"tags":["new"]}`,
		auth, http.StatusInternalServerError)
	tagCreateRoleWireError(t, body, "HTTPInternalServerError", "Request Failed: internal server error while processing your request.")
	path := networksPath + "/" + f.networkID
	for _, shared := range []bool{false, true} {
		if shared {
			f.send(t, http.MethodPost, rbacPoliciesPath, fmt.Sprintf(
				`{"rbac_policy":{"object_type":"network","object_id":%q,"target_tenant":%q,"action":"access_as_shared"}}`,
				f.networkID, f.targetProject), f.owner, http.StatusCreated)
		}
		baseline := f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)

		body := f.send(t, http.MethodPost, path+"/tags", `{"tags":["new"]}`, f.target, http.StatusForbidden)

		tagCreateRoleWireError(t, body, "PolicyNotAuthorized", "rule:create_network:tags is disallowed by policy")
		assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
	}
}
