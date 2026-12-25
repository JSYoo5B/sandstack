package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L68-L195
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/flavors.py#L43-L75
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_extra_specs.py#L73-L84
func TestComputeFlavorExtraSpecsInFlavorViewsWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	domainToken := domainScopedComputeToken(t, instance)
	createWireFlavor(t, instance, admin, `{"flavor":{"name":"specced","id":"specced","ram":64,"vcpus":1,"disk":0}}`)
	status, _, body := flavorCall(t, instance, admin, "", http.MethodPost, "/flavors/specced/os-extra_specs",
		`{"extra_specs":{"hw:cpu_policy":"dedicated"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	show := func(token, version, path string) map[string]json.RawMessage {
		t.Helper()
		status, _, body := flavorCall(t, instance, token, version, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return decodeComputeObject(t, body, "flavor")
	}
	listed := func(token, version, path string) map[string]map[string]json.RawMessage {
		t.Helper()
		status, _, body := flavorCall(t, instance, token, version, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var decoded struct {
			Flavors []map[string]json.RawMessage `json:"flavors"`
		}
		require.NoError(t, json.Unmarshal(body, &decoded))
		byID := map[string]map[string]json.RawMessage{}
		for _, flavor := range decoded.Flavors {
			var id string
			require.NoError(t, json.Unmarshal(flavor["id"], &id))
			byID[id] = flavor
		}
		return byID
	}

	before := show(member, "2.60", "/flavors/specced")
	shown := show(member, "2.61", "/flavors/specced")
	refused, _, refusal := flavorCall(t, instance, domainToken, "2.61", http.MethodGet, "/flavors/specced", "")
	detailed := listed(member, "2.61", "/flavors/detail")
	basic := listed(member, "2.61", "/flavors")
	status, _, created := flavorCall(t, instance, admin, "2.61", http.MethodPost, "/flavors",
		`{"flavor":{"name":"fresh","id":"fresh","ram":64,"vcpus":1,"disk":0}}`)
	updateStatus, _, updated := flavorCall(t, instance, admin, "2.61", http.MethodPut, "/flavors/specced",
		`{"flavor":{"description":"pinned"}}`)

	assert.NotContains(t, before, "extra_specs")
	assert.JSONEq(t, `{"hw:cpu_policy":"dedicated"}`, string(shown["extra_specs"]))
	assert.Equal(t, http.StatusForbidden, refused, "%s", refusal)
	assert.JSONEq(t, `{"hw:cpu_policy":"dedicated"}`, string(detailed["specced"]["extra_specs"]))
	assert.JSONEq(t, `{}`, string(detailed["1"]["extra_specs"]))
	assert.NotContains(t, basic["specced"], "extra_specs")
	require.Equal(t, http.StatusOK, status, "%s", created)
	assert.JSONEq(t, `{}`, string(decodeComputeObject(t, created, "flavor")["extra_specs"]))
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	assert.JSONEq(t, `{"hw:cpu_policy":"dedicated"}`, string(decodeComputeObject(t, updated, "flavor")["extra_specs"]))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L528-L537
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L779-L785
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1303-L1316
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L439-L443
func TestComputeTrustedImageCertificatesWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	create := func(version, fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, version, http.MethodPost, "/servers",
			`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":"none"`+fields+`}}`)
	}
	tooMany := make([]string, 51)
	for i := range tooMany {
		tooMany[i] = strconv.Quote("cert-" + strconv.Itoa(i))
	}
	invalid := func(value, message string) string {
		return "Invalid input for field/attribute trusted_image_certificates. Value: " + value + ". " + message
	}
	tooManyRepr := "[" + strings.ReplaceAll(strings.Join(tooMany, ", "), `"`, "'") + "]"

	for _, test := range []struct {
		name    string
		version string
		fields  string
		message string
	}{
		{"before 2.63", "2.62", `,"trusted_image_certificates":["a"]`,
			"Invalid input for field/attribute server. Value: {'name': 'web', 'imageRef': '" + fixtureImageID +
				"', 'flavorRef': '1', 'networks': 'none', 'trusted_image_certificates': ['a']}. " +
				"Additional properties are not allowed ('trusted_image_certificates' was unexpected)"},
		{"empty list", "2.63", `,"trusted_image_certificates":[]`, invalid("[]", "[] should be non-empty")},
		{"empty ID", "2.63", `,"trusted_image_certificates":[""]`, "Invalid input for field/attribute 0. Value: . '' should be non-empty"},
		{"duplicate IDs", "2.63", `,"trusted_image_certificates":["a","a"]`, invalid("['a', 'a']", "['a', 'a'] has non-unique elements")},
		{"too many IDs", "2.63", `,"trusted_image_certificates":[` + strings.Join(tooMany, ",") + `]`, invalid(tooManyRepr, tooManyRepr+" is too long")},
		{"string", "2.63", `,"trusted_image_certificates":"a"`, invalid("a", "'a' is not of type 'array', 'null'")},
		{"numeric ID", "2.63", `,"trusted_image_certificates":[1]`, "Invalid input for field/attribute 0. Value: 1. 1 is not of type 'string'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := create(test.version, test.fields)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	status, _, body := create("2.63", `,"trusted_image_certificates":["cert-a","cert-b"]`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var serverID string
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &serverID))
	server := "/servers/" + serverID
	shownStatus, _, shown := computeVersionCall(t, instance, member, "2.63", http.MethodGet, server, "")
	_, _, older := computeVersionCall(t, instance, member, "2.62", http.MethodGet, server, "")
	_, _, fixture := computeVersionCall(t, instance, member, "2.63", http.MethodGet, "/servers/"+fixtureServerID, "")
	updateStatus, _, updated := computeVersionCall(t, instance, member, "2.63", http.MethodPut, server,
		`{"server":{"name":"renamed"}}`)

	assert.NotContains(t, decodeComputeObject(t, body, "server"), "trusted_image_certificates")
	require.Equal(t, http.StatusOK, shownStatus, "%s", shown)
	assert.JSONEq(t, `["cert-a","cert-b"]`, string(decodeComputeObject(t, shown, "server")["trusted_image_certificates"]))
	assert.NotContains(t, decodeComputeObject(t, older, "server"), "trusted_image_certificates")
	assert.JSONEq(t, `null`, string(decodeComputeObject(t, fixture, "server")["trusted_image_certificates"]))
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	assert.JSONEq(t, `["cert-a","cert-b"]`,
		string(decodeComputeObject(t, updated, "server")["trusted_image_certificates"]))

	for _, test := range []struct {
		name    string
		version string
		fields  string
		want    string
	}{
		{"keep", "2.63", "", `["cert-a","cert-b"]`},
		{"replace", "2.63", `,"trusted_image_certificates":["cert-c"]`, `["cert-c"]`},
		{"unset", "2.63", `,"trusted_image_certificates":null`, `null`},
	} {
		t.Run("rebuild "+test.name, func(t *testing.T) {
			status, _, body := computeVersionCall(t, instance, member, test.version, http.MethodPost,
				server+"/action", `{"rebuild":{"imageRef":"`+fixtureImageID+`"`+test.fields+`}}`)
			require.Equal(t, http.StatusAccepted, status, "%s", body)

			_, _, shown := computeVersionCall(t, instance, member, test.version, http.MethodGet, server, "")

			assert.JSONEq(t, test.want, string(decodeComputeObject(t, body, "server")["trusted_image_certificates"]))
			assert.JSONEq(t, test.want, string(decodeComputeObject(t, shown, "server")["trusted_image_certificates"]))
		})
	}

	status, headers, body := computeVersionCall(t, instance, member, "2.62", http.MethodPost, server+"/action",
		`{"rebuild":{"imageRef":"`+fixtureImageID+`","trusted_image_certificates":["a"]}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute rebuild. Value: {'imageRef': '"+fixtureImageID+
			"', 'trusted_image_certificates': ['a']}. Additional properties are not allowed ('trusted_image_certificates' was unexpected)", status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1743-L1752
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3880-L3893
func TestComputeTrustedImageCertificatesOnVolumeBackedServersWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	devices := func(volumeID string) string {
		return `"block_device_mapping_v2":[{"source_type":"volume","destination_type":"volume","uuid":"` +
			volumeID + `","boot_index":0}]`
	}
	refusedRoot := createBootableVolume(t, instance, clients.volume)
	status, headers, body := computeVersionCall(t, instance, member, "2.63", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"1","networks":"none",`+devices(refusedRoot)+
			`,"trusted_image_certificates":["cert-a"]}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Image certificate validation is not supported when booting from volume", status, headers, body)

	root := createBootableVolume(t, instance, clients.volume)
	status, _, body = computeVersionCall(t, instance, member, "2.63", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"1","networks":"none",`+devices(root)+`}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var serverID string
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &serverID))
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	rebuild := func(fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, "2.63", http.MethodPost, "/servers/"+serverID+"/action",
			`{"rebuild":{"imageRef":"`+fixtureImageID+`"`+fields+`}}`)
	}

	refusedStatus, refusedHeaders, refused := rebuild(`,"trusted_image_certificates":["cert-a"]`)
	unsetStatus, _, unset := rebuild(`,"trusted_image_certificates":null`)

	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Image certificate validation is not supported for volume-backed servers.",
		refusedStatus, refusedHeaders, refused)
	require.Equal(t, http.StatusAccepted, unsetStatus, "%s", unset)
	assert.JSONEq(t, `null`, string(decodeComputeObject(t, unset, "server")["trusted_image_certificates"]))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_groups.py#L60-L77
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L91-L131
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L216-L258
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance_group.py#L151-L160
func TestComputeServerGroupPolicyAndRulesWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	create := func(version, body string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, version, http.MethodPost, "/os-server-groups", body)
	}

	for _, test := range []struct {
		name    string
		body    string
		message string
	}{
		{"policies at 2.64", `{"server_group":{"name":"web","policies":["affinity"]}}`,
			"Invalid input for field/attribute server_group. Value: {'name': 'web', 'policies': ['affinity']}. " +
				"'policy' is a required property"},
		{"missing policy", `{"server_group":{"name":"web"}}`, "Invalid input for field/attribute server_group. Value: {'name': 'web'}. 'policy' is a required property"},
		{"unknown policy", `{"server_group":{"name":"web","policy":"spread"}}`,
			"Invalid input for field/attribute policy. Value: spread. 'spread' is not one of " +
				"['anti-affinity', 'affinity', 'soft-anti-affinity', 'soft-affinity']"},
		{"policy list", `{"server_group":{"name":"web","policy":["affinity"]}}`, "Invalid input for field/attribute policy. Value: ['affinity']. ['affinity'] is not of type 'string'"},
		{"unknown rule", `{"server_group":{"name":"web","policy":"anti-affinity","rules":{"spread":1}}}`,
			"Invalid input for field/attribute rules. Value: {'spread': 1}. " +
				"Additional properties are not allowed ('spread' was unexpected)"},
		{"zero limit", `{"server_group":{"name":"web","policy":"anti-affinity","rules":{"max_server_per_host":0}}}`,
			"Invalid input for field/attribute max_server_per_host. Value: 0. 0 is less than the minimum of 1"},
		{"negative string limit",
			`{"server_group":{"name":"web","policy":"anti-affinity","rules":{"max_server_per_host":"-1"}}}`,
			"Invalid input for field/attribute max_server_per_host. Value: -1. '-1' does not match '^[0-9]*$'"},
		{"rules on affinity", `{"server_group":{"name":"web","policy":"affinity","rules":{"max_server_per_host":2}}}`,
			"Only anti-affinity policy supports rules."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := create("2.64", test.body)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}
	status, headers, body := create("2.63", `{"server_group":{"name":"web","policy":"affinity"}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute server_group. Value: {'name': 'web', 'policy': 'affinity'}. "+
			"'policies' is a required property", status, headers, body)

	status, _, limited := create("2.64",
		`{"server_group":{"name":"limited","policy":"anti-affinity","rules":{"max_server_per_host":"2"}}}`)
	require.Equal(t, http.StatusOK, status, "%s", limited)
	status, _, plain := create("2.64", `{"server_group":{"name":"plain","policy":"soft-affinity","rules":{}}}`)
	require.Equal(t, http.StatusOK, status, "%s", plain)
	var group struct {
		ID     string `json:"id"`
		UserID string `json:"user_id"`
	}
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, limited, "server_group")["id"], &group.ID))
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, limited, "server_group")["user_id"], &group.UserID))
	_, _, legacy := computeVersionCall(t, instance, member, "2.63", http.MethodGet, "/os-server-groups/"+group.ID, "")
	_, _, current := computeVersionCall(t, instance, member, "2.64", http.MethodGet, "/os-server-groups/"+group.ID, "")

	expected := `{"server_group":{"id":"` + group.ID + `","name":"limited","policy":"anti-affinity",` +
		`"rules":{"max_server_per_host":2},"members":[],"project_id":"` + projectID + `","user_id":"` +
		group.UserID + `"}}`
	assert.JSONEq(t, expected, string(limited))
	assert.JSONEq(t, expected, string(current))
	assert.JSONEq(t, `{"server_group":{"id":"`+group.ID+`","name":"limited","policies":["anti-affinity"],`+
		`"members":[],"metadata":{},"project_id":"`+projectID+`","user_id":"`+group.UserID+`"}}`, string(legacy))
	assert.JSONEq(t, `{}`, string(decodeComputeObject(t, plain, "server_group")["rules"]))
	assert.JSONEq(t, `"soft-affinity"`, string(decodeComputeObject(t, plain, "server_group")["policy"]))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L713-L718
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L245-L257
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1608-L1631
func TestComputeServerListChangesBeforeWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	list := func(version, query string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, version, http.MethodGet, "/servers/detail?"+query, "")
	}

	for _, test := range []struct {
		name    string
		version string
		query   string
		message string
	}{
		{"malformed", "2.66", "changes-before=bad",
			"Invalid input for query parameters changes-before. Value: bad. 'bad' is not a 'date-time'"},
		{"before the since checkpoint", "2.66",
			"changes-since=2001-01-01T00:00:00Z&changes-before=2000-01-01T00:00:00Z",
			"The value of changes-since must be less than or equal to changes-before."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := list(test.version, test.query)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	for _, test := range []struct {
		name  string
		query string
		want  []string
	}{
		{"future", "changes-before=2999-01-01T00:00:00Z", []string{fixtureServerID}},
		{"past", "changes-before=2000-01-01T00:00:00Z", []string{}},
		{"window", "changes-since=2000-01-01T00:00:00Z&changes-before=2999-01-01T00:00:00Z",
			[]string{fixtureServerID}},
		{"equal bounds", "changes-since=2000-01-01T00:00:00Z&changes-before=2000-01-01T00:00:00Z", []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := list("2.66", test.query)

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.Equal(t, test.want, listedServerIDs(t, body))
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/instance_actions.py#L40-L44
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L96-L112
func TestComputeInstanceActionChangesBeforeWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	actions := "/servers/" + fixtureServerID + "/os-instance-actions"
	list := func(version, query string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, version, http.MethodGet, actions+"?"+query, "")
	}
	status, _, body := list("2.66", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var all wireInstanceActions
	require.NoError(t, json.Unmarshal(body, &all))
	require.NotEmpty(t, all.Actions)

	for _, test := range []struct {
		name    string
		version string
		query   string
		message string
	}{
		{"before 2.66", "2.65", "changes-before=2999-01-01T00:00:00Z",
			"Additional properties are not allowed ('changes-before' was unexpected)"},
		{"malformed", "2.66", "changes-before=bad",
			"Invalid input for query parameters changes-before. Value: bad. 'bad' is not a 'date-time'"},
		{"repeated", "2.66", "changes-before=2999-01-01T00:00:00Z&changes-before=2999-01-01T00:00:00Z",
			"Invalid input for query parameters changes-before. Value: ['2999-01-01T00:00:00Z', " +
				"'2999-01-01T00:00:00Z']. ['2999-01-01T00:00:00Z', '2999-01-01T00:00:00Z'] is too long"},
		{"before the since checkpoint", "2.66",
			"changes-since=2001-01-01T00:00:00Z&changes-before=2000-01-01T00:00:00Z",
			"The value of changes-since must be less than or equal to changes-before."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := list(test.version, test.query)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	for _, test := range []struct {
		name  string
		query string
		want  []string
	}{
		{"future", "changes-before=2999-01-01T00:00:00Z", requestIDs(all.Actions)},
		{"past", "changes-before=2000-01-01T00:00:00Z", []string{}},
		{"window", "changes-since=2000-01-01T00:00:00Z&changes-before=2999-01-01T00:00:00Z", requestIDs(all.Actions)},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := list("2.66", test.query)
			require.Equal(t, http.StatusOK, status, "%s", body)

			var listed wireInstanceActions
			require.NoError(t, json.Unmarshal(body, &listed))

			assert.Equal(t, test.want, requestIDs(listed.Actions))
		})
	}
}

func createComputeVolumeType(t *testing.T, instance *httptest.Server, name string, public bool) string {
	t.Helper()
	admin := issueAdminToken(t, instance, "")
	require.NotNil(t, admin.Project)
	status, _, body := request(t, instance, http.MethodPost, volumePath+"/"+admin.Project.ID+"/types",
		`{"volume_type":{"name":"`+name+`","os-volume-type-access:is_public":`+strconv.FormatBool(public)+`}}`,
		map[string]string{"X-Auth-Token": admin.ID})
	require.Equal(t, http.StatusOK, status, "%s", body)
	var id string
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "volume_type")["id"], &id))
	return id
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L402-L406
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L210-L220
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1964-L2030
func TestComputeBlockDeviceVolumeTypeWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	goldID := createComputeVolumeType(t, instance, "gold", true)
	createComputeVolumeType(t, instance, "hidden", false)
	existing := createBootableVolume(t, instance, clients.volume)
	create := func(version, fields, device string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, version, http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"1","networks":"none"`+fields+
				`,"block_device_mapping_v2":[`+device+`]}}`)
	}
	imageVolume := func(volumeType string) string {
		return `{"source_type":"image","destination_type":"volume","uuid":"` + fixtureImageID +
			`","boot_index":0,"volume_size":1,"volume_type":` + volumeType + `}`
	}

	for _, test := range []struct {
		name    string
		version string
		fields  string
		device  string
		message string
	}{
		{"before 2.67", "2.66", "", imageVolume(`"gold"`), "Invalid input for field/attribute 0. Value: {'source_type': 'image', " +
			"'destination_type': 'volume', 'uuid': '" + fixtureImageID + "', 'boot_index': 0, 'volume_size': 1, " +
			"'volume_type': 'gold'}. Additional properties are not allowed ('volume_type' was unexpected)"},
		{"too long", "2.67", "", imageVolume(`"` + strings.Repeat("t", 256) + `"`),
			"Invalid input for field/attribute volume_type. Value: " + strings.Repeat("t", 256) + ". '" + strings.Repeat("t", 256) +
				"' is too long"},
		{"number", "2.67", "", imageVolume(`1`),
			"Invalid input for field/attribute volume_type. Value: 1. 1 is not of type 'string', 'null'"},
		{"existing volume", "2.67", "", `{"source_type":"volume","destination_type":"volume","uuid":"` + existing +
			`","boot_index":0,"volume_type":"gold"}`,
			"Block Device Mapping is Invalid: Specifying volume type to existing volume is not supported."},
		{"local destination", "2.67", `,"imageRef":"` + fixtureImageID + `"`, `{"source_type":"image",` +
			`"destination_type":"local","uuid":"` + fixtureImageID + `","boot_index":0,"volume_type":"gold"}`,
			"Block Device Mapping is Invalid: Specifying a volume_type with destination_type=local is not supported."},
		{"unknown type", "2.67", "", imageVolume(`"missing"`), "Volume type missing could not be found."},
		{"private type", "2.67", "", imageVolume(`"hidden"`), "Volume type hidden could not be found."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := create(test.version, test.fields, test.device)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	for _, test := range []struct {
		name       string
		volumeType string
		want       string
	}{
		{"by name", `"gold"`, "gold"},
		{"by ID", `"` + goldID + `"`, "gold"},
		{"empty", `""`, "standard"},
		{"null", `null`, "standard"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := create("2.67", "", imageVolume(test.volumeType))
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			var serverID string
			require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &serverID))
			waitForServer(t, clients.compute, serverID, "ACTIVE")

			server, err := servers.Get(t.Context(), clients.compute, serverID).Extract()
			require.NoError(t, err)
			require.Len(t, server.AttachedVolumes, 1)
			root, err := volumes.Get(t.Context(), clients.volume, server.AttachedVolumes[0].ID).Extract()
			require.NoError(t, err)

			assert.Equal(t, test.want, root.VolumeType)
		})
	}
}
