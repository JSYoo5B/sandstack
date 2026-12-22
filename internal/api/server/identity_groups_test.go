package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createWireGroup(t *testing.T, instance *httptest.Server, admin, body string) map[string]any {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/groups", body)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Group map[string]any `json:"group"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.Group
}

func createWireUser(t *testing.T, instance *httptest.Server, admin, name string) string {
	t.Helper()
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/users",
		fmt.Sprintf(`{"user":{"name":%q,"domain_id":"default","password":"%s-password"}}`, name, name))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.User.ID
}

func TestKeystoneGroupsCreateGetUpdateDelete(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	group := createWireGroup(t, instance, admin, `{"group":{"name":" wire-group ","team":"ops"}}`)
	groupPath := "/groups/" + group["id"].(string)
	getStatus, getData := keystoneRequest(t, instance, admin, http.MethodGet, groupPath, "")
	patchStatus, patchData := keystoneRequest(t, instance, admin, http.MethodPatch, groupPath,
		`{"group":{"description":"readers"}}`)
	deleteStatus, _ := keystoneRequest(t, instance, admin, http.MethodDelete, groupPath, "")
	missingStatus, missingData := keystoneRequest(t, instance, admin, http.MethodGet, groupPath, "")

	assert.Regexp(t, keystoneID, group["id"])
	assert.Equal(t, "wire-group", group["name"])
	assert.Equal(t, "default", group["domain_id"])
	assert.Equal(t, "", group["description"])
	assert.Equal(t, "ops", group["team"])
	assert.Equal(t, map[string]any{"self": instance.URL + identityPath + groupPath}, group["links"])
	assert.Equal(t, http.StatusOK, getStatus, "%s", getData)
	assert.JSONEq(t, `{"group":`+string(mustJSON(t, group))+`}`, string(getData))
	require.Equal(t, http.StatusOK, patchStatus, "%s", patchData)
	assert.Contains(t, string(patchData), `"description":"readers"`)
	assert.Equal(t, http.StatusNoContent, deleteStatus)
	assert.Equal(t, http.StatusNotFound, missingStatus)
	assert.JSONEq(t, `{"error":{"code":404,"title":"Not Found","message":"Could not find group: `+
		group["id"].(string)+`."}}`, string(missingData))
}

func TestKeystoneGroupRequestErrors(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	group := createWireGroup(t, instance, admin, `{"group":{"name":"errors"}}`)
	groupPath := "/groups/" + group["id"].(string)

	for name, test := range map[string]struct {
		method, path, body string
		status             int
		message            string
	}{
		"missing name": {
			method: http.MethodPost, path: "/groups", body: `{"group":{}}`, status: http.StatusBadRequest,
			message: "Invalid input for field/attribute group. Value: {}. 'name' is a required property",
		},
		"empty update": {
			method: http.MethodPatch, path: groupPath, body: `{"group":{}}`, status: http.StatusBadRequest,
			message: "Invalid input for field/attribute group. Value: {}. {} should be non-empty",
		},
		"changed ID": {
			method: http.MethodPatch, path: groupPath, body: `{"group":{"id":"other"}}`,
			status: http.StatusBadRequest, message: "Cannot change ID",
		},
		"changed domain": {
			method: http.MethodPatch, path: groupPath, body: `{"group":{"domain_id":"other"}}`,
			status: http.StatusBadRequest, message: "Cannot change Domain ID",
		},
		"duplicate name": {
			method: http.MethodPost, path: "/groups", body: `{"group":{"name":"errors"}}`,
			status: http.StatusConflict, message: "Conflict occurred attempting to store group - " +
				"Duplicate entry found with name errors at domain ID default.",
		},
		"missing member": {
			method: http.MethodGet, path: groupPath + "/users/" + bootstrapAdminUserID, status: http.StatusNotFound,
			message: "User '" + bootstrapAdminUserID + "' not found in group '" + group["id"].(string) + "'",
		},
		"missing user": {
			method: http.MethodPut, path: groupPath + "/users/missing", status: http.StatusNotFound,
			message: "Could not find user: missing.",
		},
		"missing group": {
			method: http.MethodPut, path: "/groups/missing/users/missing", status: http.StatusNotFound,
			message: "Could not find group: missing.",
		},
		"invalid expiry operator": {
			method: http.MethodGet, path: groupPath + "/users?password_expires_at=xx:2030-01-01T00:00:00Z",
			status: http.StatusBadRequest, message: "The given operator xx is not valid. " +
				"It must be one of the following: 'eq', 'neq', 'lt', 'lte', 'gt', or 'gte'.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, test.method, test.path, test.body)

			assert.Equal(t, test.status, status, "%s", data)
			encoded, _ := json.Marshal(test.message)
			assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":%d,"title":%q,"message":%s}}`,
				test.status, http.StatusText(test.status), encoded), string(data))
		})
	}
}

