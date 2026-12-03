package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func volumeVersionsBody(baseURL string) string {
	return `{"versions":[{
		"id":"v3.0",
		"status":"CURRENT",
		"version":"3.44",
		"min_version":"3.0",
		"updated":"2023-08-31T00:00:00Z",
		"links":[
			{"rel":"describedby","type":"text/html","href":"https://docs.openstack.org/"},
			{"rel":"self","href":"` + baseURL + `/volume/v3/"}
		],
		"media-types":[{"base":"application/json","type":"application/vnd.openstack.volume+json;version=3"}]
	}]}`
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/api-paste.ini#L5-L17
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/versions.py#L35-L92
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/views/versions.py#L50-L81
func TestVolumeVersionDocumentsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	expected := volumeVersionsBody(instance.URL)

	for _, test := range []struct {
		name   string
		path   string
		token  string
		status int
	}{
		{"service root without token", "/volume/", "", http.StatusMultipleChoices},
		{"service root without slash", "/volume", "", http.StatusMultipleChoices},
		{"service root with token", "/volume/", provider.Token(), http.StatusMultipleChoices},
		{"version root with project token", volumePath + "/", provider.Token(), http.StatusOK},
		{"version root without slash", volumePath, provider.Token(), http.StatusOK},
		{"version root with unscoped token", volumePath + "/", unscoped.Token(), http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := map[string]string{}
			if test.token != "" {
				headers["X-Auth-Token"] = test.token
			}

			status, responseHeaders, body := request(t, instance, http.MethodGet, test.path, "", headers)

			require.Equal(t, test.status, status, "%s", body)
			requireJSON(t, responseHeaders)
			assert.JSONEq(t, expected, string(body))
			assert.Equal(t, "volume 3.0", responseHeaders.Get("OpenStack-API-Version"))
			assert.NotEmpty(t, responseHeaders.Get("X-Openstack-Request-Id"))
		})
	}
}

func TestVolumeVersionDocumentsNegotiateAndAuthenticate(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)

	for _, test := range []struct {
		name     string
		path     string
		headers  map[string]string
		status   int
		response string
	}{
		{
			name: "version root without token", path: volumePath + "/",
			status: http.StatusUnauthorized,
		},
		{
			name: "version root with invalid token", path: volumePath + "/",
			headers: map[string]string{"X-Auth-Token": "invalid-token"}, status: http.StatusUnauthorized,
		},
		{
			name: "service root at latest", path: "/volume/",
			headers: map[string]string{"OpenStack-API-Version": "volume latest"},
			status:  http.StatusMultipleChoices, response: "volume 3.44",
		},
		{
			name: "service root above maximum", path: "/volume/",
			headers: map[string]string{"OpenStack-API-Version": "volume 3.45"},
			status:  http.StatusNotAcceptable, response: "volume 3.45",
		},
		{
			name: "version root at a middle version", path: volumePath + "/",
			headers: map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.27"},
			status:  http.StatusOK, response: "volume 3.27",
		},
		{
			name: "version root above maximum", path: volumePath + "/",
			headers: map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.45"},
			status:  http.StatusNotAcceptable, response: "volume 3.45",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, test.path, "", test.headers)

			require.Equal(t, test.status, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, test.response, headers.Get("OpenStack-API-Version"))
			if test.status == http.StatusNotAcceptable {
				assert.JSONEq(t, `{"computeFault":{"code":406,"message":"Version 3.45 is not supported by the API. `+
					`Minimum is 3.0 and maximum is 3.44."}}`, string(body))
			}
		})
	}
}

func TestGophercloudDiscoversVolumeMicroversionRange(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	versionedEndpoint, err := utils.BaseVersionedEndpoint(storage.Endpoint)
	require.NoError(t, err)
	require.Equal(t, instance.URL+volumePath+"/", versionedEndpoint)
	discovery := *storage
	discovery.Endpoint = versionedEndpoint

	supported, err := utils.GetSupportedMicroversions(t.Context(), &discovery)

	require.NoError(t, err)
	assert.Equal(t, utils.SupportedMicroversions{MinMajor: 3, MinMinor: 0, MaxMajor: 3, MaxMinor: 44}, supported)

	versioned, err := utils.RequireMicroversion(t.Context(), discovery, "3.44")

	require.NoError(t, err)
	assert.Equal(t, "3.44", versioned.Microversion)

	_, err = utils.RequireMicroversion(t.Context(), discovery, "3.45")

	assert.ErrorContains(t, err, "microversion 3.45 not supported")
}

func TestGophercloudListsBlockStorageVersions(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)

	versions, err := utils.GetServiceVersions(t.Context(), provider, instance.URL+"/volume/", true)

	require.NoError(t, err)
	require.Len(t, versions, 1)
	assert.Equal(t, utils.SupportedVersion{
		Major: 3, Minor: 0, Status: utils.StatusCurrent,
		SupportedMicroversions: utils.SupportedMicroversions{MinMajor: 3, MinMinor: 0, MaxMajor: 3, MaxMinor: 44},
	}, versions[0])
}
