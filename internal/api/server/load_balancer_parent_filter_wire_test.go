package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoadBalancerFiltersChildListsByTheirParent(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancerID := caller.balancer(t, caller.subnet(t), "parents")["id"].(string)
	listenerID := caller.listener(t, balancerID, 80)
	poolID := caller.pool(t, balancerID)
	policy := caller.l7Policy(t, listenerID, `"action":"REJECT"`)
	policyID := policy["id"].(string)
	rules := "/l7policies/" + policyID + "/rules"
	caller.send(t, http.MethodPost, loadBalancerPath+rules,
		`{"rule":{"type":"PATH","compare_type":"EQUAL_TO","value":"/a"}}`)
	caller.send(t, http.MethodPost, loadBalancerPath+"/pools/"+poolID+"/members",
		`{"member":{"address":"10.0.0.9","protocol_port":80}}`)

	for name, test := range map[string]struct {
		path, key string
		count     int
	}{
		"rules of the policy": {rules + "?l7policy_id=" + policyID, "rules", 1},
		"rules of another":    {rules + "?l7policy_id=" + balancerID, "rules", 0},
		"members of the pool": {"/pools/" + poolID + "/members?pool_id=" + poolID, "members", 1},
		"members of another":  {"/pools/" + poolID + "/members?pool_id=" + balancerID, "members", 0},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := caller.send(t, http.MethodGet, loadBalancerPath+test.path, "")

			assert.Equal(t, http.StatusOK, status, "%v", answer)
			assert.Len(t, answer[test.key], test.count)
		})
	}
}
