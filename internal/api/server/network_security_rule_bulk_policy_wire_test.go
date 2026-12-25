package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/securitygroups_db.py#L842-L858
func TestBulkSecurityGroupRulePolicyPrecedesSingleGroupCheckWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	const groups = "/network/v2.0/security-groups"
	own := createPolicyNetworkResource(t, f.instance, groups, `{"security_group":{"name":"own"}}`, f.member)
	other := createPolicyNetworkResource(t, f.instance, groups, `{"security_group":{"name":"other"}}`, f.admin)
	rule := func(group string) string {
		return `{"security_group_id":"` + group + `","direction":"ingress"}`
	}

	for _, items := range []string{rule(own) + "," + rule(other), rule(other) + "," + rule(own)} {
		body := `{"security_group_rules":[` + items + `]}`
		status, data := f.send(t, http.MethodPost, "/network/v2.0/security-group-rules", body, f.member)
		assert.Equal(t, http.StatusForbidden, status, data)
		assertPortNeutronError(t, []byte(data), "PolicyNotAuthorized")
	}
}
