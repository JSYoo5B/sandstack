package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countedListPage struct {
	Items []struct {
		ID string `json:"id"`
	}
	Links []struct {
		Rel  string `json:"rel"`
		Href string `json:"href"`
	}
	Count *int
}

func decodeCountedList(t *testing.T, body []byte, collection string) (countedListPage, bool) {
	t.Helper()
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &fields))
	var page countedListPage
	require.NoError(t, json.Unmarshal(fields[collection], &page.Items))
	if links, ok := fields[collection+"_links"]; ok {
		require.NoError(t, json.Unmarshal(links, &page.Links))
	}
	raw, counted := fields["count"]
	if counted {
		require.NoError(t, json.Unmarshal(raw, &page.Count))
	}
	return page, counted
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L154-L213
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py#L229-L256
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L297-L332
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/utils.py#L571-L580
func TestVolumeListCountByMicroversionWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := volumeProjectID(t, provider)
	collection := volumePath + "/" + projectID + "/volumes"
	auth := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}
	for _, name := range []string{"counted", "counted"} {
		status, _, body := request(t, instance, http.MethodPost, collection,
			`{"volume":{"size":1,"name":"`+name+`"}}`, auth("3.0"))
		require.Equal(t, http.StatusAccepted, status, "%s", body)
	}

	for _, test := range []struct {
		name    string
		version string
		path    string
		query   string
		listed  int
		count   int
		counted bool
		next    bool
	}{
		{name: "ignored filter at 3.30", version: "3.30", path: "/detail", query: "with_count=true", listed: 3},
		{name: "detail total", version: "3.45", path: "/detail", query: "with_count=true",
			listed: 3, counted: true, count: 3},
		{name: "summary total", version: "3.45", query: "with_count=TRUE", listed: 3, counted: true, count: 3},
		{name: "false omits count", version: "3.45", path: "/detail", query: "with_count=false", listed: 3},
		{name: "filtered total", version: "latest", path: "/detail", query: "name=counted&with_count=1",
			listed: 2, counted: true, count: 2},
		{name: "limited page", version: "3.45", path: "/detail", query: "limit=1&with_count=true",
			listed: 1, counted: true, count: 3, next: true},
		{name: "short page within count", version: "3.45", path: "/detail",
			query: "sort=id:asc&limit=2&offset=2&with_count=true", listed: 1, counted: true, count: 3, next: true},
		{name: "short page without count", version: "3.45", path: "/detail",
			query: "sort=id:asc&limit=2&offset=2", listed: 1},
		{name: "limit above count", version: "3.45", path: "/detail", query: "limit=4&with_count=true",
			listed: 3, counted: true, count: 3},
		{name: "empty page", version: "3.45", path: "/detail", query: "name=none&limit=0&with_count=true",
			listed: 0, counted: true, count: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet,
				collection+test.path+"?"+test.query, "", auth(test.version))

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			page, counted := decodeCountedList(t, body, "volumes")
			assert.Len(t, page.Items, test.listed)
			assert.Equal(t, test.counted, counted)
			if test.counted {
				assert.Equal(t, test.count, *page.Count)
			}
			assert.Equal(t, test.next, len(page.Links) == 1, "%s", body)
		})
	}

	t.Run("filtered short page", func(t *testing.T) {
		status, _, body := request(t, instance, http.MethodGet,
			collection+"/detail?status=creating&limit=1&offset=1&with_count=true", "", auth("3.45"))

		require.Equal(t, http.StatusOK, status, "%s", body)
		page, _ := decodeCountedList(t, body, "volumes")
		require.Len(t, page.Items, 1)
		require.Len(t, page.Links, 1)
		assert.Equal(t, 2, *page.Count)
		assert.Contains(t, page.Links[0].Href, "marker="+page.Items[0].ID)
		assert.Contains(t, page.Links[0].Href, "with_count=true")
	})

	for _, test := range []struct {
		name    string
		version string
		query   string
		message string
	}{
		{"filter before 3.45", "3.44", "with_count=true", "Invalid filters with_count are found in query options."},
		{"not a boolean", "3.45", "with_count=maybe", "Value 'maybe' for 'with_count' is not a boolean."},
		{"empty value", "3.45", "with_count=", "Value '' for 'with_count' is not a boolean."},
		{"limit first", "3.45", "with_count=maybe&limit=x", "limit param must be an integer"},
		{"last value parsed", "3.45", "with_count=true&with_count=maybe",
			"Value 'maybe' for 'with_count' is not a boolean."},
		{"repeated key", "3.45", "with_count=true&with_count=false",
			"Invalid filters with_count are found in query options."},
		{"filter after count", "3.45", "with_count=true&project=x", "Invalid filters project are found in query options."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet,
				collection+"/detail?"+test.query, "", auth(test.version))

			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, "volume "+test.version, headers.Get("OpenStack-API-Version"))
			assert.JSONEq(t, `{"badRequest":{"code":400,"message":`+jsonString(t, test.message)+`}}`, string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L122-L173
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/snapshots.py#L64-L81
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L101-L141
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/backups.py#L84-L100
func TestSnapshotAndBackupListCountWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := volumeProjectID(t, provider)
	project := volumePath + "/" + projectID
	auth := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for _, name := range []string{"first", "second"} {
		status, _, body := request(t, instance, http.MethodPost, project+"/snapshots",
			`{"snapshot":{"volume_id":"`+fixtureVolumeID+`","name":"`+name+`"}}`, auth("3.0"))
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		status, _, body = request(t, instance, http.MethodPost, project+"/backups",
			`{"backup":{"volume_id":"`+fixtureVolumeID+`","name":"`+name+`","force":true}}`, auth("3.0"))
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		var created struct {
			Backup struct {
				ID string `json:"id"`
			} `json:"backup"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		status, _, body = request(t, instance, http.MethodPut, backupControlPath(created.Backup.ID, "complete-create"),
			"", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}

	for _, resource := range []string{"snapshots", "backups"} {
		for _, test := range []struct {
			name    string
			version string
			path    string
			query   string
			listed  int
			count   int
			counted bool
			next    bool
		}{
			{name: "ignored before 3.31", version: "3.30", path: "/detail", query: "with_count=true", listed: 2},
			{name: "detail total", version: "3.45", path: "/detail", query: "with_count=true",
				listed: 2, counted: true, count: 2},
			{name: "summary total", version: "3.45", query: "with_count=yes", listed: 2, counted: true, count: 2},
			{name: "false omits count", version: "3.45", query: "with_count=off", listed: 2},
			{name: "filtered total", version: "3.45", path: "/detail", query: "name=second&with_count=true",
				listed: 1, counted: true, count: 1},
			{name: "short page within count", version: "3.45", path: "/detail",
				query: "limit=2&offset=1&with_count=true", listed: 1, counted: true, count: 2, next: true},
			{name: "short page without count", version: "3.45", path: "/detail", query: "limit=2&offset=1", listed: 1},
		} {
			t.Run(resource+" "+test.name, func(t *testing.T) {
				status, headers, body := request(t, instance, http.MethodGet,
					project+"/"+resource+test.path+"?"+test.query, "", auth(test.version))

				require.Equal(t, http.StatusOK, status, "%s", body)
				requireJSON(t, headers)
				page, counted := decodeCountedList(t, body, resource)
				assert.Len(t, page.Items, test.listed)
				assert.Equal(t, test.counted, counted)
				if test.counted {
					assert.Equal(t, test.count, *page.Count)
				}
				assert.Equal(t, test.next, len(page.Links) == 1, "%s", body)
			})
		}

		t.Run(resource+" invalid value", func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodGet,
				project+"/"+resource+"?with_count=2", "", auth("3.45"))

			assert.Equal(t, http.StatusBadRequest, status)
			assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Value '2' for 'with_count' is not a boolean."}}`,
				string(body))
		})
	}
}

