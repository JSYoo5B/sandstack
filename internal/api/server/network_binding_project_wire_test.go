package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPortBindingProjectAndDefaultRuleCheckOrderWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	bindings := f.port(t, "") + "/bindings"
	const defaultRules = "/network/v2.0/default-security-group-rules"

	status, body := f.send(t, http.MethodPost, bindings,
		`{"binding":{"host":"sandstack","project_id":null}}`, f.service)
	numberStatus, numberBody := f.send(t, http.MethodPost, bindings,
		`{"binding":{"host":"sandstack","tenant_id":1}}`, f.service)
	missingStatus, missingBody := f.send(t, http.MethodPost, defaultRules,
		`{"default_security_group_rule":{"direction":"ingress","tenant_id":null}}`, f.admin)
	ownerStatus, ownerBody := f.send(t, http.MethodPost, defaultRules,
		`{"default_security_group_rule":{"direction":"ingress","tenant_id":null,`+
			`"used_in_default_sg":true,"used_in_non_default_sg":true}}`, f.admin)

	assert.Equal(t, http.StatusBadRequest, status, body)
	assert.Contains(t, body, `Invalid input for project_id. Reason: 'None' is not a valid string.`)
	assert.Equal(t, http.StatusBadRequest, numberStatus, numberBody)
	assert.Contains(t, numberBody, `Invalid input for project_id. Reason: '1' is not a valid string.`)
	assert.Equal(t, http.StatusBadRequest, missingStatus, missingBody)
	assert.Contains(t, missingBody, `Required attribute 'used_in_default_sg' not specified`)
	assert.Equal(t, http.StatusBadRequest, ownerStatus, ownerBody)
	assert.Contains(t, ownerBody, `Invalid input for tenant_id. Reason: 'None' is not a valid string.`)
}
