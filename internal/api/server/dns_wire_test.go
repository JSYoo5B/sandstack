package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

const dnsPath = "/dns/v2"

func startDNSServer(t *testing.T) *httptest.Server {
	t.Helper()
	config := testConfig("")
	config.DNS = true
	handler, err := server.New(config)
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	return instance
}

type dnsWire struct {
	t        *testing.T
	instance *httptest.Server
	token    string
}

func newDNSWire(t *testing.T) dnsWire {
	t.Helper()
	instance := startDNSServer(t)
	return dnsWire{t: t, instance: instance, token: authenticate(t, instance).Token()}
}

func (w dnsWire) send(method, path, body string, want int, headers ...string) (map[string]any, http.Header) {
	w.t.Helper()
	sent := map[string]string{"X-Auth-Token": w.token}
	for i := 0; i < len(headers); i += 2 {
		sent[headers[i]] = headers[i+1]
	}
	status, received, data := request(w.t, w.instance, method, dnsPath+path, body, sent)
	require.Equal(w.t, want, status, "%s %s: %s", method, path, data)
	if len(data) == 0 {
		return nil, received
	}
	var decoded map[string]any
	require.NoError(w.t, json.Unmarshal(data, &decoded), "%s", data)
	return decoded, received
}

func (w dnsWire) control(method, path string) int {
	w.t.Helper()
	status, _, _ := request(w.t, w.instance, method, "/_sandstack/dns"+path, "", adminHeaders)
	return status
}

func (w dnsWire) createZone(name string) string {
	w.t.Helper()
	zone, _ := w.send(http.MethodPost, "/zones",
		`{"name":"`+name+`","email":"admin@example.com"}`, http.StatusAccepted)
	return zone["id"].(string)
}

func TestDNSIsAbsentUnlessEnabled(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)

	catalogStatus, _, catalog := request(t, instance, http.MethodGet, identityPath+"/auth/catalog", "",
		map[string]string{"X-Auth-Token": provider.Token()})
	versionStatus, _, _ := request(t, instance, http.MethodGet, "/dns", "", nil)
	zoneStatus, _, _ := request(t, instance, http.MethodGet, dnsPath+"/zones", "", nil)
	controlStatus, _, _ := request(t, instance, http.MethodPut, "/_sandstack/dns/hold-changes", "", adminHeaders)

	require.Equal(t, http.StatusOK, catalogStatus)
	assert.NotContains(t, string(catalog), "designate")
	assert.Equal(t, http.StatusNotFound, versionStatus)
	assert.Equal(t, http.StatusNotFound, zoneStatus)
	assert.Equal(t, http.StatusNotFound, controlStatus)
}

func TestDNSAuthenticatesBelowTheVersionRootWire(t *testing.T) {
	w := newDNSWire(t)

	versionStatus, _, versions := request(t, w.instance, http.MethodGet, "/dns/", "", nil)
	healthStatus, _, health := request(t, w.instance, http.MethodGet, "/dns/healthcheck", "", nil)
	status, headers, _ := request(t, w.instance, http.MethodGet, dnsPath+"/zones", "", nil)
	preflight, _, _ := request(t, w.instance, http.MethodOptions, dnsPath+"/zones", "", nil)

	assert.Equal(t, http.StatusOK, versionStatus)
	assert.Contains(t, string(versions), `"href":"`+w.instance.URL+dnsPath+`","rel":"self"`)
	assert.Equal(t, http.StatusOK, healthStatus)
	assert.Equal(t, "OK", string(health))
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.Equal(t, `Keystone uri="`+w.instance.URL+`/identity"`, headers.Get("WWW-Authenticate"))
	assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
	assert.Equal(t, http.StatusOK, preflight)
}

