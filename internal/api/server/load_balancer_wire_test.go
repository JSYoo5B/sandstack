package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

const (
	loadBalancerPath         = "/load-balancer/v2.0/lbaas"
	loadBalancerControlsPath = "/_sandstack/load-balancer"
)

func startLoadBalancerServer(t *testing.T) *httptest.Server {
	t.Helper()
	config := testConfig("")
	config.LoadBalancer = true
	handler, err := server.New(config)
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	return instance
}

// loadBalancerCaller sends requests with one token and decodes the answers.
type loadBalancerCaller struct {
	instance *httptest.Server
	token    string
}

func (c loadBalancerCaller) send(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	status, _, data := request(t, c.instance, method, path, body, map[string]string{
		"X-Auth-Token": c.token, "Accept": "application/json",
	})
	decoded := map[string]any{}
	if len(data) > 0 {
		require.NoError(t, json.Unmarshal(data, &decoded), "%s", data)
	}
	return status, decoded
}

func (c loadBalancerCaller) create(t *testing.T, path, name, body string) map[string]any {
	t.Helper()
	status, answer := c.send(t, http.MethodPost, path, body)
	require.Equal(t, http.StatusCreated, status, "%v", answer)
	return answer[name].(map[string]any)
}

func (c loadBalancerCaller) show(t *testing.T, path, name string) map[string]any {
	t.Helper()
	status, answer := c.send(t, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, status, "%v", answer)
	return answer[name].(map[string]any)
}

func (c loadBalancerCaller) subnet(t *testing.T) string {
	t.Helper()
	network := c.create(t, "/network/v2.0/networks", "network", `{"network":{"name":"vips"}}`)
	return c.create(t, "/network/v2.0/subnets", "subnet", fmt.Sprintf(
		`{"subnet":{"network_id":%q,"ip_version":4,"cidr":"192.0.2.0/24"}}`, network["id"]))["id"].(string)
}

func newLoadBalancerCaller(t *testing.T, instance *httptest.Server) loadBalancerCaller {
	t.Helper()
	token, _ := issueToken(t, instance, scopedPasswordRequest)
	return loadBalancerCaller{instance: instance, token: token}
}

func (c loadBalancerCaller) balancer(t *testing.T, subnetID, name string) map[string]any {
	t.Helper()
	return c.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer",
		fmt.Sprintf(`{"loadbalancer":{"name":%q,"vip_subnet_id":%q}}`, name, subnetID))
}

func loadBalancerControl(t *testing.T, instance *httptest.Server, method, path string) int {
	t.Helper()
	status, _, _ := request(t, instance, method, loadBalancerControlsPath+path, "", adminHeaders)
	return status
}

func TestLoadBalancerIsAbsentUnlessEnabled(t *testing.T) {
	instance := startServer(t, "")
	token, body := issueToken(t, instance, scopedPasswordRequest)
	headers := map[string]string{"X-Auth-Token": token}

	served, _, _ := request(t, instance, http.MethodGet, loadBalancerPath+"/loadbalancers", "", headers)
	root, _, _ := request(t, instance, http.MethodGet, "/load-balancer/", "", nil)
	hold := loadBalancerControl(t, instance, http.MethodPut, "/hold-operations")

	assert.NotContains(t, string(body), "load-balancer")
	assert.Equal(t, http.StatusNotFound, served)
	assert.Equal(t, http.StatusNotFound, root)
	assert.Equal(t, http.StatusNotFound, hold)
}

func TestLoadBalancerDiscoveryAndAuthentication(t *testing.T) {
	instance := startLoadBalancerServer(t)
	_, token := issueToken(t, instance, scopedPasswordRequest)

	status, headers, data := request(t, instance, http.MethodGet, "/load-balancer/", "", nil)
	anonymous, _, _ := request(t, instance, http.MethodGet, loadBalancerPath+"/loadbalancers", "", nil)
	invalid, challenge, _ := request(t, instance, http.MethodGet, loadBalancerPath+"/loadbalancers", "",
		map[string]string{"X-Auth-Token": "invalid"})

	assert.Contains(t, string(token), instance.URL+"/load-balancer")
	require.Equal(t, http.StatusOK, status)
	assert.True(t, strings.HasPrefix(headers.Get("X-Openstack-Request-Id"), "req-"))
	var discovery struct {
		Versions []struct {
			ID     string
			Status string
			Links  []struct{ Href string }
		}
	}
	require.NoError(t, json.Unmarshal(data, &discovery))
	current := discovery.Versions[len(discovery.Versions)-1]
	assert.Equal(t, "v2.30", current.ID)
	assert.Equal(t, "CURRENT", current.Status)
	assert.Equal(t, instance.URL+"/load-balancer/v2", current.Links[0].Href)
	assert.Equal(t, http.StatusUnauthorized, anonymous)
	assert.Equal(t, http.StatusUnauthorized, invalid)
	assert.NotEmpty(t, challenge.Get("WWW-Authenticate"))
}

