package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

const (
	placementRoot  = "11111111-1111-4111-8111-111111111111"
	placementChild = "22222222-2222-4222-8222-222222222222"
	placementOwner = "33333333-3333-4333-8333-333333333333"

	placementBadRequest = "The server could not comply with the request since " +
		"it is either malformed or otherwise incorrect. \n\n "
	placementConflict = "There was a conflict when trying to complete your request.\n\n "
	placementNotFound = "The resource could not be found.\n\n "
)

func startPlacementServer(t *testing.T) *httptest.Server {
	t.Helper()
	config := testConfig("")
	config.Placement = true
	config.AdminPassword = "bootstrap-admin-password"
	handler, err := server.New(config)
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	return instance
}

func placementAdmin(t *testing.T, instance *httptest.Server) *gophercloud.ProviderClient {
	t.Helper()
	options := authOptions(instance)
	options.Username, options.Password = "admin", "bootstrap-admin-password"
	options.Scope = &gophercloud.AuthScope{ProjectName: "admin", DomainName: "Default"}
	provider, err := openstack.AuthenticatedClient(t.Context(), options)
	require.NoError(t, err)
	return provider
}

type placementCaller struct {
	t        *testing.T
	instance *httptest.Server
	token    string
}

func newPlacementCaller(t *testing.T) placementCaller {
	t.Helper()
	instance := startPlacementServer(t)
	return placementCaller{t: t, instance: instance, token: placementAdmin(t, instance).Token()}
}

func (c placementCaller) call(method, version, path, body string) (int, http.Header, []byte) {
	c.t.Helper()
	headers := map[string]string{"X-Auth-Token": c.token}
	if version != "" {
		headers["OpenStack-API-Version"] = "placement " + version
	}
	return request(c.t, c.instance, method, "/placement"+path, body, headers)
}

func (c placementCaller) must(status int, method, version, path, body string) []byte {
	c.t.Helper()
	actual, _, data := c.call(method, version, path, body)
	require.Equal(c.t, status, actual, "%s %s: %s", method, path, data)
	return data
}

