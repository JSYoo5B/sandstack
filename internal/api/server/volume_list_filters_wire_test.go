package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type listFilterWire struct {
	t        *testing.T
	instance *httptest.Server
	token    string
	project  string
}

func newListFilterWire(t *testing.T) listFilterWire {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	return listFilterWire{t: t, instance: instance, token: provider.Token(), project: volumeProjectID(t, provider)}
}

func (w listFilterWire) send(method, version, path, body string) (int, http.Header, []byte) {
	w.t.Helper()
	headers := map[string]string{"X-Auth-Token": w.token}
	if version != "" {
		headers["OpenStack-API-Version"] = "volume " + version
	}
	return request(w.t, w.instance, method, volumePath+"/"+w.project+path, body, headers)
}

func (w listFilterWire) create(path, body string) string {
	w.t.Helper()
	status, _, data := w.send(http.MethodPost, "", path, body)
	require.Equal(w.t, http.StatusAccepted, status, "%s", data)
	var created map[string]struct {
		ID string `json:"id"`
	}
	require.NoError(w.t, json.Unmarshal(data, &created))
	for _, item := range created {
		require.NotEmpty(w.t, item.ID)
		return item.ID
	}
	require.FailNow(w.t, "missing created resource", "%s", data)
	return ""
}

func (w listFilterWire) ids(version, path, collection string) []string {
	w.t.Helper()
	status, headers, data := w.send(http.MethodGet, version, path, "")
	require.Equal(w.t, http.StatusOK, status, "%s %s: %s", version, path, data)
	requireJSON(w.t, headers)
	require.Equal(w.t, "volume "+version, headers.Get("OpenStack-API-Version"))
	var page map[string][]struct {
		ID string `json:"id"`
	}
	require.NoError(w.t, json.Unmarshal(data, &page))
	ids := []string{}
	for _, item := range page[collection] {
		ids = append(ids, item.ID)
	}
	return ids
}

