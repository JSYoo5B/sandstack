package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L1043-L1079
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L262-L276
func TestNeutronPageLinksFollowPolicyFilteringWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	other := issueAdminToken(t, instance, "").ID
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/security-groups",
		`{"security_group":{"name":"other"}}`, other)
	const rules = networkPath + "/v2.0/security-group-rules"

	list := func(query string) (int, []string) {
		status, body := networkPolicySend(t, instance, http.MethodGet, rules+query, "", owner.Token())
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Rules []struct{} `json:"security_group_rules"`
			Links []struct {
				Rel string `json:"rel"`
			} `json:"security_group_rules_links"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		relations := []string{}
		for _, link := range response.Links {
			relations = append(relations, link.Rel)
		}
		return len(response.Rules), relations
	}

	own, _ := list("")
	filtered, _ := list("?direction=egress&direction=ingress")
	assert.Equal(t, own, filtered)

	count, relations := list("?direction=egress&direction=ingress&limit=1000")
	assert.Equal(t, own, count)
	assert.Equal(t, "previous", strings.Join(relations, ","))
}
