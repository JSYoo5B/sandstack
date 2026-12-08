package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/registeredlimits"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const limitCollection = identityPath + "/limits"

// The pinned schemas distinguish an absent owner from an explicitly null owner.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/schema.py#L327-L420
func TestLimitWireSchemaNullsAndAtomicity(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	service, err := services.Create(t.Context(), admin, services.CreateOpts{Type: "limit-wire"}).Extract()
	require.NoError(t, err)
	_, err = registeredlimits.BatchCreate(t.Context(), admin, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: "wire-resource", DefaultLimit: 10},
	}).Extract()
	require.NoError(t, err)
	project := createWireProject(t, instance, admin.Token(), `{"project":{"name":"limit-wire-project"}}`)
	auth := map[string]string{"X-Auth-Token": admin.Token()}
	send := func(method, path string, body any) (int, http.Header, []byte) {
		t.Helper()
		data := ""
		if body != nil {
			encoded, err := json.Marshal(body)
			require.NoError(t, err)
			data = string(encoded)
		}
		return request(t, instance, method, path, data, auth)
	}
	entry := func() map[string]any {
		return map[string]any{"service_id": service.ID, "resource_name": "wire-resource",
			"project_id": project["id"], "resource_limit": 3}
	}
	create := func(items ...map[string]any) (int, http.Header, []byte) {
		return send(http.MethodPost, limitCollection, map[string]any{"limits": items})
	}
	list := func() []map[string]json.RawMessage {
		t.Helper()
		status, _, body := send(http.MethodGet, limitCollection+"?service_id="+service.ID, nil)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Limits []map[string]json.RawMessage `json:"limits"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		require.NotNil(t, response.Limits)
		return response.Limits
	}
	for _, change := range []map[string]any{
		{"resource_limit": -2}, {"resource_limit": int64(2147483648)}, {"resource_limit": true},
		{"resource_limit": 1.5}, {"resource_limit": nil}, {"resource_limit": "1"},
		{"domain_id": "default"}, {"project_id": nil, "domain_id": nil}, {"id": "caller-id"}, {"description": strings.Repeat("界", 256)},
		{"region_id": ""}, {"resource_name": "\u00a0\x1c"},
	} {
		item := entry()
		for key, value := range change {
			item[key] = value
		}
		status, _, body := create(item)
		assert.Equal(t, http.StatusBadRequest, status, "%v: %s", change, body)
	}
	noOwner := entry()
	delete(noOwner, "project_id")
	status, _, body := create(noOwner)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, _, body = create()
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Empty(t, list())
	// A later missing registration must not publish the first valid entry.
	missingReference := entry()
	missingReference["resource_name"] = "unregistered"
	status, _, body = create(entry(), missingReference)
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
	assert.Empty(t, list())
	// Integral JSON floats are accepted, but the response remains an integer.
	status, headers, body := request(t, instance, http.MethodPost, limitCollection,
		fmt.Sprintf(`{"limits":[{"service_id":%q,"resource_name":"wire-resource","project_id":%q,"resource_limit":1.0}]}`,
			service.ID, project["id"]), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var created struct {
		Limits []map[string]json.RawMessage `json:"limits"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.Len(t, created.Limits, 1)
	record := created.Limits[0]
	assert.Len(t, record, 9)
	assert.Equal(t, "1", string(record["resource_limit"]))
	for _, key := range []string{"region_id", "domain_id", "description"} {
		assert.JSONEq(t, "null", string(record[key]), key)
	}
	var id string
	require.NoError(t, json.Unmarshal(record["id"], &id))
	path := limitCollection + "/" + id
	for _, update := range []string{`{"limit":{"resource_limit":0,"description":null}}`, `{"limit":{"description":""}}`, `{"limit":{}}`} {
		status, _, body = request(t, instance, http.MethodPatch, path, update, auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Limit map[string]json.RawMessage `json:"limit"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		assert.Equal(t, record, response.Limit)
	}
	status, _, body = request(t, instance, http.MethodPatch, path, `{"limit":{"project_id":"default"}}`, auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	for _, path := range []string{limitCollection, path, limitCollection + "/model"} {
		status, headers, body := send(http.MethodHead, path, nil)
		assert.Equal(t, http.StatusOK, status, path)
		requireJSON(t, headers)
		assert.Empty(t, body)
	}
	status, _, body = send(http.MethodDelete, identityPath+"/projects/"+project["id"].(string), nil)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, list(), "project deletion removes its limits")
	status, _, body = send(http.MethodGet, path, nil)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}

// The stored domain_id is not a resource FK in the pinned backend; project_id
// cleanup does not remove domain-owned rows when the domain is deleted.
func TestLimitWireDomainRowsSurviveDomainDeletion(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	service, err := services.Create(t.Context(), admin, services.CreateOpts{Type: "domain-limit-wire"}).Extract()
	require.NoError(t, err)
	_, err = registeredlimits.BatchCreate(t.Context(), admin, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: "domain-resource", DefaultLimit: 10},
	}).Extract()
	require.NoError(t, err)
	domain := createWireDomain(t, instance, admin.Token(), `{"domain":{"name":"limit-domain"}}`)
	status, body := keystoneRequest(t, instance, admin.Token(), http.MethodPost, "/limits",
		fmt.Sprintf(`{"limits":[{"service_id":%q,"resource_name":"domain-resource","domain_id":%q,"resource_limit":-1}]}`, service.ID, domain["id"]))
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Limits []struct {
			ID string `json:"id"`
		} `json:"limits"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.Len(t, created.Limits, 1)
	status, body = keystoneRequest(t, instance, admin.Token(), http.MethodPatch, "/domains/"+domain["id"].(string), `{"domain":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin.Token(), http.MethodDelete, "/domains/"+domain["id"].(string), "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin.Token(), http.MethodGet, "/limits/"+created.Limits[0].ID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var orphan struct {
		Limit struct {
			DomainID string `json:"domain_id"`
		} `json:"limit"`
	}
	require.NoError(t, json.Unmarshal(body, &orphan))
	assert.Equal(t, domain["id"], orphan.Limit.DomainID)
	member := memberProjectToken(t, instance)
	status, body = keystoneRequest(t, instance, member, http.MethodGet, "/limits/"+created.Limits[0].ID, "")
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
	status, body = keystoneRequest(t, instance, member, http.MethodGet, "/limits/unknown", "")
	assert.Equal(t, http.StatusForbidden, status, "%s", body)
}

func TestLimitWireNullableOwnerBackendPaths(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	service, err := services.Create(t.Context(), admin, services.CreateOpts{Type: "nullable-owner-wire"}).Extract()
	require.NoError(t, err)
	_, err = registeredlimits.BatchCreate(t.Context(), admin, registeredlimits.BatchCreateOpts{
		{ServiceID: service.ID, ResourceName: "nullable-owner", DefaultLimit: 10},
	}).Extract()
	require.NoError(t, err)
	create := func(owner string) (int, []byte) {
		t.Helper()
		return keystoneRequest(t, instance, admin.Token(), http.MethodPost, "/limits",
			fmt.Sprintf(`{"limits":[{"service_id":%q,"resource_name":"nullable-owner",%q:null,"resource_limit":0}]}`, service.ID, owner))
	}
	// Both inputs satisfy oneOf by key presence. Native uniqueness checking
	// indexes domain_id when project_id is false, distinguishing these requests.
	status, body := create("project_id")
	assert.Equal(t, http.StatusInternalServerError, status, "%s", body)
	status, body = keystoneRequest(t, instance, admin.Token(), http.MethodGet, "/limits?service_id="+service.ID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var empty struct {
		Limits []json.RawMessage `json:"limits"`
	}
	require.NoError(t, json.Unmarshal(body, &empty))
	assert.Empty(t, empty.Limits)
	status, body = create("domain_id")
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Limits []map[string]json.RawMessage `json:"limits"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.Len(t, created.Limits, 1)
	assert.JSONEq(t, "null", string(created.Limits[0]["project_id"]))
	assert.JSONEq(t, "null", string(created.Limits[0]["domain_id"]))
	assert.Equal(t, "0", string(created.Limits[0]["resource_limit"]))
}