func TestLoadBalancerOwnsItsVIPPort(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)

	created := caller.balancer(t, caller.subnet(t), "web")
	id, portPath := created["id"].(string), "/network/v2.0/ports/"+created["vip_port_id"].(string)
	port := caller.show(t, portPath, "port")
	read := caller.show(t, loadBalancerPath+"/loadbalancers/"+id, "loadbalancer")
	deleted, _ := caller.send(t, http.MethodDelete, loadBalancerPath+"/loadbalancers/"+id, "")
	gonePort, _ := caller.send(t, http.MethodGet, portPath, "")
	gone, fault := caller.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers/"+id, "")

	assert.Equal(t, "PENDING_CREATE", created["provisioning_status"])
	assert.Nil(t, created["updated_at"])
	assert.Equal(t, "octavia-lb-"+id, port["name"])
	assert.Equal(t, "lb-"+id, port["device_id"])
	assert.Equal(t, "Octavia", port["device_owner"])
	assert.Equal(t, false, port["admin_state_up"])
	assert.Equal(t, created["vip_address"], port["fixed_ips"].([]any)[0].(map[string]any)["ip_address"])
	assert.Equal(t, "ACTIVE", read["provisioning_status"])
	assert.Equal(t, "ONLINE", read["operating_status"])
	assert.Equal(t, http.StatusNoContent, deleted)
	assert.Equal(t, http.StatusNotFound, gonePort)
	assert.Equal(t, http.StatusNotFound, gone)
	assert.Equal(t, map[string]any{
		"faultcode": "Client", "faultstring": "Load Balancer " + id + " not found.", "debuginfo": nil,
	}, fault)
}

func TestLoadBalancerRefusesAnAddressInUse(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	subnetID := caller.subnet(t)
	first := caller.balancer(t, subnetID, "first")

	status, fault := caller.send(t, http.MethodPost, loadBalancerPath+"/loadbalancers", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"vip_address":%q}}`, subnetID, first["vip_address"]))

	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, fault["faultstring"], "The VIP IP address is already in use: ")
}

func TestLoadBalancerControlsHoldAndFailOperations(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")
	id := balancer["id"].(string)
	path := loadBalancerPath + "/loadbalancers/" + id
	require.Equal(t, http.StatusNoContent, loadBalancerControl(t, instance, http.MethodPut, "/hold-operations"))

	listener := caller.create(t, loadBalancerPath+"/listeners", "listener", fmt.Sprintf(
		`{"listener":{"loadbalancer_id":%q,"protocol":"HTTP","protocol_port":80}}`, id))
	pending := caller.show(t, path, "loadbalancer")
	refused, fault := caller.send(t, http.MethodPost, loadBalancerPath+"/pools", fmt.Sprintf(
		`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, id))
	failed := loadBalancerControl(t, instance, http.MethodPut, "/loadbalancers/"+id+"/fail-operation")
	idle := loadBalancerControl(t, instance, http.MethodPut, "/loadbalancers/"+id+"/complete-operation")
	unknown := loadBalancerControl(t, instance, http.MethodPut, "/loadbalancers/missing/complete-operation")

	assert.Equal(t, "PENDING_UPDATE", pending["provisioning_status"])
	assert.Equal(t, http.StatusConflict, refused)
	assert.Equal(t, "Load Balancer "+id+" is immutable and cannot be updated.", fault["faultstring"])
	assert.Equal(t, http.StatusNoContent, failed)
	assert.Equal(t, http.StatusConflict, idle)
	assert.Equal(t, http.StatusNotFound, unknown)
	assert.Equal(t, "ACTIVE", caller.show(t, path, "loadbalancer")["provisioning_status"])
	broken := caller.show(t, loadBalancerPath+"/listeners/"+listener["id"].(string), "listener")
	assert.Equal(t, "ERROR", broken["provisioning_status"])
}

