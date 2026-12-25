package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoadBalancerRequestTypeLimits(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	const invalid = "Invalid input for field/attribute "
	long := strings.Repeat("a", 256)
	monitor := `{"healthmonitor":{"type":"HTTP","delay":5,"timeout":3,"max_retries":3,`

	for name, test := range map[string]struct{ path, body, fault string }{
		"empty domain name": {
			"/healthmonitors", monitor + `"domain_name":""}}`,
			invalid + "domain_name. Value: ''. Value should have a minimum character requirement of 1",
		},
		"negative HSTS age of a listener of its own": {
			"/listeners", `{"listener":{"protocol":"HTTP","protocol_port":80,"hsts_max_age":-1}}`,
			invalid + "hsts_max_age. Value: '-1'. Value should be greater or equal to 0",
		},
		"long expected codes": {
			"/healthmonitors", monitor + `"expected_codes":"` + long + `"}}`,
			invalid + "expected_codes. Value: '" + long + "'. Value should match the pattern " +
				`^(\d{3}(\s*,\s*\d{3})*)$|^(\d{3}-\d{3})$`,
		},
		"long port text": {
			"/listeners", `{"listener":{"protocol":"HTTP","protocol_port":"` + long + `"}}`,
			invalid + "listener_. Value: '{'listener': {'protocol': 'HTTP', 'protocol_port': '" + long + "'}}'. " +
				"invalid literal for int() with base 10: '" + long[:199],
		},
		"inline rule value over two lines": {
			"/l7policies", `{"l7policy":{"action":"REJECT","listener_id":"` + strings.Repeat("0", 32) + `",` +
				`"rules":[{"type":"PATH","compare_type":"EQUAL_TO","value":"/a\nb","zz":1}]}}`,
			"Unknown attribute for argument l7policy_.l7policy.rules: zz",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, fault := caller.send(t, http.MethodPost, loadBalancerPath+test.path, test.body)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, test.fault, fault["faultstring"])
		})
	}
}

func TestLoadBalancerInlineChildrenHaveNoTypeLimitsOfTheirOwn(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	subnet := caller.subnet(t)

	for name, listener := range map[string]string{
		"negative HSTS age": `"protocol":"HTTP","protocol_port":80,"hsts_max_age":-1`,
		"rule over two lines": `"protocol":"HTTP","protocol_port":80,"l7policies":[{"action":"REJECT",` +
			`"rules":[{"type":"PATH","compare_type":"EQUAL_TO","value":"/a\n"}]}]`,
	} {
		t.Run(name, func(t *testing.T) {
			body := `{"loadbalancer":{"vip_subnet_id":"` + subnet + `","listeners":[{` + listener + `}]}}`

			_, answer := caller.send(t, http.MethodPost, loadBalancerPath+"/loadbalancers", body)

			assert.NotContains(t, answer["faultstring"], "Invalid input for field/attribute ")
		})
	}
}