func TestDNSZoneLifecycleWire(t *testing.T) {
	w := newDNSWire(t)

	created, headers := w.send(http.MethodPost, "/zones/",
		`{"name":"example.com.","email":"admin@example.com","attributes":{"tier":"gold"}}`, http.StatusAccepted)
	path := "/zones/" + created["id"].(string)
	active, _ := w.send(http.MethodGet, path, "", http.StatusOK)
	described, _ := w.send(http.MethodPatch, path, `{"description":"tests"}`, http.StatusOK)
	updated, _ := w.send(http.MethodPatch, path, `{"ttl":60}`, http.StatusAccepted)
	servers, _ := w.send(http.MethodGet, path+"/nameservers", "", http.StatusOK)
	deleted, _ := w.send(http.MethodDelete, path, "", http.StatusAccepted)
	missing, missingHeaders := w.send(http.MethodGet, path, "", http.StatusNotFound)

	assert.Equal(t, w.instance.URL+dnsPath+path, headers.Get("Location"))
	assert.Equal(t, "PENDING", created["status"])
	assert.Equal(t, "CREATE", created["action"])
	assert.EqualValues(t, 1, created["version"])
	assert.EqualValues(t, 3600, created["ttl"])
	assert.Equal(t, map[string]any{"tier": "gold"}, created["attributes"])
	assert.Equal(t, []any{}, created["masters"])
	assert.Nil(t, created["updated_at"])
	assert.Equal(t, "ACTIVE", active["status"])
	assert.Equal(t, "NONE", active["action"])
	assert.Equal(t, "ACTIVE", described["status"])
	assert.Equal(t, "PENDING", updated["status"])
	assert.Equal(t, []any{map[string]any{"hostname": "ns1.example.org.", "priority": 1.0}}, servers["nameservers"])
	assert.Equal(t, "DELETE", deleted["action"])
	assert.Equal(t, map[string]any{
		"code": 404.0, "type": "zone_not_found", "message": "Could not find Zone",
		"request_id": missingHeaders.Get("X-Openstack-Request-Id"),
	}, missing)
}

func TestDNSRefusesInvalidZonesWire(t *testing.T) {
	w := newDNSWire(t)
	for name, test := range map[string]struct {
		body    string
		status  int
		kind    string
		message any
	}{
		"empty body":   {"", http.StatusUnsupportedMediaType, "unsupported_content_type", "Content-type must be application/json"},
		"null body":    {"null", http.StatusBadRequest, "empty_request_body", "Request Body is empty"},
		"unknown keys": {`{"name":"example.com.","x":1,"y":2}`, http.StatusBadRequest, "invalid_object", "Provided object does not match schema. Keys ['x', 'y'] are not valid for zone"},
		"read-only":    {`{"status":"ACTIVE"}`, http.StatusBadRequest, "invalid_object", "Provided object does not match schema. Keys ['status'] are not valid for zone"},
		"name":         {`{"name":"example.com"}`, http.StatusBadRequest, "invalid_object", "Provided object is not valid. Got a ValueError error with message Domain example.com does not end with a dot"},
		"ttl":          {`{"ttl":-1}`, http.StatusBadRequest, "invalid_object", "Provided object is not valid. Got a ValueError error with message Value must be >= 0 for field ttl"},
		"list":         {`[]`, http.StatusBadRequest, "invalid_object", "Provided object is not valid. Got an AttributeError with message 'list' object has no attribute 'items'"},
	} {
		t.Run(name, func(t *testing.T) {
			refusal, _ := dnsWire{t: t, instance: w.instance, token: w.token}.send(
				http.MethodPost, "/zones", test.body, test.status)

			assert.Equal(t, test.kind, refusal["type"])
			assert.Equal(t, test.message, refusal["message"])
		})
	}

	missing, _ := w.send(http.MethodPost, "/zones", `{"name":"example.com."}`, http.StatusBadRequest)

	assert.NotContains(t, missing, "message")
	assert.Equal(t, []any{map[string]any{
		"path": []any{"type", "email"}, "message": "'email' is a required property",
		"validator": "required", "validator_value": "email",
	}}, missing["errors"])
}

