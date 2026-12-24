package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/tree/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/policies
func TestNovaServiceRolePassesOnlyServiceRulesWire(t *testing.T) {
	sandbox := newPersonaSandbox(t)
	token := computeRoleToken(t, sandbox.instance, sandbox.projectID, "service")
	serviceRules := []string{
		"os-assisted-volume-snapshots:create", "os-assisted-volume-snapshots:delete",
		"os-server-external-events:create", "os-volumes-attachments:swap",
	}
	for _, operation := range sandbox.operations {
		status, body := sandbox.callAs(t, token, operation)
		allowed := operation.level == levelAny
		for _, rule := range serviceRules {
			allowed = allowed || operation.rule == rule
		}

		label := operation.method + " " + operation.path + " " + operation.body
		if allowed {
			assert.NotContains(t, body, "Policy doesn't allow", label)
			continue
		}
		assert.Equal(t, http.StatusForbidden, status, "%s: %s", label, body)
		assert.Contains(t, body, "Policy doesn't allow "+policyName(operation.rule)+" to be performed.", label)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/context.py#L342-L358
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/server_tags.py#L36-L41
func TestNovaRoutesRefuseTokensWithoutProjectWire(t *testing.T) {
	sandbox := newPersonaSandbox(t)
	system := issueAdminToken(t, sandbox.instance, `{"scope":"system"}`).ID
	domain := domainScopedComputeToken(t, sandbox.instance)
	for _, operation := range sandbox.operations {
		label := operation.method + " " + operation.path + " " + operation.body
		refusal := "Policy doesn't allow " + policyName(operation.rule) + " to be performed."

		status, body := sandbox.callAs(t, system, operation)

		assert.Equal(t, http.StatusForbidden, status, "system %s: %s", label, body)
		assert.Contains(t, body, refusal, "system %s", label)

		status, body = sandbox.callAs(t, domain, operation)

		loadsServer := strings.HasPrefix(operation.path, "/servers/"+fixtureServerID) &&
			!strings.HasPrefix(operation.rule, "os-server-tags:") && !strings.Contains(operation.body, "Console\":{\"type")
		switch {
		case operation.rule == "os-floating-ips:remove":
			require.Equal(t, http.StatusNotFound, status, "domain %s: %s", label, body)
		case operation.rule == "os-server-groups:show", operation.rule == "os-server-groups:delete":
			require.Equal(t, http.StatusNotFound, status, "domain %s: %s", label, body)
		case loadsServer:
			assert.Equal(t, http.StatusForbidden, status, "domain %s: %s", label, body)
			assert.JSONEq(t, `{"forbidden":{"code":403,"message":"Forbidden"}}`, body, "domain %s", label)
		default:
			assert.Equal(t, http.StatusForbidden, status, "domain %s: %s", label, body)
			assert.Contains(t, body, refusal, "domain %s", label)
		}
	}
}

func (s personaSandbox) callAs(t *testing.T, token string, operation personaOperation) (int, string) {
	t.Helper()
	s.tokens = []string{token}
	return s.call(t, levelAny, operation)
}
