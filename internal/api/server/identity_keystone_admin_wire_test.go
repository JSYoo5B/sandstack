package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const keystoneClientErrorSuffix = " The server could not comply with the request since it is either malformed or " +
	"otherwise incorrect. The client is assumed to be in error."

func badRequestBody(message string) string {
	encoded, _ := json.Marshal(message)
	return `{"error":{"code":400,"title":"Bad Request","message":` + string(encoded) + `}}`
}

func TestKeystoneAdminCreatesProjectsWithKeystoneDefaults(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/projects",
		`{"project":{"name":"wire-project"}}`)

	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Project map[string]any `json:"project"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	assert.Regexp(t, keystoneID, created.Project["id"])
	assert.Equal(t, "wire-project", created.Project["name"])
	assert.Equal(t, "default", created.Project["domain_id"])
	assert.Equal(t, "default", created.Project["parent_id"])
	assert.Equal(t, true, created.Project["enabled"])
	assert.Equal(t, false, created.Project["is_domain"])
	assert.Equal(t, "", created.Project["description"])
	assert.Equal(t, []any{}, created.Project["tags"])
	assert.Contains(t, created.Project, "links")

	duplicate, body := keystoneRequest(t, instance, admin, http.MethodPost, "/projects",
		`{"project":{"name":"wire-project"}}`)
	assert.Equal(t, http.StatusConflict, duplicate, "%s", body)
}

func TestKeystoneAdminRequestBodyErrors(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for name, test := range map[string]struct {
		path, body, message string
		headers             map[string]string
	}{
		"invalid JSON": {
			path: "/projects", body: `{`,
			message: "Expecting to find valid JSON in request body." + keystoneClientErrorSuffix,
		},
		"JSON array": {
			path: "/projects", body: `[]`,
			message: "Expecting to find valid JSON object in request body." + keystoneClientErrorSuffix,
		},
		"text content type": {
			path: "/users", body: `{"user":{"name":"x"}}`, headers: map[string]string{"Content-Type": "text/plain"},
			message: "Expecting to find application/json in Content-Type header." + keystoneClientErrorSuffix,
		},
		"missing project name": {
			path: "/projects", body: `{"project":{}}`,
			message: "Invalid input for field/attribute project. Value: {}. 'name' is a required property",
		},
		"numeric user name": {
			path: "/users", body: `{"user":{"name":1}}`,
			message: "Invalid input for field/attribute name. Value: 1. 1 is not of type 'string'",
		},
	} {
		t.Run(name, func(t *testing.T) {
			headers := map[string]string{"X-Auth-Token": admin}
			for key, value := range test.headers {
				headers[key] = value
			}

			status, _, data := request(t, instance, http.MethodPost, identityPath+test.path, test.body, headers)

			assert.Equal(t, http.StatusBadRequest, status, "%s", data)
			assert.JSONEq(t, badRequestBody(test.message), string(data))
		})
	}
}

func TestKeystoneAdminPlaceholdersAreAllowedButNotImplemented(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for _, path := range []string{"/users", "/groups", "/services", "/endpoints", "/roles/" + memberRoleID} {
		t.Run(path, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, http.MethodGet, path, "")

			assert.Equal(t, http.StatusNotImplemented, status, "%s", data)
			assert.JSONEq(t, `{"error":{"code":501,"title":"Not Implemented",`+
				`"message":"The action you have requested has not been implemented."}}`, string(data))
		})
	}

	status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/groups/missing", "")
	assert.Equal(t, http.StatusNotFound, status, "%s", data)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find group: missing."}}`,
		string(data))
}

func TestKeystoneAdminGrantTargetsAreLookedUpBeforePolicy(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for name, test := range map[string]struct{ path, message string }{
		"missing role": {
			path:    "/projects/" + bootstrapProjectID + "/users/" + bootstrapAdminUserID + "/roles/missing",
			message: "Could not find role: missing.",
		},
		"missing user": {
			path:    "/projects/" + bootstrapProjectID + "/users/missing/roles/" + memberRoleID,
			message: "Could not find user: missing.",
		},
		"missing project": {
			path:    "/projects/missing/users/" + bootstrapAdminUserID + "/roles/" + memberRoleID,
			message: "Could not find project: missing.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, http.MethodPut, test.path, "")

			assert.Equal(t, http.StatusNotFound, status, "%s", data)
			assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":`+
				`"`+test.message+`"}}`, string(data))
		})
	}
}
