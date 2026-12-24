package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/objects/base.py#L418-L424
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/objects/extensions/standardattributes.py
func TestBulkPortForwardingsReportStandardAttributesWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	floating, err := floatingips.Create(t.Context(), resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)
	collection := floatingIPsPath + "/" + floating.ID + "/port_forwardings"
	item := func(port int) string {
		return portForwardingRequest(port, port, "tcp", resources.portID, resources.fixedIP)
	}

	bulkStatus, bulk := networkPolicySend(t, instance, http.MethodPost, collection,
		`{"port_forwardings":[`+item(80)+`]}`, provider.Token())
	singleStatus, single := networkPolicySend(t, instance, http.MethodPost, collection, item(81), provider.Token())

	require.Equal(t, http.StatusCreated, bulkStatus, "%s", bulk)
	require.Equal(t, http.StatusCreated, singleStatus, "%s", single)
	var response struct {
		Forwardings []map[string]any `json:"port_forwardings"`
	}
	require.NoError(t, json.Unmarshal(bulk, &response))
	require.Len(t, response.Forwardings, 1)
	created := response.Forwardings[0]
	assert.Regexp(t, `^20\d\d-\d\d-\d\dT\d\d:\d\d:\d\dZ$`, created["created_at"])
	assert.Equal(t, created["created_at"], created["updated_at"])
	assert.EqualValues(t, 0, created["revision_number"])
	assert.Contains(t, created, "revision_number")
	assert.NotContains(t, string(single), "created_at")
	assert.NotContains(t, string(single), "revision_number")
}
