package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const registeredLimitCollection = identityPath + "/registered_limits"

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/schema.py#L21-L47
func TestRegisteredLimitWireSchemaNullsAndAtomicity(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	service, err := services.Create(t.Context(), admin, services.CreateOpts{Type: "limit-wire"}).Extract()
	require.NoError(t, err)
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
	create := func(items ...map[string]any) (int, http.Header, []byte) {
		return send(http.MethodPost, registeredLimitCollection, map[string]any{"registered_limits": items})
	}
	entry := func(name string, limit any) map[string]any {
		return map[string]any{"service_id": service.ID, "resource_name": name, "default_limit": limit}
	}
	list := func() []map[string]json.RawMessage {
		t.Helper()
		status, headers, body := send(http.MethodGet, registeredLimitCollection+"?service_id="+service.ID, nil)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Items []map[string]json.RawMessage `json:"registered_limits"`
			Links map[string]json.RawMessage   `json:"links"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		require.NotNil(t, response.Items)
		assert.JSONEq(t, "null", string(response.Links["next"]))
		assert.JSONEq(t, "null", string(response.Links["previous"]))
		return response.Items
	}
	for i, value := range []any{-1, 0, 2147483647, float64(1)} {
		status, headers, body := create(entry(fmt.Sprintf("boundary-%d", i), value))
		require.Equal(t, http.StatusCreated, status, "%s", body)
		requireJSON(t, headers)
		var response map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &response))
		assert.NotContains(t, response, "links")
		var items []map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(response["registered_limits"], &items))
		require.Len(t, items, 1)
		assert.Len(t, items[0], 7)
		assert.JSONEq(t, "null", string(items[0]["region_id"]))
		assert.JSONEq(t, "null", string(items[0]["description"]))
		var id string
		require.NoError(t, json.Unmarshal(items[0]["id"], &id))
		require.Regexp(t, keystoneID, id)
		assert.JSONEq(t, fmt.Sprintf(`{"self":%q}`, admin.ServiceURL("registered_limits", id)), string(items[0]["links"]))
	}
	baseline := list()
	require.Len(t, baseline, 4)
	for _, value := range []any{-2, int64(2147483648), true, 1.5, "1", nil} {
		status, headers, body := create(entry("invalid-value", value))
		require.Equal(t, http.StatusBadRequest, status, "%v: %s", value, body)
		requireJSON(t, headers)
	}
	for _, name := range []string{"", " \t\n", "\u00a0\u2003\x1c", strings.Repeat("a", 256)} {
		status, _, body := create(entry(name, 1))
		assert.Equal(t, http.StatusBadRequest, status, "%q: %s", name, body)
	}
	for _, change := range []map[string]any{
		{"id": "chosen"}, {"unexpected": true}, {"service_id": "bad"}, {"region_id": ""}, {"description": strings.Repeat("界", 256)},
	} {
		item := entry("invalid-shape", 1)
		for key, value := range change {
			item[key] = value
		}
		status, _, body := create(item)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	}
	status, _, body := create()
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Equal(t, baseline, list(), "invalid requests publish no records")
	// A late invalid reference rolls back the entire batch, even when an earlier item is valid.
	missingService := entry("bad-reference", 1)
	missingService["service_id"] = "00000000000000000000000000000000"
	status, _, body = create(entry("would-be-created", 2), missingService)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "Expecting to find service_id in registered_limit.")
	assert.Equal(t, baseline, list())
	status, _, body = create(entry("new-before-conflict", 2), entry("boundary-0", 2))
	assert.Equal(t, http.StatusConflict, status, "%s", body)
	assert.JSONEq(t, `{"error":{"code":409,"title":"Conflict","message":"Conflict occurred attempting to store registered_limit - Duplicate entry."}}`, string(body))
	assert.Equal(t, baseline, list())
	// Preserve the source's Unicode character count and untrimmed resource value.
	valid := entry("  preserved name  ", 3)
	valid["description"] = strings.Repeat("界", 255)
	status, _, body = create(valid)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var accepted struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"resource_name"`
		} `json:"registered_limits"`
	}
	require.NoError(t, json.Unmarshal(body, &accepted))
	require.Len(t, accepted.Items, 1)
	assert.Equal(t, "  preserved name  ", accepted.Items[0].Name)
	path := registeredLimitCollection + "/" + accepted.Items[0].ID
	status, _, body = request(t, instance, http.MethodPost, registeredLimitCollection,
		fmt.Sprintf(`{"registered_limits":[{"service_id":%q,"resource_name":"integral-float","default_limit":1.0}]}`, service.ID), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var numberForm struct {
		Items []struct {
			DefaultLimit json.RawMessage `json:"default_limit"`
		} `json:"registered_limits"`
	}
	require.NoError(t, json.Unmarshal(body, &numberForm))
	require.Len(t, numberForm.Items, 1)
	assert.Equal(t, "1", string(numberForm.Items[0].DefaultLimit))
	status, _, body = request(t, instance, http.MethodDelete, identityPath+"/services/"+service.ID, "", auth)
	assert.Equal(t, http.StatusInternalServerError, status)
	preserved, err := services.Get(t.Context(), admin, service.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, service, preserved)
	status, headers, body := send(http.MethodHead, path, nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, body)
	requireJSON(t, headers)
	query := url.Values{"service_id": {"not-a-uuid"}}
	status, _, body = send(http.MethodGet, registeredLimitCollection+"?"+query.Encode(), nil)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
}

