package server_test

import (
	"encoding/json"
	"net/http"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/validation/validators.py#L103-L127
func TestKeystoneLazySchemaReportsFirstError(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{"Content-Type": "application/json"}

	for name, test := range map[string]struct {
		path, body, first string
		details           []string
	}{
		"token takes declaration order over depth": {
			"/identity/v3/auth/tokens", `{"auth":{"identity":{"methods":1},"scope":1}}`,
			"Invalid input for field 'identity/methods': 1 is not of type 'array'", nil,
		},
		"token system scope enum": {
			"/identity/v3/auth/tokens",
			`{"auth":{"identity":{"methods":[]},"scope":{"system":{"all":"yes"}}}}`,
			"Invalid input for field 'scope/system/all': 'yes' is not of type 'boolean'",
			[]string{"{'type': 'boolean', 'enum': [True, False, None]}"},
		},
		"SAML root": {
			samlPath, `{}`, "None is not of type 'object'",
			[]string{"Failed validating 'type' in schema:", "On instance:\n    None"},
		},
		"SAML nested": {
			samlPath + "/ecp", `{"auth":{"identity":{"token":1},"extra":1}}`,
			"Invalid input for field 'identity/token': 1 is not of type 'object'",
			[]string{"Failed validating 'type' in schema['properties']['identity']['properties']['token']:"},
		},
		"SAML extra member": {
			samlPath, `{"auth":{"identity":{"token":{"id":"x"}},"scope":{"service_provider":{"id":"x"}},"b":1,"a":1}}`,
			"Additional properties are not allowed ('a', 'b' were unexpected)",
			[]string{"Failed validating 'additionalProperties' in schema:"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, test.path, test.body, headers)

			require.Equal(t, http.StatusBadRequest, status, string(body))
			var response struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.Regexp(t, "^"+regexp.QuoteMeta(test.first)+"\n\nFailed validating ", response.Error.Message)
			for _, detail := range test.details {
				assert.Contains(t, response.Error.Message, detail)
			}
		})
	}
}

func TestKeystoneSchemaPrecedesMissingToken(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{"Content-Type": "application/json"}

	for name, test := range map[string]struct{ method, path, body string }{
		"application credential": {
			http.MethodPost, "/identity/v3/users/nobody/application_credentials", `{}`,
		},
		"project list": {http.MethodGet, "/identity/v3/projects?domain_id=", ""},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, body := request(t, instance, test.method, test.path, test.body, headers)

			assert.Equal(t, http.StatusBadRequest, status, string(body))
		})
	}

	status, _, body := request(t, instance, http.MethodGet, "/identity/v3/projects", "", headers)

	assert.Equal(t, http.StatusUnauthorized, status, string(body))
}