// refusal returns the detail and code of an error body.
func (c placementCaller) refusal(status int, method, version, path, body string) (detail, code string) {
	c.t.Helper()
	actual, headers, data := c.call(method, version, path, body)
	require.Equal(c.t, status, actual, "%s %s: %s", method, path, data)
	var document struct {
		Errors []struct {
			Status    int    `json:"status"`
			Title     string `json:"title"`
			Detail    string `json:"detail"`
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"errors"`
	}
	require.NoError(c.t, json.Unmarshal(data, &document), "%s", data)
	require.Len(c.t, document.Errors, 1)
	require.Equal(c.t, status, document.Errors[0].Status)
	require.Equal(c.t, headers.Get("X-Openstack-Request-Id"), document.Errors[0].RequestID)
	return document.Errors[0].Detail, document.Errors[0].Code
}

func TestPlacementNegotiatesMicroversionsWire(t *testing.T) {
	caller := newPlacementCaller(t)
	const versions = `{"versions":[{"id":"v1.0","max_version":"1.39","min_version":"1.0","status":"CURRENT",` +
		`"links":[{"rel":"self","href":""}]}]}`

	status, headers, body := request(t, caller.instance, http.MethodGet, "/placement", "", nil)

	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, versions, string(body))
	assert.Equal(t, "placement 1.0", headers.Get("OpenStack-API-Version"))
	assert.Equal(t, "openstack-api-version", headers.Get("Vary"))
	assert.Empty(t, headers.Get("Cache-Control"))

	for name, test := range map[string]struct {
		header, want, detail string
		status               int
	}{
		"latest":        {header: "placement latest", want: "placement 1.39", status: http.StatusOK},
		"last matching": {header: "placement 1.2, compute 2.1, Placement 1.15", want: "placement 1.15", status: 200},
		"other service": {header: "compute 2.1", want: "placement 1.0", status: http.StatusOK},
		"unknown": {
			header: "placement 1.40", status: http.StatusNotAcceptable,
			detail: "The resource could not be generated that was acceptable to your browser " +
				"(content of type application/json. \n\n Invalid microversion: Unacceptable version header: 1.40",
		},
		"malformed": {
			header: "placement 1.x", status: http.StatusBadRequest,
			detail: placementBadRequest + "Invalid microversion: invalid version string: 1.x; " +
				"invalid literal for int() with base 10: 'x'  ",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, headers, body := request(t, caller.instance, http.MethodGet, "/placement/", "",
				map[string]string{"OpenStack-API-Version": test.header})

			assert.Equal(t, test.status, status)
			assert.Equal(t, test.want, headers.Get("OpenStack-API-Version"))
			if test.detail == "" {
				return
			}
			id := headers.Get("X-Openstack-Request-Id")
			detail, err := json.Marshal(test.detail)
			require.NoError(t, err)
			limits := ""
			if test.status == http.StatusNotAcceptable {
				limits = `,"max_version":"1.39","min_version":"1.0"`
			}
			assert.JSONEq(t, `{"errors":[{"status":`+jsonNumber(test.status)+
				`,"title":"`+http.StatusText(test.status)+`","detail":`+string(detail)+
				`,"request_id":"`+id+`"`+limits+`}]}`, string(body))
		})
	}
}

func jsonNumber(value int) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func TestPlacementGuardsItsRoutesWire(t *testing.T) {
	caller := newPlacementCaller(t)
	member := caller
	member.token = authenticate(t, caller.instance).Token()

	anonymous, headers, body := request(t, caller.instance, http.MethodGet, "/placement/resource_providers", "", nil)
	denied, code := member.refusal(http.StatusForbidden, http.MethodGet, "1.39", "/resource_providers", "")
	reshape, _ := caller.refusal(http.StatusForbidden, http.MethodPost, "1.30", "/reshaper", "{}")
	missing, _ := caller.refusal(http.StatusNotFound, http.MethodGet, "", "/resource_providers/", "")
	tooOld, _ := caller.refusal(http.StatusNotFound, http.MethodGet, "1.5", "/traits", "")
	methodStatus, methodHeaders, _ := caller.call(http.MethodPatch, "", "/resource_providers/"+placementRoot, "")

	assert.Equal(t, http.StatusUnauthorized, anonymous)
	assert.JSONEq(t, `{"error":{"code":401,"title":"Unauthorized",`+
		`"message":"The request you have made requires authentication."}}`, string(body))
	assert.NotEmpty(t, headers.Get("WWW-Authenticate"))
	assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
	assert.Equal(t, "Access was denied to this resource.\n\n "+
		"Policy does not allow placement:resource_providers:list to be performed.  ", denied)
	assert.Equal(t, "placement.undefined_code", code)
	assert.Contains(t, reshape, "placement:reshaper:reshape")
	assert.Equal(t, placementNotFound+"  ", missing)
	assert.Equal(t, placementNotFound+"  ", tooOld)
	assert.Equal(t, http.StatusMethodNotAllowed, methodStatus)
	assert.Equal(t, "GET, DELETE, PUT", methodHeaders.Get("Allow"))
}

func TestPlacementManagesProviderTreesWire(t *testing.T) {
	caller := newPlacementCaller(t)

	createdStatus, created, createdBody := caller.call(http.MethodPost, "1.0", "/resource_providers",
		`{"name":"root","uuid":"`+strings.ToUpper(strings.ReplaceAll(placementRoot, "-", ""))+`"}`)
	child := caller.must(http.StatusOK, http.MethodPost, "1.20", "/resource_providers",
		`{"name":"child","uuid":"`+placementChild+`","parent_provider_uuid":"`+placementRoot+`"}`)
	oldest := caller.must(http.StatusOK, http.MethodGet, "1.0", "/resource_providers/"+placementRoot, "")

	assert.Equal(t, http.StatusCreated, createdStatus)
	assert.Empty(t, createdBody)
	assert.Equal(t, caller.instance.URL+"/placement/resource_providers/"+placementRoot, created.Get("Location"))
	base := "/placement/resource_providers/" + placementChild
	assert.JSONEq(t, `{"uuid":"`+placementChild+`","name":"child","generation":0,`+
		`"parent_provider_uuid":"`+placementRoot+`","root_provider_uuid":"`+placementRoot+`","links":[`+
		`{"rel":"self","href":"`+base+`"},{"rel":"inventories","href":"`+base+`/inventories"},`+
		`{"rel":"usages","href":"`+base+`/usages"},{"rel":"aggregates","href":"`+base+`/aggregates"},`+
		`{"rel":"traits","href":"`+base+`/traits"},{"rel":"allocations","href":"`+base+`/allocations"}]}`, string(child))
	assert.NotContains(t, string(oldest), "aggregates")
	assert.NotContains(t, string(oldest), "root_provider_uuid")

	duplicate, duplicateCode := caller.refusal(http.StatusConflict, http.MethodPost, "1.23", "/resource_providers",
		`{"name":"child"}`)
	orphan, _ := caller.refusal(http.StatusBadRequest, http.MethodPut, "1.37", "/resource_providers/"+placementRoot,
		`{"name":"root","parent_provider_uuid":"`+placementChild+`"}`)
	unparent, _ := caller.refusal(http.StatusBadRequest, http.MethodPut, "1.36", "/resource_providers/"+placementChild,
		`{"name":"child","parent_provider_uuid":null}`)
	parent, parentCode := caller.refusal(http.StatusConflict, http.MethodDelete, "1.23",
		"/resource_providers/"+placementRoot, "")
	extra, _ := caller.refusal(http.StatusBadRequest, http.MethodPost, "1.13", "/resource_providers",
		`{"name":"new","parent_provider_uuid":null}`)

	assert.Equal(t, placementConflict+"Conflicting resource provider name: child already exists.  ", duplicate)
	assert.Equal(t, "placement.duplicate_name", duplicateCode)
	assert.Contains(t, orphan, "Object action update failed because: creating loop in the provider tree is not allowed.")
	assert.Contains(t, unparent, "un-parenting a provider is not currently allowed.")
	assert.Contains(t, parent, "It has child resource providers.")
	assert.Equal(t, "placement.resource_provider.cannot_delete_parent", parentCode)
	assert.Equal(t, placementBadRequest+"JSON does not validate: Additional properties are not allowed "+
		"('parent_provider_uuid' was unexpected)  Failed validating 'additionalProperties' in schema:     "+
		"{'type': 'object',      'properties': {'name': {'type': 'string', 'maxLength': 200},                     "+
		"'uuid': {'type': 'string', 'format': 'uuid'}},      'required': ['name'],      "+
		"'additionalProperties': False}  On instance:     {'name': 'new', 'parent_provider_uuid': None}  ", extra)

	caller.must(http.StatusOK, http.MethodPut, "1.37", "/resource_providers/"+placementChild,
		`{"name":"child","parent_provider_uuid":null}`)
	caller.must(http.StatusNoContent, http.MethodDelete, "1.0", "/resource_providers/"+placementRoot, "")
}

func (c placementCaller) seed() {
	c.t.Helper()
	c.must(http.StatusCreated, http.MethodPost, "", "/resource_providers",
		`{"name":"root","uuid":"`+placementRoot+`"}`)
	c.must(http.StatusOK, http.MethodPut, "", "/resource_providers/"+placementRoot+"/inventories",
		`{"resource_provider_generation":0,"inventories":{"VCPU":{"total":8,"allocation_ratio":2.0},`+
			`"MEMORY_MB":{"total":1024,"reserved":24,"step_size":8}}}`)
}

func TestPlacementGuardsInventoriesWire(t *testing.T) {
	caller := newPlacementCaller(t)
	caller.seed()
	path := "/resource_providers/" + placementRoot + "/inventories"

	listed := caller.must(http.StatusOK, http.MethodGet, "", path, "")
	shown := caller.must(http.StatusOK, http.MethodGet, "", path+"/VCPU", "")
	stale, staleCode := caller.refusal(http.StatusConflict, http.MethodPut, "1.39", path+"/VCPU",
		`{"resource_provider_generation":0,"total":4}`)
	reserved, _ := caller.refusal(http.StatusBadRequest, http.MethodPut, "1.25", path+"/VCPU",
		`{"resource_provider_generation":1,"total":4,"reserved":4}`)
	unknown, _ := caller.refusal(http.StatusBadRequest, http.MethodPost, "1.39", path,
		`{"resource_class":"CUSTOM_GOLD","total":1}`)
	invalid, _ := caller.refusal(http.StatusBadRequest, http.MethodPost, "1.39", path,
		`{"resource_class":"DISK_GB","total":0}`)
	created := caller.must(http.StatusCreated, http.MethodPost, "1.39", path, `{"resource_class":"DISK_GB","total":5}`)
	caller.must(http.StatusOK, http.MethodPut, "1.26", path+"/VCPU",
		`{"resource_provider_generation":2,"total":4,"reserved":4}`)
	old, _, _ := caller.call(http.MethodDelete, "1.4", path, "")
	missing, _ := caller.refusal(http.StatusNotFound, http.MethodDelete, "1.39", path+"/VGPU", "")
	caller.must(http.StatusNoContent, http.MethodDelete, "1.5", path, "")

	assert.JSONEq(t, `{"resource_provider_generation":1,"inventories":{`+
		`"VCPU":{"total":8,"reserved":0,"min_unit":1,"max_unit":2147483647,"step_size":1,"allocation_ratio":2.0},`+
		`"MEMORY_MB":{"total":1024,"reserved":24,"min_unit":1,"max_unit":2147483647,"step_size":8,`+
		`"allocation_ratio":1.0}}}`, string(listed))
	assert.Contains(t, string(shown), `"allocation_ratio":2.0`)
	assert.Equal(t, placementConflict+"resource provider generation conflict  ", stale)
	assert.Equal(t, "placement.concurrent_update", staleCode)
	assert.Contains(t, reserved, "The reserved value is greater than or equal to total.")
	assert.Contains(t, unknown, "No such resource class CUSTOM_GOLD.")
	assert.Contains(t, invalid, "JSON does not validate: 0 is less than the minimum of 1")
	assert.Contains(t, string(created), `"resource_provider_generation":2`)
	assert.Equal(t, http.StatusMethodNotAllowed, old)
	assert.Contains(t, missing, "No inventory of class VGPU found for delete: No inventory of class VGPU found for delete")
}

func placementHold(version, resources, generation string) string {
	body := `{"allocations":{"` + placementRoot + `":{"resources":` + resources + `}},` +
		`"project_id":"project","user_id":"user"`
	if generation != "" {
		body += `,"consumer_generation":` + generation
	}
	if version == "1.38" {
		body += `,"consumer_type":"COMPUTE_INSTANCE"`
	}
	return body + "}"
}

func TestPlacementTracksConsumersWire(t *testing.T) {
	caller := newPlacementCaller(t)
	caller.seed()
	path := "/allocations/" + placementOwner

	list := caller.must(http.StatusNoContent, http.MethodPut, "1.0", path, `{"allocations":[{"resource_provider":{"uuid":"`+
		placementRoot+`"},"resources":{"VCPU":2}}]}`)
	first := caller.must(http.StatusOK, http.MethodGet, "1.28", path, "")
	expected, code := caller.refusal(http.StatusConflict, http.MethodPut, "1.28", path,
		placementHold("1.28", `{"VCPU":1}`, "null"))
	caller.must(http.StatusNoContent, http.MethodPut, "1.38", path, placementHold("1.38", `{"VCPU":3}`, "1"))
	typed := caller.must(http.StatusOK, http.MethodGet, "1.38", path, "")
	step, _ := caller.refusal(http.StatusConflict, http.MethodPut, "1.12", path,
		placementHold("1.12", `{"MEMORY_MB":7}`, ""))
	excess, _ := caller.refusal(http.StatusConflict, http.MethodPut, "1.12", path,
		placementHold("1.12", `{"VCPU":17}`, ""))
	unknown, _ := caller.refusal(http.StatusBadRequest, http.MethodPut, "1.12", path,
		strings.ReplaceAll(placementHold("1.12", `{"VCPU":1}`, ""), placementRoot, placementChild))
	usages := caller.must(http.StatusOK, http.MethodGet, "1.38", "/usages?project_id=project", "")
	oldUsages := caller.must(http.StatusOK, http.MethodGet, "1.9", "/usages?project_id=project&user_id=user", "")
	held := caller.must(http.StatusOK, http.MethodGet, "1.28",
		"/resource_providers/"+placementRoot+"/allocations", "")
	inUse, inUseCode := caller.refusal(http.StatusConflict, http.MethodDelete, "1.23",
		"/resource_providers/"+placementRoot+"/inventories", "")

	assert.Empty(t, list)
	assert.JSONEq(t, `{"allocations":{"`+placementRoot+`":{"generation":2,"resources":{"VCPU":2}}},`+
		`"project_id":"00000000-0000-0000-0000-000000000000","user_id":"00000000-0000-0000-0000-000000000000",`+
		`"consumer_generation":1}`, string(first))
	assert.Equal(t, placementConflict+"consumer generation conflict - expected 1 but got None  ", expected)
	assert.Equal(t, "placement.concurrent_update", code)
	assert.JSONEq(t, `{"allocations":{"`+placementRoot+`":{"generation":3,"resources":{"VCPU":3}}},`+
		`"project_id":"project","user_id":"user","consumer_generation":2,"consumer_type":"COMPUTE_INSTANCE"}`, string(typed))
	assert.Contains(t, step, "would violate inventory constraints.")
	assert.Contains(t, excess, "would exceed the capacity.")
	assert.Contains(t, unknown, "Allocation for resource provider '"+placementChild+"' that does not exist.")
	assert.JSONEq(t, `{"usages":{"COMPUTE_INSTANCE":{"VCPU":3,"consumer_count":1}}}`, string(usages))
	assert.JSONEq(t, `{"usages":{"VCPU":3}}`, string(oldUsages))
	assert.JSONEq(t, `{"allocations":{"`+placementOwner+`":{"resources":{"VCPU":3},"consumer_generation":2}},`+
		`"resource_provider_generation":3}`, string(held))
	assert.Equal(t, placementConflict+"Inventory for 'VCPU' on resource provider '"+placementRoot+"' in use.  ", inUse)
	assert.Equal(t, "placement.inventory.inuse", inUseCode)

	other := `"` + placementChild + `":` + placementHold("1.13", `{"VCPU":3}`, "")
	caller.must(http.StatusNoContent, http.MethodPost, "1.13", "/allocations",
		`{"`+placementOwner+`":{"allocations":{},"project_id":"project","user_id":"user"},`+other+`}`)
	released := caller.must(http.StatusOK, http.MethodGet, "1.38", path, "")
	missing, _ := caller.refusal(http.StatusNotFound, http.MethodDelete, "", path, "")

	assert.JSONEq(t, `{"allocations":{}}`, string(released))
	assert.Equal(t, placementNotFound+"No allocations for consumer '"+placementOwner+"'  ", missing)
}

func TestPlacementListsCandidatesByMicroversionWire(t *testing.T) {
	caller := newPlacementCaller(t)
	caller.seed()
	path := "/allocation_candidates?resources=VCPU:1&in_tree=" + placementRoot

	oldest := caller.must(http.StatusOK, http.MethodGet, "1.10",
		"/allocation_candidates?resources=VCPU:1&resources=VCPU:16,MEMORY_MB:8", "")
	newest := caller.must(http.StatusOK, http.MethodGet, "1.39", path, "")

	assert.JSONEq(t, `{"allocation_requests":[{"allocations":[{"resource_provider":{"uuid":"`+placementRoot+`"},`+
		`"resources":{"VCPU":16,"MEMORY_MB":8}}]}],"provider_summaries":{"`+placementRoot+`":{"resources":{`+
		`"VCPU":{"capacity":16,"used":0},"MEMORY_MB":{"capacity":1000,"used":0}}}}}`,
		withoutPlacementHost(t, oldest))
	assert.JSONEq(t, `{"allocation_requests":[{"allocations":{"`+placementRoot+`":{"resources":{"VCPU":1}}},`+
		`"mappings":{"":["`+placementRoot+`"]}}],"provider_summaries":{"`+placementRoot+`":{"resources":{`+
		`"VCPU":{"capacity":16,"used":0},"MEMORY_MB":{"capacity":1000,"used":0}},"traits":[],`+
		`"parent_provider_uuid":null,"root_provider_uuid":"`+placementRoot+`"}}}`, string(newest))

	for query, want := range map[string]struct{ version, detail, code string }{
		"": {"1.24", "Invalid query string parameters: 'resources' is a required property  " +
			"Failed validating 'required' in schema:     {'type': 'object',      " +
			"'properties': {'resources': {'type': 'string'},                     " +
			"'limit': {'type': ['integer', 'string'],                               " +
			"'pattern': '^[1-9][0-9]*$',                               'minimum': 1,                               " +
			"'minLength': 1},                     'required': {'type': ['string']},                     " +
			"'member_of': {'type': ['string']}},      'required': ['resources'],      " +
			"'additionalProperties': False}  On instance:     {}", "placement.undefined_code"},
		"?resources=VCPU:0": {
			"1.39", "Requested resource VCPU requires amount >= 1. Got: 0.", "placement.undefined_code",
		},
		"?resources=NOPE:1": {
			"1.39", "Invalid resource class in resources parameter: No such resource class NOPE.",
			"placement.undefined_code",
		},
		"?resources=VCPU:1&required=NOPE": {"1.39", "No such trait(s): NOPE.", "placement.undefined_code"},
		"?resources=VCPU:1&limit=0": {
			"1.39", "Invalid query string parameters: '0' does not match '^[1-9][0-9]*$'  " +
				"Failed validating 'pattern' in schema['properties']['limit']:     {'type': ['integer', 'string'],      " +
				"'pattern': '^[1-9][0-9]*$',      'minimum': 1,      'minLength': 1}  On instance['limit']:     '0'",
			"placement.undefined_code",
		},
		"?resources1=VCPU:1&resources2=VCPU:1": {
			"1.39", `The "group_policy" parameter is required when specifying more than one "resources{N}" parameter.`,
			"placement.undefined_code",
		},
		"?resources=VCPU:1&required_A=COMPUTE_NODE": {
			"1.36", "Resourceless suffixed group request should be specified in `same_subtree` query param: " +
				"bad group(s) - ['_A'].", "placement.query.bad_value",
		},
		"?resources=VCPU:1&root_required=A&root_required=B": {
			"1.35", "Query parameter 'root_required' may be specified only once.", "placement.query.duplicate_key",
		},
		"?resources=VCPU:1&required=in:A,B": {
			"1.38", "Invalid query string parameters: The format 'in:HW_CPU_X86_VMX,CUSTOM_MAGIC' only supported " +
				"since microversion 1.39. Got: in:A,B", "placement.undefined_code",
		},
	} {
		t.Run(query, func(t *testing.T) {
			detail, code := caller.refusal(http.StatusBadRequest, http.MethodGet, want.version,
				"/allocation_candidates"+query, "")

			assert.Equal(t, placementBadRequest+want.detail+"  ", detail)
			assert.Equal(t, want.code, code)
		})
	}
}

// withoutPlacementHost drops the compute host from a candidates body of a
// microversion with lists.
func withoutPlacementHost(t *testing.T, body []byte) string {
	t.Helper()
	var document struct {
		Requests []struct {
			Allocations []struct {
				Provider struct {
					UUID string `json:"uuid"`
				} `json:"resource_provider"`
				Resources map[string]int `json:"resources"`
			} `json:"allocations"`
		} `json:"allocation_requests"`
		Summaries map[string]json.RawMessage `json:"provider_summaries"`
	}
	require.NoError(t, json.Unmarshal(body, &document))
	require.Contains(t, document.Summaries, hypervisorUUID)
	delete(document.Summaries, hypervisorUUID)
	kept := document.Requests[:0]
	for _, candidate := range document.Requests {
		if candidate.Allocations[0].Provider.UUID != hypervisorUUID {
			kept = append(kept, candidate)
		}
	}
	document.Requests = kept
	data, err := json.Marshal(document)
	require.NoError(t, err)
	return string(data)
}

func TestPlacementChecksMediaTypesAndNamesWire(t *testing.T) {
	caller := newPlacementCaller(t)
	caller.seed()
	media, _, mediaBody := request(t, caller.instance, http.MethodPost, "/placement/resource_providers", "x",
		map[string]string{"X-Auth-Token": caller.token, "Content-Type": "text/plain"})
	accept, _, _ := request(t, caller.instance, http.MethodGet, "/placement/resource_providers", "",
		map[string]string{"X-Auth-Token": caller.token, "Accept": "image/png"})
	malformed, _ := caller.refusal(http.StatusBadRequest, http.MethodPost, "1.39", "/resource_providers", "[}")
	classStatus, _, _ := caller.call(http.MethodPut, "1.7", "/resource_classes/CUSTOM_GOLD", "")
	classAgain, _, _ := caller.call(http.MethodPut, "1.7", "/resource_classes/CUSTOM_GOLD", "")
	standard, _ := caller.refusal(http.StatusBadRequest, http.MethodDelete, "1.2", "/resource_classes/VCPU", "")
	trait, _ := caller.refusal(http.StatusBadRequest, http.MethodPut, "1.6", "/traits/GOLD", "")
	named := caller.must(http.StatusOK, http.MethodGet, "1.6", "/traits?name=startswith:COMPUTE_IMAGE_TYPE_V", "")

	assert.Equal(t, http.StatusUnsupportedMediaType, media)
	assert.Contains(t, string(mediaBody), "The media type text/plain is not supported, use application/json")
	assert.Equal(t, http.StatusNotAcceptable, accept)
	assert.Contains(t, malformed, "Malformed JSON: ")
	assert.Equal(t, http.StatusCreated, classStatus)
	assert.Equal(t, http.StatusNoContent, classAgain)
	assert.Contains(t, standard, "Error in delete resource class: Cannot delete standard resource class VCPU.")
	assert.Contains(t, trait, "The trait is invalid.")
	assert.JSONEq(t, `{"traits":["COMPUTE_IMAGE_TYPE_VDI","COMPUTE_IMAGE_TYPE_VHD","COMPUTE_IMAGE_TYPE_VHDX",`+
		`"COMPUTE_IMAGE_TYPE_VMDK"]}`, string(named))
}

func TestPlacementPatternsAllowOneFinalNewlineWire(t *testing.T) {
	caller := newPlacementCaller(t)

	caller.must(http.StatusCreated, http.MethodPut, "1.39", "/traits/CUSTOM_GOLD%0A", "")
	caller.must(http.StatusCreated, http.MethodPost, "1.39", "/resource_classes", `{"name":"CUSTOM_GPU\n"}`)
	caller.must(http.StatusOK, http.MethodGet, "1.39", "/usages?project_id=p&consumer_type=INSTANCE%0A", "")
	caller.must(http.StatusOK, http.MethodGet, "1.39", "/allocation_candidates?resources=VCPU:1&limit=1%0A", "")
	twice, _ := caller.refusal(http.StatusBadRequest, http.MethodPut, "1.39", "/traits/CUSTOM_GOLD%0A%0A", "")
	unknown, _ := caller.refusal(http.StatusBadRequest, http.MethodGet, "1.39",
		"/allocation_candidates?resources=VCPU:1&zz=1", "")

	assert.Contains(t, twice, "The trait is invalid.")
	assert.Contains(t, unknown, `'^in_tree([a-zA-Z0-9_-]{1,64})?$'`)
}

func TestPlacementNamesTheLastFailingSiblingWire(t *testing.T) {
	caller := newPlacementCaller(t)

	provider, _ := caller.refusal(http.StatusBadRequest, http.MethodPost, "1.39", "/resource_providers",
		`{"uuid":7,"name":5}`)
	parent, _ := caller.refusal(http.StatusBadRequest, http.MethodPost, "1.39", "/resource_providers",
		`{"parent_provider_uuid":"x","name":5}`)

	assert.Contains(t, provider, "7 is not of type 'string'")
	assert.Contains(t, parent, "'x' is not a 'uuid'")
}
