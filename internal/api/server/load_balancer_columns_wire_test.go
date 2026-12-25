package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

const unknownFault = "Something unknown went wrong"

func TestLoadBalancerCreateRefusesWhatItsColumnsCannotHold(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "columns")["id"].(string)
	pool := caller.pool(t, balancer)
	monitor := `{"healthmonitor":{"pool_id":"` + pool + `","type":"HTTP","max_retries":3,`
	onBalancer := `"loadbalancer_id":"` + balancer + `","protocol":"HTTP",`

	for name, test := range map[string]struct {
		path, body string
		status     int
		fault      string
	}{
		"expected codes": {
			"/healthmonitors", monitor + `"delay":5,"timeout":3,"expected_codes":"` + codes(65) + `"}}`,
			http.StatusInternalServerError, unknownFault,
		},
		"URL path": {
			"/healthmonitors", monitor + `"delay":5,"timeout":3,"url_path":"/` + strings.Repeat("a", 2048) + `"}}`,
			http.StatusInternalServerError, unknownFault,
		},
		"delay": {
			"/healthmonitors", monitor + `"delay":2147483648,"timeout":3}}`,
			http.StatusInternalServerError, unknownFault,
		},
		"persistence timeout": {
			"/pools", `{"pool":{` + onBalancer + `"lb_algorithm":"ROUND_ROBIN",` +
				`"session_persistence":{"type":"SOURCE_IP","persistence_timeout":2147483648}}}`,
			http.StatusBadRequest, "",
		},
		"connection limit": {
			"/listeners", `{"listener":{` + onBalancer + `"protocol_port":80,"connection_limit":2147483648}}`,
			http.StatusBadRequest, "HTTP is not a valid option for protocol",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, fault := caller.send(t, http.MethodPost, loadBalancerPath+test.path, test.body)

			assert.Equal(t, test.status, status)
			if test.fault != "" {
				assert.Equal(t, test.fault, fault["faultstring"])
			}
		})
	}
}

func TestLoadBalancerUpdateRefusesWhatItsColumnsCannotHold(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "columns")["id"].(string)
	listener := "/listeners/" + caller.listener(t, balancer, 80)
	monitor := "/healthmonitors/" + caller.create(t, loadBalancerPath+"/healthmonitors", "healthmonitor",
		`{"healthmonitor":{"pool_id":"`+caller.pool(t, balancer)+`","type":"HTTP","delay":5,"timeout":3,`+
			`"max_retries":3,"expected_codes":"`+codes(63)+`"}}`)["id"].(string)

	for name, test := range map[string]struct{ path, body, fault string }{
		"expected codes": {
			monitor, `{"healthmonitor":{"expected_codes":"` + codes(65) + `"}}`,
			"Data too long for column 'expected_codes' at row 1",
		},
		"timeout": {
			monitor, `{"healthmonitor":{"timeout":2147483648}}`, "Out of range value for column 'timeout' at row 1",
		},
		"connection limit": {
			listener, `{"listener":{"connection_limit":2147483648}}`,
			"Out of range value for column 'connection_limit' at row 1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, fault := caller.send(t, http.MethodPut, loadBalancerPath+test.path, test.body)

			assert.Equal(t, http.StatusInternalServerError, status)
			assert.Equal(t, test.fault, fault["faultstring"])
		})
	}
	status, _ := caller.send(t, http.MethodPut, loadBalancerPath+monitor, `{"healthmonitor":{"timeout":4}}`)
	assert.Equal(t, http.StatusOK, status)
}

func codes(length int) string {
	return "200" + strings.Repeat(" ", (length-3)%4) + strings.Repeat(",200", (length-3)/4)
}
