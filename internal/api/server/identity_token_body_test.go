package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/schema.py
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/core.py
func TestKeystoneTokenRequestBodyErrors(t *testing.T) {
	instance := startServer(t, "")
	const malformedSuffix = " The server could not comply with the request since it is either malformed or " +
		"otherwise incorrect. The client is assumed to be in error."
	const user = `{"name":"nobody","password":"x","domain":{"id":"default"}}`
	identity := func(members string) string {
		return `{"auth":{"identity":` + members + `}}`
	}
	password := `{"methods":["password"],"password":{"user":` + user + `}}`
	scoped := func(scope string) string {
		return `{"auth":{"identity":` + password + `,"scope":` + scope + `}}`
	}
	expecting := func(what string) string { return "Expecting to find " + what + "." + malformedSuffix }

	for name, tc := range map[string]struct{ body, message string }{
		"empty body":   {"", expecting("auth in request body")},
		"empty object": {`{}`, expecting("auth in request body")},
		"wrong type": {
			identity(`{"methods":"password"}`),
			"Invalid input for field 'identity/methods': 'password' is not of type 'array'\n\n" +
				"Failed validating 'type' in schema['properties']['identity']['properties']['methods']:\n" +
				"    {'type': 'array', 'items': {'type': 'string'}}\n\n" +
				"On instance['identity']['methods']:\n    'password'",
		},
		"wrong item type": {
			identity(`{"methods":[1]}`),
			"Invalid input for field 'identity/methods/0': 1 is not of type 'string'\n\n" +
				"Failed validating 'type' in schema['properties']['identity']['properties']['methods']['items']:\n" +
				"    {'type': 'string'}\n\nOn instance['identity']['methods'][0]:\n    1",
		},
		"missing payload":  {identity(`{"methods":["zz"]}`), expecting("zz in identity")},
		"missing password": {identity(`{"methods":["password"]}`), expecting("password in identity")},
		"missing user":     {identity(`{"methods":["password"],"password":{}}`), expecting("user in None")},
		"missing domain id": {
			identity(`{"methods":["password"],"password":{"user":{"name":"a","domain":{}}}}`),
			"Invalid input for field identity/password/user/domain: id or name must be present.",
		},
		"missing user domain": {
			identity(`{"methods":["password"],"password":{"user":{"name":"a"}}}`), expecting("domain in user"),
		},
		"scope without domain":   {scoped(`{"project":{"name":"x"}}`), expecting("domain in project")},
		"empty scope":            {scoped(`{}`), expecting("system, project, domain, OS-TRUST:trust or unscoped in scope")},
		"two scopes":             {scoped(`{"project":{"id":"x"},"domain":{"id":"x"}}`), expecting("system, project, domain, OS-TRUST:trust or unscoped in scope")},
		"scope without trust id": {scoped(`{"OS-TRUST:trust":{}}`), expecting("trust_id in trust")},
		"empty application credential": {
			identity(`{"methods":["application_credential"],"application_credential":{}}`),
			expecting("name or ID in application credential"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, tokensPath, tc.body, nil)

			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			var response struct {
				Error struct{ Message string }
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.Equal(t, tc.message, response.Error.Message)
		})
	}

	for name, tc := range map[string]struct{ body, prefix string }{
		"missing identity": {
			`{"auth":{}}`,
			"'identity' is a required property\n\nFailed validating 'required' in schema:\n" +
				"    {'type': 'object',\n     'properties': {'identity': {'type': 'object',\n" +
				"                                 'properties': {'methods': {'type': 'array',\n" +
				"                                                            'items",
		},
		"auth array": {
			`{"auth":[]}`,
			"[] is not of type 'object'\n\nFailed validating 'type' in schema:\n    {'type': 'object',",
		},
		"repeated auth": {
			`{"auth":{},"auth":{"identity":{}}}`,
			"Invalid input for field 'identity': 'methods' is a required property\n\n" +
				"Failed validating 'required' in schema['properties']['identity']:\n    {'type': 'object',\n" +
				"     'properties': {'methods': {'type': 'array',\n                                'items': {'type': 'string'}},\n",
		},
		"token without id": {
			identity(`{"methods":["token"],"token":{}}`),
			"Invalid input for field 'identity/token': 'id' is a required property\n\n" +
				"Failed validating 'required' in schema['properties']['identity']['properties']['token']:\n" +
				"    {'type': 'object',\n     'properties': {'id': {'type': 'string'}},\n     'required': ['id']}\n\n" +
				"On instance['identity']['token']:\n    {}",
		},
		"integer name": {
			identity(`{"methods":["password"],"password":{"user":{"name":5}}}`),
			"Invalid input for field 'identity/password/user/name': 5 is not of type 'string'\n\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, tokensPath, tc.body, nil)

			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			var response struct {
				Error struct{ Message string }
			}
			require.NoError(t, json.Unmarshal(body, &response))
			assert.Contains(t, response.Error.Message, tc.prefix)
		})
	}

	for name, body := range map[string]string{
		"unknown members": `{"auth":{"identity":` + password + `,"x":1}}`,
		"missing secret":  identity(`{"methods":["password"],"password":{"user":{"id":"nobody"}}}`),
		"unknown domain":  scoped(`{"domain":{"name":""}, "extra":1}`),
	} {
		t.Run(name, func(t *testing.T) {
			status, _, response := request(t, instance, http.MethodPost, tokensPath, body, nil)

			assert.Equal(t, http.StatusUnauthorized, status, "%s", response)
		})
	}
}