func jsonString(t *testing.T, text string) string {
	t.Helper()
	data, err := json.Marshal(text)
	require.NoError(t, err)
	return string(data)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L621-L631
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L669-L683
func TestAdminVolumeListCountProjectScopeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminAt := map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.45"}
	collection := volumePath + "/" + f.adminProject + "/volumes"
	f.send(t, http.MethodPost, collection, `{"volume":{"size":1}}`, adminAt, http.StatusAccepted)

	for _, test := range []struct {
		name   string
		query  string
		listed int
		count  int
	}{
		{"own project", "with_count=true", 1, 1},
		{"every project", "all_tenants=1&with_count=true", 2, 2},
		{"project filter across projects", "all_tenants=1&project_id=" + f.project + "&with_count=true", 1, 1},
		{"project filter without all_tenants", "project_id=" + f.project + "&with_count=true", 1, 1},
		{"false all_tenants", "all_tenants=0&with_count=true", 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodGet, collection+"/detail?"+test.query, "", adminAt, http.StatusOK)

			page, counted := decodeCountedList(t, body, "volumes")
			assert.Len(t, page.Items, test.listed)
			require.True(t, counted)
			assert.Equal(t, test.count, *page.Count)
		})
	}
}

func TestAdminSnapshotListProjectScopeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminAt := map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.45"}
	project := volumePath + "/" + f.adminProject
	created := f.send(t, http.MethodPost, project+"/volumes", `{"volume":{"size":1}}`, adminAt, http.StatusAccepted)
	var volume struct{ Volume struct{ ID string } }
	require.NoError(t, json.Unmarshal(created, &volume))
	f.send(t, http.MethodPost, project+"/volumes/"+volume.Volume.ID+"/action",
		`{"os-reset_status":{"status":"available"}}`, adminAt, http.StatusAccepted)
	f.send(t, http.MethodPost, project+"/snapshots",
		`{"snapshot":{"volume_id":"`+volume.Volume.ID+`"}}`, adminAt, http.StatusAccepted)

	for _, test := range []struct {
		name   string
		query  string
		listed int
		count  int
	}{
		{"project filter replaced", "project_id=" + f.project + "&with_count=true", 1, 1},
		{"false all_tenants", "all_tenants=0&with_count=true", 1, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodGet, project+"/snapshots/detail?"+test.query, "", adminAt, http.StatusOK)

			page, counted := decodeCountedList(t, body, "snapshots")
			assert.Len(t, page.Items, test.listed)
			require.True(t, counted)
			assert.Equal(t, test.count, *page.Count)
		})
	}
}
