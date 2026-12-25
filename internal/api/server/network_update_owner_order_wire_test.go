package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNeutronUpdateReportsProjectFaultsInNeutronOrderWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	forwardStatus, forward := networkPolicySend(t, instance, http.MethodPut,
		"/network/v2.0/floatingips/missing/port_forwardings/missing",
		`{"port_forwarding":{"project_id":null}}`, admin)
	rbacStatus, rbac := networkPolicySend(t, instance, http.MethodPut, "/network/v2.0/rbac-policies/missing",
		`{"rbac_policy":{"project_id":"a","tenant_id":"b"}}`, admin)

	assert.Equal(t, http.StatusBadRequest, forwardStatus)
	assert.Contains(t, string(forward), "Cannot update read-only attribute project_id")
	assert.Equal(t, http.StatusBadRequest, rbacStatus)
	assert.Contains(t, string(rbac), "'project_id' and 'tenant_id' do not match")
}
