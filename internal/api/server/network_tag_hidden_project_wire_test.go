package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L151-L204
func TestTagsOfAnotherProjectsPrivateResourcesAreRefusedByPolicy(t *testing.T) {
	f := newPortMACWireFixture(t)
	other := newTagCreateRoleClient(t, f.instance, f.targetProject, "member")
	auth := map[string]string{"X-Auth-Token": other.TokenID}
	for _, resource := range []struct{ path, key, member, body string }{
		{securityGroupsPath, "security_group", "security_group", `{"security_group":{"name":"private"}}`},
		{"/network/v2.0/subnetpools", "subnetpool", "subnetpool", `{"subnetpool":{"name":"private","prefixes":["10.20.0.0/16"]}}`},
	} {
		created := f.send(t, http.MethodPost, resource.path, resource.body, f.owner, http.StatusCreated)
		var object map[string]struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(created, &object))
		tags := resource.path + "/" + object[resource.key].ID + "/tags"

		read := f.send(t, http.MethodGet, tags, "", auth, http.StatusForbidden)
		written := f.send(t, http.MethodPut, tags+"/red", "", auth, http.StatusForbidden)

		assert.Equal(t, "rule:get_"+resource.member+":tags is disallowed by policy",
			decodeNeutronError(t, read).Message)
		assert.Equal(t, "rule:update_"+resource.member+":tags is disallowed by policy",
			decodeNeutronError(t, written).Message)
	}
}
