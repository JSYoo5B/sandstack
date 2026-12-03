package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

const groupGenericNotFound = `{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`

type groupWire struct {
	call    func(method, path, version, body string) (int, http.Header, []byte)
	project string
}

func newGroupWire(t *testing.T) groupWire {
	t.Helper()
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	project := volumePath + "/" + volumeProjectID(t, provider)
	return groupWire{
		project: project,
		call: func(method, path, version, body string) (int, http.Header, []byte) {
			t.Helper()
			headers := map[string]string{"X-Auth-Token": provider.Token()}
			if version != "" {
				headers["OpenStack-API-Version"] = "volume " + version
			}
			return request(t, instance, method, project+path, body, headers)
		},
	}
}

func groupFault(t *testing.T, status int, kind, message string) string {
	t.Helper()
	data, err := json.Marshal(map[string]map[string]any{kind: {"code": status, "message": message}})
	require.NoError(t, err)
	return string(data)
}

func listedGroupType(t *testing.T, wire groupWire) map[string]any {
	t.Helper()
	status, _, body := wire.call(http.MethodGet, "/group_types", "3.11", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		GroupTypes []map[string]any `json:"group_types"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.GroupTypes, 1)
	return listed.GroupTypes[0]
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_types.py#L164-L221
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/group_types.py#L22-L42
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/migrations/versions/921e1a36b076_initial.py#L1031-L1059
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
func TestVolumeGroupTypesByMicroversionWire(t *testing.T) {
	wire := newGroupWire(t)

	for _, test := range []struct {
		version  string
		response string
		served   bool
	}{
		{version: "", response: "volume 3.0"},
		{version: "3.10", response: "volume 3.10"},
		{version: "3.11", response: "volume 3.11", served: true},
		{version: "latest", response: "volume 3.44", served: true},
	} {
		t.Run(test.response, func(t *testing.T) {
			listCode, listHeaders, listed := wire.call(http.MethodGet, "/group_types", test.version, "")
			defaultCode, _, defaultBody := wire.call(http.MethodGet, "/group_types/default", test.version, "")
			missingCode, _, missing := wire.call(http.MethodGet, "/group_types/missing-id", test.version, "")

			requireJSON(t, listHeaders)
			assert.Equal(t, test.response, listHeaders.Get("OpenStack-API-Version"))
			assert.NotEmpty(t, listHeaders.Get("X-Openstack-Request-Id"))
			assert.Equal(t, http.StatusNotFound, defaultCode)
			assert.Equal(t, http.StatusNotFound, missingCode)
			if !test.served {
				assert.Equal(t, http.StatusNotFound, listCode)
				assert.JSONEq(t, groupGenericNotFound, string(listed))
				assert.JSONEq(t, groupGenericNotFound, string(defaultBody))
				assert.JSONEq(t, groupGenericNotFound, string(missing))
				return
			}
			assert.Equal(t, http.StatusOK, listCode)
			assert.JSONEq(t, groupFault(t, http.StatusNotFound, "itemNotFound",
				"Default group type can not be found."), string(defaultBody))
			assert.JSONEq(t, groupFault(t, http.StatusNotFound, "itemNotFound",
				"Group type missing-id could not be found."), string(missing))
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/migrations/versions/921e1a36b076_initial.py#L1031-L1059
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/group_types.py#L22-L42
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/group_types.py#L86-L95
func TestVolumeGroupTypeIsTheReservedDefaultWire(t *testing.T) {
	wire := newGroupWire(t)

	groupType := listedGroupType(t, wire)
	id, _ := groupType["id"].(string)
	status, _, shown := wire.call(http.MethodGet, "/group_types/"+url.PathEscape(id), "3.11", "")

	require.NotEmpty(t, id)
	assert.Equal(t, map[string]any{
		"id":          id,
		"name":        "default_cgsnapshot_type",
		"description": "Default group type for migrating cgsnapshot",
		"is_public":   true,
	}, groupType)
	assert.Equal(t, http.StatusOK, status)
	var decoded map[string]map[string]any
	require.NoError(t, json.Unmarshal(shown, &decoded))
	assert.Equal(t, map[string]map[string]any{"group_type": groupType}, decoded)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_types.py#L192-L221
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L63-L188
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L297-L350
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2960-L3016
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L4773-L4785
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L115-L128
func TestVolumeGroupTypeListQueryWire(t *testing.T) {
	wire := newGroupWire(t)
	groupType := listedGroupType(t, wire)
	id, _ := groupType["id"].(string)
	full := map[string]any{"group_types": []any{groupType}}
	empty := map[string]any{"group_types": []any{}}
	badRequest := func(message string) string { return groupFault(t, http.StatusBadRequest, "badRequest", message) }

	for _, test := range []struct {
		name   string
		query  string
		status int
		want   any
	}{
		{"filters are ignored", "is_public=false&name=other", http.StatusOK, full},
		{"unknown marker is ignored", "marker=missing", http.StatusOK, full},
		{"marker skips the type", "marker=" + id, http.StatusOK, empty},
		{"offset", "offset=1", http.StatusOK, empty},
		{"zero limit", "limit=0", http.StatusOK, empty},
		{"sort by name", "sort=name:asc", http.StatusOK, full},
		{"limit type", "limit=x", http.StatusBadRequest, badRequest("limit param must be an integer")},
		{"limit sign", "limit=-1", http.StatusBadRequest, badRequest("limit param must be positive")},
		{"offset type", "offset=x", http.StatusBadRequest, badRequest("offset must be an integer")},
		{"sort conflict", "sort=name&sort_dir=asc", http.StatusBadRequest, badRequest(
			"The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter.")},
		{"sort direction", "sort=bogus:up", http.StatusBadRequest, badRequest(
			"Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.")},
		{"sort key", "sort_key=group_specs&marker=missing", http.StatusBadRequest,
			badRequest("Invalid input received: Invalid sort key")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := wire.call(http.MethodGet, "/group_types?"+test.query, "3.11", "")

			assert.Equal(t, test.status, status)
			if text, ok := test.want.(string); ok {
				assert.JSONEq(t, text, string(body))
				return
			}
			var decoded map[string]any
			require.NoError(t, json.Unmarshal(body, &decoded))
			assert.Equal(t, test.want, decoded)
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L297-L350
func TestVolumeGroupTypeListLimitLinksTheNextPageWire(t *testing.T) {
	wire := newGroupWire(t)
	groupType := listedGroupType(t, wire)
	id, _ := groupType["id"].(string)

	status, _, body := wire.call(http.MethodGet, "/group_types?limit=1", "3.11", "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	var decoded struct {
		GroupTypes []map[string]any `json:"group_types"`
		Links      []struct {
			Rel  string `json:"rel"`
			Href string `json:"href"`
		} `json:"group_type_links"`
	}
	require.NoError(t, json.Unmarshal(body, &decoded))
	assert.Equal(t, []map[string]any{groupType}, decoded.GroupTypes)
	require.Len(t, decoded.Links, 1)
	assert.Equal(t, "next", decoded.Links[0].Rel)
	next, err := url.Parse(decoded.Links[0].Href)
	require.NoError(t, err)
	assert.Equal(t, wire.project+"/group_types", next.Path)
	assert.Equal(t, url.Values{"limit": {"1"}, "marker": {id}}, next.Query())
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_types.py#L54-L162
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_specs.py#L48-L128
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/group_types.py#L23-L61
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/group_specs.py#L18-L43
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/group_types.py#L22-L155
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L164-L165
func TestVolumeGroupTypeAdministrationIsRefusedWire(t *testing.T) {
	wire := newGroupWire(t)
	id, _ := listedGroupType(t, wire)["id"].(string)
	typePath := "/group_types/" + id

	for _, test := range []struct {
		method string
		path   string
		body   string
		rule   string
	}{
		{http.MethodPost, "/group_types", `{"group_type":{"name":"grp","group_specs":{"k":"v"}}}`, "group:group_types:create"},
		{http.MethodPut, typePath, `{"group_type":{"description":"d"}}`, "group:group_types:update"},
		{http.MethodDelete, typePath, "", "group:group_types:delete"},
		{http.MethodGet, typePath + "/group_specs", "", "group:group_types_specs:get_all"},
		{http.MethodPost, typePath + "/group_specs", `{"group_specs":{"k":"v"}}`, "group:group_types_specs:create"},
		{http.MethodGet, typePath + "/group_specs/k", "", "group:group_types_specs:get"},
		{http.MethodPut, typePath + "/group_specs/k", `{"k":"v"}`, "group:group_types_specs:update"},
		{http.MethodPost, typePath + "/group_specs", `{"group_specs":{"k\n":"v"}}`, "group:group_types_specs:create"},
		{http.MethodPut, typePath + "/group_specs/k", `{"k\n":"v"}`, "group:group_types_specs:update"},
		{http.MethodDelete, typePath + "/group_specs/k", "", "group:group_types_specs:delete"},
	} {
		t.Run(test.rule, func(t *testing.T) {
			oldCode, _, old := wire.call(test.method, test.path, "3.10", test.body)
			code, headers, body := wire.call(test.method, test.path, "3.11", test.body)

			assert.Equal(t, http.StatusNotFound, oldCode)
			assert.JSONEq(t, groupGenericNotFound, string(old))
			assert.Equal(t, http.StatusForbidden, code)
			assert.JSONEq(t, groupFault(t, http.StatusForbidden, "forbidden",
				"Policy doesn't allow "+test.rule+" to be performed."), string(body))
			assert.Equal(t, "volume 3.11", headers.Get("OpenStack-API-Version"))
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/group_types.py#L23-L61
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/group_specs.py#L18-L43
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L139-L148
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L458
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L120-L143
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L852-L892
func TestVolumeGroupTypeAdministrationChecksSchemaFirstWire(t *testing.T) {
	wire := newGroupWire(t)
	const typePath = "/group_types/any"

	for _, test := range []struct {
		name    string
		method  string
		path    string
		body    string
		message string
	}{
		{"malformed", http.MethodPost, "/group_types", `{"group_type":`, "Malformed request body"},
		{"missing envelope", http.MethodPost, "/group_types", `{}`, "'group_type' is a required property"},
		{"unexpected top-level key", http.MethodPost, "/group_types", `{"group_type":{"name":"g"},"x":1}`,
			"Additional properties are not allowed ('x' was unexpected)"},
		{"missing name", http.MethodPost, "/group_types", `{"group_type":{"description":"d"}}`,
			"Invalid input for field/attribute group_type. Value: {'description': 'd'}. 'name' is a required property"},
		{"empty name", http.MethodPost, "/group_types", `{"group_type":{"name":""}}`,
			"Invalid input for field/attribute name. Value: . '' should be non-empty"},
		{"blank name", http.MethodPost, "/group_types", `{"group_type":{"name":"  "}}`,
			"An invalid 'name' value was provided. The 'name' can not be empty."},
		{"public flag", http.MethodPost, "/group_types", `{"group_type":{"name":"g","is_public":"maybe"}}`,
			"Invalid input for field/attribute is_public. Value: maybe. 'maybe' is not one of [True, 'True', " +
				"'TRUE', 'true', '1', 'ON', 'On', 'on', 'YES', 'Yes', 'yes', 'y', 't', False, 'False', 'FALSE', " +
				"'false', '0', 'OFF', 'Off', 'off', 'NO', 'No', 'no', 'n', 'f']"},
		{"spec key", http.MethodPost, "/group_types", `{"group_type":{"name":"g","group_specs":{"a!":"v"}}}`,
			"Invalid input for field/attribute group_specs. Value: {'a!': 'v'}. 'a!' does not match any of " +
				"the regexes: '^[a-zA-Z0-9-_:. /]{1,255}$'"},
		{"update extra field", http.MethodPut, typePath, `{"group_type":{"group_specs":{}}}`,
			"Invalid input for field/attribute group_type. Value: {'group_specs': {}}. " +
				"Additional properties are not allowed ('group_specs' was unexpected)"},
		{"update name type", http.MethodPut, typePath, `{"group_type":{"name":5}}`,
			"Invalid input for field/attribute name. Value: 5. 5 is not of type 'string', 'null'"},
		{"specs envelope", http.MethodPost, typePath + "/group_specs", `{"group_specs":[]}`,
			"Invalid input for field/attribute group_specs. Value: []. [] is not of type 'object'"},
		{"spec value", http.MethodPost, typePath + "/group_specs", `{"group_specs":{"k":1}}`,
			"Invalid input for field/attribute k. Value: 1. 1 is not of type 'string', 'null'"},
		{"spec key space", http.MethodPost, typePath + "/group_specs", `{"group_specs":{"a b":"v"}}`,
			"Invalid input for field/attribute group_specs. Value: {'a b': 'v'}. 'a b' does not match any of " +
				"the regexes: '^[a-zA-Z0-9-_:.]{1,255}$'"},
		{"spec update empty", http.MethodPut, typePath + "/group_specs/k", `{}`, "{} should be non-empty"},
		{"spec update pair", http.MethodPut, typePath + "/group_specs/k", `{"k":"v","l":"w"}`,
			"{'k': 'v', 'l': 'w'} has too many properties"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := wire.call(test.method, test.path, "3.11", test.body)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.JSONEq(t, groupFault(t, http.StatusBadRequest, "badRequest", test.message), string(body))
		})
	}
}