func TestDNSSecondaryZoneWire(t *testing.T) {
	w := newDNSWire(t)

	zone, _ := w.send(http.MethodPost, "/zones",
		`{"name":"example.com.","type":"SECONDARY","masters":["192.0.2.1","192.0.2.2:5354"]}`, http.StatusAccepted)
	refusal, _ := w.send(http.MethodPost, "/zones",
		`{"name":"example.net.","type":"SECONDARY","ttl":60}`, http.StatusBadRequest)
	sets, _ := w.send(http.MethodGet, "/zones/"+zone["id"].(string)+"/recordsets", "", http.StatusOK)

	assert.Equal(t, []any{"192.0.2.1", "192.0.2.2:5354"}, zone["masters"])
	assert.Equal(t, "hostmaster@example.com", zone["email"])
	assert.EqualValues(t, 1, zone["serial"])
	assert.Len(t, refusal["errors"], 2)
	require.Len(t, sets["recordsets"], 1)
	assert.Equal(t, "SOA", sets["recordsets"].([]any)[0].(map[string]any)["type"])
}

func TestDNSRecordSetLifecycleWire(t *testing.T) {
	w := newDNSWire(t)
	sets := "/zones/" + w.createZone("example.com.") + "/recordsets"

	created, headers := w.send(http.MethodPost, sets,
		`{"name":"www.example.com.","type":"A","records":["192.0.2.1"]}`, http.StatusAccepted)
	path := sets + "/" + created["id"].(string)
	active, _ := w.send(http.MethodGet, path, "", http.StatusOK)
	updated, _ := w.send(http.MethodPut, path, `{"ttl":300,"records":["192.0.2.1","192.0.2.2"]}`, http.StatusAccepted)
	filtered, _ := w.send(http.MethodGet, "/recordsets?data=192.0.2.2", "", http.StatusOK)
	bare, _ := w.send(http.MethodPost, sets, `{"name":"bare.example.com.","type":"A"}`, http.StatusCreated)
	refusal, _ := w.send(http.MethodPost, sets,
		`{"name":"bad.example.com.","type":"A","records":["192.0.2.1","bad"]}`, http.StatusBadRequest)
	deleted, _ := w.send(http.MethodDelete, path, "", http.StatusAccepted)
	w.send(http.MethodGet, path, "", http.StatusNotFound)

	assert.Equal(t, w.instance.URL+dnsPath+path, headers.Get("Location"))
	assert.Equal(t, "PENDING", created["status"])
	assert.Equal(t, "CREATE", created["action"])
	assert.Equal(t, "example.com.", created["zone_name"])
	assert.Nil(t, created["ttl"])
	assert.Equal(t, "ACTIVE", active["status"])
	assert.Equal(t, "UPDATE", updated["action"])
	assert.Equal(t, []any{"192.0.2.1", "192.0.2.2"}, updated["records"])
	assert.Equal(t, map[string]any{"total_count": 1.0}, filtered["metadata"])
	assert.Equal(t, "ACTIVE", bare["status"])
	assert.Equal(t, []any{map[string]any{
		"path": []any{"records", 1.0}, "message": "'bad' is not a 'A' Record",
		"validator": "format", "validator_value": []any{"A"},
	}}, refusal["errors"])
	assert.Equal(t, "DELETE", deleted["action"])
}

func TestDNSManagedRecordSetsAreReadOnlyWire(t *testing.T) {
	w := newDNSWire(t)
	sets := "/zones/" + w.createZone("example.com.") + "/recordsets"
	listed, _ := w.send(http.MethodGet, sets+"?type=NS", "", http.StatusOK)
	path := sets + "/" + listed["recordsets"].([]any)[0].(map[string]any)["id"].(string)

	updateRefusal, _ := w.send(http.MethodPut, path, `{"records":["ns.example.net."]}`, http.StatusBadRequest)
	deleteRefusal, _ := w.send(http.MethodDelete, path, "", http.StatusBadRequest)
	createRefusal, _ := w.send(http.MethodPost, sets,
		`{"name":"example.com.","type":"SOA","records":["a. b. 1 2 3 4 5"]}`, http.StatusBadRequest)

	assert.Equal(t, "Managed records may not be updated", updateRefusal["message"])
	assert.Equal(t, "Managed records may not be deleted", deleteRefusal["message"])
	assert.Equal(t, "Creating a SOA recordset is not allowed", createRefusal["message"])
}

