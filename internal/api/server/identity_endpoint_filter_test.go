package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projectendpoints"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const identityEndpointID = "9a077ab4b7f0463b95f1baccde36b964"

func catalogTypes(view tokenCatalogView) []string {
	types := []string{}
	for _, entry := range view.Token.Catalog {
		types = append(types, entry.Type)
	}
	return types
}

func TestGophercloudFiltersProjectEndpoints(t *testing.T) {
	instance := startServer(t, "")
	client, ctx := domainAdminClient(t, instance, false), t.Context()
	_, issued := issueToken(t, instance, scopedPasswordRequest)
	projectID := memberCatalog(t, issued).Token.Project.ID

	require.NoError(t, projectendpoints.Create(ctx, client, projectID, computeEndpointID).ExtractErr())
	pages, err := projectendpoints.List(client, projectID).AllPages(ctx)
	require.NoError(t, err)
	listed, err := projectendpoints.ExtractEndpoints(pages)
	require.NoError(t, err)
	_, issued = issueToken(t, instance, scopedPasswordRequest)
	filtered := memberCatalog(t, issued)
	require.NoError(t, projectendpoints.Delete(ctx, client, projectID, computeEndpointID).ExtractErr())
	_, issued = issueToken(t, instance, scopedPasswordRequest)
	restored := memberCatalog(t, issued)

	require.Len(t, listed, 1)
	assert.Equal(t, computeEndpointID, listed[0].ID)
	assert.Equal(t, "RegionOne", listed[0].Region)
	assert.Equal(t, []string{"compute"}, catalogTypes(filtered))
	assert.Greater(t, len(restored.Token.Catalog), 1)
}

func TestEndpointGroupWireBodiesFilterTheCatalog(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member, issued := issueToken(t, instance, scopedPasswordRequest)
	projectID := memberCatalog(t, issued).Token.Project.ID

	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/OS-EP-FILTER/endpoint_groups",
		`{"endpoint_group":{"name":"identity","filters":{"interface":"public","service_id":"`+
			"f67f532d68cc4616bc5b81a6eb84ab7f"+`"}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Group map[string]any `json:"endpoint_group"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	groupID, _ := created.Group["id"].(string)
	groupPath := "/OS-EP-FILTER/endpoint_groups/" + groupID
	putStatus, _ := keystoneRequest(t, instance, admin, http.MethodPut, groupPath+"/projects/"+projectID, "")
	associationStatus, association := keystoneRequest(t, instance, admin, http.MethodGet,
		groupPath+"/projects/"+projectID, "")
	_, endpoints := keystoneRequest(t, instance, admin, http.MethodGet, groupPath+"/endpoints", "")
	_, projectGroups := keystoneRequest(t, instance, admin, http.MethodGet,
		"/OS-EP-FILTER/projects/"+projectID+"/endpoint_groups", "")
	_, issued = issueToken(t, instance, scopedPasswordRequest)
	catalogStatus, catalog := keystoneRequest(t, instance, member, http.MethodGet, "/auth/catalog", "")
	deleteStatus, _ := keystoneRequest(t, instance, admin, http.MethodDelete, groupPath, "")
	_, restored := issueToken(t, instance, scopedPasswordRequest)

	assert.Equal(t, map[string]any{
		"id": groupID, "name": "identity", "description": nil,
		"filters": map[string]any{"interface": "public", "service_id": "f67f532d68cc4616bc5b81a6eb84ab7f"},
		"links":   map[string]any{"self": instance.URL + "/identity/v3" + groupPath},
	}, created.Group)
	assert.Equal(t, http.StatusNoContent, putStatus)
	assert.Equal(t, http.StatusOK, associationStatus)
	assert.JSONEq(t, `{"project_endpoint_group":{"endpoint_group_id":"`+groupID+`","project_id":"`+projectID+
		`","links":{"self":"/OS-EP-FILTER/endpoint_groups/`+groupID+`/projects/`+projectID+`"}}}`,
		string(association))
	assert.JSONEq(t, `{"endpoints":[{"id":"`+identityEndpointID+`","interface":"public","region":"RegionOne",`+
		`"region_id":"RegionOne","service_id":"f67f532d68cc4616bc5b81a6eb84ab7f","url":"`+instance.URL+
		`/identity/v3","enabled":true,"links":{"self":"`+instance.URL+`/identity/v3/endpoints/`+
		identityEndpointID+`"}}],"links":{"self":"`+instance.URL+`/identity/v3`+groupPath+
		`/endpoints","previous":null,"next":null}}`, string(endpoints))
	assert.Contains(t, string(projectGroups), `"id":"`+groupID+`"`)
	assert.Equal(t, []string{"identity"}, catalogTypes(memberCatalog(t, issued)))
	assert.Equal(t, http.StatusOK, catalogStatus)
	assert.Contains(t, string(catalog), identityEndpointID)
	assert.NotContains(t, string(catalog), computeEndpointID)
	assert.Equal(t, http.StatusNoContent, deleteStatus)
	assert.Greater(t, len(memberCatalog(t, restored).Token.Catalog), 1)
}

