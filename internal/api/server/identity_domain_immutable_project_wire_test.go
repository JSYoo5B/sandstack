package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDomainDeleteStopsAtAnImmutableProject(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	domainID := createWireDomain(t, instance, admin, `{"domain":{"name":"guarded"}}`)["id"].(string)
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/projects",
		`{"project":{"name":"kept","domain_id":"`+domainID+`","options":{"immutable":true}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	status, data = keystoneRequest(t, instance, admin, http.MethodPatch, "/domains/"+domainID,
		`{"domain":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)

	status, data = keystoneRequest(t, instance, admin, http.MethodDelete, "/domains/"+domainID, "")

	assert.Equal(t, http.StatusForbidden, status, "%s", data)
	assert.Contains(t, string(data), "Unable to delete immutable project resource")
	status, _ = keystoneRequest(t, instance, admin, http.MethodGet, "/domains/"+domainID, "")
	assert.Equal(t, http.StatusOK, status)
}
