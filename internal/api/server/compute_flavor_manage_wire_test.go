package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var generatedFlavorID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func flavorCall(
	t *testing.T, instance *httptest.Server, token, version, method, path, body string,
) (int, http.Header, []byte) {
	t.Helper()
	headers := map[string]string{"X-Auth-Token": token}
	if version != "" {
		headers["OpenStack-API-Version"] = "compute " + version
	}
	return request(t, instance, method, computePath+path, body, headers)
}

func requireNovaMessage(t *testing.T, status int, kind, message string, gotStatus int, headers http.Header, body []byte) {
	t.Helper()
	require.Equal(t, status, gotStatus, "%s", body)
	assert.Equal(t, "application/json; charset=UTF-8", headers.Get("Content-Type"))
	expected, err := json.Marshal(map[string]map[string]any{kind: {"code": status, "message": message}})
	require.NoError(t, err)
	assert.JSONEq(t, string(expected), string(body))
}

func createWireFlavor(t *testing.T, instance *httptest.Server, admin, body string) {
	t.Helper()
	status, _, data := flavorCall(t, instance, admin, "", http.MethodPost, "/flavors", body)
	require.Equal(t, http.StatusOK, status, "%s", data)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_manage.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_access.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_extra_specs.py
func TestComputeMemberIsRefusedFlavorManagement(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	createWireFlavor(t, instance, admin, `{"flavor":{"name":"private","id":"private","ram":64,"vcpus":1,"disk":0,`+
		`"os-flavor-access:is_public":false}}`)
	_, _, before := flavorCall(t, instance, admin, "2.55", http.MethodGet, "/flavors/detail?is_public=none", "")

	refused := []struct {
		rule, method, path, body string
	}{
		{"os_compute_api:os-flavor-manage:create", http.MethodPost, "/flavors",
			`{"flavor":{"name":"new","ram":64,"vcpus":1,"disk":0}}`},
		{"os_compute_api:os-flavor-manage:update", http.MethodPut, "/flavors/1", `{"flavor":{"description":"d"}}`},
		{"os_compute_api:os-flavor-manage:delete", http.MethodDelete, "/flavors/1", ""},
		{"os_compute_api:os-flavor-access", http.MethodGet, "/flavors/private/os-flavor-access", ""},
		{"os_compute_api:os-flavor-access:add_tenant_access", http.MethodPost, "/flavors/private/action",
			`{"addTenantAccess":{"tenant":"x"}}`},
		{"os_compute_api:os-flavor-access:remove_tenant_access", http.MethodPost, "/flavors/private/action",
			`{"removeTenantAccess":{"tenant":"x"}}`},
		{"os_compute_api:os-flavor-extra-specs:create", http.MethodPost, "/flavors/1/os-extra_specs",
			`{"extra_specs":{"k":"v"}}`},
		{"os_compute_api:os-flavor-extra-specs:update", http.MethodPut, "/flavors/1/os-extra_specs/k", `{"k":"v"}`},
		{"os_compute_api:os-flavor-extra-specs:delete", http.MethodDelete, "/flavors/1/os-extra_specs/k", ""},
	}
	for _, call := range refused {
		t.Run(call.rule, func(t *testing.T) {
			status, headers, body := flavorCall(t, instance, member, "2.55", call.method, call.path, call.body)

			requireNovaPolicyRefusal(t, call.rule, status, headers, body)
		})
	}

	_, _, after := flavorCall(t, instance, admin, "2.55", http.MethodGet, "/flavors/detail?is_public=none", "")
	status, headers, body := flavorCall(t, instance, member, "", http.MethodPost, "/flavors", `{"flavor":{}}`)
	assert.JSONEq(t, string(before), string(after))
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute flavor. Value: {}. 'name' is a required property", status, headers, body)
	status, headers, body = flavorCall(t, instance, member, "", http.MethodGet, "/flavors/private", "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Flavor private could not be found.",
		status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L56-L139
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py#L29-L115
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/flavors.py#L58-L125
func TestComputeFlavorCreateUpdateAndDeleteWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	status, headers, body := flavorCall(t, instance, admin, "2.55", http.MethodPost, "/flavors",
		`{"flavor":{"name":"m1.custom","id":"custom","ram":"256","vcpus":2,"disk":3,`+
			`"OS-FLV-EXT-DATA:ephemeral":4,"swap":5,"rxtx_factor":"1.5","description":"first"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, "compute 2.55", headers.Get("OpenStack-API-Version"))
	assert.Equal(t, "2.55", headers.Get("X-OpenStack-Nova-API-Version"))
	assert.JSONEq(t, `{"flavor":{"id":"custom","name":"m1.custom","ram":256,"disk":3,"swap":5,`+
		`"OS-FLV-EXT-DATA:ephemeral":4,"OS-FLV-DISABLED:disabled":false,"vcpus":2,`+
		`"os-flavor-access:is_public":true,"rxtx_factor":1.5,"description":"first","links":[`+
		`{"rel":"self","href":"`+instance.URL+computePath+`/flavors/custom"},`+
		`{"rel":"bookmark","href":"`+instance.URL+`/compute/flavors/custom"}]}}`, string(body))

	status, _, body = flavorCall(t, instance, admin, "", http.MethodPost, "/flavors",
		`{"flavor":{"name":"generated","id":0,"ram":64,"vcpus":1,"disk":0}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var generated struct {
		Flavor map[string]any `json:"flavor"`
	}
	require.NoError(t, json.Unmarshal(body, &generated))
	assert.Regexp(t, generatedFlavorID, generated.Flavor["id"])
	assert.Equal(t, "", generated.Flavor["swap"])
	assert.NotContains(t, generated.Flavor, "description")

	failures := []struct {
		name, version, body string
		status              int
		kind, message       string
	}{
		{"duplicate ID", "", `{"flavor":{"name":"other","id":"custom","ram":64,"vcpus":1,"disk":0}}`,
			http.StatusConflict, "conflictingRequest", "Flavor with ID custom already exists."},
		{"duplicate name", "", `{"flavor":{"name":"m1.tiny","id":"other","ram":64,"vcpus":1,"disk":0}}`,
			http.StatusConflict, "conflictingRequest", "Flavor with name m1.tiny already exists."},
		{"description before 2.55", "2.54",
			`{"flavor":{"name":"d","ram":64,"vcpus":1,"disk":0,"description":"x"}}`,
			http.StatusBadRequest, "badRequest", "Invalid input for field/attribute flavor. Value: " +
				"{'name': 'd', 'ram': 64, 'vcpus': 1, 'disk': 0, 'description': 'x'}. " +
				"Additional properties are not allowed ('description' was unexpected)"},
		{"zero RAM", "", `{"flavor":{"name":"z","ram":0,"vcpus":1,"disk":0}}`,
			http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute ram. Value: 0. 0 is less than the minimum of 1"},
		{"RAM pattern", "", `{"flavor":{"name":"z","ram":"lots","vcpus":1,"disk":0}}`,
			http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute ram. Value: lots. 'lots' does not match '^[0-9]+$'"},
		{"fractional vCPUs", "", `{"flavor":{"name":"z","ram":64,"vcpus":1.5,"disk":0}}`,
			http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute vcpus. Value: 1.5. 1.5 is not of type 'integer', 'string'"},
		{"integral float", "", `{"flavor":{"name":"z","ram":64.0,"vcpus":1,"disk":0}}`,
			http.StatusBadRequest, "badRequest", "Invalid input received: ram must be an integer"},
		{"blank name", "", `{"flavor":{"name":" x","ram":64,"vcpus":1,"disk":0}}`,
			http.StatusBadRequest, "badRequest", "An invalid 'name' value was provided. The name must be: " +
				"printable characters. Can not start or end with whitespace."},
		{"public flag", "", `{"flavor":{"name":"z","ram":64,"vcpus":1,"disk":0,"os-flavor-access:is_public":1}}`,
			http.StatusBadRequest, "badRequest", "Invalid input for field/attribute os-flavor-access:is_public. " +
				"Value: 1. 1 is not of type 'boolean', 'string'"},
		{"zero rxtx string", "", `{"flavor":{"name":"z","ram":64,"vcpus":1,"disk":0,"rxtx_factor":"0"}}`,
			http.StatusBadRequest, "badRequest",
			"Invalid input received: 'rxtx_factor' argument must be a float between 0 and 3.40282e+38"},
		{"missing envelope", "", `{}`, http.StatusBadRequest, "badRequest", "'flavor' is a required property"},
		{"malformed", "", `{"flavor":`, http.StatusBadRequest, "badRequest", "Malformed request body"},
	}
	for _, failure := range failures {
		t.Run(failure.name, func(t *testing.T) {
			status, headers, body := flavorCall(t, instance, admin, failure.version, http.MethodPost, "/flavors",
				failure.body)

			requireNovaMessage(t, failure.status, failure.kind, failure.message, status, headers, body)
		})
	}

	status, headers, body = flavorCall(t, instance, admin, "2.54", http.MethodPut, "/flavors/custom",
		`{"flavor":{"description":"second"}}`)
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "The resource could not be found.",
		status, headers, body)
	status, _, body = flavorCall(t, instance, admin, "2.55", http.MethodPut, "/flavors/custom",
		`{"flavor":{"description":null}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"description":null`)
	status, headers, body = flavorCall(t, instance, admin, "2.55", http.MethodPut, "/flavors/missing",
		`{"flavor":{"description":"x"}}`)
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Flavor missing could not be found.",
		status, headers, body)
	status, headers, body = flavorCall(t, instance, admin, "2.105", http.MethodGet, "/flavors/custom", "")
	requireNovaFault(t, http.StatusNotAcceptable, "computeFault", status, headers, body)
	status, headers, body = flavorCall(t, instance, admin, "2.105", http.MethodGet, "/servers", "")
	requireNovaFault(t, http.StatusNotAcceptable, "computeFault", status, headers, body)

	status, _, body = flavorCall(t, instance, admin, "", http.MethodDelete, "/flavors/custom", "")
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	status, headers, body = flavorCall(t, instance, admin, "", http.MethodDelete, "/flavors/custom", "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Flavor custom could not be found.",
		status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavor_access.py#L39-L127
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L71-L92
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L197-L254
func TestComputeFlavorAccessWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	createWireFlavor(t, instance, admin, `{"flavor":{"name":"private","id":"private","ram":64,"vcpus":1,"disk":0,`+
		`"os-flavor-access:is_public":false}}`)
	action := "/flavors/private/action"

	status, _, body := flavorCall(t, instance, admin, "", http.MethodPost, action,
		`{"addTenantAccess":{"tenant":"`+projectID+`"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"flavor_access":[{"flavor_id":"private","tenant_id":"`+projectID+`"}]}`, string(body))
	status, _, listed := flavorCall(t, instance, admin, "", http.MethodGet, "/flavors/private/os-flavor-access", "")
	require.Equal(t, http.StatusOK, status, "%s", listed)
	assert.JSONEq(t, string(body), string(listed))
	status, _, body = flavorCall(t, instance, member, "", http.MethodGet, "/flavors?is_public=false", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"id":"private"`)
	assert.Contains(t, string(body), `"id":"1"`)

	failures := []struct {
		name, version, path, body string
		status                    int
		kind, message             string
	}{
		{"repeated grant", "", action, `{"addTenantAccess":{"tenant":"` + projectID + `"}}`, http.StatusConflict,
			"conflictingRequest", "Flavor access already exists for flavor 11 and project " + projectID +
				" combination."},
		{"unknown project", "", action, `{"addTenantAccess":{"tenant":"missing"}}`, http.StatusBadRequest,
			"badRequest", "Project ID missing is not a valid project."},
		{"public grant", "2.7", "/flavors/1/action", `{"addTenantAccess":{"tenant":"` + projectID + `"}}`,
			http.StatusConflict, "conflictingRequest", "Can not add access to a public flavor."},
		{"missing revoke", "", action, `{"removeTenantAccess":{"tenant":"missing"}}`, http.StatusNotFound,
			"itemNotFound", "Flavor access not found for 11 / missing combination."},
		{"unknown action", "", action, `{"grant":{}}`, http.StatusBadRequest, "badRequest",
			"There is no such action: grant"},
		{"two actions", "", action, `{"addTenantAccess":{},"removeTenantAccess":{}}`, http.StatusBadRequest,
			"badRequest", "Malformed request body"},
		{"missing tenant", "", action, `{"addTenantAccess":{}}`, http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute addTenantAccess. Value: {}. 'tenant' is a required property"},
		{"public list", "", "/flavors/1/os-flavor-access", "", http.StatusNotFound, "itemNotFound",
			"Access list not available for public flavors."},
		{"admin filter", "", "/flavors?is_public=maybe", "", http.StatusBadRequest, "badRequest",
			"Invalid is_public filter [maybe]"},
	}
	for _, failure := range failures {
		t.Run(failure.name, func(t *testing.T) {
			method := http.MethodPost
			if failure.body == "" {
				method = http.MethodGet
			}
			status, headers, body := flavorCall(t, instance, admin, failure.version, method, failure.path, failure.body)

			requireNovaMessage(t, failure.status, failure.kind, failure.message, status, headers, body)
		})
	}

	status, _, body = flavorCall(t, instance, admin, "", http.MethodGet, "/flavors?is_public=false", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"id":"private"`)
	assert.NotContains(t, string(body), `"id":"1"`)
	status, _, body = flavorCall(t, instance, admin, "", http.MethodPost, "/flavors/1/action",
		`{"addTenantAccess":{"tenant":"`+projectID+`"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = flavorCall(t, instance, admin, "", http.MethodPost, action,
		`{"removeTenantAccess":{"tenant":"`+projectID+`"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"flavor_access":[]}`, string(body))
	status, headers, body := flavorCall(t, instance, member, "", http.MethodPost, "/servers",
		`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"private"}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	status, headers, body = flavorCall(t, instance, member, "", http.MethodGet, "/flavors/private/os-extra_specs", "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Flavor private could not be found.",
		status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors_extraspecs.py#L38-L149
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors_extraspecs.py#L19-L40
func TestComputeFlavorExtraSpecWritesWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	specs := "/flavors/1/os-extra_specs"

	status, _, body := flavorCall(t, instance, admin, "", http.MethodPost, specs,
		`{"extra_specs":{"hw:cpu_policy":"dedicated","hw:numa_nodes":2,"quota:cpu_shares":1.5}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"extra_specs":{"hw:cpu_policy":"dedicated","hw:numa_nodes":2,"quota:cpu_shares":1.5}}`,
		string(body))
	status, _, body = flavorCall(t, instance, admin, "", http.MethodPut, specs+"/hw:cpu_policy",
		`{"hw:cpu_policy":"shared"}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"hw:cpu_policy":"shared"}`, string(body))
	status, _, body = flavorCall(t, instance, admin, "", http.MethodDelete, specs+"/quota:cpu_shares", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Empty(t, body)
	status, _, body = flavorCall(t, instance, member, "", http.MethodGet, specs, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"extra_specs":{"hw:cpu_policy":"shared","hw:numa_nodes":"2"}}`, string(body))

	failures := []struct {
		name, method, path, body string
		status                   int
		kind, message            string
	}{
		{"key pattern", http.MethodPost, specs, `{"extra_specs":{"bad/key":"v"}}`, http.StatusBadRequest,
			"badRequest", "Invalid input for field/attribute extra_specs. Value: {'bad/key': 'v'}. " +
				"'bad/key' does not match any of the regexes: '^[a-zA-Z0-9-_:. ]{1,255}$'"},
		{"value type", http.MethodPost, specs, `{"extra_specs":{"k":true}}`, http.StatusBadRequest,
			"badRequest", "Invalid input for field/attribute k. Value: True. True is not of type 'string', 'number'"},
		{"URI mismatch", http.MethodPut, specs + "/a", `{"b":"v"}`, http.StatusBadRequest, "badRequest",
			"Request body and URI mismatch"},
		{"two keys", http.MethodPut, specs + "/a", `{"a":"v","b":"v"}`, http.StatusBadRequest, "badRequest",
			"{'a': 'v', 'b': 'v'} has too many properties"},
		{"missing key", http.MethodDelete, specs + "/missing", "", http.StatusNotFound, "itemNotFound",
			"Flavor 1 has no extra specs with key missing."},
		{"missing flavor", http.MethodPost, "/flavors/missing/os-extra_specs", `{"extra_specs":{"k":"v"}}`,
			http.StatusNotFound, "itemNotFound", "Flavor missing could not be found."},
	}
	for _, failure := range failures {
		t.Run(failure.name, func(t *testing.T) {
			status, headers, body := flavorCall(t, instance, admin, "", failure.method, failure.path, failure.body)

			requireNovaMessage(t, failure.status, failure.kind, failure.message, status, headers, body)
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L43-L54
func TestComputeResetRestoresSeededFlavors(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	_, _, baseline := flavorCall(t, instance, member, "", http.MethodGet, "/flavors/detail", "")
	admin := issueAdminToken(t, instance, "").ID
	createWireFlavor(t, instance, admin, `{"flavor":{"name":"runtime","id":"runtime","ram":64,"vcpus":1,"disk":0}}`)
	status, _, body := flavorCall(t, instance, admin, "", http.MethodDelete, "/flavors/2", "")
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = flavorCall(t, instance, admin, "", http.MethodPost, "/flavors/1/os-extra_specs",
		`{"extra_specs":{"k":"v"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	_, _, changed := flavorCall(t, instance, member, "", http.MethodGet, "/flavors/detail", "")
	require.NotEqual(t, string(baseline), string(changed))

	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	member, _ = primaryComputeToken(t, instance)
	_, _, restored := flavorCall(t, instance, member, "", http.MethodGet, "/flavors/detail", "")
	_, _, extraSpecs := flavorCall(t, instance, member, "", http.MethodGet, "/flavors/1/os-extra_specs", "")
	status, headers, body := flavorCall(t, instance, member, "", http.MethodGet, "/flavors/runtime", "")
	assert.JSONEq(t, string(baseline), string(restored))
	assert.JSONEq(t, `{"extra_specs":{}}`, string(extraSpecs))
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Flavor runtime could not be found.",
		status, headers, body)
}