func TestKeystoneGroupMembershipLists(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	group := createWireGroup(t, instance, admin, `{"group":{"name":"members"}}`)
	groupID := group["id"].(string)
	userID := createWireUser(t, instance, admin, "member-user")

	putStatus, _ := keystoneRequest(t, instance, admin, http.MethodPut, "/groups/"+groupID+"/users/"+userID, "")
	headStatus, headData := keystoneRequest(t, instance, admin, http.MethodHead,
		"/groups/"+groupID+"/users/"+userID, "")
	usersStatus, usersData := keystoneRequest(t, instance, admin, http.MethodGet, "/groups/"+groupID+"/users", "")
	groupsStatus, groupsData := keystoneRequest(t, instance, admin, http.MethodGet,
		"/users/"+userID+"/groups?name=members", "")
	listStatus, listData := keystoneRequest(t, instance, admin, http.MethodGet, "/groups?name=members", "")

	assert.Equal(t, http.StatusNoContent, putStatus)
	assert.Equal(t, http.StatusNoContent, headStatus)
	assert.Empty(t, headData)
	require.Equal(t, http.StatusOK, usersStatus, "%s", usersData)
	var members struct {
		Users []map[string]any `json:"users"`
		Links map[string]any   `json:"links"`
	}
	require.NoError(t, json.Unmarshal(usersData, &members))
	require.Len(t, members.Users, 1)
	assert.Equal(t, userID, members.Users[0]["id"])
	assert.Contains(t, members.Users[0], "password_expires_at")
	assert.Equal(t, map[string]any{
		"self": instance.URL + identityPath + "/groups/" + groupID + "/users", "previous": nil, "next": nil,
	}, members.Links)
	require.Equal(t, http.StatusOK, groupsStatus, "%s", groupsData)
	assert.JSONEq(t, `{"groups":[{"id":"`+groupID+`","name":"members","domain_id":"default","description":"",`+
		`"membership_expires_at":null,"links":{"self":"`+instance.URL+identityPath+"/groups/"+groupID+`"}}],`+
		`"links":{"self":"`+instance.URL+identityPath+"/users/"+userID+`/groups?name=members",`+
		`"previous":null,"next":null}}`, string(groupsData))
	require.Equal(t, http.StatusOK, listStatus, "%s", listData)
	assert.Contains(t, string(listData), `"id":"`+groupID+`"`)
}

