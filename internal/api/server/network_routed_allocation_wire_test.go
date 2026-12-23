package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type routedNetwork struct {
	instance             *httptest.Server
	token                string
	networkID            string
	reachable, stranded  string
	reachableID, otherID string
}

func (n routedNetwork) send(t *testing.T, method, path, body string) (int, []byte) {
	t.Helper()
	return networkPolicySend(t, n.instance, method, path, body, n.token)
}

func (n routedNetwork) create(t *testing.T, path, body string) string {
	t.Helper()
	status, data := n.send(t, http.MethodPost, networkPath+path, body)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created map[string]struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	for _, resource := range created {
		return resource.ID
	}
	return ""
}

// newRoutedNetwork has a VLAN segment the host is mapped to and a Geneve
// segment it cannot reach, each with one subnet.
func newRoutedNetwork(t *testing.T) routedNetwork {
	instance := startServer(t, "")
	n := routedNetwork{instance: instance, token: issueAdminToken(t, instance, "").ID}
	n.networkID = n.create(t, "/v2.0/networks", `{"network":{"name":"routed",`+
		`"mtu":1442,"shared":true,"provider:network_type":"vlan","provider:physical_network":"public","provider:segmentation_id":10}}`)
	status, body := n.send(t, http.MethodGet, segmentsPath+"?network_id="+n.networkID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Segments []wireSegment `json:"segments"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Segments, 1)
	n.reachable = listed.Segments[0].ID
	n.reachableID = n.create(t, "/v2.0/subnets", `{"subnet":{"network_id":"`+n.networkID+
		`","ip_version":4,"cidr":"10.1.0.0/24","segment_id":"`+n.reachable+`"}}`)
	n.stranded = n.create(t, "/v2.0/segments", `{"segment":{"network_id":"`+n.networkID+`","network_type":"geneve"}}`)
	n.otherID = n.create(t, "/v2.0/subnets", `{"subnet":{"network_id":"`+n.networkID+
		`","ip_version":4,"cidr":"10.2.0.0/24","segment_id":"`+n.stranded+`"}}`)
	return n
}

type routedPort struct {
	Port struct {
		ID         string `json:"id"`
		Allocation string `json:"ip_allocation"`
		FixedIPs   []struct {
			SubnetID string `json:"subnet_id"`
		} `json:"fixed_ips"`
	} `json:"port"`
}

func (p routedPort) subnets() []string {
	ids := []string{}
	for _, fixedIP := range p.Port.FixedIPs {
		ids = append(ids, fixedIP.SubnetID)
	}
	return ids
}

func (n routedNetwork) port(t *testing.T, method, path, fields string, want int) routedPort {
	t.Helper()
	if method == http.MethodPost {
		fields = `"network_id":"` + n.networkID + `",` + fields
	}
	status, body := n.send(t, method, networkPath+"/v2.0/ports"+path, `{"port":{`+fields+`}}`)
	require.Equal(t, want, status, "%s", body)
	var port routedPort
	require.NoError(t, json.Unmarshal(body, &port))
	return port
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L713-L780
func TestRoutedNetworkPortAllocationWire(t *testing.T) {
	n := newRoutedNetwork(t)

	deferred := n.port(t, http.MethodPost, "", `"name":"later"`, http.StatusCreated)
	bound := n.port(t, http.MethodPut, "/"+deferred.Port.ID, `"binding:host_id":"sandstack"`, http.StatusOK)
	immediate := n.port(t, http.MethodPost, "", `"binding:host_id":"sandstack"`, http.StatusCreated)
	none := n.port(t, http.MethodPost, "", `"fixed_ips":[]`, http.StatusCreated)
	stranded := n.port(t, http.MethodPost, "", `"fixed_ips":[{"subnet_id":"`+n.otherID+`"}]`, http.StatusCreated)

	assert.Equal(t, "deferred", deferred.Port.Allocation)
	assert.Empty(t, deferred.subnets())
	assert.Equal(t, "deferred", bound.Port.Allocation)
	assert.Equal(t, []string{n.reachableID}, bound.subnets())
	assert.Equal(t, "immediate", immediate.Port.Allocation)
	assert.Equal(t, []string{n.reachableID}, immediate.subnets())
	assert.Equal(t, "none", none.Port.Allocation)
	assert.Equal(t, "immediate", stranded.Port.Allocation)
	assert.Equal(t, []string{n.otherID}, stranded.subnets())

	unconnected := neutronError("HostNotConnectedToAnySegment", "Host elsewhere is not connected to any segments "+
		"on routed provider network '"+n.networkID+"'.  It should be connected to one.")
	for _, test := range []struct {
		name, method, path, fields string
		status                     int
		want                       string
	}{
		{"unmapped host on create", http.MethodPost, "",
			`"network_id":"` + n.networkID + `","binding:host_id":"elsewhere"`, http.StatusConflict, unconnected},
		{"unmapped host on update", http.MethodPut, "/" + immediate.Port.ID, `"binding:host_id":"elsewhere"`,
			http.StatusConflict, unconnected},
		{"host cannot reach the addresses", http.MethodPut, "/" + stranded.Port.ID, `"binding:host_id":"sandstack"`,
			http.StatusConflict, neutronError("HostNotCompatibleWithFixedIps", "Host sandstack is not connected to "+
				"a segment where the existing fixed_ips on port "+stranded.Port.ID+
				" will function given the routed network topology.")},
		{"addresses of two segments", http.MethodPost, "", `"network_id":"` + n.networkID +
			`","fixed_ips":[{"subnet_id":"` + n.reachableID + `"},{"subnet_id":"` + n.otherID + `"}]`,
			http.StatusBadRequest,
			neutronError("FixedIpsSubnetsNotOnSameSegment", "Cannot allocate addresses from different segments.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := n.send(t, test.method, networkPath+"/v2.0/ports"+test.path, `{"port":{`+test.fields+`}}`)

			assert.Equal(t, test.status, status, "%s", body)
			assert.JSONEq(t, test.want, string(body))
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2555-L2574
func TestNovaBootsOnRoutedNetworkWire(t *testing.T) {
	n := newRoutedNetwork(t)
	n.token, _ = primaryComputeToken(t, n.instance)
	boot := func(t *testing.T, networks string) (status, fault string, addresses string) {
		t.Helper()
		code, _, body := computeCall(t, n.instance, n.token, http.MethodPost, "/servers",
			`{"server":{"name":"routed","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":[`+networks+`]}}`)
		require.Equal(t, http.StatusAccepted, code, "%s", body)
		var created struct {
			Server struct {
				ID string `json:"id"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		code, _, body = computeCall(t, n.instance, n.token, http.MethodGet, "/servers/"+created.Server.ID, "")
		require.Equal(t, http.StatusOK, code, "%s", body)
		var shown struct {
			Server struct {
				Status    string          `json:"status"`
				Addresses json.RawMessage `json:"addresses"`
				Fault     struct {
					Message string `json:"message"`
				} `json:"fault"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &shown))
		return shown.Server.Status, shown.Server.Fault.Message, string(shown.Server.Addresses)
	}
	deferred := n.port(t, http.MethodPost, "", `"name":"later"`, http.StatusCreated)
	stranded := n.port(t, http.MethodPost, "", `"fixed_ips":[{"subnet_id":"`+n.otherID+`"}]`, http.StatusCreated)

	created, _, createdAddresses := boot(t, `{"uuid":"`+n.networkID+`"}`)
	supplied, _, suppliedAddresses := boot(t, `{"port":"`+deferred.Port.ID+`"}`)
	refused, fault, _ := boot(t, `{"port":"`+stranded.Port.ID+`"}`)

	assert.Equal(t, "ACTIVE", created)
	assert.Contains(t, createdAddresses, `"10.1.0.`)
	assert.Equal(t, "ACTIVE", supplied)
	assert.Contains(t, suppliedAddresses, `"10.1.0.`)
	assert.Equal(t, "ERROR", refused)
	assert.Contains(t, fault, "is not compatible with the host.")
}
