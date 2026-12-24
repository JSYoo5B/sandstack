package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	emptyGroupList        = `{"groups":[]}`
	absentGroupID         = "0b6ad7e4-3a87-4c9f-9a1e-6f3c2d1b5e70"
	absentGroupSnapshotID = "4e2c9b17-8d3f-4a65-b0c1-7a9e5f2d3c48"
	groupWebobBadRequest  = "The server could not comply with the request since " +
		"it is either malformed or otherwise incorrect."
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L210-L225
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/groups.py#L55-L183
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7420-L7430
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L983-L984
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
func TestVolumeGroupsByMicroversionWire(t *testing.T) {
	wire := newGroupWire(t)
	missing := groupFault(t, http.StatusNotFound, "itemNotFound", "Group missing-id could not be found.")

	for _, test := range []struct {
		version string
		list    string
		code    int
		show    string
	}{
		{version: "", list: groupGenericNotFound, code: http.StatusNotFound, show: groupGenericNotFound},
		{version: "3.12", list: groupGenericNotFound, code: http.StatusNotFound, show: groupGenericNotFound},
		{version: "3.13", list: emptyGroupList, code: http.StatusOK, show: missing},
		{version: "latest", list: emptyGroupList, code: http.StatusOK, show: missing},
	} {
		t.Run(test.version, func(t *testing.T) {
			listCode, headers, listed := wire.call(http.MethodGet, "/groups", test.version, "")
			detailCode, _, detailed := wire.call(http.MethodGet, "/groups/detail", test.version, "")
			showCode, _, shown := wire.call(http.MethodGet, "/groups/missing-id", test.version, "")
			updateCode, _, updated := wire.call(http.MethodPut, "/groups/missing-id", test.version,
				`{"group":{"name":"renamed"}}`)

			requireJSON(t, headers)
			assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
			assert.Equal(t, test.code, listCode)
			assert.JSONEq(t, test.list, string(listed))
			assert.Equal(t, test.code, detailCode)
			assert.JSONEq(t, test.list, string(detailed))
			assert.Equal(t, http.StatusNotFound, showCode)
			assert.JSONEq(t, test.show, string(shown))
			assert.Equal(t, http.StatusNotFound, updateCode)
			assert.JSONEq(t, test.show, string(updated))
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/groups.py#L148-L183
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L63-L188
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L455-L504
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/resource_filters.json#L1-L20
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2960-L3016
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3186-L3225
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7452-L7508
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7807-L7830
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L115-L128
func TestVolumeGroupListQueryWire(t *testing.T) {
	wire := newGroupWire(t)
	badRequest := func(message string) string { return groupFault(t, http.StatusBadRequest, "badRequest", message) }
	missingMarker := groupFault(t, http.StatusNotFound, "itemNotFound", "Group m1 could not be found.")

	for _, test := range []struct {
		name    string
		version string
		query   string
		status  int
		body    string
	}{
		{"unknown column empties the list", "3.13", "foo=bar&marker=m1&sort=bogus", http.StatusOK, emptyGroupList},
		{"metadata empties the list", "3.13", "metadata=x&marker=m1", http.StatusOK, emptyGroupList},
		{"list_volume is not a filter", "3.25", "list_volume=true&marker=m1", http.StatusNotFound, missingMarker},
		{"marker", "3.13", "marker=m1&status=available", http.StatusNotFound, missingMarker},
		{"host and backend level", "3.13", "host=h&backend_match_level=pool&marker=m1",
			http.StatusNotFound, missingMarker},
		{"limit", "3.13", "limit=x", http.StatusBadRequest, badRequest("limit param must be an integer")},
		{"offset", "3.13", "offset=-1", http.StatusBadRequest, badRequest("offset must be >= 0")},
		{"sort direction before filters", "3.13", "foo=bar&sort=name:up", http.StatusBadRequest,
			badRequest("Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.")},
		{"sort key", "3.13", "sort=bogus", http.StatusBadRequest, badRequest("Invalid input received: Invalid sort key")},
		{"configured filter", "3.31", "name=g&list_volume=true&all_tenants=1", http.StatusOK, emptyGroupList},
		{"unconfigured filter", "3.31", "status=available&foo=bar", http.StatusBadRequest,
			badRequest("Invalid filters status,foo are found in query options.")},
		{"with_count is a filter", "3.44", "with_count=true", http.StatusBadRequest,
			badRequest("Invalid filters with_count are found in query options.")},
		{"with_count stays a filter", "3.47", "with_count=true", http.StatusBadRequest,
			badRequest("Invalid filters with_count are found in query options.")},
		{"like filter stays unconfigured", "3.34", "name~=g", http.StatusBadRequest,
			badRequest("Invalid filters name~ are found in query options.")},
		{"marker after filters", "3.31", "name=g&marker=m1", http.StatusNotFound, missingMarker},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, path := range []string{"/groups", "/groups/detail"} {
				status, _, body := wire.call(http.MethodGet, path+"?"+test.query, test.version, "")

				assert.Equal(t, test.status, status, path)
				assert.JSONEq(t, test.body, string(body), path)
			}
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/groups.py#L48-L53
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/groups.py#L185-L223
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/group/api.py#L109-L131
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/group_types.py#L141-L164
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L4922-L4970
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L366-L415
func TestVolumeGroupCreateCannotSucceedWire(t *testing.T) {
	wire := newGroupWire(t)
	reservedID, _ := listedGroupType(t, wire)["id"].(string)
	reserved := groupFault(t, http.StatusBadRequest, "badRequest", "Group_type "+reservedID+
		" is reserved for migrating CGs to groups. Migrated group can only be operated by CG APIs.")
	notFound := func(message string) string { return groupFault(t, http.StatusNotFound, "itemNotFound", message) }
	missingVolumeType := "2c8e4f6a-1b3d-4e5f-8a7b-9c0d1e2f3a4b"

	for _, test := range []struct {
		name   string
		body   string
		status int
		want   string
	}{
		{"reserved type by name", `{"group":{"group_type":"default_cgsnapshot_type","volume_types":["missing"]}}`,
			http.StatusBadRequest, reserved},
		{"reserved type by ID", `{"group":{"group_type":"` + reservedID + `","volume_types":["standard"]}}`,
			http.StatusBadRequest, reserved},
		{"group type name", `{"group":{"group_type":"gold","volume_types":["missing"]}}`,
			http.StatusNotFound, notFound("Group type with name gold could not be found.")},
		{"volume type name before group type ID", `{"group":{"group_type":"` + absentGroupID +
			`","volume_types":["standard","missing"]}}`,
			http.StatusNotFound, notFound("Volume type with name missing could not be found.")},
		{"volume type ID", `{"group":{"group_type":"` + absentGroupID + `","volume_types":["` +
			missingVolumeType + `"]}}`,
			http.StatusNotFound, notFound("Volume type " + missingVolumeType + " could not be found.")},
		{"group type ID", `{"group":{"group_type":"` + absentGroupID +
			`","volume_types":["standard","__DEFAULT__"],"availability_zone":"elsewhere"}}`,
			http.StatusNotFound, notFound("Group type " + absentGroupID + " could not be found.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := wire.call(http.MethodPost, "/groups", "3.13", test.body)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}

	status, _, listed := wire.call(http.MethodGet, "/groups/detail", "3.13", "")
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, emptyGroupList, string(listed))
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/groups.py#L23-L130
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L296-L311
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L458
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
func TestVolumeGroupCreateAndUpdateSchemaWire(t *testing.T) {
	wire := newGroupWire(t)

	for _, test := range []struct {
		name    string
		method  string
		version string
		body    string
		status  int
		message string
	}{
		{"create before 3.13", http.MethodPost, "3.12", `{"group":{}}`, http.StatusNotFound, ""},
		{"missing volume types", http.MethodPost, "3.13", `{"group":{"group_type":"g"}}`, http.StatusBadRequest,
			"Invalid input for field/attribute group. Value: {'group_type': 'g'}. 'volume_types' is a required property"},
		{"empty volume types", http.MethodPost, "3.13", `{"group":{"group_type":"g","volume_types":[]}}`,
			http.StatusBadRequest, "Invalid input for field/attribute volume_types. Value: []. [] should be non-empty"},
		{"repeated volume type", http.MethodPost, "3.13", `{"group":{"group_type":"g","volume_types":["a","a"]}}`,
			http.StatusBadRequest,
			"Invalid input for field/attribute volume_types. Value: ['a', 'a']. ['a', 'a'] has non-unique elements"},
		{"volume type item", http.MethodPost, "3.13", `{"group":{"group_type":"g","volume_types":[1]}}`,
			http.StatusBadRequest, "Invalid input for field/attribute 0. Value: 1. 1 is not of type 'string'"},
		{"blank group type", http.MethodPost, "3.13", `{"group":{"group_type":" ","volume_types":["a"]}}`,
			http.StatusBadRequest, "Invalid input for field/attribute group_type. Value:  . ' ' is not a 'group_type'"},
		{"empty zone", http.MethodPost, "3.13",
			`{"group":{"group_type":"g","volume_types":["a"],"availability_zone":""}}`,
			http.StatusBadRequest, "The 'availability_zone' can not be None."},
		{"blank zone", http.MethodPost, "3.13",
			`{"group":{"group_type":"g","volume_types":["a"],"availability_zone":" "}}`,
			http.StatusBadRequest, "Invalid input received: availability_zone has 0 characters, less than 1."},
		{"unexpected field", http.MethodPost, "3.13", `{"group":{"group_type":"g","volume_types":["a"],"size":1}}`,
			http.StatusBadRequest, "Invalid input for field/attribute group. Value: {'group_type': 'g', " +
				"'volume_types': ['a'], 'size': 1}. Additional properties are not allowed ('size' was unexpected)"},
		{"update before 3.13", http.MethodPut, "3.12", `{"group":{}}`, http.StatusNotFound, ""},
		{"update without a change", http.MethodPut, "3.13", `{"group":{}}`, http.StatusBadRequest,
			"Invalid input for field/attribute group. Value: {}. {} is not valid under any of the given schemas"},
		{"update volume list type", http.MethodPut, "3.13", `{"group":{"add_volumes":["v"]}}`, http.StatusBadRequest,
			"Invalid input for field/attribute add_volumes. Value: ['v']. ['v'] is not of type 'string', 'null'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := "/groups"
			if test.method == http.MethodPut {
				path = "/groups/" + absentGroupID
			}

			status, _, body := wire.call(test.method, path, test.version, test.body)

			assert.Equal(t, test.status, status)
			if test.status == http.StatusNotFound {
				assert.JSONEq(t, groupGenericNotFound, string(body))
				return
			}
			assert.JSONEq(t, groupFault(t, test.status, "badRequest", test.message), string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L214-L225
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/groups.py#L70-L136
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/groups.py#L225-L280
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/groups.py#L339-L421
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L565-L617
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L852-L870
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L968-L1010
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L278-L294
func TestVolumeGroupActionsWire(t *testing.T) {
	wire := newGroupWire(t)
	member := "/groups/" + absentGroupID + "/action"
	missingGroup := groupFault(t, http.StatusNotFound, "itemNotFound", "Group "+absentGroupID+" could not be found.")
	badRequest := func(message string) string { return groupFault(t, http.StatusBadRequest, "badRequest", message) }

	for _, test := range []struct {
		name    string
		path    string
		version string
		body    string
		status  int
		want    string
	}{
		{"malformed body", member, "3.0", `{"delete":`, http.StatusBadRequest, badRequest("Malformed request body")},
		{"two actions", member, "3.0", `{"delete":{},"reset_status":{}}`, http.StatusBadRequest,
			badRequest("Malformed request body")},
		{"unknown action", member, "3.0", `{"os-extend":{}}`, http.StatusBadRequest, badRequest(
			"There is no such action: os-extend. Verify the request body and Content-Type header and try again.")},
		{"delete before 3.13", member, "3.12", `{"delete":{}}`, http.StatusNotFound, groupGenericNotFound},
		{"delete", member, "3.13", `{"delete":{"delete-volumes":true}}`, http.StatusNotFound, missingGroup},
		{"delete flag", member, "3.13", `{"delete":{"delete-volumes":"x"}}`, http.StatusBadRequest, badRequest(
			"Invalid input for field/attribute delete-volumes. Value: x. 'x' is not one of [True, 'True', " +
				"'TRUE', 'true', '1', 'ON', 'On', 'on', 'YES', 'Yes', 'yes', 'y', 't', False, 'False', 'FALSE', " +
				"'false', '0', 'OFF', 'Off', 'off', 'NO', 'No', 'no', 'n', 'f']")},
		{"reset before 3.20", member, "3.19", `{"reset_status":{"status":"error"}}`,
			http.StatusNotFound, groupGenericNotFound},
		{"reset", member, "3.20", `{"reset_status":{"status":"ERROR"}}`, http.StatusNotFound, missingGroup},
		{"reset in-use", member, "3.20", `{"reset_status":{"status":"in-use"}}`, http.StatusBadRequest, badRequest(
			"Invalid Group Status: Group status: in-use is invalid, valid status are: ('error', 'available', " +
				"'creating', 'deleting', 'deleted', 'updating', 'in-use', 'error_deleting').")},
		{"reset blank", member, "3.20", `{"reset_status":{"status":" "}}`, http.StatusBadRequest,
			badRequest("Invalid Group Status: The 'status' can not be empty.")},
		{"enable before 3.38", member, "3.37", `{"enable_replication":{}}`,
			http.StatusNotFound, groupGenericNotFound},
		{"enable", member, "3.38", `{"enable_replication":{}}`, http.StatusNotFound, missingGroup},
		{"enable body type", member, "3.38", `{"enable_replication":[]}`, http.StatusBadRequest,
			badRequest("Invalid input for field/attribute enable_replication. Value: []. [] is not of type 'object'")},
		{"disable", member, "3.38", `{"disable_replication":{}}`, http.StatusNotFound, missingGroup},
		{"failover", member, "3.38", `{"failover_replication":{"allow_attached_volume":"yes",` +
			`"secondary_backend_id":null}}`, http.StatusNotFound, missingGroup},
		{"failover field", member, "3.38", `{"failover_replication":{"backend":"b"}}`, http.StatusBadRequest,
			badRequest("Invalid input for field/attribute failover_replication. Value: {'backend': 'b'}. " +
				"Additional properties are not allowed ('backend' was unexpected)")},
		{"list targets", member, "3.38", `{"list_replication_targets":{}}`, http.StatusNotFound, missingGroup},
		{"create-from-src on a group", member, "3.14", `{"create-from-src":{"source_group_id":"` +
			absentGroupID + `"}}`, http.StatusBadRequest, badRequest(groupWebobBadRequest)},
		{"delete on the collection", "/groups/action", "3.13", `{"delete":{}}`, http.StatusBadRequest,
			badRequest(groupWebobBadRequest)},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := wire.call(http.MethodPost, test.path, test.version, test.body)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/groups.py#L225-L280
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/groups.py#L53-L73
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L1005-L1006
func TestVolumeGroupCreateFromSourceWire(t *testing.T) {
	wire := newGroupWire(t)
	badRequest := func(message string) string { return groupFault(t, http.StatusBadRequest, "badRequest", message) }

	for _, test := range []struct {
		name    string
		version string
		body    string
		status  int
		want    string
	}{
		{"before 3.14", "3.13", `{"create-from-src":{"source_group_id":"` + absentGroupID + `"}}`,
			http.StatusNotFound, groupGenericNotFound},
		{"group snapshot", "3.14", `{"create-from-src":{"group_snapshot_id":"` + absentGroupSnapshotID + `","name":"n"}}`,
			http.StatusNotFound, groupFault(t, http.StatusNotFound, "itemNotFound",
				"GroupSnapshot "+absentGroupSnapshotID+" could not be found.")},
		{"source group", "3.14", `{"create-from-src":{"source_group_id":"` + absentGroupID + `"}}`,
			http.StatusNotFound, groupFault(t, http.StatusNotFound, "itemNotFound",
				"Group "+absentGroupID+" could not be found.")},
		{"no source", "3.14", `{"create-from-src":{"name":"n"}}`, http.StatusBadRequest, badRequest(
			"Invalid input for field/attribute create-from-src. Value: {'name': 'n'}. " +
				"{'name': 'n'} is not valid under any of the given schemas")},
		{"two sources", "3.14", `{"create-from-src":{"group_snapshot_id":"` + absentGroupSnapshotID +
			`","source_group_id":"` + absentGroupID + `"}}`, http.StatusBadRequest, badRequest(
			"Invalid input for field/attribute create-from-src. Value: {'group_snapshot_id': '" + absentGroupSnapshotID +
				"', 'source_group_id': '" + absentGroupID + "'}. {'group_snapshot_id': '" + absentGroupSnapshotID +
				"', 'source_group_id': '" + absentGroupID + "'} is valid under each of " +
				"{'required': ['source_group_id']}, {'required': ['group_snapshot_id']}")},
		{"source format", "3.14", `{"create-from-src":{"source_group_id":"g1"}}`, http.StatusBadRequest,
			badRequest("Invalid input for field/attribute source_group_id. Value: g1. 'g1' is not a 'uuid'")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := wire.call(http.MethodPost, "/groups/action", test.version, test.body)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L350-L431
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volumes.py#L24-L77
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/group/api.py#L810-L813
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L350-L431
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L7423-L7433
func TestVolumeCreateLooksUpTheRequestedGroupWire(t *testing.T) {
	wire := newGroupWire(t)
	missingGroup := func(id string) string {
		return groupFault(t, http.StatusNotFound, "itemNotFound", "Group "+id+" could not be found.")
	}
	count := func() int {
		t.Helper()
		status, _, body := wire.call(http.MethodGet, "/volumes/detail", "", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Volumes []json.RawMessage `json:"volumes"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		return len(listed.Volumes)
	}
	before := count()
	longGroup := strings.Repeat("g", 256)

	for _, test := range []struct {
		name    string
		version string
		body    string
		status  int
		want    string
	}{
		{"group at 3.13", "3.13", `{"volume":{"size":1,"group_id":"g1"}}`, http.StatusNotFound, missingGroup("g1")},
		{"group at 3.0", "", `{"volume":{"size":1,"group_id":"g1"}}`, http.StatusNotFound, missingGroup("g1")},
		{"long group at 3.12", "3.12", `{"volume":{"size":1,"group_id":"` + longGroup + `"}}`, http.StatusNotFound,
			missingGroup(longGroup)},
		{"long group at 3.13", "3.13", `{"volume":{"size":1,"group_id":"` + longGroup + `"}}`, http.StatusBadRequest,
			groupFault(t, http.StatusBadRequest, "badRequest", "Invalid input for field/attribute group_id. Value: "+
				longGroup+". '"+longGroup+"' is too long")},
		{"number at 3.12", "3.12", `{"volume":{"size":1,"group_id":5}}`, http.StatusNotFound, missingGroup("5")},
		{"float at 3.12", "3.12", `{"volume":{"size":1,"group_id":1.50}}`, http.StatusNotFound, missingGroup("1.5")},
		{"boolean at 3.12", "3.12", `{"volume":{"size":1,"group_id":false}}`, http.StatusNotFound,
			missingGroup("False")},
		{"volume type before a number", "3.12", `{"volume":{"size":1,"volume_type":"missing","group_id":5}}`,
			http.StatusNotFound, groupFault(t, http.StatusNotFound, "itemNotFound", "Volume type with name missing could not be found.")},
		{"boolean at 3.13", "3.13", `{"volume":{"size":1,"group_id":true}}`, http.StatusBadRequest,
			groupFault(t, http.StatusBadRequest, "badRequest", "Invalid input for field/attribute group_id. "+
				"Value: True. True is not of type 'string', 'null'")},
		{"group before size", "3.13", `{"volume":{"group_id":"g1"}}`, http.StatusNotFound, missingGroup("g1")},
		{"group before image", "3.13", `{"volume":{"size":1,"imageRef":"x","group_id":"g1"}}`,
			http.StatusNotFound, missingGroup("g1")},
		{"consistency group first", "3.13", `{"volume":{"size":1,"group_id":"g1","consistencygroup_id":"` +
			absentGroupID + `"}}`, http.StatusNotFound, missingGroup(absentGroupID)},
		{"null group", "3.13", `{"volume":{"size":1,"group_id":null,"volume_type":"missing"}}`, http.StatusNotFound,
			groupFault(t, http.StatusNotFound, "itemNotFound", "Volume type with name missing could not be found.")},
		{"volume type first", "3.13", `{"volume":{"size":1,"volume_type":"missing","group_id":"g1"}}`,
			http.StatusNotFound, groupFault(t, http.StatusNotFound, "itemNotFound", "Volume type with name missing could not be found.")},
		{"snapshot first", "3.13", `{"volume":{"snapshot_id":"` + absentGroupSnapshotID + `","group_id":"g1"}}`,
			http.StatusNotFound, groupFault(t, http.StatusNotFound, "itemNotFound", "Snapshot "+absentGroupSnapshotID+" could not be found.")},
		{"source volume first", "3.13", `{"volume":{"source_volid":"` + absentGroupSnapshotID + `","group_id":"g1"}}`,
			http.StatusNotFound, groupFault(t, http.StatusNotFound, "itemNotFound", "Volume "+absentGroupSnapshotID+" could not be found.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := wire.call(http.MethodPost, "/volumes", test.version, test.body)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}

	assert.Equal(t, before, count())
}
