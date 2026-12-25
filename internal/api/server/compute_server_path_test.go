package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RFC 3986 sections 2.3 and 2.4 require equivalent unreserved characters
// and decoding each captured path component only once.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
func TestGophercloudReadsEncodedServerIDAndConsumesItsDetailFailure(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	baseline, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	escapedID := "%64" + fixtureServerID[1:]
	encoded, err := servers.Get(t.Context(), compute, escapedID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, encoded)

	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, unavailableControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = servers.Get(t.Context(), compute, escapedID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := servers.Get(t.Context(), compute, fixtureServerID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, recovered)
}

func TestComputeEncodedServerAndProjectPathsPreserveScopeAndLinks(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := routerProjectID(t, provider)
	escapedProject := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	escapedServer := "%64" + fixtureServerID[1:]
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	canonical := computePath + "/" + projectID + "/servers/" + fixtureServerID
	status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", baseline)

	for _, path := range []string{
		computePath + "/" + projectID + "/servers/" + escapedServer,
		computePath + "/" + escapedProject + "/servers/" + fixtureServerID,
		computePath + "/" + escapedProject + "/servers/" + escapedServer,
	} {
		status, _, body := request(t, instance, http.MethodGet, path, "", auth)
		if assert.Equal(t, http.StatusOK, status, "%s: %s", path, body) {
			assert.JSONEq(t, string(baseline), string(body), "canonical links must be preserved")
		}
	}

	for _, test := range []struct {
		name   string
		path   string
		status int
	}{
		{"encoded foreign project", computePath + "/%66oreign/servers/" + escapedServer, http.StatusBadRequest},
		{"double encoded project", computePath + "/" + strings.Replace(escapedProject, "%", "%25", 1) + "/servers/" + fixtureServerID, http.StatusBadRequest},
		{"double encoded server", computePath + "/servers/%2564" + fixtureServerID[1:], http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodGet, test.path, "", auth)
			assert.Equal(t, test.status, status, "%s", body)
		})
	}

	path := computePath + "/" + escapedProject + "/servers/" + escapedServer
	for _, headers := range []map[string]string{nil, {"X-Auth-Token": "invalid"}} {
		status, _, body := request(t, instance, http.MethodGet, path, "", headers)
		assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for path, expected := range map[string]int{
		path: http.StatusBadRequest, computePath + "/servers/" + escapedServer: http.StatusForbidden,
	} {
		status, _, body := request(t, instance, http.MethodGet, path, "",
			map[string]string{"X-Auth-Token": unscoped.Token()})
		assert.Equal(t, expected, status, "%s", body)
	}
}
