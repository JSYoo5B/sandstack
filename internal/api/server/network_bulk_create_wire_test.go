package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L712-L747
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/resource.py#L165-L180
func TestNeutronBulkCreatesNetworksSubnetsAndPortsWire(t *testing.T) {
	wire := newNeutronWire(t)
	send := func(path, body string, status int) []byte {
		code, response := wire.call(http.MethodPost, path, body)
		require.Equal(t, status, code, "%s", response)
		return response
	}
	type resource struct {
		ID, Name string
	}
	var created struct {
		Networks, Subnets, Ports []resource
	}
	require.NoError(t, json.Unmarshal(send(networksPath,
		`{"networks":[{"name":"a"},{"network":{"name":"b"}}]}`, http.StatusCreated), &created))
	require.Len(t, created.Networks, 2)
	first, second := created.Networks[0].ID, created.Networks[1].ID

	require.NoError(t, json.Unmarshal(send(subnetsPath,
		`{"subnets":[{"network_id":"`+first+`","ip_version":4,"cidr":"10.60.0.0/24"},`+
			`{"network_id":"`+second+`","ip_version":4,"cidr":"10.61.0.0/24"}]}`,
		http.StatusCreated), &created))
	require.NoError(t, json.Unmarshal(send(portsPath,
		`{"ports":[{"network_id":"`+first+`","name":"one"},{"network_id":"`+second+`","name":"two"}]}`,
		http.StatusCreated), &created))

	assert.Equal(t, "a", created.Networks[0].Name)
	assert.Equal(t, "b", created.Networks[1].Name)
	assert.Len(t, created.Subnets, 2)
	require.Len(t, created.Ports, 2)
	assert.Equal(t, "two", created.Ports[1].Name)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1135-L1180
func TestNeutronBulkCreateIsAllOrNothingWire(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.object(http.MethodPost, networksPath, `{"network":{}}`, http.StatusCreated, "network")
	id := network["id"].(string)
	list := func(path string) string {
		status, body := wire.call(http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status)
		return string(body)
	}
	networks, subnets, ports := list(networksPath), list(subnetsPath), list(portsPath)
	subnet := `{"network_id":"` + id + `","ip_version":4,"cidr":"10.62.0.0/24"}`

	overlapStatus, overlap := wire.call(http.MethodPost, subnetsPath, `{"subnets":[`+subnet+`,`+subnet+`]}`)
	missingStatus, _ := wire.call(http.MethodPost, portsPath,
		`{"ports":[{"network_id":"`+id+`"},{"network_id":"00000000-0000-4000-8000-000000000000"}]}`)
	invalidStatus, _ := wire.call(http.MethodPost, networksPath, `{"networks":[{"name":"ok"},{"bogus":1}]}`)
	emptyStatus, empty := wire.call(http.MethodPost, networksPath, `{"networks":[]}`)
	quotaStatus, quota := wire.call(http.MethodPost, networksPath,
		`{"networks":[`+strings.Repeat(`{},`, 100)+`{}]}`)

	assert.Equal(t, http.StatusBadRequest, overlapStatus, "%s", overlap)
	assert.Equal(t, http.StatusNotFound, missingStatus)
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.Equal(t, http.StatusBadRequest, emptyStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Resources required"), string(empty))
	assert.Equal(t, http.StatusConflict, quotaStatus)
	assert.JSONEq(t, neutronError("OverQuota", "Quota exceeded for resources: ['network']."), string(quota))
	assert.JSONEq(t, networks, list(networksPath))
	assert.JSONEq(t, subnets, list(subnetsPath))
	assert.JSONEq(t, ports, list(portsPath))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/extensions/tag_ports_during_bulk_creation.py#L45-L51
func TestNeutronBulkCreateTagsPortsWire(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.object(http.MethodPost, networksPath, `{"network":{}}`, http.StatusCreated, "network")
	id := network["id"].(string)

	rejectedStatus, rejected := wire.call(http.MethodPost, portsPath,
		`{"ports":[{"network_id":"`+id+`","tags":["a"]},{"network_id":"`+id+`","tags":["b","b"]}]}`)
	_, afterRejection := wire.call(http.MethodGet, portsPath, "")
	createdStatus, created := wire.call(http.MethodPost, portsPath,
		`{"ports":[{"network_id":"`+id+`","tags":["web","blue"]},{"network_id":"`+id+`"}]}`)

	assert.Equal(t, http.StatusBadRequest, rejectedStatus, "%s", rejected)
	assert.JSONEq(t, `{"ports":[]}`, string(afterRejection))
	require.Equal(t, http.StatusCreated, createdStatus, "%s", created)
	var response struct {
		Ports []struct{ Tags []string }
	}
	require.NoError(t, json.Unmarshal(created, &response))
	require.Len(t, response.Ports, 2)
	assert.Equal(t, []string{"blue", "web"}, response.Ports[0].Tags)
	assert.Empty(t, response.Ports[1].Tags)
}
