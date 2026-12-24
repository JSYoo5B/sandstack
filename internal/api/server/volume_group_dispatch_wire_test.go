package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const noUpdateAction = "There is no such action: update. Verify the request body and Content-Type header and try again."

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/router.py#L211-L289
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L852-L1010
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/__init__.py#L40-L62
func TestVolumeGroupRoutesWithoutTheirMethodWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	fault := func(status int, kind, message string) string { return groupFault(t, status, kind, message) }
	badRequest := func(message string) string { return fault(http.StatusBadRequest, "badRequest", message) }
	notFound := func(message string) string { return fault(http.StatusNotFound, "itemNotFound", message) }
	unmapped := notFound("The resource could not be found.")
	unsupported := fault(http.StatusUnsupportedMediaType, "badMediaType", "Unsupported Content-Type")
	failed := fault(http.StatusInternalServerError, "computeFault",
		"The server has either erred or is incapable of performing the requested operation.")
	const group, snapshot, consistencyGroup = "/groups/g", "/group_snapshots/s", "/consistencygroups/g"

	for _, test := range []struct {
		name        string
		method      string
		path        string
		version     string
		contentType string
		body        string
		status      int
		want        string
	}{
		{"delete a group before 3.13", http.MethodDelete, group, "3.12", "", "", http.StatusNotFound, unmapped},
		{"delete a group without a body", http.MethodDelete, group, "3.13", "", "",
			http.StatusInternalServerError, failed},
		{"delete a group with a malformed body", http.MethodDelete, group, "3.12", "", "{",
			http.StatusBadRequest, badRequest("Malformed request body")},
		{"delete a group with another action", http.MethodDelete, group, "3.13", "", `{}`,
			http.StatusBadRequest, badRequest("'delete' is a required property")},
		{"delete a missing group", http.MethodDelete, group, "3.13", "", `{"delete":{}}`,
			http.StatusNotFound, notFound("Group g could not be found.")},
		{"delete a group as text", http.MethodDelete, group, "3.13", "text/plain", "x",
			http.StatusUnsupportedMediaType, unsupported},
		{"update a group snapshot", http.MethodPut, snapshot, "3.14", "", `{"group_snapshot":{"name":"n"}}`,
			http.StatusBadRequest, badRequest(noUpdateAction)},
		{"update a group snapshot at 3.0", http.MethodPut, snapshot, "3.0", "", "",
			http.StatusBadRequest, badRequest(noUpdateAction)},
		{"update a group snapshot with a malformed body", http.MethodPut, snapshot, "3.14", "", "{",
			http.StatusBadRequest, badRequest(noUpdateAction)},
		{"update a group snapshot as text", http.MethodPut, snapshot, "3.14", "text/plain", "x",
			http.StatusUnsupportedMediaType, unsupported},
		{"act on a consistency group", http.MethodPost, consistencyGroup + "/action", "3.0", "", `{"delete":{}}`,
			http.StatusNotFound, unmapped},
		{"act on a consistency group without a body", http.MethodPost, consistencyGroup + "/action", "3.0", "", "",
			http.StatusNotFound, unmapped},
		{"act on a consistency group as text", http.MethodPost, consistencyGroup + "/action", "3.0", "text/plain", "x",
			http.StatusUnsupportedMediaType, unsupported},
		{"update a cgsnapshot", http.MethodPut, "/cgsnapshots/s", "3.0", "", `{"cgsnapshot":{}}`,
			http.StatusNotFound, unmapped},
		{"delete a consistency group without a body", http.MethodDelete, consistencyGroup, "3.0", "", "",
			http.StatusInternalServerError, failed},
		{"post a consistency group delete without a body", http.MethodPost, consistencyGroup + "/delete", "3.0", "", "",
			http.StatusInternalServerError, failed},
		{"delete a missing consistency group", http.MethodDelete, consistencyGroup, "3.0", "", "null",
			http.StatusNotFound, notFound("Group g could not be found.")},
		{"update a missing consistency group", http.MethodPut, consistencyGroup, "3.0", "", `{"consistencygroup":{}}`,
			http.StatusNotFound, notFound("Group g could not be found.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := map[string]string{
				"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume " + test.version,
			}
			if test.contentType != "" {
				headers["Content-Type"] = test.contentType
			}

			status, _, body := request(t, f.instance, test.method, volumePath+"/"+f.project+test.path, test.body, headers)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/groups.py#L109-L136
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/consistencygroups.py
func TestVolumeGroupDeleteRoutesWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	group := "/groups/" + wire.group(t, wire.groupType(t, "ordinary"))
	consistencyWire := memberGroupWire(t, wire.f)
	placed := createdConsistencyGroup(t, consistencyWire, standardTypeGroup)
	wire.f.adminRequest(t, http.MethodPost, "/types",
		`{"volume_type":{"name":"elsewhere","extra_specs":{"volume_backend_name":"ceph"}}}`, http.StatusOK)
	unplaced := createdConsistencyGroup(t, consistencyWire, `{"consistencygroup":{"volume_types":"elsewhere"}}`)

	wire.member(t, http.MethodGet, group, "", http.StatusOK)
	deleted := wire.member(t, http.MethodDelete, group, `{"delete":{"delete-volumes":false}}`, http.StatusAccepted)
	reserved := wire.member(t, http.MethodDelete, "/groups/"+placed, `{"delete":{}}`, http.StatusBadRequest)
	status, _, body := consistencyWire.call(http.MethodDelete, "/consistencygroups/"+unplaced, "",
		`{"consistencygroup":{"force":false}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, deleted)
	assert.Contains(t, string(reserved), "is reserved for migrating CGs to groups.")
	wire.member(t, http.MethodGet, group, "", http.StatusNotFound)
	wire.member(t, http.MethodGet, "/consistencygroups/"+unplaced, "", http.StatusNotFound)
	assert.Equal(t, "error", consistencyGroupStatus(t, consistencyWire, placed))
}
