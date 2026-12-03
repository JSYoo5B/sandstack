package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L223-L245
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L51-L66
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
func TestVolumeSummaryByMicroversionWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	collection := volumePath + "/" + volumeProjectID(t, provider) + "/volumes"
	auth := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.44"}
	status, _, body := request(t, instance, http.MethodPost, collection,
		`{"volume":{"size":2,"metadata":{"tier":"gold","env":"prod"}}}`, auth)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, collection,
		`{"volume":{"size":4,"metadata":{"tier":"bronze"}}}`, auth)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	for _, test := range []struct {
		header   string
		response string
		status   int
		body     string
	}{
		{
			response: "volume 3.0", status: http.StatusNotFound,
			body: `{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`,
		},
		{
			header: "volume 3.11", response: "volume 3.11", status: http.StatusNotFound,
			body: `{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`,
		},
		{
			header: "volume 3.12", response: "volume 3.12", status: http.StatusOK,
			body: `{"volume-summary":{"total_count":3,"total_size":7}}`,
		},
		{
			header: "volume 3.35", response: "volume 3.35", status: http.StatusOK,
			body: `{"volume-summary":{"total_count":3,"total_size":7}}`,
		},
		{
			header: "volume 3.36", response: "volume 3.36", status: http.StatusOK,
			body: `{"volume-summary":{"total_count":3,"total_size":7,` +
				`"metadata":{"env":["prod"],"tier":["bronze","gold"]}}}`,
		},
		{
			header: "volume latest", response: "volume 3.44", status: http.StatusOK,
			body: `{"volume-summary":{"total_count":3,"total_size":7,` +
				`"metadata":{"env":["prod"],"tier":["bronze","gold"]}}}`,
		},
	} {
		t.Run(test.response, func(t *testing.T) {
			headers := map[string]string{"X-Auth-Token": provider.Token()}
			if test.header != "" {
				headers["OpenStack-API-Version"] = test.header
			}

			status, responseHeaders, body := request(t, instance, http.MethodGet, collection+"/summary", "", headers)

			require.Equal(t, test.status, status, "%s", body)
			requireJSON(t, responseHeaders)
			assert.Equal(t, test.response, responseHeaders.Get("OpenStack-API-Version"))
			assert.Equal(t, []string{"OpenStack-API-Version"}, responseHeaders.Values("Vary"))
			assert.NotEmpty(t, responseHeaders.Get("X-Openstack-Request-Id"))
			assert.JSONEq(t, test.body, string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L228-L236
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/api_utils.py#L69-L84
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L688-L703
func TestVolumeSummaryIgnoresQueryParametersWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	summary := volumePath + "/" + volumeProjectID(t, provider) + "/volumes/summary"
	headers := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.36"}
	status, _, baseline := request(t, instance, http.MethodGet, summary, "", headers)
	require.Equal(t, http.StatusOK, status, "%s", baseline)

	for _, query := range []string{
		"all_tenants=1",
		"name=missing&status=error",
		"metadata=%7B%22tier%22%3A%22gold%22%7D",
		"limit=0&offset=5&sort=name",
		"with_count=true",
		"unknown=value",
	} {
		t.Run(query, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodGet, summary+"?"+query, "", headers)

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, string(baseline), string(body))
		})
	}
	assert.JSONEq(t, `{"volume-summary":{"total_count":1,"total_size":1,"metadata":{}}}`, string(baseline))
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2757-L2804
func TestVolumeSummaryCoversOnlyTheTokenProjectWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	createControlFixture(t, instance, secondFixtureBody)
	primary := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	primaryCollection := volumePath + "/" + volumeProjectID(t, primary) + "/volumes"
	secondCollection := volumePath + "/" + volumeProjectID(t, second) + "/volumes"
	primaryHeaders := map[string]string{"X-Auth-Token": primary.Token(), "OpenStack-API-Version": "volume 3.36"}
	secondHeaders := map[string]string{"X-Auth-Token": second.Token(), "OpenStack-API-Version": "volume 3.36"}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	summarize := func(collection string, headers map[string]string) string {
		t.Helper()
		status, responseHeaders, body := request(t, instance, http.MethodGet, collection+"/summary", "", headers)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, responseHeaders)
		return string(body)
	}
	empty := summarize(secondCollection, secondHeaders)
	status, _, body := request(t, instance, http.MethodPost, secondCollection,
		`{"volume":{"size":3,"metadata":{"tier":"gold"}}}`, secondHeaders)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+created.Volume.ID+"/fault", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	secondSummary := summarize(secondCollection, secondHeaders)
	primarySummary := summarize(primaryCollection, primaryHeaders)

	assert.JSONEq(t, `{"volume-summary":{"total_count":0,"total_size":0,"metadata":{}}}`, empty)
	assert.JSONEq(t, `{"volume-summary":{"total_count":1,"total_size":3,"metadata":{"tier":["gold"]}}}`,
		secondSummary)
	assert.JSONEq(t, `{"volume-summary":{"total_count":1,"total_size":1,"metadata":{}}}`, primarySummary)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2757-L2804
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2108-L2147
func TestVolumeSummaryDropsDeletedVolumesWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	collection := volumePath + "/" + volumeProjectID(t, provider) + "/volumes"
	headers := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.36"}
	status, _, body := request(t, instance, http.MethodPost, collection,
		`{"volume":{"size":5,"metadata":{"tier":"silver"}}}`, headers)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+created.Volume.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, before := request(t, instance, http.MethodGet, collection+"/summary", "", headers)
	require.Equal(t, http.StatusOK, status, "%s", before)
	require.JSONEq(t, `{"volume-summary":{"total_count":2,"total_size":6,"metadata":{"tier":["silver"]}}}`,
		string(before))
	status, _, body = request(t, instance, http.MethodDelete, collection+"/"+created.Volume.ID, "", headers)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	status, _, after := request(t, instance, http.MethodGet, collection+"/summary", "", headers)

	require.Equal(t, http.StatusOK, status, "%s", after)
	assert.JSONEq(t, `{"volume-summary":{"total_count":1,"total_size":1,"metadata":{}}}`, string(after))
}

func TestVolumeSummaryPathKeepsVolumeMethodsWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	summary := volumePath + "/" + volumeProjectID(t, provider) + "/volumes/summary"
	headers := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.12"}

	for _, test := range []struct {
		method string
		body   string
	}{
		{method: http.MethodPut, body: `{"volume":{"name":"renamed"}}`},
		{method: http.MethodDelete},
	} {
		t.Run(test.method, func(t *testing.T) {
			status, responseHeaders, body := request(t, instance, test.method, summary, test.body, headers)

			require.Equal(t, http.StatusNotFound, status, "%s", body)
			requireJSON(t, responseHeaders)
			assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"The volume could not be found."}}`, string(body))
		})
	}
}
