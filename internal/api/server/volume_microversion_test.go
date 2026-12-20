package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVolumeMicroversionNegotiationWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	detail := volumePath + "/" + volumeProjectID(t, provider) + "/volumes/" + fixtureVolumeID
	const malformed = "The server could not comply with the request since\r\n" +
		"it is either malformed or otherwise incorrect.\r\n"
	const serverError = "The server has either erred or is incapable of performing\r\n" +
		"the requested operation.\r\n"

	for _, test := range []struct {
		name     string
		header   string
		status   int
		response string
		fault    string
	}{
		{name: "absent header", status: http.StatusOK, response: "volume 3.0"},
		{name: "explicit minimum", header: "volume 3.0", status: http.StatusOK, response: "volume 3.0"},
		{name: "explicit middle", header: "volume 3.27", status: http.StatusOK, response: "volume 3.27"},
		{name: "explicit maximum", header: "volume 3.71", status: http.StatusOK, response: "volume 3.71"},
		{name: "latest", header: "volume latest", status: http.StatusOK, response: "volume 3.71"},
		{
			name: "several services", header: "compute 2.22, volume 3.12, identity 3.0",
			status: http.StatusOK, response: "volume 3.12",
		},
		{
			name: "above advertised maximum", header: "volume 3.72",
			status: http.StatusNotAcceptable, response: "volume 3.72",
			fault: `{"computeFault":{"code":406,"message":"Version 3.72 is not supported by the API. ` +
				`Minimum is 3.0 and maximum is 3.71."}}`,
		},
		{
			name: "legacy version", header: "volume 2.0", status: http.StatusNotAcceptable,
			fault: `{"computeFault":{"code":406,"message":"Version 2.0 is not supported by the API. ` +
				`Minimum is 3.0 and maximum is 3.71."}}`,
		},
		{
			name: "invalid format", header: "volume 3.x", status: http.StatusBadRequest,
			fault: `{"badRequest":{"code":400,"message":"API Version String 3.x is of invalid format. ` +
				`Must be of format MajorNum.MinorNum."}}`,
		},
		{
			name: "no volume entry", header: "compute 2.1", status: http.StatusBadRequest,
			fault: string(mustJSON(t, map[string]any{"badRequest": map[string]any{"code": 400, "message": malformed}})),
		},
		{
			name: "volume entry without version", header: "volume", status: http.StatusInternalServerError,
			fault: string(mustJSON(t, map[string]any{
				"computeFault": map[string]any{"code": 500, "message": serverError},
			})),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := map[string]string{"X-Auth-Token": provider.Token()}
			if test.header != "" {
				headers["OpenStack-API-Version"] = test.header
			}

			status, responseHeaders, body := request(t, instance, http.MethodGet, detail, "", headers)

			require.Equal(t, test.status, status, "%s", body)
			requireJSON(t, responseHeaders)
			assert.Equal(t, test.response, responseHeaders.Get("OpenStack-API-Version"))
			if test.response == "" {
				assert.Empty(t, responseHeaders.Values("Vary"))
			} else {
				assert.Equal(t, []string{"OpenStack-API-Version"}, responseHeaders.Values("Vary"))
			}
			if test.fault != "" {
				assert.JSONEq(t, test.fault, string(body))
			}
		})
	}
}

func TestGophercloudListsVolumesAtNegotiatedMicroversions(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)

	for _, microversion := range []string{"", "3.0", "3.44", "3.47", "3.58", "3.66", "3.67", "3.68", "3.69", "3.70", "3.71", "latest"} {
		t.Run("microversion "+microversion, func(t *testing.T) {
			client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
				Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
			})
			require.NoError(t, err)
			client.Microversion = microversion

			pages, err := volumes.List(client, nil).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := volumes.ExtractVolumes(pages)

			require.NoError(t, err)
			require.Len(t, listed, 1)
			assert.Equal(t, fixtureVolumeID, listed[0].ID)
		})
	}

	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	client.Microversion = "3.72"

	_, err = volumes.List(client, nil).AllPages(t.Context())

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotAcceptable), "%v", err)
}