func TestEndpointFilterWireErrors(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member, _ := issueToken(t, instance, scopedPasswordRequest)
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/OS-EP-FILTER/endpoint_groups",
		`{"endpoint_group":{"name":"all","filters":{"interface":"admin"}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Group struct {
			ID string `json:"id"`
		} `json:"endpoint_group"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	groupPath := "/OS-EP-FILTER/endpoint_groups/" + created.Group.ID
	status, data = keystoneRequest(t, instance, admin, http.MethodPut,
		"/OS-EP-FILTER/projects/"+bootstrapProjectID+"/endpoints/"+computeEndpointID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)

	for name, test := range map[string]struct {
		token, method, path, body string
		status                    int
		message                   string
	}{
		"member lists groups": {
			member, http.MethodGet, "/OS-EP-FILTER/endpoint_groups", "", http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:list_endpoint_groups.",
		},
		"member reads unknown association": {
			member, http.MethodGet, "/OS-EP-FILTER/projects/missing/endpoints/missing", "", http.StatusForbidden,
			"You are not authorized to perform the requested action: identity:check_endpoint_in_project.",
		},
		"empty filters": {
			admin, http.MethodPost, "/OS-EP-FILTER/endpoint_groups",
			`{"endpoint_group":{"name":"x","filters":{}}}`, http.StatusBadRequest,
			"filters field is required and cannot be empty",
		},
		"missing group body": {
			admin, http.MethodPost, "/OS-EP-FILTER/endpoint_groups", `{}`, http.StatusBadRequest,
			"filters field is required and cannot be empty",
		},
		"unsupported filter": {
			admin, http.MethodPost, "/OS-EP-FILTER/endpoint_groups",
			`{"endpoint_group":{"name":"x","filters":{"enabled":true}}}`, http.StatusBadRequest,
			"Expecting to find service_id or region_id or interface in endpoint_group." + keystoneClientErrorSuffix,
		},
		"unknown group field": {
			admin, http.MethodPatch, groupPath, `{"endpoint_group":{"id":"x"}}`, http.StatusBadRequest,
			"Invalid input for field/attribute endpoint_group. Value: {'id': 'x'}. " +
				"Additional properties are not allowed ('id' was unexpected)",
		},
		"unknown group": {
			admin, http.MethodGet, "/OS-EP-FILTER/endpoint_groups/missing", "", http.StatusNotFound,
			"Could not find Endpoint Group: missing.",
		},
		"unknown group endpoints": {
			admin, http.MethodGet, "/OS-EP-FILTER/endpoint_groups/missing/endpoints", "", http.StatusNotFound,
			"Could not find Endpoint Group: missing.",
		},
		"association project first": {
			admin, http.MethodGet, "/OS-EP-FILTER/endpoint_groups/missing/projects/missing", "",
			http.StatusNotFound, "Could not find project: missing.",
		},
		"absent group association": {
			admin, http.MethodDelete, groupPath + "/projects/" + bootstrapProjectID, "", http.StatusNotFound,
			"Endpoint Group Project Association not found",
		},
		"endpoint before project": {
			admin, http.MethodPut, "/OS-EP-FILTER/projects/missing/endpoints/missing", "", http.StatusNotFound,
			"Could not find endpoint: missing.",
		},
		"duplicate project endpoint": {
			admin, http.MethodPut, "/OS-EP-FILTER/projects/" + bootstrapProjectID + "/endpoints/" +
				computeEndpointID, "", http.StatusConflict,
			"Conflict occurred attempting to store project_endpoint - Duplicate entry.",
		},
		"absent project endpoint": {
			admin, http.MethodGet, "/OS-EP-FILTER/projects/" + bootstrapProjectID + "/endpoints/" +
				identityEndpointID, "", http.StatusNotFound,
			"Endpoint " + identityEndpointID + " not found in project " + bootstrapProjectID,
		},
		"removal without lookups": {
			admin, http.MethodDelete, "/OS-EP-FILTER/projects/missing/endpoints/missing", "", http.StatusNotFound,
			"Endpoint missing not found in project missing",
		},
		"unknown project groups": {
			admin, http.MethodGet, "/OS-EP-FILTER/projects/missing/endpoint_groups", "", http.StatusNotFound,
			"Could not find project: missing.",
		},
		"group list query": {
			admin, http.MethodGet, "/OS-EP-FILTER/endpoint_groups?limit=1", "", http.StatusBadRequest,
			"Additional properties are not allowed ('limit' was unexpected)",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, test.token, test.method, test.path, test.body)

			assert.Equal(t, test.status, status, "%s", data)
			var body struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(data, &body))
			assert.Equal(t, test.message, body.Error.Message)
		})
	}

	status, data = keystoneRequest(t, instance, admin, http.MethodGet,
		"/OS-EP-FILTER/endpoint_groups/missing/projects", "")
	assert.Equal(t, http.StatusOK, status, "%s", data)
	status, data = keystoneRequest(t, instance, admin, http.MethodGet,
		"/OS-EP-FILTER/endpoints/"+computeEndpointID+"/projects", "")
	assert.Equal(t, http.StatusOK, status, "%s", data)
	assert.Contains(t, string(data), `"id":"`+bootstrapProjectID+`"`)
}
