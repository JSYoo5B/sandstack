package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tag GET enforces its resource read rule before looking up the individual tag.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L144-L226
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/network.py
func TestTagReadOwnedServiceDeniedAndReaderAllowedWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	service := newTagCreateRoleClient(t, f.instance, f.ownerProject, "service")
	reader := newTagCreateRoleClient(t, f.instance, f.ownerProject, "reader")
	serviceAuth := map[string]string{"X-Auth-Token": service.TokenID}
	readerAuth := map[string]string{"X-Auth-Token": reader.TokenID}
	path := networksPath + "/" + f.networkID
	tagsPath := path + "/tags"
	f.send(t, http.MethodPut, tagsPath, `{"tags":["existing"]}`, f.owner, http.StatusOK)
	baseline := f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)
	for _, suffix := range []string{"", "/existing", "/missing"} {
		body := f.send(t, http.MethodGet, tagsPath+suffix, "", serviceAuth, http.StatusForbidden)
		tagCreateRoleWireError(t, body, "PolicyNotAuthorized", "rule:get_network:tags is disallowed by policy")
	}
	assert.JSONEq(t, `{"tags":["existing"]}`, string(f.send(t, http.MethodGet, tagsPath, "", readerAuth, http.StatusOK)))
	f.send(t, http.MethodGet, tagsPath+"/existing", "", readerAuth, http.StatusNoContent)
	body := f.send(t, http.MethodGet, tagsPath+"/missing", "", readerAuth, http.StatusNotFound)
	tagCreateRoleWireError(t, body, "TagNotFound", "Tag missing could not be found.")
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
}

func TestTagReadValidationAndParentBeforeServicePolicyWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	service := newTagCreateRoleClient(t, f.instance, f.ownerProject, "service")
	auth := map[string]string{"X-Auth-Token": service.TokenID}
	path := networksPath + "/" + f.networkID
	baseline := f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)
	longTag := strings.Repeat("x", 256)
	for _, id := range []string{f.networkID, unknownTagResourceID} {
		body := f.send(t, http.MethodGet, networksPath+"/"+id+"/tags/"+longTag, "", auth, http.StatusBadRequest)
		tagCreateRoleWireError(t, body, "InvalidInput", "Invalid input for operation: '"+longTag+"' exceeds maximum length of 255.")
	}
	for _, suffix := range []string{"", "/missing"} {
		body := f.send(t, http.MethodGet, networksPath+"/"+unknownTagResourceID+"/tags"+suffix, "", auth, http.StatusInternalServerError)
		tagCreateRoleWireError(t, body, "HTTPInternalServerError", "Request Failed: internal server error while processing your request.")
	}
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
}

// External/shared predicates are alternatives to the reader-role policy.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/network.py
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/subnet.py
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/security_group.py
func TestTagReadSharedAndExternalRoleIndependentVisibilityWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	service := newTagCreateRoleClient(t, f.instance, f.targetProject, "service")
	auth := map[string]string{"X-Auth-Token": service.TokenID}
	created := f.send(t, http.MethodPost, securityGroupsPath, `{"security_group":{"name":"tag-read-shared"}}`, f.owner, http.StatusCreated)
	var group struct {
		Group struct {
			ID string `json:"id"`
		} `json:"security_group"`
	}
	require.NoError(t, json.Unmarshal(created, &group))
	require.NotEmpty(t, group.Group.ID)
	for _, object := range []struct{ kind, id string }{{"network", f.networkID}, {"security_group", group.Group.ID}} {
		f.send(t, http.MethodPost, rbacPoliciesPath, fmt.Sprintf(
			`{"rbac_policy":{"object_type":%q,"object_id":%q,"target_tenant":%q,"action":"access_as_shared"}}`,
			object.kind, object.id, f.targetProject), f.owner, http.StatusCreated)
	}
	for _, path := range []string{
		networksPath + "/" + f.networkID,
		subnetsPath + "/" + f.subnetID,
		securityGroupsPath + "/" + group.Group.ID,
	} {
		f.send(t, http.MethodPut, path+"/tags", `{"tags":["visible"]}`, f.owner, http.StatusOK)
		baseline := f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)

		assert.JSONEq(t, `{"tags":["visible"]}`, string(f.send(t, http.MethodGet, path+"/tags", "", auth, http.StatusOK)))
		f.send(t, http.MethodGet, path+"/tags/visible", "", auth, http.StatusNoContent)
		body := f.send(t, http.MethodGet, path+"/tags/missing", "", auth, http.StatusNotFound)
		tagCreateRoleWireError(t, body, "TagNotFound", "Tag missing could not be found.")
		assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
	}
	// A truly unscoped token has no effective reader role. External visibility
	// remains available without assigning it a project or new privileges.
	scoped, ok := service.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	user, err := scoped.ExtractUser()
	require.NoError(t, err)
	unscopedResult := tokens.Create(t.Context(), adminIdentityClient(t, f.instance), &tokens.AuthOptions{
		UserID: user.ID, Password: grantUserPassword,
	})
	unscoped, err := unscopedResult.ExtractToken()
	require.NoError(t, err)
	roles, err := unscopedResult.ExtractRoles()
	require.NoError(t, err)
	require.Empty(t, roles)
	for _, caller := range []map[string]string{auth, {"X-Auth-Token": unscoped.ID}} {
		for _, path := range []string{networksPath + "/" + externalNetworkID, subnetsPath + "/" + externalSubnetID} {
			assert.JSONEq(t, `{"tags":[]}`, string(f.send(t, http.MethodGet, path+"/tags", "", caller, http.StatusOK)))
			body := f.send(t, http.MethodGet, path+"/tags/missing", "", caller, http.StatusNotFound)
			tagCreateRoleWireError(t, body, "TagNotFound", "Tag missing could not be found.")
		}
	}
}
