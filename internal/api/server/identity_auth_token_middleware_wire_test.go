package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The requests of a service that validates tokens with auth_token's defaults:
// discover Identity, authenticate the service user, find the internal Identity
// endpoint, discover its version and validate the user's token there.
//
// https://github.com/openstack/keystonemiddleware/blob/284b2e41f076bba1c776de4cc86d79d223bca824/keystonemiddleware/auth_token/_opts.py#L42-L47
// https://github.com/openstack/keystonemiddleware/blob/284b2e41f076bba1c776de4cc86d79d223bca824/keystonemiddleware/auth_token/_identity.py#L113-L148
func TestAuthTokenMiddlewareValidatesTokensAtTheInternalEndpointWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	projectID := tokenProjectID(t, owner)
	admin := issueAdminToken(t, instance, "").ID
	userID := createWireUser(t, instance, admin, "external-service")
	_, data := keystoneRequest(t, instance, admin, http.MethodGet, "/roles?name=service", "")
	roles := listedIDs(t, data, "roles")
	require.Len(t, roles, 1)
	status, data := keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+projectID+"/users/"+userID+"/roles/"+roles[0], "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	service, issued := issueToken(t, instance, `{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":"`+
		userID+`","password":"external-service-password"}}},"scope":{"project":{"id":"`+projectID+`"}}}}`)

	var catalog struct {
		Token struct {
			Catalog []struct {
				Type      string `json:"type"`
				Endpoints []struct{ Interface, URL string }
			} `json:"catalog"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issued, &catalog))
	internal := ""
	for _, entry := range catalog.Token.Catalog {
		for _, endpoint := range entry.Endpoints {
			if entry.Type == "identity" && endpoint.Interface == "internal" {
				internal = strings.TrimPrefix(endpoint.URL, instance.URL)
			}
		}
	}
	require.NotEmpty(t, internal, "%s", issued)

	discovered, _, version := request(t, instance, http.MethodGet, internal, "", map[string]string{"Accept": "application/json"})
	validated, headers, body := request(t, instance, http.MethodGet, internal+"/auth/tokens?nocatalog&allow_expired=1", "",
		map[string]string{
			"X-Auth-Token": service, "X-Subject-Token": owner.Token(), "OpenStack-Identity-Access-Rules": "1",
		})

	require.Equal(t, http.StatusOK, discovered, "%s", version)
	assert.Contains(t, string(version), `"id":"v3.14"`)
	require.Equal(t, http.StatusOK, validated, "%s", body)
	assert.Equal(t, owner.Token(), headers.Get("X-Subject-Token"))
	assert.NotContains(t, string(body), `"catalog"`)
	assert.Contains(t, string(body), projectID)
}