func TestRegisteredLimitWireLookupAndPolicyPrecedence(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	member := authenticate(t, instance)
	unknown := "00000000000000000000000000000000"
	path := registeredLimitCollection + "/" + unknown
	send := func(token, method string, body string) (int, []byte) {
		t.Helper()
		status, _, data := request(t, instance, method, path, body, map[string]string{"X-Auth-Token": token})
		return status, data
	}
	status, body := send(admin.Token(), http.MethodGet, "")
	assert.Equal(t, http.StatusNotFound, status)
	assert.JSONEq(t, fmt.Sprintf(`{"error":{"code":404,"title":"Not Found","message":%q}}`, "Could not find registered limit for "+unknown+"."), string(body))
	status, body = send(admin.Token(), http.MethodPatch, fmt.Sprintf(`{"registered_limit":{"service_id":%q}}`, unknown))
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "Expecting to find service_id in registered_limit.")
	status, body = send(admin.Token(), http.MethodPatch, `{"registered_limit":{"region_id":"missing-region"}}`)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "Expecting to find region_id in registered_limit.")
	status, body = send(admin.Token(), http.MethodPatch, `{"registered_limit":{}}`)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		requestBody := ""
		if method == http.MethodPatch {
			requestBody = `{"registered_limit":{}}`
		}
		status, body = send(member.Token(), method, requestBody)
		assert.Equal(t, http.StatusForbidden, status, "%s", body)
	}
	// Request schemas run before write policy for authenticated requests.
	status, body = send(member.Token(), http.MethodPatch, `{"registered_limit":{"id":"forbidden-field"}}`)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, body = send("invalid-token", http.MethodGet, "")
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/sql/core.py#L474-L491
func TestRegisteredLimitWireTruncationRetainsNativeIgnoredMarker(t *testing.T) {
	instance := startServer(t, "")
	client := domainAdminClient(t, instance, false)
	service, err := services.Create(t.Context(), client, services.CreateOpts{Type: "truncated-limits"}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": client.Token()}
	for _, name := range []string{"first", "second", "third"} {
		data := fmt.Sprintf(`{"registered_limits":[{"service_id":%q,"resource_name":%q,"default_limit":1}]}`, service.ID, name)
		status, _, body := request(t, instance, http.MethodPost, registeredLimitCollection, data, auth)
		require.Equal(t, http.StatusCreated, status, "%s", body)
	}
	type response struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"registered_limits"`
		Links struct {
			Self     string  `json:"self"`
			Next     *string `json:"next"`
			Previous *string `json:"previous"`
		} `json:"links"`
		Truncated *bool `json:"truncated"`
	}
	read := func(path string) response {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page response
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Items)
		return page
	}
	query := url.Values{"service_id": {service.ID, service.ID}, "limit": {"1", "2"}, "ignored": {"first", "last"}}
	path := registeredLimitCollection + "?" + query.Encode()
	first := read(path)
	require.Len(t, first.Items, 1)
	require.NotNil(t, first.Truncated)
	assert.True(t, *first.Truncated)
	assert.Equal(t, instance.URL+path, first.Links.Self)
	assert.Nil(t, first.Links.Previous)
	require.NotNil(t, first.Links.Next)
	next, err := url.Parse(*first.Links.Next)
	require.NoError(t, err)
	assert.Equal(t, []string{service.ID}, next.Query()["service_id"])
	assert.Equal(t, []string{"first"}, next.Query()["ignored"])
	assert.Equal(t, []string{"1"}, next.Query()["limit"])
	assert.Equal(t, first.Items[0].ID, next.Query().Get("marker"))
	second := read(next.RequestURI())
	assert.Equal(t, first.Items, second.Items, "the pinned SQL driver ignores the marker")
	query.Set("marker", "missing")
	query.Set("limit", "3")
	exact := read(registeredLimitCollection + "?" + query.Encode())
	assert.Len(t, exact.Items, 3)
	assert.Nil(t, exact.Truncated)
	assert.Nil(t, exact.Links.Next)
	query.Set("limit", "0")
	zero := read(registeredLimitCollection + "?" + query.Encode())
	assert.Empty(t, zero.Items)
	require.NotNil(t, zero.Truncated)
	assert.True(t, *zero.Truncated)
	assert.Nil(t, zero.Links.Next)
	query.Set("limit", "bad")
	status, _, body := request(t, instance, http.MethodGet, registeredLimitCollection+"?"+query.Encode(), "", auth)
	assert.Equal(t, http.StatusInternalServerError, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, registeredLimitCollection+"?"+query.Encode(), "", nil)
	assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
}
