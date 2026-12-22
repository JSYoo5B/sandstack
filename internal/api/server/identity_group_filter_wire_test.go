package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeystoneGroupInexactListFiltersOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	create := func(path, body, key string) string {
		status, data := keystoneRequest(t, instance, admin, http.MethodPost, path, body)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var created map[string]struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(data, &created))
		return created[key].ID
	}
	names := func(path, key string) []string {
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		var body map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(data, &body))
		var listed []struct {
			Name string `json:"name"`
		}
		require.NoError(t, json.Unmarshal(body[key], &listed))
		found := []string{}
		for _, item := range listed {
			found = append(found, item.Name)
		}
		return found
	}
	operators := create("/groups", `{"group":{"name":"Operators"}}`, "group")
	auditors := create("/groups", `{"group":{"name":"auditors"}}`, "group")
	user := create("/users", `{"user":{"name":"Carol"}}`, "user")
	for _, group := range []string{operators, auditors} {
		status, data := keystoneRequest(t, instance, admin, http.MethodPut,
			fmt.Sprintf("/groups/%s/users/%s", group, user), "")
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}
	userGroups := "/users/" + user + "/groups"
	members := "/groups/" + operators + "/users"

	for query, want := range map[string][]string{
		"name__contains=rator":       {"Operators"},
		"name__startswith=op":        {},
		"name__istartswith=op":       {"Operators"},
		"name__iendswith=ORS":        {"Operators", "auditors"},
		"name__unknown=zzz":          {"Operators", "auditors"},
		"domain_id__icontains=FAULT": {"Operators", "auditors"},
	} {
		assert.ElementsMatch(t, want, names("/groups?"+query, "groups"), query)
	}
	assert.Equal(t, []string{"auditors"}, names(userGroups+"?name__startswith=aud", "groups"))
	assert.Equal(t, []string{"Operators"}, names(userGroups+"?name__istartswith=OPER", "groups"))
	assert.Equal(t, []string{"Carol"}, names(members+"?name__icontains=ARO", "users"))
	assert.Empty(t, names(members+"?name__startswith=car", "users"))
}

func TestKeystoneGroupListQueryValidationOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := memberProjectToken(t, instance)

	for _, query := range []string{"name=", "domain_id=bad%20id", "sort_dir=up"} {
		status, data := keystoneRequest(t, instance, member, http.MethodGet, "/groups?"+query, "")
		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", query, data)
	}
	status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/groups?sort_dir=desc&other=1", "")
	assert.Equal(t, http.StatusOK, status, "%s", data)
}