func (w listFilterWire) rejected(version, path, message string) {
	w.t.Helper()
	status, headers, data := w.send(http.MethodGet, version, path, "")
	require.Equal(w.t, http.StatusBadRequest, status, "%s %s: %s", version, path, data)
	requireJSON(w.t, headers)
	requireFault(w.t, data, http.StatusBadRequest, "badRequest", message)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L44-L53
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L113-L189
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/api_utils.py#L69-L84
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L455-L526
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2345-L2414
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3036-L3150
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/utils.py#L571-L580
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/resource_filters.json
func TestVolumeListFiltersByMicroversionWire(t *testing.T) {
	wire := newListFilterWire(t)
	second := wire.create("/volumes", `{"volume":{"size":2,"name":"second","metadata":{"tier":"gold"}}}`)
	both := []string{fixtureVolumeID, second}
	detail := "/volumes/detail?"
	var created struct {
		Volume struct {
			CreatedAt string `json:"created_at"`
		} `json:"volume"`
	}
	status, _, data := wire.send(http.MethodGet, "", "/volumes/"+second, "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	require.NoError(t, json.Unmarshal(data, &created))
	fromSecond := url.Values{"created_at": {"gte:" + created.Volume.CreatedAt}}.Encode()

	for _, test := range []struct {
		version string
		query   string
		want    []string
	}{
		{"3.0", "unknown_filter=x&project_id=other&all_tenants=1", both},
		{"3.0", "size=2", []string{second}},
		{"3.0", "size=2.0", []string{second}},
		{"3.0", "size=%272%27", []string{second}},
		{"3.0", "size=02", []string{second}},
		{"3.0", "size=%5B%272%27%5D", []string{second}},
		{"3.0", "size=%272x%27", []string{}},
		{"3.0", "availability_zone=nova", both},
		{"3.0", "availability_zone=%27nova%27", both},
		{"3.0", "availability_zone=other", []string{}},
		{"3.0", "migration_status=None", both},
		{"3.0", "migration_status=migrating", []string{}},
		{"3.0", "status=%27available%27", []string{fixtureVolumeID}},
		{"3.0", "status=None", []string{}},
		{"3.0", "consumes_quota=true", []string{}},
		{"3.1", "bootable=maybe", []string{}},
		{"3.2", "bootable=No", both},
		{"3.2", "bootable=%20off%20", both},
		{"3.9", "group_id=group", both},
		{"3.10", "group_id=group", []string{}},
		{"3.10", "group_id=None", both},
		{"3.30", fromSecond, both},
		{"3.30", "metadata=%7B%27tier%27%3A%27gold%27%7D", []string{second}},
		{"3.31", fromSecond, []string{second}},
		{"3.31", "created_at=lt:2000-01-01,gte:2000-01-01", both},
		{"3.31", "created_at=lt:2000-01-01", []string{}},
		{"3.31", "created_at=gt:20000102T0304Z", both},
		{"3.31", "created_at=gt:2000-01-02%0A", both},
		{"3.31", "created_at=gt:0001-01-01T00:00:00%2B01:00", both},
		{"3.31", "created_at=gt:9999-12-31T23:59:59-01:00", []string{}},
		{"3.31", "consumes_quota=TRUE", both},
		{"3.31", "consumes_quota=0", []string{}},
		{"3.31", "all_tenants=1&size=1", []string{fixtureVolumeID}},
		{"3.31", "group_id=None&migration_status=None&availability_zone=nova", both},
		{"3.44", "name=second&status=creating&metadata=%7B%27tier%27%3A%27gold%27%7D", []string{second}},
	} {
		got := wire.ids(test.version, detail+test.query, "volumes")

		assert.ElementsMatch(t, test.want, got, "%s %s", test.version, test.query)
	}

	wire.rejected("3.2", detail+"bootable=maybe", "Invalid input received: 'bootable = maybe'")
	wire.rejected("3.31", detail+"unknown_filter=x&project_id=other",
		"Invalid filters unknown_filter,project_id are found in query options.")
	wire.rejected("3.31", detail+"glance_metadata=x", "Invalid filters glance_metadata are found in query options.")
	wire.rejected("3.31", detail+"with_count=true", "Invalid filters with_count are found in query options.")
	wire.rejected("3.31", detail+"n%C3%A4me=x", "Filter keys can only contain ASCII characters.")
	wire.rejected("3.31", detail+"consumes_quota=maybe", "Value 'maybe' for 'use_quota' is not a boolean.")
	wire.rejected("3.31", detail+"created_at=after:2000-01-01", "Invalid after operator")
	wire.rejected("3.31", detail+"created_at=gt:yesterday", "Invalid yesterday value")
	wire.rejected("3.31", detail+"created_at=gt:2000-01-01T00:00:00%2B24:00",
		"Invalid 2000-01-01T00:00:00+24:00 value")
	wire.rejected("3.31", detail+"updated_at=gt", "Invalid gt value")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshots.py#L77-L181
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3868-L3937
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L116-L128
func TestSnapshotListFiltersAndNameSortByMicroversionWire(t *testing.T) {
	wire := newListFilterWire(t)
	gold := wire.create("/snapshots",
		`{"snapshot":{"volume_id":"`+fixtureVolumeID+`","name":"b-snapshot","metadata":{"tier":"gold"}}}`)
	plain := wire.create("/snapshots", `{"snapshot":{"volume_id":"`+fixtureVolumeID+`","name":"a-snapshot"}}`)
	both := []string{gold, plain}
	goldFilter := "metadata=%7B%27tier%27%3A%27gold%27%7D"

	for _, test := range []struct {
		version string
		query   string
		want    []string
	}{
		{"3.0", "unknown_filter=x&availability_zone=other&consumes_quota=false", both},
		{"3.21", goldFilter, both},
		{"3.22", goldFilter, []string{gold}},
		{"3.22", "metadata=not-a-dictionary", []string{}},
		{"3.22", "metadata=%7B%7D", both},
		{"3.31", "availability_zone=nova", both},
		{"3.31", "availability_zone=", both},
		{"3.31", "availability_zone=other", []string{}},
		{"3.31", "consumes_quota=yes", both},
		{"3.31", "consumes_quota=no", []string{}},
		{"3.44", goldFilter + "&volume_id=" + fixtureVolumeID + "&status=creating&name=b-snapshot", []string{gold}},
	} {
		for _, path := range []string{"/snapshots?", "/snapshots/detail?"} {
			got := wire.ids(test.version, path+test.query, "snapshots")

			assert.ElementsMatch(t, test.want, got, "%s %s%s", test.version, path, test.query)
		}
	}
	assert.Equal(t, []string{plain, gold}, wire.ids("3.30", "/snapshots/detail?sort=name:asc", "snapshots"))
	assert.Equal(t, []string{gold, plain}, wire.ids("3.30", "/snapshots?sort=name:desc", "snapshots"))
	assert.Equal(t, []string{gold}, wire.ids("3.30", "/snapshots?sort=name:asc&offset=1", "snapshots"))

	wire.rejected("3.29", "/snapshots?sort=name:asc", "Invalid input received: Invalid sort key")
	wire.rejected("3.31", "/snapshots/detail?bootable=true&size=1",
		"Invalid filters bootable,size are found in query options.")
	wire.rejected("3.31", "/snapshots?consumes_quota=maybe", "Value 'maybe' for 'use_quota' is not a boolean.")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/backups.py#L84-L131
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/backups.py#L109-L111
func TestBackupListFiltersAndNameSortByMicroversionWire(t *testing.T) {
	wire := newListFilterWire(t)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	var created []string
	for _, name := range []string{"b-backup", "a-backup"} {
		id := wire.create("/backups", `{"backup":{"volume_id":"`+fixtureVolumeID+`","name":"`+name+`"}}`)
		status, _, data := request(t, wire.instance, http.MethodPut, backupControlPath(id, "complete-create"), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", data)
		created = append(created, id)
	}
	second, first := created[0], created[1]

	for _, test := range []struct {
		version string
		query   string
		want    []string
	}{
		{"3.0", "unknown_filter=x&metadata=%7B%7D", created},
		{"3.30", "name=a-backup&status=available&volume_id=" + fixtureVolumeID, []string{first}},
		{"3.31", "name=b-backup&all_tenants=1", []string{second}},
	} {
		for _, path := range []string{"/backups?", "/backups/detail?"} {
			got := wire.ids(test.version, path+test.query, "backups")

			assert.ElementsMatch(t, test.want, got, "%s %s%s", test.version, path, test.query)
		}
	}
	assert.Equal(t, []string{first, second}, wire.ids("3.37", "/backups/detail?sort=name:asc", "backups"))
	assert.Equal(t, []string{second, first}, wire.ids("3.37", "/backups?sort=name:desc", "backups"))
	assert.Equal(t, []string{second}, wire.ids("3.37", "/backups?sort=name:asc&offset=1", "backups"))

	wire.rejected("3.36", "/backups?sort=name:asc", "Invalid input received: Invalid sort key")
	wire.rejected("3.31", "/backups/detail?metadata=%7B%7D", "Invalid filters metadata are found in query options.")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/resource_filters.py#L21-L41
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/resource_filters.py#L15-L35
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L413-L435
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
func TestResourceFiltersByMicroversionWire(t *testing.T) {
	wire := newListFilterWire(t)
	volume := `{"resource":"volume","filters":["name","status","metadata","bootable","migration_status",` +
		`"availability_zone","group_id","size","created_at","updated_at","consumes_quota"]}`
	all := `{"resource_filters":[` + volume + `,` +
		`{"resource":"backup","filters":["name","status","volume_id"]},` +
		`{"resource":"snapshot","filters":["name","status","volume_id","metadata","availability_zone","consumes_quota"]},` +
		`{"resource":"group","filters":["name"]},` +
		`{"resource":"group_snapshot","filters":["name","status","group_id"]},` +
		`{"resource":"attachment","filters":["volume_id","status","instance_id","attach_status"]},` +
		`{"resource":"message","filters":["resource_uuid","resource_type","event_id","request_id","message_level"]},` +
		`{"resource":"pool","filters":["name","volume_type"]},` +
		`{"resource":"volume_type","filters":["is_public","extra_specs"]}]}`

	for _, test := range []struct {
		version string
		query   string
		status  int
		body    string
	}{
		{"3.32", "", http.StatusNotFound, `{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`},
		{"3.33", "", http.StatusOK, all},
		{"3.33", "?resource=", http.StatusOK, all},
		{"3.33", "?resource=volume", http.StatusOK, `{"resource_filters":[` + volume + `]}`},
		{"3.44", "?resource=transfer&resource=volume&other=x", http.StatusOK, `{"resource_filters":[` + volume + `]}`},
		{"3.44", "?resource=transfer", http.StatusOK, `{"resource_filters":[]}`},
	} {
		status, headers, data := wire.send(http.MethodGet, test.version, "/resource_filters"+test.query, "")

		require.Equal(t, test.status, status, "%s %s: %s", test.version, test.query, data)
		requireJSON(t, headers)
		assert.Equal(t, "volume "+test.version, headers.Get("OpenStack-API-Version"))
		assert.JSONEq(t, test.body, string(data))
	}

	status, _, data := request(t, wire.instance, http.MethodGet,
		volumePath+"/"+wire.project+"/resource_filters", "", map[string]string{"OpenStack-API-Version": "volume 3.33"})
	assert.Equal(t, http.StatusUnauthorized, status, "%s", data)
}
