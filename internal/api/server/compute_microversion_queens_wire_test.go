package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L325-L337
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L767-L768
func TestComputeCreateServerTagsWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	create := func(version, fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, version, http.MethodPost, "/servers",
			`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"1","networks":"none"`+fields+`}}`)
	}
	tooMany := make([]string, 51)
	for i := range tooMany {
		tooMany[i] = strconv.Quote("t" + strconv.Itoa(i))
	}

	tooManyRepr := "[" + strings.ReplaceAll(strings.Join(tooMany, ", "), `"`, "'") + "]"

	for _, test := range []struct {
		name    string
		version string
		fields  string
		message string
	}{
		{"tags before 2.52", "2.51", `,"tags":["web"]`, "Invalid input for field/attribute server. Value: {'name': 'web', 'imageRef': '" + fixtureImageID +
			"', 'flavorRef': '1', 'networks': 'none', 'tags': ['web']}. Additional properties are not allowed ('tags' was unexpected)"},
		{"tag with slash", "2.52", `,"tags":["a/b"]`, "Invalid input for field/attribute 0. Value: a/b. 'a/b' does not match '^[^,/]*$'"},
		{"tag with comma", "2.52", `,"tags":["a,b"]`, "Invalid input for field/attribute 0. Value: a,b. 'a,b' does not match '^[^,/]*$'"},
		{"empty tag", "2.52", `,"tags":[""]`, "Invalid input for field/attribute 0. Value: . '' should be non-empty"},
		{"tag too long", "2.52", `,"tags":["` + strings.Repeat("t", 61) + `"]`, "Invalid input for field/attribute 0. Value: " + strings.Repeat("t", 61) +
			". '" + strings.Repeat("t", 61) + "' is too long"},
		{"too many tags", "2.52", `,"tags":[` + strings.Join(tooMany, ",") + `]`, "Invalid input for field/attribute tags. Value: " + tooManyRepr + ". " + tooManyRepr + " is too long"},
		{"tags object", "2.52", `,"tags":{"web":1}`, "Invalid input for field/attribute tags. Value: {'web': 1}. {'web': 1} is not of type 'array'"},
		{"null tags", "2.52", `,"tags":null`, "Invalid input for field/attribute tags. Value: None. None is not of type 'array'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := create(test.version, test.fields)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	status, _, body := create("2.52", `,"tags":["web","db","web"]`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var serverID string
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &serverID))
	created := decodeComputeObject(t, body, "server")

	status, _, shown := computeVersionCall(t, instance, member, "2.52", http.MethodGet, "/servers/"+serverID, "")
	tagStatus, _, tags := computeVersionCall(t, instance, member, "2.52", http.MethodGet,
		"/servers/"+serverID+"/tags", "")

	assert.NotContains(t, created, "tags")
	require.Equal(t, http.StatusOK, status, "%s", shown)
	assert.JSONEq(t, `["db","web"]`, string(decodeComputeObject(t, shown, "server")["tags"]))
	require.Equal(t, http.StatusOK, tagStatus, "%s", tags)
	assert.JSONEq(t, `{"tags":["db","web"]}`, string(tags))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L440-L453
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1291-L1301
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1355-L1419
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3833-L3849
func TestComputeRebuildKeyPairAndUserDataWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	server := "/servers/" + fixtureServerID
	status, _, body := computeVersionCall(t, instance, member, "2.2", http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"deploy","public_key":"`+novaImportedKey+`"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	rebuild := func(version, fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, version, http.MethodPost, server+"/action",
			`{"rebuild":{"imageRef":"`+fixtureImageID+`"`+fields+`}}`)
	}

	for _, test := range []struct {
		name    string
		version string
		fields  string
		message string
	}{
		{"key name before 2.54", "2.53", `,"key_name":"deploy"`,
			"Invalid input for field/attribute rebuild. Value: {'imageRef': '" + fixtureImageID +
				"', 'key_name': 'deploy'}. Additional properties are not allowed ('key_name' was unexpected)"},
		{"empty key name", "2.54", `,"key_name":""`, "Invalid input for field/attribute key_name. Value: . '' is not valid under any of the given schemas"},
		{"numeric key name", "2.54", `,"key_name":1`, "Invalid input for field/attribute key_name. Value: 1. 1 is not valid under any of the given schemas"},
		{"unknown key name", "2.54", `,"key_name":"missing"`, "Invalid key_name provided."},
		{"user data before 2.57", "2.56", `,"user_data":"aGVsbG8="`,
			"Invalid input for field/attribute rebuild. Value: {'imageRef': '" + fixtureImageID +
				"', 'user_data': 'aGVsbG8='}. Additional properties are not allowed ('user_data' was unexpected)"},
		{"user data not base64", "2.57", `,"user_data":"not base64!"`, "Invalid input for field/attribute user_data. Value: not base64!. 'not base64!' is not a 'base64'"},
		{"personality at 2.57", "2.57", `,"personality":[]`,
			"Invalid input for field/attribute rebuild. Value: {'imageRef': '" + fixtureImageID +
				"', 'personality': []}. Additional properties are not allowed ('personality' was unexpected)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := rebuild(test.version, test.fields)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	for _, test := range []struct {
		name     string
		version  string
		fields   string
		keyName  string
		userData string
		shown    string
	}{
		{"view at 2.53", "2.53", "", "", "", `null`},
		{"set key name", "2.54", `,"key_name":"deploy"`, `"deploy"`, "", `"deploy"`},
		{"keep key name", "2.56", "", `"deploy"`, "", `"deploy"`},
		{"set user data", "2.57", `,"user_data":"aGVsbG8="`, `"deploy"`, `"aGVsbG8="`, `"deploy"`},
		{"keep user data", "2.57", "", `"deploy"`, `"aGVsbG8="`, `"deploy"`},
		{"clear key name and user data", "2.57", `,"key_name":null,"user_data":null`, `null`, `null`, `null`},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := rebuild(test.version, test.fields)
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			rebuilt := decodeComputeObject(t, body, "server")

			status, _, shown := computeVersionCall(t, instance, member, test.version, http.MethodGet, server, "")

			if test.keyName == "" {
				assert.NotContains(t, rebuilt, "key_name")
			} else {
				assert.JSONEq(t, test.keyName, string(rebuilt["key_name"]))
			}
			if test.userData == "" {
				assert.NotContains(t, rebuilt, "user_data")
			} else {
				assert.JSONEq(t, test.userData, string(rebuilt["user_data"]))
			}
			require.Equal(t, http.StatusOK, status, "%s", shown)
			assert.JSONEq(t, test.shown, string(decodeComputeObject(t, shown, "server")["key_name"]))
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L335-L337
func TestComputeCreatePersonalityRemovedWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	for _, test := range []struct {
		version string
		message string
	}{
		{"2.57", "Invalid input for field/attribute server. Value: {'name': 'web', 'imageRef': '" + fixtureImageID +
			"', 'flavorRef': '1', 'networks': 'none', 'personality': []}. Additional properties are not allowed ('personality' was unexpected)"},
	} {
		t.Run(test.version, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, test.version, http.MethodPost,
				"/servers", `{"server":{"name":"web","imageRef":"`+fixtureImageID+
					`","flavorRef":"1","networks":"none","personality":[]}}`)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L30-L61
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L37-L46
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_classes.py#L39-L45
func TestComputePersonalityQuotasRemovedWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	setV257 := `"cores":20,"instances":10,"key_pairs":100,"metadata_items":128,"ram":51200,` +
		`"server_group_members":10,"server_groups":10`

	for _, test := range []struct {
		version  string
		set      string
		class    string
		personal bool
	}{
		{"2.56", novaQuotaSetV236, `"cores":20,"injected_file_content_bytes":10240,"injected_file_path_bytes":255,` +
			`"injected_files":5,"instances":10,"key_pairs":100,"metadata_items":128,"ram":51200,` +
			`"server_group_members":10,"server_groups":10`, true},
		{"2.57", setV257, setV257, false},
	} {
		t.Run(test.version, func(t *testing.T) {
			setStatus, _, set := quotaCall(t, instance, admin, http.MethodGet, "/os-quota-sets/"+projectID, "",
				test.version)
			classStatus, _, class := quotaCall(t, instance, admin, http.MethodGet, "/os-quota-class-sets/gold", "",
				test.version)
			limitStatus, _, limits := computeVersionCall(t, instance, member, test.version, http.MethodGet,
				"/limits", "")

			requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+test.set+`}}`, setStatus, set)
			requireQuotaBody(t, `{"quota_class_set":{"id":"gold",`+test.class+`}}`, classStatus, class)
			require.Equal(t, http.StatusOK, limitStatus, "%s", limits)
			for _, key := range []string{`"maxPersonality":5`, `"maxPersonalitySize":10240`} {
				if test.personal {
					assert.Contains(t, string(limits), key)
				} else {
					assert.NotContains(t, string(limits), strings.Split(key, ":")[0])
				}
			}
		})
	}

	for _, resource := range []string{"injected_files", "injected_file_content_bytes", "injected_file_path_bytes"} {
		for _, path := range []string{"/os-quota-sets/" + projectID, "/os-quota-class-sets/gold"} {
			envelope := "quota_set"
			if strings.Contains(path, "class") {
				envelope = "quota_class_set"
			}
			t.Run(resource+" "+envelope, func(t *testing.T) {
				payload := `{"` + envelope + `":{"` + resource + `":1}}`
				status, _, body := quotaCall(t, instance, admin, http.MethodPut, path, payload, "2.56")
				require.Equal(t, http.StatusOK, status, "%s", body)

				status, headers, body := quotaCall(t, instance, admin, http.MethodPut, path, payload, "2.57")

				requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
				assert.Contains(t, string(body),
					"Additional properties are not allowed ('"+resource+"' was unexpected)")
			})
		}
	}
}

type wireInstanceAction struct {
	RequestID string  `json:"request_id"`
	StartTime string  `json:"start_time"`
	UpdatedAt *string `json:"updated_at"`
}

type wireInstanceActions struct {
	Actions []wireInstanceAction `json:"instanceActions"`
	Links   []struct {
		Rel  string `json:"rel"`
		Href string `json:"href"`
	} `json:"links"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L82-L165
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/instance_actions.py#L26-L38
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3896-L3928
func TestComputeInstanceActionPagingWire(t *testing.T) {
	instance := startServer(t, "")
	compute := newBootClients(t, instance).compute
	member := compute.ProviderClient.Token()
	server := "/servers/" + fixtureServerID
	actions := server + "/os-instance-actions"
	for _, action := range []string{"os-stop", "os-start", "lock"} {
		status, _, body := computeVersionCall(t, instance, member, "2.58", http.MethodPost, server+"/action",
			`{"`+action+`":null}`)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		if action == "os-stop" {
			waitForServer(t, compute, fixtureServerID, "SHUTOFF")
		}
	}
	list := func(version, query string) (int, http.Header, wireInstanceActions, []byte) {
		t.Helper()
		status, headers, body := computeVersionCall(t, instance, member, version, http.MethodGet,
			actions+query, "")
		var decoded wireInstanceActions
		if status == http.StatusOK {
			require.NoError(t, json.Unmarshal(body, &decoded), "%s", body)
		}
		return status, headers, decoded, body
	}
	status, _, all, body := list("2.58", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	require.GreaterOrEqual(t, len(all.Actions), 3)
	newest, second := all.Actions[0].RequestID, all.Actions[1].RequestID

	for _, test := range []struct {
		name     string
		version  string
		query    string
		requests []string
		next     string
	}{
		{"query ignored before 2.58", "2.57", "?limit=1&marker=missing&other=1", requestIDs(all.Actions), ""},
		{"limit", "2.58", "?limit=1", []string{newest}, "limit=1&marker=" + newest},
		{"marker", "2.58", "?limit=1&marker=" + newest, []string{second}, "limit=1&marker=" + second},
		{"marker without limit", "2.58", "?marker=" + newest, requestIDs(all.Actions[1:]), ""},
		{"zero limit", "2.58", "?limit=0", []string{}, ""},
		{"changes since the past", "2.58", "?changes-since=2000-01-01T00:00:00Z", requestIDs(all.Actions), ""},
		{"changes since a time without an offset", "2.58", "?changes-since=2000-01-01T00:00:00", requestIDs(all.Actions), ""},
		{"changes since the future", "2.58", "?changes-since=2999-01-01T00:00:00Z", []string{}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, listed, body := list(test.version, test.query)

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.Equal(t, test.requests, requestIDs(listed.Actions))
			if test.next == "" {
				assert.NotContains(t, string(body), `"links"`)
				return
			}
			require.Len(t, listed.Links, 1)
			assert.Equal(t, "next", listed.Links[0].Rel)
			next, err := url.Parse(listed.Links[0].Href)
			require.NoError(t, err)
			assert.True(t, strings.HasSuffix(next.Path, actions), next.Path)
			assert.Equal(t, test.next, next.RawQuery)
		})
	}

	for _, test := range []struct {
		name    string
		query   string
		message string
	}{
		{"unknown parameter", "?other=1", "Additional properties are not allowed ('other' was unexpected)"},
		{"unknown parameters", "?b=1&a=1", "Additional properties are not allowed ('b', 'a' were unexpected)"},
		{"repeated limit", "?limit=1&limit=2",
			"Invalid input for query parameters limit. Value: ['1', '2']. ['1', '2'] is too long"},
		{"negative limit", "?limit=-1",
			"Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'"},
		{"empty limit", "?limit=", "Invalid input for query parameters limit. Value: . '' should be non-empty"},
		{"invalid changes-since", "?changes-since=yesterday",
			"Invalid input for query parameters changes-since. Value: yesterday. 'yesterday' is not a 'date-time'"},
		{"unknown marker", "?marker=missing", "Marker None could not be found."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, _, body := list("2.58", test.query)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	for _, test := range []struct {
		version string
		updated bool
	}{
		{"2.57", false},
		{"2.58", true},
	} {
		t.Run("updated_at "+test.version, func(t *testing.T) {
			_, _, listed, body := list(test.version, "")
			showStatus, _, shown := computeVersionCall(t, instance, member, test.version, http.MethodGet,
				actions+"/"+newest, "")

			require.Equal(t, http.StatusOK, showStatus, "%s", shown)
			action := decodeComputeObject(t, shown, "instanceAction")
			if !test.updated {
				assert.NotContains(t, string(body), "updated_at")
				assert.NotContains(t, action, "updated_at")
				return
			}
			require.NotNil(t, listed.Actions[0].UpdatedAt)
			assert.Equal(t, listed.Actions[0].StartTime, *listed.Actions[0].UpdatedAt)
			assert.JSONEq(t, string(action["start_time"]), string(action["updated_at"]))
		})
	}
}

func requestIDs(actions []wireInstanceAction) []string {
	ids := make([]string, len(actions))
	for i, action := range actions {
		ids[i] = action.RequestID
	}
	return ids
}
