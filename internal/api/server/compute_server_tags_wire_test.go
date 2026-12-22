package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unmappedServerID = "00000000-0000-0000-0000-0000000000aa"

func serverTagNames(count int) string {
	names := make([]string, count)
	for i := range names {
		names[i] = strconv.Quote("tag-" + strconv.Itoa(i))
	}
	return "[" + strings.Join(names, ",") + "]"
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_tags.py#L44-L231
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_tags.py#L18-L35
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L661-L667
func TestComputeServerTagsRoutesWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	tags := "/servers/" + fixtureServerID + "/tags"

	for _, test := range []struct {
		method, path, body string
	}{
		{http.MethodGet, tags, ""},
		{http.MethodPut, tags, `{"tags":["a"]}`},
		{http.MethodDelete, tags, ""},
		{http.MethodGet, tags + "/a", ""},
		{http.MethodPut, tags + "/a", ""},
		{http.MethodDelete, tags + "/a", ""},
	} {
		t.Run("2.25 "+test.method+" "+test.path, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, "2.25", test.method, test.path, test.body)

			requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "The resource could not be found.",
				status, headers, body)
		})
	}

	status, _, body := computeVersionCall(t, instance, member, "2.26", http.MethodGet, tags, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"tags":[]}`, string(body))

	status, headers, body := computeVersionCall(t, instance, member, "2.26", http.MethodPut, tags+"/web", "")
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Empty(t, body)
	assert.Equal(t, instance.URL+computePath+tags+"/web", headers.Get("Location"))
	status, headers, body = computeVersionCall(t, instance, member, "2.26", http.MethodPut, tags+"/web", "null")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, headers.Get("Location"))
	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodGet, tags+"/web", "")
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	status, headers, body = computeVersionCall(t, instance, member, "2.26", http.MethodGet, tags+"/db", "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"Server "+fixtureServerID+" has no tag 'db'", status, headers, body)

	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodPut, tags,
		`{"tags":["web","blue","web","api"]}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"tags":["api","blue","web"]}`, string(body))
	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodGet, tags, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"tags":["api","blue","web"]}`, string(body))

	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodDelete, tags+"/blue", "")
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	status, headers, body = computeVersionCall(t, instance, member, "2.26", http.MethodDelete, tags+"/blue", "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"Instance "+fixtureServerID+" has no tag 'blue'", status, headers, body)
	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodGet, tags, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"tags":["api","web"]}`, string(body))

	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodDelete, tags, "")
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodGet, tags, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"tags":[]}`, string(body))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_tags.py#L108-L180
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L514-L519
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance.py#L79
func TestComputeServerTagsValidationWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	tags := "/servers/" + fixtureServerID + "/tags"

	for _, test := range []struct {
		name, method, path, body, message string
	}{
		{"missing tags", http.MethodPut, tags, `{}`, "'tags' is a required property"},
		{"extra field", http.MethodPut, tags, `{"tags":[],"name":"x"}`,
			"Additional properties are not allowed ('name' was unexpected)"},
		{"comma", http.MethodPut, tags, `{"tags":["a,b"]}`,
			"Invalid input for field/attribute 0. Value: a,b. 'a,b' does not match '^[^,/]*$'"},
		{"empty", http.MethodPut, tags, `{"tags":[""]}`,
			"Invalid input for field/attribute 0. Value: . '' should be non-empty"},
		{"too long", http.MethodPut, tags, `{"tags":["` + strings.Repeat("t", 61) + `"]}`,
			"Invalid input for field/attribute 0. Value: " + strings.Repeat("t", 61) + ". '" +
				strings.Repeat("t", 61) + "' is too long"},
		{"not a string", http.MethodPut, tags, `{"tags":[1]}`,
			"Invalid input for field/attribute 0. Value: 1. 1 is not of type 'string'"},
		{"single tag body", http.MethodPut, tags + "/web", `{}`, "{} is not of type 'null'"},
		{"slash in tag", http.MethodPut, tags + "/a%2Fb", "",
			"Tag 'a/b' is invalid. It must be a non empty string without characters '/' and ','. " +
				"Validation error message: 'a/b' does not match '^[^,/]*$'"},
		{"comma in tag", http.MethodPut, tags + "/a,b", "",
			"Tag 'a,b' is invalid. It must be a non empty string without characters '/' and ','. " +
				"Validation error message: 'a,b' does not match '^[^,/]*$'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, "2.26", test.method, test.path, test.body)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	status, headers, body := computeVersionCall(t, instance, member, "2.26", http.MethodPut, tags,
		`{"tags":`+serverTagNames(51)+`}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.Contains(t, string(body), "is too long")

	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodPut, tags,
		`{"tags":`+serverTagNames(50)+`}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	for _, tag := range []string{"tag-0", "new"} {
		status, headers, body = computeVersionCall(t, instance, member, "2.26", http.MethodPut, tags+"/"+tag, "")

		requireNovaMessage(t, http.StatusBadRequest, "badRequest",
			"The number of tags exceeded the per-server limit 50", status, headers, body)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_tags.py#L52-L62
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_tags.py#L20-L93
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1235-L1239
func TestComputeServerTagsTargetsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	foreign, _ := bootSecondProjectServer(t, instance, "foreign-web")
	tags := "/servers/" + fixtureServerID + "/tags"

	for _, test := range []struct {
		method, path, body, rule string
	}{
		{http.MethodGet, "/servers/" + foreign + "/tags", "", "os_compute_api:os-server-tags:index"},
		{http.MethodPut, "/servers/" + foreign + "/tags", `{"tags":[]}`, "os_compute_api:os-server-tags:update_all"},
		{http.MethodDelete, "/servers/" + foreign + "/tags", "", "os_compute_api:os-server-tags:delete_all"},
		{http.MethodGet, "/servers/" + foreign + "/tags/a", "", "os_compute_api:os-server-tags:show"},
		{http.MethodPut, "/servers/" + foreign + "/tags/a", "", "os_compute_api:os-server-tags:update"},
		{http.MethodDelete, "/servers/" + foreign + "/tags/a", "", "os_compute_api:os-server-tags:delete"},
	} {
		t.Run("member "+test.method+" "+test.path, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, "2.26", test.method, test.path, test.body)

			requireNovaPolicyRefusal(t, test.rule, status, headers, body)
		})
	}

	status, _, body := computeVersionCall(t, instance, admin, "2.26", http.MethodPut,
		"/servers/"+foreign+"/tags/audited", "")
	require.Equal(t, http.StatusCreated, status, "%s", body)
	status, _, body = computeVersionCall(t, instance, admin, "2.26", http.MethodGet, "/servers/"+foreign+"/tags", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"tags":["audited"]}`, string(body))

	status, headers, body := computeVersionCall(t, instance, member, "2.26", http.MethodGet,
		"/servers/"+unmappedServerID+"/tags", "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"Instance "+unmappedServerID+" has no mapping to a cell.", status, headers, body)

	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodPost,
		"/servers/"+fixtureServerID+"/action", `{"shelve":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodGet, tags, "")
	assert.Equal(t, http.StatusOK, status, "%s", body)
	for _, test := range []struct {
		method, path, body, operation string
	}{
		{http.MethodPut, tags + "/a", "", "update tag"},
		{http.MethodPut, tags, `{"tags":["a"]}`, "update tags"},
		{http.MethodDelete, tags + "/a", "", "delete tag"},
		{http.MethodDelete, tags, "", "delete tags"},
	} {
		t.Run("shelved "+test.operation, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, "2.26", test.method, test.path, test.body)

			requireNovaMessage(t, http.StatusConflict, "conflictingRequest", "Cannot '"+test.operation+
				"' instance "+fixtureServerID+" while it is in vm_state shelved_offloaded", status, headers, body)
		})
	}

	status, _, body = computeVersionCall(t, instance, member, "2.26", http.MethodDelete,
		"/servers/"+fixtureServerID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, headers, body = computeVersionCall(t, instance, member, "2.26", http.MethodGet, tags, "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"Instance "+fixtureServerID+" could not be found.", status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L436-L437
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L286-L290
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1768-L1806
func TestComputeServerTagViewsAndFiltersWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	red := bootImageServer(t, clients.compute, "red", fixtureImageID)
	both := bootImageServer(t, clients.compute, "both", fixtureImageID)
	for serverID, tags := range map[string]string{
		fixtureServerID: `[]`, red: `["red"]`, both: `["red","blue"]`,
	} {
		status, _, body := computeVersionCall(t, instance, token, "2.26", http.MethodPut,
			"/servers/"+serverID+"/tags", `{"tags":`+tags+`}`)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}

	for _, test := range []struct {
		version string
		tagged  bool
	}{
		{"2.25", false},
		{"2.26", true},
	} {
		t.Run("views at "+test.version, func(t *testing.T) {
			status, _, showBody := computeVersionCall(t, instance, token, test.version, http.MethodGet,
				"/servers/"+both, "")
			require.Equal(t, http.StatusOK, status, "%s", showBody)
			status, _, updateBody := computeVersionCall(t, instance, token, test.version, http.MethodPut,
				"/servers/"+both, `{"server":{"name":"both"}}`)
			require.Equal(t, http.StatusOK, status, "%s", updateBody)
			status, _, listBody := computeVersionCall(t, instance, token, test.version, http.MethodGet,
				"/servers/detail", "")
			require.Equal(t, http.StatusOK, status, "%s", listBody)

			for _, fields := range append(listedServerFields(t, listBody),
				decodeComputeObject(t, showBody, "server"), decodeComputeObject(t, updateBody, "server")) {
				if !test.tagged {
					assert.NotContains(t, fields, "tags")
					continue
				}
				var id string
				require.NoError(t, json.Unmarshal(fields["id"], &id))
				switch id {
				case both:
					assert.JSONEq(t, `["blue","red"]`, string(fields["tags"]))
				case red:
					assert.JSONEq(t, `["red"]`, string(fields["tags"]))
				default:
					assert.JSONEq(t, `[]`, string(fields["tags"]))
				}
			}
		})
	}

	for _, test := range []struct {
		query string
		want  []string
	}{
		{"tags=red", []string{red, both}},
		{"tags=red,blue", []string{both}},
		{"tags-any=blue,green", []string{both}},
		{"not-tags=red,blue", []string{fixtureServerID, red}},
		{"not-tags-any=blue,green", []string{fixtureServerID, red}},
		{"tags=red&not-tags-any=blue", []string{red}},
		{"tags=red,", []string{}},
	} {
		t.Run(test.query, func(t *testing.T) {
			status, _, body := computeVersionCall(t, instance, token, "2.26", http.MethodGet,
				"/servers?"+test.query, "")

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.ElementsMatch(t, test.want, listedServerIDs(t, body))
		})
	}

	status, headers, body := computeVersionCall(t, instance, token, "2.25", http.MethodGet, "/servers?tags=unused", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotEmpty(t, listedServerIDs(t, body))
	status, headers, body = computeVersionCall(t, instance, token, "2.26", http.MethodGet, "/servers?tags-any=(", "")
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for query parameters tags-any. Value: (. '(' is not a 'regex'", status, headers, body)
}
