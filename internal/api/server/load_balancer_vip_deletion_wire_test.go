package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/network/drivers/neutron/allowed_address_pairs.py#L486-L506
func TestLoadBalancerDeletionFailsWhileATrunkHoldsItsPort(t *testing.T) {
	for name, trunkBody := range map[string]func(vipPort, otherPort string) string{
		"parent": func(vipPort, _ string) string { return fmt.Sprintf(`{"trunk":{"port_id":%q}}`, vipPort) },
		"subport": func(vipPort, otherPort string) string {
			return fmt.Sprintf(`{"trunk":{"port_id":%q,"sub_ports":[
				{"port_id":%q,"segmentation_type":"vlan","segmentation_id":7}]}}`, otherPort, vipPort)
		},
	} {
		t.Run(name, func(t *testing.T) {
			instance := startLoadBalancerServer(t)
			caller := newLoadBalancerCaller(t, instance)
			balancer := caller.balancer(t, caller.subnet(t), "web")
			balancerPath := loadBalancerPath + "/loadbalancers/" + balancer["id"].(string)
			listener := caller.listener(t, balancer["id"].(string), 80)
			vipPort := balancer["vip_port_id"].(string)
			portPath := "/network/v2.0/ports/" + vipPort
			network := caller.show(t, portPath, "port")["network_id"]
			other := caller.create(t, "/network/v2.0/ports", "port", fmt.Sprintf(`{"port":{"network_id":%q}}`, network))
			if name == "subport" {
				// Networking takes no port with a device as a subport.
				admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
				detached, answer := admin.send(t, http.MethodPut, portPath, `{"port":{"device_id":""}}`)
				require.Equal(t, http.StatusOK, detached, "%v", answer)
			}
			trunk := caller.create(
				t, "/network/v2.0/trunks", "trunk", trunkBody(vipPort, other["id"].(string)))

			accepted, _ := caller.send(t, http.MethodDelete, balancerPath+"?cascade=true", "")
			failed := caller.show(t, balancerPath, "loadbalancer")
			keptPort, _ := caller.send(t, http.MethodGet, portPath, "")
			goneListener, _ := caller.send(t, http.MethodGet, loadBalancerPath+"/listeners/"+listener, "")

			assert.Equal(t, http.StatusNoContent, accepted)
			assert.Equal(t, "ERROR", failed["provisioning_status"])
			assert.Equal(t, http.StatusOK, keptPort)
			assert.Equal(t, http.StatusNotFound, goneListener)

			freed, _ := caller.send(t, http.MethodDelete, "/network/v2.0/trunks/"+trunk["id"].(string), "")
			require.Equal(t, http.StatusNoContent, freed)
			retried, _ := caller.send(t, http.MethodDelete, balancerPath, "")
			gone, _ := caller.send(t, http.MethodGet, balancerPath, "")
			gonePort, _ := caller.send(t, http.MethodGet, portPath, "")
			assert.Equal(t, http.StatusNoContent, retried)
			assert.Equal(t, http.StatusNotFound, gone)
			assert.Equal(t, http.StatusNotFound, gonePort)
		})
	}
}

func TestLoadBalancerDeletionToleratesAMissingPort(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")
	balancerPath := loadBalancerPath + "/loadbalancers/" + balancer["id"].(string)
	removed, _ := caller.send(t, http.MethodDelete, "/network/v2.0/ports/"+balancer["vip_port_id"].(string), "")
	require.Equal(t, http.StatusNoContent, removed)

	accepted, _ := caller.send(t, http.MethodDelete, balancerPath, "")
	gone, _ := caller.send(t, http.MethodGet, balancerPath, "")

	assert.Equal(t, http.StatusNoContent, accepted)
	assert.Equal(t, http.StatusNotFound, gone)
}
