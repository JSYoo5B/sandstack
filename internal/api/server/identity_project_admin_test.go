package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const projectTagListSchemaRepr = "{'type': 'array',\n" +
	"     'items': {'type': 'string',\n" +
	"               'minLength': 1,\n" +
	"               'maxLength': 255,\n" +
	"               'pattern': '^[^,/]*$'},\n" +
	"     'required': [],\n" +
	"     'maxItems': 80,\n" +
	"     'uniqueItems': True}"

func createWireProject(t *testing.T, instance *httptest.Server, admin, body string) map[string]any {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/projects", body)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Project map[string]any `json:"project"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.Project
}

func memberProjectToken(t *testing.T, instance *httptest.Server) string {
	t.Helper()
	token, _ := issueToken(t, instance, scopedPasswordRequest)
	return token
}

func listedProjectIDs(t *testing.T, data []byte) []string {
	t.Helper()
	var listed struct {
		Projects []struct {
			ID string `json:"id"`
		} `json:"projects"`
	}
	require.NoError(t, json.Unmarshal(data, &listed))
	ids := []string{}
	for _, project := range listed.Projects {
		ids = append(ids, project.ID)
	}
	return ids
}

func TestKeystoneProjectListFiltersOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := memberProjectToken(t, instance)
	alpha := createWireProject(t, instance, admin, `{"project":{"name":"alpha","tags":["red","blue"]}}`)
	beta := createWireProject(t, instance, admin, `{"project":{"name":"beta","tags":["red"]}}`)
	child := createWireProject(t, instance, admin,
		fmt.Sprintf(`{"project":{"name":"child","parent_id":%q}}`, alpha["id"]))

	for name, test := range map[string]struct {
		query string
		want  []string
	}{
		"exact name":     {query: "name=alpha", want: []string{alpha["id"].(string)}},
		"inexact name":   {query: "name__iendswith=TA", want: []string{beta["id"].(string)}},
		"parent":         {query: "parent_id=" + alpha["id"].(string), want: []string{child["id"].(string)}},
		"all tags":       {query: "tags=red,blue", want: []string{alpha["id"].(string)}},
		"any tag":        {query: "tags-any=red&name__startswith=b", want: []string{beta["id"].(string)}},
		"domain project": {query: "is_domain=true&name=Default", want: []string{"default"}},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/projects?"+test.query, "")

			require.Equal(t, http.StatusOK, status, "%s", data)
			assert.ElementsMatch(t, test.want, listedProjectIDs(t, data))
			var links struct {
				Links struct {
					Self string `json:"self"`
				} `json:"links"`
			}
			require.NoError(t, json.Unmarshal(data, &links))
			assert.Equal(t, instance.URL+identityPath+"/projects?"+test.query, links.Links.Self)
		})
	}

	forbidden, body := keystoneRequest(t, instance, member, http.MethodGet, "/projects", "")
	assert.Equal(t, http.StatusForbidden, forbidden)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden",`+
		`"message":"You are not authorized to perform the requested action: identity:list_projects."}}`,
		string(body))
}

func TestKeystoneProjectListValidatesQuery(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for query, message := range map[string]string{
		"parent_id=default": "Invalid input for field/attribute parent_id. Value: default. 'default' is not a 'uuid'",
		"enabled=maybe": "Invalid input for field/attribute enabled. Value: maybe. 'maybe' is not one of " +
			"[True, 'True', 'TRUE', 'true', False, 'False', 'FALSE', 'false', '', '1', '0', 'y', 'Y', 'n', 'N', " +
			"'on', 'ON', 'off', 'OFF', 'yes', 'no']",
		"domain_id=a.b": "Invalid input for field/attribute domain_id. Value: a.b. 'a.b' does not match " +
			"'^[a-zA-Z0-9-]+$'",
	} {
		t.Run(query, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/projects?"+query, "")

			assert.Equal(t, http.StatusBadRequest, status)
			assert.JSONEq(t, badRequestBody(message), string(data))
		})
	}
}

func TestKeystoneProjectHierarchyViews(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	root := createWireProject(t, instance, admin, `{"project":{"name":"root"}}`)
	rootID := root["id"].(string)
	leaf := createWireProject(t, instance, admin, fmt.Sprintf(`{"project":{"name":"leaf","parent_id":%q}}`, rootID))
	leafID := leaf["id"].(string)
	status, data := keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+rootID+"/users/"+bootstrapAdminUserID+"/roles/"+memberRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)

	idsStatus, ids := keystoneRequest(t, instance, admin, http.MethodGet,
		"/projects/"+leafID+"?parents_as_ids&subtree_as_ids", "")
	listStatus, listed := keystoneRequest(t, instance, admin, http.MethodGet,
		"/projects/"+rootID+"?subtree_as_list=1&include_limits=true", "")
	bothStatus, both := keystoneRequest(t, instance, admin, http.MethodGet,
		"/projects/"+leafID+"?parents_as_list&parents_as_ids", "")
	missingStatus, _ := keystoneRequest(t, instance, admin, http.MethodGet,
		"/projects/missing?parents_as_list&parents_as_ids", "")

	require.Equal(t, http.StatusOK, idsStatus, "%s", ids)
	var idView struct {
		Project map[string]any `json:"project"`
	}
	require.NoError(t, json.Unmarshal(ids, &idView))
	assert.Equal(t, map[string]any{rootID: map[string]any{"default": nil}}, idView.Project["parents"])
	assert.Contains(t, idView.Project, "subtree")
	assert.Nil(t, idView.Project["subtree"])
	require.Equal(t, http.StatusOK, listStatus, "%s", listed)
	var listView struct {
		Project struct {
			Subtree []struct {
				Project map[string]any `json:"project"`
			} `json:"subtree"`
		} `json:"project"`
	}
	require.NoError(t, json.Unmarshal(listed, &listView))
	assert.Empty(t, listView.Project.Subtree)
	assert.Equal(t, http.StatusBadRequest, bothStatus)
	assert.JSONEq(t, badRequestBody("Cannot use parents_as_list and parents_as_ids query params at the same time."),
		string(both))
	assert.Equal(t, http.StatusNotFound, missingStatus)
}

func TestKeystoneProjectUpdateOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := memberProjectToken(t, instance)
	project := createWireProject(t, instance, admin, `{"project":{"name":"before"}}`)
	path := "/projects/" + project["id"].(string)

	status, data := keystoneRequest(t, instance, admin, http.MethodPatch, path,
		`{"project":{"name":"after","description":"new","team":"ops"}}`)
	extraStatus, extra := keystoneRequest(t, instance, admin, http.MethodPatch, path, `{"project":{},"x":1}`)
	parentStatus, parent := keystoneRequest(t, instance, admin, http.MethodPatch, path,
		`{"project":{"parent_id":"`+bootstrapProjectID+`"}}`)
	memberStatus, _ := keystoneRequest(t, instance, member, http.MethodPatch, path, `{"project":{}}`)
	missingStatus, missing := keystoneRequest(t, instance, admin, http.MethodPatch, "/projects/missing",
		`{"project":{}}`)
	readStatus, read := keystoneRequest(t, instance, admin, http.MethodGet, path, "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	var updated struct {
		Project map[string]any `json:"project"`
	}
	require.NoError(t, json.Unmarshal(data, &updated))
	assert.Equal(t, "after", updated.Project["name"])
	assert.Equal(t, "new", updated.Project["description"])
	assert.Equal(t, "ops", updated.Project["team"])
	assert.Equal(t, map[string]any{"team": "ops"}, updated.Project["extra"])
	require.Equal(t, http.StatusOK, readStatus, "%s", read)
	var fetched struct {
		Project map[string]any `json:"project"`
	}
	require.NoError(t, json.Unmarshal(read, &fetched))
	assert.Equal(t, "ops", fetched.Project["team"])
	assert.NotContains(t, fetched.Project, "extra")
	assert.Equal(t, http.StatusBadRequest, extraStatus)
	assert.JSONEq(t, badRequestBody("Additional properties are not allowed ('x' was unexpected)"), string(extra))
	assert.Equal(t, http.StatusForbidden, parentStatus)
	assert.JSONEq(t, `{"error":{"code":403,"title":"Forbidden","message":"Update of `+"`parent_id`"+
		` is not allowed."}}`, string(parent))
	assert.Equal(t, http.StatusForbidden, memberStatus)
	assert.Equal(t, http.StatusNotFound, missingStatus)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find project: missing."}}`,
		string(missing))
}

func TestKeystoneProjectTagsOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	project := createWireProject(t, instance, admin, `{"project":{"name":"tagged"}}`)
	projectID := project["id"].(string)
	tagsPath := "/projects/" + projectID + "/tags"

	replaced, replacedBody := keystoneRequest(t, instance, admin, http.MethodPut, tagsPath, `{"tags":[" one ","two"]}`)
	addStatus, addHeaders, _ := request(t, instance, http.MethodPut, identityPath+tagsPath+"/three", "",
		map[string]string{"X-Auth-Token": admin})
	duplicate, duplicateBody := keystoneRequest(t, instance, admin, http.MethodPut, tagsPath+"/three", "")
	invalid, invalidBody := keystoneRequest(t, instance, admin, http.MethodPut, tagsPath+"/a,b", "")
	found, _ := keystoneRequest(t, instance, admin, http.MethodGet, tagsPath+"/three", "")
	removed, _ := keystoneRequest(t, instance, admin, http.MethodDelete, tagsPath+"/two", "")
	absent, absentBody := keystoneRequest(t, instance, admin, http.MethodGet, tagsPath+"/two", "")
	listed, listedBody := keystoneRequest(t, instance, admin, http.MethodGet, tagsPath+"?x=1", "")
	missingTags, missingBody := keystoneRequest(t, instance, admin, http.MethodPut, tagsPath, `{}`)
	cleared, _ := keystoneRequest(t, instance, admin, http.MethodDelete, tagsPath, "")

	require.Equal(t, http.StatusOK, replaced, "%s", replacedBody)
	assert.JSONEq(t, `{"links":{"self":"`+instance.URL+identityPath+`"},"tags":["one","two"]}`,
		string(replacedBody))
	assert.Equal(t, http.StatusCreated, addStatus)
	assert.Equal(t, instance.URL+identityPath+"/"+projectID+"/tags/three", addHeaders.Get("Location"))
	assert.Equal(t, "text/html; charset=utf-8", addHeaders.Get("Content-Type"))
	assert.Equal(t, http.StatusBadRequest, duplicate)
	assert.JSONEq(t, badRequestBody("['one', 'two', 'three', 'three'] has non-unique elements\n\n"+
		"Failed validating 'uniqueItems' in schema:\n    "+projectTagListSchemaRepr+"\n\n"+
		"On instance:\n    ['one', 'two', 'three', 'three']"), string(duplicateBody))
	assert.Equal(t, http.StatusBadRequest, invalid)
	assert.JSONEq(t, badRequestBody("'a,b' does not match '^[^,/]*$'\n\n"+
		"Failed validating 'pattern' in schema:\n"+
		"    {'type': 'string',\n     'minLength': 1,\n     'maxLength': 255,\n     'pattern': '^[^,/]*$'}\n\n"+
		"On instance:\n    'a,b'"), string(invalidBody))
	assert.Equal(t, http.StatusNoContent, found)
	assert.Equal(t, http.StatusNoContent, removed)
	assert.Equal(t, http.StatusNotFound, absent)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find project tag: two."}}`,
		string(absentBody))
	require.Equal(t, http.StatusOK, listed)
	assert.JSONEq(t, `{"links":{"self":"`+instance.URL+identityPath+`?x=1"},"tags":["one","three"]}`,
		string(listedBody))
	assert.Equal(t, http.StatusBadRequest, missingTags)
	assert.JSONEq(t, badRequestBody("{} is not of type 'array'\n\nFailed validating 'type' in schema:\n    "+
		projectTagListSchemaRepr+"\n\nOn instance:\n    {}"), string(missingBody))
	assert.Equal(t, http.StatusNoContent, cleared)
}

func TestKeystoneProjectTagCountLimit(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	project := createWireProject(t, instance, admin, `{"project":{"name":"many"}}`)
	tagsPath := "/projects/" + project["id"].(string) + "/tags"
	tags := make([]string, 80)
	for i := range tags {
		tags[i] = fmt.Sprintf("t%d", i)
	}
	encoded, err := json.Marshal(map[string]any{"tags": tags})
	require.NoError(t, err)

	filled, filledBody := keystoneRequest(t, instance, admin, http.MethodPut, tagsPath, string(encoded))
	extra, extraBody := keystoneRequest(t, instance, admin, http.MethodPut, tagsPath+"/t80", "")

	require.Equal(t, http.StatusOK, filled, "%s", filledBody)
	assert.Equal(t, http.StatusBadRequest, extra)
	var failure struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(extraBody, &failure))
	assert.True(t, strings.HasPrefix(failure.Error.Message, "['t0', 't1', "), failure.Error.Message)
	assert.Contains(t, failure.Error.Message, "'t80'] is too long\n\nFailed validating 'maxItems' in schema:\n    "+
		projectTagListSchemaRepr+"\n\nOn instance:\n    ['t0',\n     't1',\n")
	assert.True(t, strings.HasSuffix(failure.Error.Message, ",\n     't79',\n     't80']"), failure.Error.Message)
}

func TestKeystoneProjectsWithGophercloud(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	ctx := t.Context()
	provider, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, TokenID: admin,
	})
	require.NoError(t, err)
	client := identityClient(t, provider, instance.URL)
	created, err := projects.Create(ctx, client, projects.CreateOpts{Name: "sdk-project", Tags: []string{"red"}}).
		Extract()
	require.NoError(t, err)

	description := "updated"
	disabled := false
	updated, updateErr := projects.Update(ctx, client, created.ID, projects.UpdateOpts{
		Description: &description, Enabled: &disabled,
	}).Extract()
	pages, listErr := projects.List(client, projects.ListOpts{Tags: "red", Enabled: &disabled}).AllPages(ctx)
	modified, modifyErr := projects.ModifyTags(ctx, client, created.ID, projects.ModifyTagsOpts{
		Tags: []string{"blue", "green"},
	}).Extract()
	listedTags, tagsErr := projects.ListTags(ctx, client, created.ID).Extract()
	deleteTagsErr := projects.DeleteTags(ctx, client, created.ID).ExtractErr()
	fetched, getErr := projects.Get(ctx, client, created.ID).Extract()

	require.NoError(t, updateErr)
	assert.Equal(t, "updated", updated.Description)
	assert.False(t, updated.Enabled)
	require.NoError(t, listErr)
	listed, err := projects.ExtractProjects(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
	require.NoError(t, modifyErr)
	assert.Equal(t, instance.URL+identityPath, modified.Links["self"])
	require.NoError(t, tagsErr)
	assert.Equal(t, []string{"blue", "green"}, listedTags.Tags)
	require.NoError(t, deleteTagsErr)
	require.NoError(t, getErr)
	assert.Empty(t, fetched.Tags)
	assert.NoError(t, projects.Delete(ctx, client, created.ID).ExtractErr())
}
