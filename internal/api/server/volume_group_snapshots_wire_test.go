package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

const emptyGroupSnapshotList = `{"group_snapshots":[]}`

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L227-L238
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_snapshots.py#L55-L180
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7963-L7974
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L1005-L1006
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
func TestVolumeGroupSnapshotsByMicroversionWire(t *testing.T) {
	wire := newGroupWire(t)
	missing := groupFault(t, http.StatusNotFound, "itemNotFound", "GroupSnapshot missing-id could not be found.")
	missingGroup := groupFault(t, http.StatusNotFound, "itemNotFound", "Group "+absentGroupID+" could not be found.")
	create := `{"group_snapshot":{"group_id":"` + absentGroupID + `","name":"s","description":null}}`

	for _, test := range []struct {
		version string
		list    string
		code    int
		show    string
		created string
	}{
		{version: "", list: groupGenericNotFound, code: http.StatusNotFound, show: groupGenericNotFound,
			created: groupGenericNotFound},
		{version: "3.13", list: groupGenericNotFound, code: http.StatusNotFound, show: groupGenericNotFound,
			created: groupGenericNotFound},
		{version: "3.14", list: emptyGroupSnapshotList, code: http.StatusOK, show: missing, created: missingGroup},
		{version: "latest", list: emptyGroupSnapshotList, code: http.StatusOK, show: missing, created: missingGroup},
	} {
		t.Run(test.version, func(t *testing.T) {
			listCode, headers, listed := wire.call(http.MethodGet, "/group_snapshots", test.version, "")
			detailCode, _, detailed := wire.call(http.MethodGet, "/group_snapshots/detail", test.version, "")
			showCode, _, shown := wire.call(http.MethodGet, "/group_snapshots/missing-id", test.version, "")
			deleteCode, _, deleted := wire.call(http.MethodDelete, "/group_snapshots/missing-id", test.version, "")
			createCode, _, created := wire.call(http.MethodPost, "/group_snapshots", test.version, create)

			requireJSON(t, headers)
			assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
			assert.Equal(t, test.code, listCode)
			assert.JSONEq(t, test.list, string(listed))
			assert.Equal(t, test.code, detailCode)
			assert.JSONEq(t, test.list, string(detailed))
			assert.Equal(t, http.StatusNotFound, showCode)
			assert.JSONEq(t, test.show, string(shown))
			assert.Equal(t, http.StatusNotFound, deleteCode)
			assert.JSONEq(t, test.show, string(deleted))
			assert.Equal(t, http.StatusNotFound, createCode)
			assert.JSONEq(t, test.created, string(created))
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_snapshots.py#L107-L147
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L63-L188
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L455-L504
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/resource_filters.json#L1-L20
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7983-L8075
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2960-L3016
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L115-L128
func TestVolumeGroupSnapshotListQueryWire(t *testing.T) {
	wire := newGroupWire(t)
	badRequest := func(message string) string { return groupFault(t, http.StatusBadRequest, "badRequest", message) }
	missingMarker := groupFault(t, http.StatusNotFound, "itemNotFound", "GroupSnapshot m1 could not be found.")

	for _, test := range []struct {
		name    string
		version string
		query   string
		status  int
		body    string
	}{
		{"3.28 ignores the query", "3.28", "limit=x&marker=m1&sort=bogus:up&foo=bar", http.StatusOK,
			emptyGroupSnapshotList},
		{"limit", "3.29", "limit=x", http.StatusBadRequest, badRequest("limit param must be an integer")},
		{"offset", "3.29", "offset=x", http.StatusBadRequest, badRequest("offset must be an integer")},
		{"sort conflict", "3.29", "sort=name&sort_key=name", http.StatusBadRequest, badRequest(
			"The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter.")},
		{"unknown column before sort direction", "3.29", "foo=bar&sort=name:up&marker=m1", http.StatusOK,
			emptyGroupSnapshotList},
		{"sort direction", "3.29", "status=available&sort=name:up", http.StatusBadRequest,
			badRequest("Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.")},
		{"marker", "3.29", "group_id=g&marker=m1", http.StatusNotFound, missingMarker},
		{"sort key", "3.29", "sort=group", http.StatusBadRequest, badRequest("Invalid input received: Invalid sort key")},
		{"configured filters", "3.31", "name=s&status=available&group_id=g&all_tenants=1", http.StatusOK,
			emptyGroupSnapshotList},
		{"unconfigured filter", "3.31", "group_type_id=t", http.StatusBadRequest,
			badRequest("Invalid filters group_type_id are found in query options.")},
		{"non-ASCII filter", "3.31", "na%C3%AFve=x", http.StatusBadRequest,
			badRequest("Filter keys can only contain ASCII characters.")},
		{"marker after filters", "3.31", "status=available&marker=m1", http.StatusNotFound, missingMarker},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, path := range []string{"/group_snapshots", "/group_snapshots/detail"} {
				status, _, body := wire.call(http.MethodGet, path+"?"+test.query, test.version, "")

				assert.Equal(t, test.status, status, path)
				assert.JSONEq(t, test.body, string(body), path)
			}
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_snapshots.py#L149-L221
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/group_snapshots.py#L23-L59
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L170-L181
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L852-L870
func TestVolumeGroupSnapshotCreateAndResetWire(t *testing.T) {
	wire := newGroupWire(t)
	action := "/group_snapshots/" + absentGroupSnapshotID + "/action"
	missing := groupFault(t, http.StatusNotFound, "itemNotFound", "GroupSnapshot "+absentGroupSnapshotID+" could not be found.")
	badRequest := func(message string) string { return groupFault(t, http.StatusBadRequest, "badRequest", message) }

	for _, test := range []struct {
		name    string
		path    string
		version string
		body    string
		status  int
		want    string
	}{
		{"missing group", "/group_snapshots", "3.14", `{"group_snapshot":{"name":"s"}}`, http.StatusBadRequest,
			badRequest("Invalid input for field/attribute group_snapshot. Value: {'name': 's'}. " +
				"'group_id' is a required property")},
		{"group format", "/group_snapshots", "3.14", `{"group_snapshot":{"group_id":"g1"}}`, http.StatusBadRequest,
			badRequest("Invalid input for field/attribute group_id. Value: g1. 'g1' is not a 'uuid'")},
		{"unexpected field", "/group_snapshots", "3.14", `{"group_snapshot":{"group_id":"` + absentGroupID +
			`"},"force":true}`, http.StatusBadRequest,
			badRequest("Additional properties are not allowed ('force' was unexpected)")},
		{"unknown action", action, "3.0", `{"delete":{}}`, http.StatusBadRequest, badRequest(
			"There is no such action: delete. Verify the request body and Content-Type header and try again.")},
		{"reset before 3.19", action, "3.18", `{"reset_status":{"status":"error"}}`,
			http.StatusNotFound, groupGenericNotFound},
		{"reset", action, "3.19", `{"reset_status":{"status":"Available"}}`, http.StatusNotFound, missing},
		{"reset in-use", action, "3.19", `{"reset_status":{"status":"in-use"}}`, http.StatusBadRequest, badRequest(
			"Invalid GroupSnapshot Status: Group snapshot status: in-use is invalid, valid statuses are: " +
				"('error', 'available', 'creating', 'deleting', 'deleted', 'updating', 'error_deleting').")},
		{"reset blank", action, "3.19", `{"reset_status":{"status":""}}`, http.StatusBadRequest,
			badRequest("Invalid GroupSnapshot Status: The 'status' can not be empty.")},
		{"reset missing status", action, "3.19", `{"reset_status":{}}`, http.StatusBadRequest,
			badRequest("Invalid input for field/attribute reset_status. Value: {}. 'status' is a required property")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := wire.call(http.MethodPost, test.path, test.version, test.body)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}
}
