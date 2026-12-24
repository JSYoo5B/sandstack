package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	standardTypeGroup = `{"consistencygroup":{"name":" cg ","volume_types":"__DEFAULT__,"}}`
	groupedVolume     = `{"volume":{"size":1,"consistencygroup_id":%q}}`
)

func createdConsistencyGroup(t *testing.T, wire groupWire, body string) string {
	t.Helper()
	status, _, data := wire.call(http.MethodPost, "/consistencygroups", "", body)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	var created struct {
		Group struct {
			ID string `json:"id"`
		} `json:"consistencygroup"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.Group.ID
}

func consistencyGroupStatus(t *testing.T, wire groupWire, id string) string {
	t.Helper()
	status, _, data := wire.call(http.MethodGet, "/consistencygroups/"+id, "", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var shown struct {
		Group struct {
			Status string `json:"status"`
		} `json:"consistencygroup"`
	}
	require.NoError(t, json.Unmarshal(data, &shown))
	return shown.Group.Status
}

func memberGroupWire(t *testing.T, f volumePolicyWireFixture) groupWire {
	t.Helper()
	return groupWire{call: func(method, path, _, body string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, f.instance, method, volumePath+"/"+f.project+path, body, f.owner)
	}}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/consistencygroups.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/consistencygroups.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py
func TestVolumeConsistencyGroupLifecycleWire(t *testing.T) {
	wire := newGroupWire(t)
	fault := func(status int, kind, message string) string { return groupFault(t, status, kind, message) }
	badRequest := func(message string) string { return fault(http.StatusBadRequest, "badRequest", message) }

	id := createdConsistencyGroup(t, wire, standardTypeGroup)
	group := "/consistencygroups/" + id
	assert.Equal(t, "error", consistencyGroupStatus(t, wire, id))

	_, _, listed := wire.call(http.MethodGet, "/consistencygroups?limit=1&name=cg", "", "")
	assert.Contains(t, string(listed), `"consistencygroup_links":[{"href":`)
	_, _, empty := wire.call(http.MethodGet, "/consistencygroups?marker="+id, "", "")
	assert.JSONEq(t, `{"consistencygroups":[]}`, string(empty))
	_, _, quotas := wire.call(http.MethodGet, "/os-quota-sets/"+path.Base(wire.project)+"?usage=true", "", "")
	assert.Regexp(t, `"groups":\{[^}]*"in_use":1`, string(quotas))

	reserved := `Group_type [0-9a-f-]+ is reserved for migrating CGs to groups`
	status, _, body := wire.call(http.MethodGet, "/groups/"+id, "3.13", "")
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Regexp(t, reserved, string(body))
	_, _, groups := wire.call(http.MethodGet, "/groups?marker="+id, "3.13", "")
	assert.JSONEq(t, emptyGroupList, string(groups))

	for _, test := range []struct {
		name    string
		method  string
		path    string
		version string
		body    string
		status  int
		want    string
	}{
		{"snapshot an empty group", http.MethodPost, "/cgsnapshots", "",
			`{"cgsnapshot":{"consistencygroup_id":"` + id + `"}}`, http.StatusBadRequest,
			badRequest("Invalid Group: Source group cannot be empty or in 'creating' or 'updating' state. " +
				"No group snapshot will be created.")},
		{"copy an empty group", http.MethodPost, "/consistencygroups/create_from_src", "",
			`{"consistencygroup-from-src":{"source_cgid":"` + id + `"}}`, http.StatusBadRequest,
			badRequest("Invalid Group: Source Group is empty. No group will be created.")},
		{"replication", http.MethodPost, "/groups/" + id + "/action", "3.38", `{"enable_replication":{}}`,
			http.StatusBadRequest,
			badRequest("Invalid group type: Group " + id + " is not a replication group type.")},
		{"reset needs an administrator", http.MethodPost, "/groups/" + id + "/action", "3.20",
			`{"reset_status":{"status":"available"}}`, http.StatusForbidden,
			fault(http.StatusForbidden, "forbidden", "Policy doesn't allow group:reset_status to be performed.")},
		{"nothing to update", http.MethodPut, group, "3.6", `{"consistencygroup":{}}`, http.StatusBadRequest,
			badRequest("Must specify one or more of the following keys to update: name, description, " +
				"add_volumes, remove_volumes.")},
		{"empty update", http.MethodPut, group + "/update", "3.6", `{"consistencygroup":{"name":""}}`,
			http.StatusBadRequest,
			badRequest("Name, description, add_volumes, and remove_volumes can not be all empty in the request body.")},
		{"unchanged name", http.MethodPut, group, "", `{"consistencygroup":{"name":"cg"}}`, http.StatusBadRequest,
			badRequest("Invalid Group: Cannot update group " + id + " because no valid name, description, " +
				"add_volumes, or remove_volumes were provided.")},
		{"remove a volume", http.MethodPut, group, "", `{"consistencygroup":{"remove_volumes":"v"}}`,
			http.StatusBadRequest,
			badRequest("Invalid volume: Cannot remove volume v from group " + id + " because it is not in the group.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := wire.call(test.method, test.path, test.version, test.body)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}

	renamed, _, _ := wire.call(http.MethodPut, group, "", `{"consistencygroup":{"name":"renamed"}}`)
	assert.Equal(t, http.StatusAccepted, renamed)
	assert.Equal(t, "available", consistencyGroupStatus(t, wire, id))

	deleted, _, _ := wire.call(http.MethodPost, group+"/delete", "", "{}")
	assert.Equal(t, http.StatusAccepted, deleted)
	assert.Equal(t, "error", consistencyGroupStatus(t, wire, id))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/consistencygroups.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/cgsnapshots.py
func TestVolumeConsistencyGroupRefusalsWire(t *testing.T) {
	wire := newGroupWire(t)
	fault := func(status int, kind, message string) string { return groupFault(t, status, kind, message) }

	for _, test := range []struct {
		method string
		path   string
		body   string
		status int
		want   string
	}{
		{http.MethodPost, "/consistencygroups", `{"consistencygroup":{"name":"a","volume_types":""}}`,
			http.StatusBadRequest, fault(http.StatusBadRequest, "badRequest",
				"volume_types must be provided to create consistency group a.")},
		{http.MethodPost, "/consistencygroups", `{"consistencygroup":{"volume_types":"missing"}}`,
			http.StatusNotFound, fault(http.StatusNotFound, "itemNotFound",
				"Volume type with name missing could not be found.")},
		{http.MethodPost, "/consistencygroups",
			`{"consistencygroup":{"volume_types":"__DEFAULT__","availability_zone":"az"}}`, http.StatusBadRequest,
			fault(http.StatusBadRequest, "badRequest", "Invalid input received: Availability zone 'az' is invalid.")},
		{http.MethodGet, "/consistencygroups/detail", "", http.StatusOK, `{"consistencygroups":[]}`},
		{http.MethodGet, "/consistencygroups/missing", "", http.StatusNotFound,
			fault(http.StatusNotFound, "itemNotFound", "Group missing could not be found.")},
		{http.MethodGet, "/cgsnapshots?limit=1", "", http.StatusOK, `{"cgsnapshots":[]}`},
		{http.MethodGet, "/cgsnapshots/detail?offset=-1", "", http.StatusBadRequest,
			fault(http.StatusBadRequest, "badRequest", "offset must be >= 0")},
		{http.MethodDelete, "/cgsnapshots/missing", "", http.StatusNotFound,
			fault(http.StatusNotFound, "itemNotFound", "GroupSnapshot missing could not be found.")},
	} {
		status, _, body := wire.call(test.method, test.path, "", test.body)

		assert.Equal(t, test.status, status, test.path)
		assert.JSONEq(t, test.want, string(body), test.path)
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py
func TestVolumeConsistencyGroupVolumesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	wire := memberGroupWire(t, f)
	id := createdConsistencyGroup(t, wire, `{"consistencygroup":{"volume_types":"standard"}}`)
	join := fmt.Sprintf(groupedVolume, id)
	status, _, data := wire.call(http.MethodPost, "/volumes", "", `{"volume":{"size":1}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	completed, _, data := request(t, f.instance, http.MethodPut, volumeCompleteCreatePath(created.Volume.ID), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, completed, "%s", data)

	refused, _, body := wire.call(http.MethodPost, "/volumes", "", join)
	assert.Equal(t, http.StatusBadRequest, refused)
	assert.Contains(t, string(body), "Originating group status must be one of")
	wire.call(http.MethodPut, "/consistencygroups/"+id, "", `{"consistencygroup":{"name":"ready"}}`)
	unsupported, _, body := wire.call(http.MethodPost, "/volumes", "", join)
	assert.Equal(t, http.StatusBadRequest, unsupported)
	assert.Contains(t, string(body), "SandStack does not support volumes in a consistency group.")

	added, _, _ := wire.call(http.MethodPut, "/consistencygroups/"+id, "",
		`{"consistencygroup":{"add_volumes":"`+created.Volume.ID+`"}}`)

	assert.Equal(t, http.StatusAccepted, added)
	assert.Equal(t, "error", consistencyGroupStatus(t, wire, id))
	_, _, shown := wire.call(http.MethodGet, "/volumes/"+created.Volume.ID, "", "")
	assert.Contains(t, string(shown), `"status":"error"`)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py
func TestVolumeUnscheduledConsistencyGroupWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	f.adminRequest(t, http.MethodPost, "/types",
		`{"volume_type":{"name":"elsewhere","extra_specs":{"volume_backend_name":"ceph"}}}`, http.StatusOK)
	create := `{"consistencygroup":{"volume_types":"elsewhere"}}`
	wire := memberGroupWire(t, f)
	id := createdConsistencyGroup(t, wire, create)

	copied, _, body := wire.call(http.MethodPost, "/consistencygroups/create_from_src", "",
		`{"consistencygroup-from-src":{"source_cgid":"`+id+`"}}`)
	assert.Equal(t, http.StatusBadRequest, copied)
	assert.Contains(t, string(body), "Invalid Group: No valid host to create group ")

	deleted, _, _ := wire.call(http.MethodPost, "/consistencygroups/"+id+"/delete", "",
		`{"consistencygroup":{"force":false}}`)
	missing, _, _ := wire.call(http.MethodGet, "/consistencygroups/"+id, "", "")
	assert.Equal(t, http.StatusAccepted, deleted)
	assert.Equal(t, http.StatusNotFound, missing)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota.py#L910-L935
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/group_actions.py
func TestVolumeConsistencyGroupAdministratorWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	wire := memberGroupWire(t, f)
	data := f.adminRequest(t, http.MethodPost, "/types", `{"volume_type":{"name":"grouped"}}`, http.StatusOK)
	var created struct {
		Type struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	id := createdConsistencyGroup(t, wire, `{"consistencygroup":{"volume_types":"grouped"}}`)

	f.adminRequest(t, http.MethodDelete, "/types/"+created.Type.ID, "", http.StatusBadRequest)
	headers := map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.20"}
	reset, _, body := request(t, f.instance, http.MethodPost,
		volumePath+"/"+f.adminProject+"/groups/"+id+"/action", `{"reset_status":{"status":"Available"}}`, headers)
	require.Equal(t, http.StatusAccepted, reset, "%s", body)
	assert.Equal(t, "available", consistencyGroupStatus(t, wire, id))

	f.adminRequest(t, http.MethodPut, "/os-quota-sets/"+f.project, `{"quota_set":{"groups":1}}`, http.StatusOK)
	status, _, body := wire.call(http.MethodPost, "/consistencygroups", "", standardTypeGroup)
	assert.Equal(t, http.StatusRequestEntityTooLarge, status)
	assert.Contains(t, string(body), "Maximum number of groups allowed (1) exceeded")
}
