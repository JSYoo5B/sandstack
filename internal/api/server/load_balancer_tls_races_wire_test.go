package server_test

import (
	"fmt"
	"net/http"
	"path"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The two services lock separately, so a secret can go away between the reads
// of one check.
func TestLoadBalancerChecksACertificateThatIsBeingDeleted(t *testing.T) {
	const rounds = 12
	instance := startLoadBalancerServerWithKeys(t)
	caller := newLoadBalancerCaller(t, instance)
	balancerID := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	certificate, key := keyPair(t)
	create := func(port int, reference string) (int, any) {
		status, answer := caller.send(t, http.MethodPost, loadBalancerPath+"/listeners", fmt.Sprintf(
			`{"listener":{"loadbalancer_id":%q,"protocol":"TERMINATED_HTTPS","protocol_port":%d,`+
				`"default_tls_container_ref":%q}}`, balancerID, port, reference))
		return status, answer["faultstring"]
	}
	created := 0

	for port := 1; port <= rounds; port++ {
		container := caller.certificateContainer(t, certificate, key)
		_, shown := caller.send(t, http.MethodGet, "/key-manager/v1/containers/"+path.Base(container), "")
		secrets := shown["secret_refs"].([]any)
		require.Len(t, secrets, 2)
		secret := secrets[port%2].(map[string]any)["secret_ref"].(string)
		var deletion sync.WaitGroup
		deletion.Go(func() {
			status, _ := caller.send(t, http.MethodDelete, "/key-manager/v1/secrets/"+path.Base(secret), "")
			assert.Equal(t, http.StatusNoContent, status)
		})
		status, fault := create(port, container)
		deletion.Wait()
		lateStatus, lateFault := create(rounds+port, container)

		refusal := "Could not retrieve certificate: ['" + container + "']"
		if status == http.StatusCreated {
			created++
		} else {
			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, refusal, fault)
		}
		assert.Equal(t, http.StatusBadRequest, lateStatus)
		assert.Equal(t, refusal, lateFault)
	}

	_, listed := caller.send(t, http.MethodGet, loadBalancerPath+"/listeners", "")
	assert.Len(t, listed["listeners"], created)
}

func TestLoadBalancerQuotaIsEnforcedUntilItIsUnset(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
	balancer := caller.balancer(t, caller.subnet(t), "web")
	limit := func(value string) {
		status, answer := admin.send(t, http.MethodPut,
			loadBalancerPath+"/quotas/"+balancer["project_id"].(string), `{"quota":{"pool":`+value+`}}`)
		require.Equal(t, http.StatusAccepted, status, "%v", answer)
	}
	create := func() int {
		status, _ := caller.send(t, http.MethodPost, loadBalancerPath+"/pools", fmt.Sprintf(
			`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, balancer["id"]))
		return status
	}

	limit("1")
	within, beyond := create(), create()
	limit("null")
	unset := create()
	limit("2")
	again := create()

	assert.Equal(t, []int{http.StatusCreated, http.StatusForbidden, http.StatusCreated, http.StatusForbidden},
		[]int{within, beyond, unset, again})
}
