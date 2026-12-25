package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestQoSPolicyWithEmptyOwnerIsRefused(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID

	for _, key := range []string{"project_id", "tenant_id"} {
		status, body := networkPolicySend(t, instance, http.MethodPost, networkPath+"/v2.0/qos/policies",
			`{"policy":{"name":"q","`+key+`":""}}`, token)

		assert.Equal(t, http.StatusBadRequest, status, key)
		assert.Contains(t, string(body), `Bad QoS policy request: Must have \"policy_id\".`, key)
	}
}
