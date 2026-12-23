package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeystoneProjectHierarchyIncludesLimitsOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	rootID := createWireProject(t, instance, admin, `{"project":{"name":"root"}}`)["id"].(string)
	leafID := createWireProject(t, instance, admin,
		fmt.Sprintf(`{"project":{"name":"leaf","parent_id":%q}}`, rootID))["id"].(string)
	post := func(path, body string) []byte {
		status, data := keystoneRequest(t, instance, admin, http.MethodPost, path, body)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		return data
	}
	var service struct {
		Service struct {
			ID string `json:"id"`
		} `json:"service"`
	}
	require.NoError(t, json.Unmarshal(post("/services", `{"service":{"type":"limited"}}`), &service))
	serviceID := service.Service.ID
	post("/registered_limits", `{"registered_limits":[{"service_id":"`+serviceID+
		`","resource_name":"cores","default_limit":5}]}`)
	var created struct {
		Limits []map[string]any `json:"limits"`
	}
	require.NoError(t, json.Unmarshal(post("/limits", `{"limits":[{"service_id":"`+serviceID+
		`","resource_name":"cores","resource_limit":3,"project_id":"`+leafID+`"}]}`), &created))
	for _, projectID := range []string{rootID, leafID} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPut,
			"/projects/"+projectID+"/users/"+bootstrapAdminUserID+"/roles/"+memberRoleID, "")
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}

	status, data := keystoneRequest(t, instance, admin, http.MethodGet,
		"/projects/"+rootID+"?subtree_as_list&include_limits", "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	var view struct {
		Project struct {
			Subtree []struct {
				Project struct {
					Limits []map[string]any `json:"limits"`
				} `json:"project"`
			} `json:"subtree"`
		} `json:"project"`
	}
	require.NoError(t, json.Unmarshal(data, &view))
	require.Len(t, view.Project.Subtree, 1)
	delete(created.Limits[0], "links")
	assert.Equal(t, created.Limits, view.Project.Subtree[0].Project.Limits)
}
