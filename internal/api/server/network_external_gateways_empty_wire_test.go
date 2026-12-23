package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_extra_gws_db.py#L357-L364
func TestRemoveExternalGatewaysWithoutEntriesKeepsThemWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	id := createPolicyNetworkResource(t, instance, routersPath,
		`{"router":{"external_gateway_info":{"network_id":"`+externalNetworkID+`"}}}`, token)

	for _, empty := range []string{`{}`, `null`, `[]`} {
		status, body := networkPolicySend(t, instance, http.MethodPut,
			routersPath+"/"+id+"/remove_external_gateways", `{"router":{"external_gateways":`+empty+`}}`, token)

		require.Equal(t, http.StatusOK, status, "%s: %s", empty, body)
		assert.Len(t, decodeGateways(t, body).Gateways, 1, "%s", empty)
	}
}
