package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIdentitySchemaReportsFirstErrorInSchemaOrder(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for _, test := range []struct {
		name, method, path, body, message string
	}{
		{
			name: "credential property before required", method: http.MethodPost, path: "/credentials",
			body:    `{"credential":{"type":"zz","blob":5}}`,
			message: "Invalid input for field/attribute blob. Value: 5. 5 is not of type 'string'",
		},
		{
			name: "credential extra before required", method: http.MethodPatch, path: "/credentials/missing",
			body: `{"credential":{"extra":1}}`,
			message: "Invalid input for field/attribute credential. Value: {'extra': 1}. " +
				"Additional properties are not allowed ('extra' was unexpected)",
		},
		{
			name: "application credential extra before required", method: http.MethodPost,
			path: "/users/missing/application_credentials", body: `{"application_credential":{"extra":1}}`,
			message: "Invalid input for field/attribute application_credential. Value: {'extra': 1}. " +
				"Additional properties are not allowed ('extra' was unexpected)",
		},
		{
			name: "project nested property before root extra", method: http.MethodPost, path: "/projects",
			body:    `{"extra":1,"project":{"name":"x","tags":[5]}}`,
			message: "Invalid input for field/attribute 0. Value: 5. 5 is not of type 'string'",
		},
		{
			name: "project tag item before unique", method: http.MethodPost, path: "/projects",
			body:    `{"project":{"name":"x","tags":["a","a","b/c"]}}`,
			message: "Invalid input for field/attribute 2. Value: b/c. 'b/c' does not match '^[^,/]*$'",
		},
		{
			name: "domain property order", method: http.MethodPost, path: "/domains",
			body:    `{"domain":{"name":5,"enabled":"maybe"}}`,
			message: "Invalid input for field/attribute enabled. Value: maybe. 'maybe' is not one of ",
		},
		{
			name: "user update property order", method: http.MethodPatch, path: "/users/missing",
			body:    `{"user":{"domain_id":5,"description":5}}`,
			message: "Invalid input for field/attribute description. Value: 5. 5 is not of type 'string', 'null'",
		},
		{
			name: "group property before root required", method: http.MethodPost, path: "/groups",
			body:    `{"extra":1,"group":{"name":5}}`,
			message: "Invalid input for field/attribute name. Value: 5. 5 is not of type 'string'",
		},
		{
			name: "role property before required", method: http.MethodPost, path: "/roles",
			body:    `{"role":{"description":5}}`,
			message: "Invalid input for field/attribute description. Value: 5. 5 is not of type 'string', 'null'",
		},
		{
			name: "region property before root extra", method: http.MethodPost, path: "/regions",
			body:    `{"extra":1,"region":{"id":5}}`,
			message: "Invalid input for field/attribute id. Value: 5. 5 is not of type 'string', 'null'",
		},
		{
			name: "endpoint property before required", method: http.MethodPost, path: "/endpoints",
			body:    `{"endpoint":{"url":"relative"}}`,
			message: "Invalid input for field/attribute url. Value: relative. 'relative' does not match ",
		},
		{
			name: "registered limit extra before required", method: http.MethodPost, path: "/registered_limits",
			body: `{"registered_limits":[{"extra":1}]}`,
			message: "Invalid input for field/attribute 0. Value: {'extra': 1}. " +
				"Additional properties are not allowed ('extra' was unexpected)",
		},
		{
			name: "registered limit update root extra before required", method: http.MethodPatch,
			path: "/registered_limits/missing", body: `{"extra":1}`,
			message: "Additional properties are not allowed ('extra' was unexpected)",
		},
		{
			name: "limit required before one of", method: http.MethodPost, path: "/limits",
			body: `{"limits":[{}]}`,
			message: "Invalid input for field/attribute 0. Value: {}. " +
				"'service_id' is a required property",
		},
		{
			name: "limit property order", method: http.MethodPost, path: "/limits",
			body:    `{"limits":[{"service_id":5,"resource_name":5}]}`,
			message: "Invalid input for field/attribute resource_name. Value: 5. 5 is not of type 'string'",
		},
		{
			name: "limit update root extra before required", method: http.MethodPatch, path: "/limits/missing",
			body: `{"extra":1}`, message: "Additional properties are not allowed ('extra' was unexpected)",
		},
		{
			name: "trust root extra before required", method: http.MethodPost, path: "/OS-TRUST/trusts",
			body: `{"extra":1}`, message: "Additional properties are not allowed ('extra' was unexpected)",
		},
		{
			name: "protocol extra before required", method: http.MethodPut,
			path: "/OS-FEDERATION/identity_providers/missing/protocols/saml2", body: `{"protocol":{"extra":1}}`,
			message: "Invalid input for field/attribute protocol. Value: {'extra': 1}. " +
				"Additional properties are not allowed ('extra' was unexpected)",
		},
		{
			name: "query property order", method: http.MethodGet, path: "/users?sort_dir=up&enabled=maybe",
			message: "Invalid input for field/attribute enabled. Value: maybe. 'maybe' is not one of ",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, test.method, test.path, test.body)

			require.Equal(t, http.StatusBadRequest, status, "%s", data)
			var failure struct {
				Error struct{ Message string } `json:"error"`
			}
			require.NoError(t, json.Unmarshal(data, &failure))
			assert.Contains(t, failure.Error.Message, test.message)
		})
	}
}
