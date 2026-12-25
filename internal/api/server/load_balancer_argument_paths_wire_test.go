package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Octavia locks the load balancer before it reads the members.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/member.py#L427-L441
func TestLoadBalancerChecksItsStatusBeforeAnEmptyMemberBatch(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	pool := caller.pool(t, balancer)
	members := loadBalancerPath + "/pools/" + pool + "/members"
	require.Equal(t, http.StatusNoContent, loadBalancerControl(t, instance, http.MethodPut, "/hold-operations"))
	changing, answer := caller.send(t, http.MethodPut, loadBalancerPath+"/loadbalancers/"+balancer,
		`{"loadbalancer":{"name":"renamed"}}`)
	require.Equal(t, http.StatusOK, changing, "%v", answer)

	for _, body := range []string{`{}`, `{"members":null}`} {
		status, refusal := caller.send(t, http.MethodPut, members, body)

		assert.Equal(t, http.StatusConflict, status, body)
		assert.Contains(t, refusal["faultstring"], "is immutable and cannot be updated", body)
	}
}

// Every root reaches the same controller, which reads the last segment as a
// boolean, so only a true value may take the children along.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/load_balancer.py#L913-L931
func TestLoadBalancerCascadeSegmentOnEveryRoot(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	subnet := caller.subnet(t)
	for _, root := range []string{"/v2.0", "/v2.0/lbaas", "/v2", "/v2/lbaas"} {
		t.Run(root, func(t *testing.T) {
			balancer := caller.balancer(t, subnet, "web")["id"].(string)
			pool := caller.pool(t, balancer)
			path := fmt.Sprintf("/load-balancer%s/loadbalancers/%s", root, balancer)

			refused, _ := caller.send(t, http.MethodDelete, path+"/false", "")
			deeper, _ := caller.send(t, http.MethodDelete, path+"/true/true", "")
			kept, _ := caller.send(t, http.MethodGet, loadBalancerPath+"/pools/"+pool, "")
			deleted, _ := caller.send(t, http.MethodDelete, path+"/yes", "")
			gone, _ := caller.send(t, http.MethodGet, loadBalancerPath+"/pools/"+pool, "")

			assert.Equal(t, http.StatusBadRequest, refused)
			assert.Equal(t, http.StatusNotFound, deeper)
			assert.Equal(t, http.StatusOK, kept)
			assert.Equal(t, http.StatusNoContent, deleted)
			assert.Equal(t, http.StatusNotFound, gone)
		})
	}
}
