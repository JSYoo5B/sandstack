package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRBACPolicyValueFaultsForAdministratorsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const policies = "/network/v2.0/rbac-policies"
	network := createPolicyNetworkResource(t, instance, "/network/v2.0/networks", `{"network":{"name":"shared"}}`, admin)
	long := strings.Repeat("a", 256)

	cases := []struct {
		body, message string
		status        int
	}{
		{`"object_type":"network","tenant_id":null`,
			"Invalid input for tenant_id. Reason: 'None' is not a valid string.", 400},
		{`"object_type":"network","project_id":1`, "Invalid input for tenant_id. Reason: '1' is not a valid string.", 400},
		{`"object_type":"zz","tenant_id":"` + long + `"`, "'zz' is not a valid RBAC object type", 400},
		{`"object_type":null`, "internal server error", 500},
		{`"object_type":1`, "internal server error", 500},
		{``, "internal server error", 500},
	}
	for _, c := range cases {
		body := `{"rbac_policy":{"object_id":"` + network + `","action":"access_as_shared","target_tenant":"*"`
		if c.body != "" {
			body += "," + c.body
		}
		status, data := networkPolicySend(t, instance, http.MethodPost, policies, body+"}}", admin)

		assert.Equal(t, c.status, status, c.body)
		assert.Contains(t, string(data), c.message, c.body)
	}
}