func TestDNSRecordSetByIDRedirectsToItsZoneWire(t *testing.T) {
	w := newDNSWire(t)
	sets := "/zones/" + w.createZone("example.com.") + "/recordsets"
	created, _ := w.send(http.MethodPost, sets,
		`{"name":"www.example.com.","type":"A","records":["192.0.2.1"]}`, http.StatusAccepted)
	id := created["id"].(string)

	found, _ := w.send(http.MethodGet, "/recordsets/"+id, "", http.StatusOK)

	assert.Equal(t, id, found["id"])
}

func TestDNSPecanAnswersWire(t *testing.T) {
	w := newDNSWire(t)
	zoneID := w.createZone("example.com.")
	created, _ := w.send(http.MethodPost, "/zones/"+zoneID+"/recordsets",
		`{"name":"www.example.com.","type":"A","records":["192.0.2.1"]}`, http.StatusAccepted)
	id := created["id"].(string)
	location := w.instance.URL + dnsPath + "/zones/" + zoneID + "/recordsets/" + id
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	for name, test := range map[string]struct {
		method, path, accept string
		body                 io.Reader
		status               int
		want                 string
	}{
		"redirect": {
			method: http.MethodGet, path: "/recordsets/" + id, status: http.StatusMovedPermanently,
			want: "301 Moved Permanently\n\nThe resource has been moved to " + location,
		},
		"redirect for a JSON client": {
			method: http.MethodGet, path: "/recordsets/" + id, accept: "application/json",
			status: http.StatusMovedPermanently,
			want:   `{"code":301,"title":"Moved Permanently","description":null}`,
		},
		"other media type": {
			method: http.MethodGet, path: "/zones", accept: "text/dns", status: http.StatusNotAcceptable,
			want: "acceptable to your browser (content of type text/dns.",
		},
		"undeclared large body": {
			method: http.MethodPost, path: "/zones", status: http.StatusRequestEntityTooLarge,
			body: io.MultiReader(strings.NewReader(strings.Repeat(" ", 114689))),
			want: "Request is too large. Larger than 114688.",
		},
		"task list without a name": {
			method: http.MethodGet, path: "/zones/tasks", status: http.StatusNotFound, want: `"not_found"`,
		},
		"below the limits": {
			method: http.MethodGet, path: "/limits/zones", status: http.StatusMethodNotAllowed,
			want: `"method_not_allowed"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			sent, err := http.NewRequestWithContext(t.Context(), test.method, w.instance.URL+dnsPath+test.path, test.body)
			require.NoError(t, err)
			sent.Header.Set("X-Auth-Token", w.token)
			sent.Header.Set("Content-Type", "application/json")
			if test.accept != "" {
				sent.Header.Set("Accept", test.accept)
			}

			response, err := client.Do(sent)
			require.NoError(t, err)
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			require.NoError(t, err)

			assert.Equal(t, test.status, response.StatusCode)
			assert.Contains(t, string(body), test.want)
		})
	}
}

func TestDNSHeldChangesWire(t *testing.T) {
	w := newDNSWire(t)
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, "/hold-changes"))
	id := w.createZone("example.com.")

	pending, _ := w.send(http.MethodGet, "/zones/"+id, "", http.StatusOK)
	failStatus := w.control(http.MethodPut, "/zones/"+id+"/fail-change")
	failed, _ := w.send(http.MethodGet, "/zones/"+id, "", http.StatusOK)
	sets, _ := w.send(http.MethodGet, "/zones/"+id+"/recordsets?status=ERROR", "", http.StatusOK)
	completeStatus := w.control(http.MethodPut, "/zones/"+id+"/complete-change")
	active, _ := w.send(http.MethodGet, "/zones/"+id, "", http.StatusOK)

	assert.Equal(t, "PENDING", pending["status"])
	assert.Equal(t, http.StatusNoContent, failStatus)
	assert.Equal(t, "ERROR", failed["status"])
	assert.Equal(t, "CREATE", failed["action"])
	assert.Len(t, sets["recordsets"], 2)
	assert.Equal(t, http.StatusNoContent, completeStatus)
	assert.Equal(t, "ACTIVE", active["status"])
	assert.Equal(t, http.StatusConflict, w.control(http.MethodPut, "/zones/"+id+"/complete-change"))
	assert.Equal(t, http.StatusNotFound, w.control(http.MethodPut, "/zones/missing/complete-change"))
}

func TestDNSListsPageAndRefuseUnknownParametersWire(t *testing.T) {
	w := newDNSWire(t)
	for _, name := range []string{"a.example.", "b.example.", "c.example."} {
		w.createZone(name)
	}

	first, _ := w.send(http.MethodGet, "/zones?limit=2&sort_key=name", "", http.StatusOK)
	next := first["links"].(map[string]any)["next"].(string)
	second, _ := w.send(http.MethodGet, strings.TrimPrefix(next, w.instance.URL+dnsPath), "", http.StatusOK)

	assert.Equal(t, w.instance.URL+dnsPath+"/zones?limit=2&sort_key=name",
		first["links"].(map[string]any)["self"])
	assert.Equal(t, map[string]any{"total_count": 3.0}, first["metadata"])
	require.Len(t, second["zones"], 1)
	assert.Equal(t, "c.example.", second["zones"].([]any)[0].(map[string]any)["name"])
	assert.NotContains(t, second["links"], "next")
	for query, message := range map[string]string{
		"?limit=0":          "limit should be an integer between 1 and 1000",
		"?sort_dir=up":      "Unknown sort direction, must be 'desc' or 'asc'",
		"?bogus=1":          "Invalid filters bogus",
		"?name=a&name=b":    "Duplicate filters name",
		"?sort_key=masters": "sort key must be one of ['created_at', 'id', 'updated_at', 'name', 'tenant_id', 'serial', 'ttl', 'status']",
	} {
		refusal, _ := w.send(http.MethodGet, "/zones"+query, "", http.StatusBadRequest)
		assert.Equal(t, message, refusal["message"])
	}
}

func TestDNSProjectOptionsNeedAnAdministratorWire(t *testing.T) {
	w := newDNSWire(t)
	id := w.createZone("example.com.")
	project, _ := w.send(http.MethodGet, "/zones/"+id, "", http.StatusOK)
	admin := dnsWire{t: t, instance: w.instance, token: issueAdminToken(t, w.instance, "").ID}

	status, _, body := request(t, w.instance, http.MethodGet, dnsPath+"/zones", "",
		map[string]string{"X-Auth-Token": w.token, "X-Auth-All-Projects": "true"})
	hidden, _ := admin.send(http.MethodGet, "/zones/"+id, "", http.StatusNotFound)
	seen, _ := admin.send(http.MethodGet, "/zones/"+id, "", http.StatusOK, "X-Auth-All-Projects", "true")
	owned, _ := admin.send(http.MethodPost, "/zones", `{"name":"example.net.","email":"admin@example.com"}`,
		http.StatusAccepted, "X-Auth-Sudo-Project-ID", project["project_id"].(string))

	assert.Equal(t, http.StatusForbidden, status)
	assert.Empty(t, body)
	assert.Equal(t, "zone_not_found", hidden["type"])
	assert.Equal(t, id, seen["id"])
	assert.Equal(t, project["project_id"], owned["project_id"])
}

func TestDNSQuotasWire(t *testing.T) {
	w := newDNSWire(t)
	zone, _ := w.send(http.MethodGet, "/zones/"+w.createZone("example.com."), "", http.StatusOK)
	quotas := "/quotas/" + zone["project_id"].(string)
	admin := dnsWire{t: t, instance: w.instance, token: issueAdminToken(t, w.instance, "").ID}

	defaults, _ := w.send(http.MethodGet, "/quotas", "", http.StatusOK)
	w.send(http.MethodPatch, quotas, `{"zones":1}`, http.StatusForbidden)
	admin.send(http.MethodPatch, quotas, `{"zones":1}`, http.StatusForbidden)
	changed, _ := admin.send(http.MethodPatch, quotas, `{"zones":1}`, http.StatusOK, "X-Auth-All-Projects", "true")
	refusal, _ := w.send(http.MethodPost, "/zones",
		`{"name":"example.net.","email":"admin@example.com"}`, http.StatusRequestEntityTooLarge)
	limits, _ := w.send(http.MethodGet, "/limits", "", http.StatusOK)
	admin.send(http.MethodDelete, quotas, "", http.StatusNoContent)
	restored, _ := w.send(http.MethodGet, quotas, "", http.StatusOK)

	assert.Equal(t, map[string]any{
		"zones": 10.0, "zone_recordsets": 500.0, "zone_records": 500.0,
		"recordset_records": 20.0, "api_export_size": 1000.0,
	}, defaults)
	assert.EqualValues(t, 1, changed["zones"])
	assert.Equal(t, "over_quota", refusal["type"])
	assert.Equal(t, "Quota exceeded for zones.", refusal["message"])
	assert.EqualValues(t, 1, limits["max_zones"])
	assert.Equal(t, defaults, restored)
}

func TestDNSTransferHidesTheKeyFromTheTargetWire(t *testing.T) {
	w := newDNSWire(t)
	created := createControlFixture(t, w.instance, secondFixtureBody)
	target := dnsWire{t: t, instance: w.instance, token: authenticateSecond(t, w.instance).Token()}
	id := w.createZone("example.com.")

	offer, _ := w.send(http.MethodPost, "/zones/"+id+"/tasks/transfer_requests",
		`{"target_project_id":"`+created.ProjectID+`"}`, http.StatusCreated)
	requestPath := "/zones/tasks/transfer_requests/" + offer["id"].(string)
	repeated, _ := w.send(http.MethodPost, "/zones/"+id+"/tasks/transfer_requests", "", http.StatusConflict,
		"Content-Type", "application/json")
	seen, _ := target.send(http.MethodGet, requestPath, "", http.StatusOK)
	accept, _ := target.send(http.MethodPost, "/zones/tasks/transfer_accepts",
		`{"key":"`+offer["key"].(string)+`","zone_transfer_request_id":"`+offer["id"].(string)+`"}`,
		http.StatusCreated)
	moved, _ := target.send(http.MethodGet, "/zones/"+id, "", http.StatusOK)
	w.send(http.MethodGet, "/zones/"+id, "", http.StatusNotFound)

	assert.Equal(t, "ACTIVE", offer["status"])
	assert.Equal(t, "duplicate_zone_transfer_request", repeated["type"])
	assert.Equal(t, "example.com.", seen["zone_name"])
	assert.NotContains(t, seen, "key")
	assert.NotContains(t, seen, "project_id")
	assert.Equal(t, "COMPLETE", accept["status"])
	assert.Equal(t, w.instance.URL+dnsPath+"/zones/"+id, accept["links"].(map[string]any)["zone"])
	assert.Equal(t, created.ProjectID, moved["project_id"])
}

func TestDNSUnroutedRequestsAndResetWire(t *testing.T) {
	w := newDNSWire(t)
	id := w.createZone("example.com.")

	unknown, _ := w.send(http.MethodGet, "/service_statuses", "", http.StatusNotFound)
	method, _ := w.send(http.MethodPut, "/zones", `{}`, http.StatusMethodNotAllowed)
	malformed, _ := w.send(http.MethodGet, "/zones/nope", "", http.StatusBadRequest)
	status, _, _ := request(t, w.instance, http.MethodPost, resetControlPath, "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status)
	w.token = authenticate(t, w.instance).Token()
	gone, _ := w.send(http.MethodGet, "/zones/"+id, "", http.StatusNotFound)

	assert.Equal(t, "not_found", unknown["type"])
	assert.Equal(t, "method_not_allowed", method["type"])
	assert.Equal(t, "Invalid UUID zone_id: nope", malformed["message"])
	assert.Equal(t, "zone_not_found", gone["type"])
}