func TestLoadBalancerRequestValidation(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	const invalid = "Invalid input for field/attribute "
	for name, test := range map[string]struct{ path, body, fault string }{
		"broken JSON": {"/loadbalancers", `{`, "Request is not in valid JSON format"},
		"unknown attribute": {
			"/loadbalancers", `{"loadbalancer":{"color":"red"}}`,
			"Unknown attribute for argument load_balancer.loadbalancer: color",
		},
		"empty subnet": {
			"/loadbalancers", `{"loadbalancer":{"vip_subnet_id":""}}`,
			invalid + "vip_subnet_id. Value: ''. Value should be UUID format",
		},
		"missing protocol": {
			"/listeners", `{"listener":{}}`, invalid + "protocol. Value: 'None'. Mandatory field missing.",
		},
		"port range": {
			"/listeners", `{"listener":{"protocol":"HTTP","protocol_port":70000}}`,
			invalid + "protocol_port. Value: '70000'. Value should be lower or equal to 65535",
		},
		"port text": {
			"/listeners", `{"listener":{"protocol_port":"abc","protocol":"HTTP"}}`,
			invalid + "listener_. Value: '{'listener': {'protocol_port': 'abc', 'protocol': 'HTTP'}}'. " +
				"invalid literal for int() with base 10: 'abc'",
		},
		"boolean text": {
			"/loadbalancers", `{"loadbalancer":{"admin_state_up":"maybe"}}`,
			invalid + "load_balancer. Value: '{'loadbalancer': {'admin_state_up': 'maybe'}}'. " +
				"Value not an unambiguous boolean: maybe",
		},
		"no body": {"/loadbalancers", ``, `Missing argument: "load_balancer"`},
		"no wrapper": {
			"/pools", `{"protocol":"HTTP"}`, "Unknown attribute for argument pool_: protocol",
		},
		"empty wrapper": {
			"/pools", `{}`, invalid + "pool. Value: 'None'. Mandatory field missing.",
		},
		"ID after POST": {
			"/pools/some-id", `{}`, invalid + "pool_. Value: 'some-id'. unable to convert to PoolRootPOST. " +
				"Error: Base.__init__() takes 1 positional argument but 2 were given",
		},
		"nested member": {
			"/pools", `{"pool":{"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN","members":[{"address":"x"}]}}`,
			invalid + "address. Value: 'x'. Value should be IPv4 or IPv6 format",
		},
		"no VIP": {
			"/loadbalancers", `{"loadbalancer":{}}`,
			"Validation failure: VIP must contain one of: vip_port_id, vip_network_id, vip_subnet_id.",
		},
		"no parent": {
			"/pools", `{"pool":{"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`,
			"Validation failure: Must provide at least one of: loadbalancer_id, listener_id",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, fault := caller.send(t, http.MethodPost, loadBalancerPath+test.path, test.body)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, test.fault, fault["faultstring"])
		})
	}
}

func TestLoadBalancerListPagesFiltersAndFields(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	subnetID := caller.subnet(t)
	for _, name := range []string{"c", "a", "b"} {
		caller.balancer(t, subnetID, name)
	}
	list := func(query string) ([]string, []any) {
		t.Helper()
		status, answer := caller.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers"+query, "")
		require.Equal(t, http.StatusOK, status, "%v", answer)
		names := []string{}
		for _, item := range answer["loadbalancers"].([]any) {
			names = append(names, item.(map[string]any)["name"].(string))
		}
		return names, answer["loadbalancers_links"].([]any)
	}

	page, links := list("?sort=name&limit=2")
	next := links[0].(map[string]any)["href"].(string)
	rest, restLinks := list(next[strings.Index(next, "?"):])
	filtered, _ := list("?name=b&fields=name")
	status, fault := caller.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers?color=red", "")
	badLimit, limitFault := caller.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers?limit=x", "")

	assert.Equal(t, []string{"a", "b"}, page)
	assert.Contains(t, next, "?limit=2&sort=name&marker=")
	assert.Equal(t, []string{"c"}, rest)
	require.Len(t, restLinks, 1)
	assert.Equal(t, "previous", restLinks[0].(map[string]any)["rel"])
	assert.Equal(t, []string{"b"}, filtered)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "One or more arguments are either duplicate or invalid", fault["faultstring"])
	assert.Equal(t, http.StatusBadRequest, badLimit)
	assert.Equal(t, "Supplied pagination limit 'x' is not valid.", limitFault["faultstring"])
}

