package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/apiversions"
	"github.com/gophercloud/gophercloud/v2/openstack/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func computeVersionCall(
	t *testing.T, instance *httptest.Server, token, version, method, path, body string,
) (int, http.Header, []byte) {
	t.Helper()
	headers := map[string]string{}
	if token != "" {
		headers["X-Auth-Token"] = token
	}
	if version != "" {
		headers["OpenStack-API-Version"] = "compute " + version
	}
	return request(t, instance, method, computePath+path, body, headers)
}

func requireComputeVersion(t *testing.T, version string, headers http.Header) {
	t.Helper()
	assert.Equal(t, "compute "+version, headers.Get("OpenStack-API-Version"))
	assert.Equal(t, version, headers.Get("X-OpenStack-Nova-API-Version"))
	assert.Equal(t, []string{"OpenStack-API-Version", "X-OpenStack-Nova-API-Version"}, headers.Values("Vary"))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/etc/nova/api-paste.ini#L18-L80
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/versions.py#L33-L128
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/versions.py#L50-L95
func TestComputeVersionDocumentsWire(t *testing.T) {
	instance := startServer(t, "")
	token, projectID := primaryComputeToken(t, instance)
	document := `{"version":{
		"id":"v2.1","status":"CURRENT","version":"2.101","min_version":"2.1",
		"updated":"2013-07-23T11:33:21Z",
		"links":[
			{"rel":"self","href":"` + instance.URL + `/compute/v2.1/"},
			{"rel":"describedby","type":"text/html","href":"http://docs.openstack.org/"}
		],
		"media-types":[{"base":"application/json","type":"application/vnd.openstack.compute+json;version=2.1"}]
	}}`

	for _, path := range []string{"/compute", "/compute/"} {
		t.Run("service root "+path, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, path, "",
				map[string]string{"OpenStack-API-Version": "compute 9.9"})

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, `{"versions":[{
				"id":"v2.1","status":"CURRENT","version":"2.101","min_version":"2.1",
				"updated":"2013-07-23T11:33:21Z",
				"links":[{"rel":"self","href":"`+instance.URL+`/compute/v2.1/"}]
			}]}`, string(body))
			assert.Empty(t, headers.Get("OpenStack-API-Version"))
			assert.Empty(t, headers.Get("X-Openstack-Request-Id"))
		})
	}

	for _, test := range []struct {
		name  string
		path  string
		token string
	}{
		{"version root without token", "/", ""},
		{"version root without slash", "", ""},
		{"project version root", "/" + projectID + "/", token},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, test.token, "2.101", http.MethodGet, test.path, "")

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, document, string(body))
			requireComputeVersion(t, "2.101", headers)
			assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
		})
	}

	status, headers, body := computeVersionCall(t, instance, "", "2.102", http.MethodGet, "/", "")
	requireNovaMessage(t, http.StatusNotAcceptable, "computeFault",
		"Version 2.102 is not supported by the API. Minimum is 2.1 and maximum is 2.101.", status, headers, body)
	requireComputeVersion(t, "2.102", headers)

	status, headers, body = computeVersionCall(t, instance, "", "", http.MethodGet, "/"+projectID+"/", "")
	require.Equal(t, http.StatusUnauthorized, status, "%s", body)
	requireJSON(t, headers)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/apiversions/urls.go#L10-L20
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/utils/discovery.go#L164-L263
func TestGophercloudDiscoversComputeMicroversionRange(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)

	pages, err := apiversions.List(compute).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := apiversions.ExtractAPIVersions(pages)
	require.NoError(t, err)
	current, err := apiversions.Get(t.Context(), compute, "v2.1").Extract()
	require.NoError(t, err)
	supported, err := utils.GetSupportedMicroversions(t.Context(), compute)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, "v2.1", listed[0].ID)
	assert.Equal(t, "2.101", listed[0].Version)
	assert.Equal(t, "2.1", listed[0].MinVersion)
	assert.Equal(t, "CURRENT", current.Status)
	assert.Equal(t, "2.101", current.Version)
	assert.Equal(t, utils.SupportedMicroversions{MinMajor: 2, MinMinor: 1, MaxMajor: 2, MaxMinor: 101}, supported)
	required, err := utils.RequireMicroversion(t.Context(), *compute, "2.101")
	require.NoError(t, err)
	assert.Equal(t, "2.101", required.Microversion)
	_, err = utils.RequireMicroversion(t.Context(), *compute, "2.102")
	assert.Error(t, err)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L149-L174
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L492-L503
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L900-L935
// https://github.com/openstack/microversion-parse/blob/1.0.1/microversion_parse/__init__.py#L50-L113
func TestComputeMicroversionNegotiationWire(t *testing.T) {
	instance := startServer(t, "")
	token, projectID := primaryComputeToken(t, instance)
	routes := []string{
		"/servers/" + fixtureServerID, "/servers/detail", "/os-keypairs", "/os-server-groups", "/limits",
		"/os-availability-zone", "/" + projectID + "/servers", "/flavors/1", "/flavors/detail",
	}

	for _, test := range []struct {
		name    string
		headers map[string]string
		version string
	}{
		{"default", nil, "2.1"},
		{"standard header", map[string]string{"OpenStack-API-Version": "compute 2.74"}, "2.74"},
		{"legacy header", map[string]string{"X-OpenStack-Nova-API-Version": "2.19"}, "2.19"},
		{"latest", map[string]string{"OpenStack-API-Version": "compute latest"}, "2.101"},
		{"legacy latest", map[string]string{"X-OpenStack-Nova-API-Version": "latest"}, "2.101"},
		{"other services", map[string]string{"OpenStack-API-Version": "volume 3.5, COMPUTE 2.9"}, "2.9"},
		{"last compute entry", map[string]string{"OpenStack-API-Version": "compute 2.3,compute 2.9"}, "2.9"},
		{"standard header precedes legacy", map[string]string{
			"OpenStack-API-Version": "compute 2.4", "X-OpenStack-Nova-API-Version": "2.6",
		}, "2.4"},
		{"legacy fallback", map[string]string{
			"OpenStack-API-Version": "volume 3.5", "X-OpenStack-Nova-API-Version": "2.6",
		}, "2.6"},
	} {
		for _, route := range routes {
			t.Run(test.name+" "+route, func(t *testing.T) {
				headers := map[string]string{"X-Auth-Token": token}
				for name, value := range test.headers {
					headers[name] = value
				}

				status, responseHeaders, body := request(t, instance, http.MethodGet, computePath+route, "", headers)

				require.Equal(t, http.StatusOK, status, "%s", body)
				requireComputeVersion(t, test.version, responseHeaders)
			})
		}
	}

	for _, test := range []struct {
		name    string
		version string
		routes  []string
	}{
		{"above maximum", "2.102", routes},
		{"below minimum", "2.0", routes},
		{"next major", "3.0", routes},
	} {
		for _, route := range test.routes {
			t.Run(test.name+" "+route, func(t *testing.T) {
				status, headers, body := computeVersionCall(t, instance, token, test.version, http.MethodGet, route, "")

				requireNovaMessage(t, http.StatusNotAcceptable, "computeFault", "Version "+test.version+
					" is not supported by the API. Minimum is 2.1 and maximum is 2.101.", status, headers, body)
				requireComputeVersion(t, test.version, headers)
			})
		}
	}

	for _, value := range []string{"bad", "2", "2.01", "02.1", "2.1.1"} {
		t.Run("invalid "+value, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, token, value, http.MethodGet, routes[0], "")

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", "API Version String "+value+
				" is of invalid format. Must be of format MajorNum.MinorNum.", status, headers, body)
			assert.Empty(t, headers.Get("OpenStack-API-Version"))
			assert.Empty(t, headers.Values("Vary"))
		})
	}

	status, headers, body := computeVersionCall(t, instance, token, "2.55", http.MethodGet, "/flavors/1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireComputeVersion(t, "2.55", headers)
	assert.Contains(t, string(body), `"description":null`)
	status, headers, body = computeVersionCall(t, instance, token, "2.54", http.MethodGet, "/flavors/1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireComputeVersion(t, "2.54", headers)
	assert.NotContains(t, string(body), `"description"`)
	status, headers, body = computeVersionCall(t, instance, token, "latest", http.MethodGet, "/flavors/1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireComputeVersion(t, "2.101", headers)
	assert.Contains(t, string(body), `"description":null`)

	status, headers, body = computeVersionCall(t, instance, token, "2.50", http.MethodGet, "/servers/missing", "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Instance missing could not be found.",
		status, headers, body)
	requireComputeVersion(t, "2.50", headers)
}