func TestKeystoneGroupRemovalRevokesMemberTokens(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	group := createWireGroup(t, instance, admin, `{"group":{"name":"revoking"}}`)
	groupID := group["id"].(string)
	userID := createWireUser(t, instance, admin, "revoked-user")
	status, data := keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+bootstrapProjectID+"/users/"+userID+"/roles/"+memberRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	provider, err := openstack.AuthenticatedClient(t.Context(), gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, UserID: userID, Password: "revoked-user-password",
		Scope: &gophercloud.AuthScope{ProjectID: bootstrapProjectID},
	})
	require.NoError(t, err)
	memberToken := provider.Token()
	status, _ = keystoneRequest(t, instance, admin, http.MethodPut, "/groups/"+groupID+"/users/"+userID, "")
	require.Equal(t, http.StatusNoContent, status)

	validBefore, _, _ := request(t, instance, http.MethodGet, tokensPath, "",
		map[string]string{"X-Auth-Token": admin, "X-Subject-Token": memberToken})
	removed, _ := keystoneRequest(t, instance, admin, http.MethodDelete, "/groups/"+groupID+"/users/"+userID, "")
	validAfter, _, _ := request(t, instance, http.MethodGet, tokensPath, "",
		map[string]string{"X-Auth-Token": admin, "X-Subject-Token": memberToken})

	assert.Equal(t, http.StatusOK, validBefore)
	assert.Equal(t, http.StatusNoContent, removed)
	assert.Equal(t, http.StatusNotFound, validAfter)
}

func TestKeystoneGroupsWithGophercloud(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	ctx := t.Context()
	provider, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint: instance.URL + identityPath, TokenID: admin,
	})
	require.NoError(t, err)
	client := identityClient(t, provider, instance.URL)
	user, err := users.Create(ctx, client, users.CreateOpts{Name: "sdk-user", DomainID: "default"}).Extract()
	require.NoError(t, err)

	created, err := groups.Create(ctx, client, groups.CreateOpts{
		Name: "sdk-group", Description: "first", Extra: map[string]any{"team": "ops"},
	}).Extract()
	require.NoError(t, err)
	description := "second"
	updated, updateErr := groups.Update(ctx, client, created.ID, groups.UpdateOpts{Description: &description}).
		Extract()
	pages, listErr := groups.List(client, groups.ListOpts{Name: "sdk-group"}).AllPages(ctx)
	inexact, inexactErr := groups.List(client, groups.ListOpts{
		Filters: map[string]string{"name__icontains": "SDK-GR"},
	}).AllPages(ctx)
	addErr := users.AddToGroup(ctx, client, created.ID, user.ID).ExtractErr()
	member, memberErr := users.IsMemberOfGroup(ctx, client, created.ID, user.ID).Extract()
	userPages, inGroupErr := users.ListInGroup(client, created.ID, nil).AllPages(ctx)
	groupPages, userGroupsErr := users.ListGroups(client, user.ID).AllPages(ctx)
	removeErr := users.RemoveFromGroup(ctx, client, created.ID, user.ID).ExtractErr()
	stillMember, stillErr := users.IsMemberOfGroup(ctx, client, created.ID, user.ID).Extract()
	deleteErr := groups.Delete(ctx, client, created.ID).ExtractErr()

	assert.Equal(t, "sdk-group", created.Name)
	assert.Equal(t, "default", created.DomainID)
	assert.Equal(t, map[string]any{"team": "ops"}, created.Extra)
	require.NoError(t, updateErr)
	assert.Equal(t, "second", updated.Description)
	require.NoError(t, listErr)
	require.NoError(t, inexactErr)
	matched, err := groups.ExtractGroups(inexact)
	require.NoError(t, err)
	require.Len(t, matched, 1)
	assert.Equal(t, created.ID, matched[0].ID)
	listed, err := groups.ExtractGroups(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
	require.NoError(t, addErr)
	require.NoError(t, memberErr)
	assert.True(t, member)
	require.NoError(t, inGroupErr)
	inGroup, err := users.ExtractUsers(userPages)
	require.NoError(t, err)
	require.Len(t, inGroup, 1)
	assert.Equal(t, user.ID, inGroup[0].ID)
	require.NoError(t, userGroupsErr)
	userGroups, err := groups.ExtractGroups(groupPages)
	require.NoError(t, err)
	require.Len(t, userGroups, 1)
	assert.Equal(t, created.ID, userGroups[0].ID)
	require.NoError(t, removeErr)
	require.NoError(t, stillErr)
	assert.False(t, stillMember)
	assert.NoError(t, deleteErr)
}