func TestLoadBalancerHidesOtherProjects(t *testing.T) {
	instance := startLoadBalancerServer(t)
	createControlFixture(t, instance, secondFixtureBody)
	owner := newLoadBalancerCaller(t, instance)
	token, _ := issueToken(t, instance, passwordRequest(secondUsername, secondPassword, secondProjectName))
	stranger := loadBalancerCaller{instance: instance, token: token}
	id := owner.balancer(t, owner.subnet(t), "web")["id"].(string)

	shown, fault := stranger.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers/"+id, "")
	_, listed := stranger.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers", "")

	assert.Equal(t, http.StatusForbidden, shown)
	assert.Equal(t, "Policy does not allow this request to be performed.", fault["faultstring"])
	assert.Empty(t, listed["loadbalancers"])
}

func TestLoadBalancerResetAndUnservedPaths(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	caller.balancer(t, caller.subnet(t), "web")
	unserved, _ := caller.send(t, http.MethodGet, loadBalancerPath+"/l7policies", "")
	missingPool, _ := caller.send(t, http.MethodGet, loadBalancerPath+"/pools/none/members", "")

	reset, _, _ := request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	_, listed := newLoadBalancerCaller(t, instance).send(
		t, http.MethodGet, loadBalancerPath+"/loadbalancers", "")

	assert.Equal(t, http.StatusNotFound, unserved)
	assert.Equal(t, http.StatusNotFound, missingPool)
	assert.Equal(t, http.StatusNoContent, reset)
	assert.Empty(t, listed["loadbalancers"])
}

func TestLoadBalancerRefusesMethodsAsPecanDoes(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	id := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	for name, test := range map[string]struct {
		method string
		path   string
		status int
		allow  string
	}{
		"patch":              {http.MethodPatch, "/loadbalancers/" + id, 405, "DELETE, GET, POST, PUT"},
		"status":             {http.MethodPut, "/loadbalancers/" + id + "/status", 405, "GET"},
		"quota creation":     {http.MethodPost, "/quotas", 405, "DELETE, GET, PUT"},
		"provider":           {http.MethodGet, "/providers/amphora", 405, "GET"},
		"unknown change":     {http.MethodPost, "/unknown", 405, "GET"},
		"unknown read":       {http.MethodGet, "/unknown", 404, ""},
		"members of no pool": {http.MethodPatch, "/pools/none/members", 404, ""},
		"change without ID":  {http.MethodPut, "/loadbalancers", 400, ""},
		"delete without ID":  {http.MethodDelete, "/listeners", 400, ""},
	} {
		t.Run(name, func(t *testing.T) {
			status, headers, data := request(t, instance, test.method, loadBalancerPath+test.path, "",
				map[string]string{"X-Auth-Token": caller.token})

			assert.Equal(t, test.status, status, "%s", data)
			assert.Equal(t, test.allow, headers.Get("Allow"))
			requireJSON(t, headers)
		})
	}
}

func TestLoadBalancerReadsOnlyJSONBodies(t *testing.T) {
	instance := startLoadBalancerServer(t)
	token := newLoadBalancerCaller(t, instance).token
	for media, want := range map[string]struct {
		status int
		fault  string
	}{
		"text/plain":                        {http.StatusUnsupportedMediaType, "Unknown mimetype: text/plain"},
		"application/x-www-form-urlencoded": {http.StatusBadRequest, `Unknown argument: "{}"`},
	} {
		status, _, data := request(t, instance, http.MethodPost, loadBalancerPath+"/pools", "{}",
			map[string]string{"X-Auth-Token": token, "Content-Type": media})

		assert.Equal(t, want.status, status)
		var fault struct{ Faultstring string }
		require.NoError(t, json.Unmarshal(data, &fault))
		assert.Equal(t, want.fault, fault.Faultstring)
	}
}

func TestLoadBalancerNormalizesIdentifiersAndCIDRs(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	id := caller.balancer(t, caller.subnet(t), "web")["id"].(string)

	listener := caller.create(t, loadBalancerPath+"/listeners", "listener", fmt.Sprintf(
		`{"listener":{"loadbalancer_id":%q,"protocol":"HTTP","protocol_port":80,
		  "allowed_cidrs":["192.0.2.7/24","198.51.100.1"]}}`, strings.ToUpper(strings.ReplaceAll(id, "-", ""))))

	assert.Equal(t, []any{map[string]any{"id": id}}, listener["loadbalancers"])
	assert.Equal(t, []any{"192.0.2.0/24", "198.51.100.1/32"}, listener["allowed_cidrs"])
}
