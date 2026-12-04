package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/openstack/wsgi.py#L897-L902
func TestGophercloudUsesEquivalentEncodedProjectEndpointForVolumeLifecycle(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	canonical, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	projectID := volumeProjectID(t, provider)
	encodedProject := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	encoded := *canonical
	encoded.Endpoint = strings.Replace(canonical.Endpoint, projectID, encodedProject, 1)
	require.NotEqual(t, canonical.Endpoint, encoded.Endpoint)
	ctx := t.Context()
	baseline, err := volumes.Get(ctx, canonical, fixtureVolumeID).Extract()
	require.NoError(t, err)

	pages, err := volumes.List(&encoded, nil).AllPages(ctx)
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, *baseline, listed[0])
	read, err := volumes.Get(ctx, &encoded, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, read)
	created, err := volumes.Create(ctx, &encoded, volumes.CreateOpts{
		Size: 1, Name: "created%2Dname", Metadata: map[string]string{"purpose": "data%2Fvalue"},
	}, nil).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	current, err := volumes.Get(ctx, canonical, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", current.Status)
	assert.Equal(t, "created%2Dname", current.Name)
	assert.Equal(t, map[string]string{"purpose": "data%2Fvalue"}, current.Metadata)
	name := "updated%2Dname"
	updated, err := volumes.Update(ctx, &encoded, created.ID, volumes.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	assert.Equal(t, name, updated.Name)
	current, err = volumes.Get(ctx, canonical, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, name, current.Name)
	require.NoError(t, volumes.Delete(ctx, &encoded, created.ID, nil).ExtractErr())
	_, err = volumes.Get(ctx, canonical, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func TestEncodedVolumeProjectGatePreservesOrderingAndTenantIsolation(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	secondary := authenticateSecond(t, instance)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	projectID := volumeProjectID(t, provider)
	secondProject := volumeProjectID(t, secondary)
	encodedProject := fmt.Sprintf("%%%02X%s", projectID[0], projectID[1:])
	encodedSecond := fmt.Sprintf("%%%02X%s", secondProject[0], secondProject[1:])
	canonical := volumePath + "/" + projectID + "/volumes/" + fixtureVolumeID
	equivalent := volumePath + "/" + encodedProject + "/volumes/" + fixtureVolumeID
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", baseline)
	status, _, body := request(t, instance, http.MethodGet, equivalent, "", auth)
	if assert.Equal(t, http.StatusOK, status, "%s", body) {
		assert.JSONEq(t, string(baseline), string(body), "links and ownership remain canonical")
	}
	wrong := volumePath + "/00000000000000000000000000000000/volumes/" + fixtureVolumeID
	for _, test := range []struct {
		name, path, token, version string
		status                     int
		message                    string
	}{
		{"missing token before version and project", wrong, "", "volume malformed", 401, ""},
		{"invalid token before project", wrong, "invalid", "volume 3.0", 401, ""},
		{"unscoped before version and project", wrong, unscoped.Token(), "volume 3.1", 403, "A project-scoped token is required."},
		{"version before project mismatch", wrong, provider.Token(), "volume 3.45", 406, "Version 3.45 is not supported by the API. Minimum is 3.0 and maximum is 3.44."},
		{"malformed version before project mismatch", wrong, provider.Token(), "volume malformed", 400, "API Version String malformed is of invalid format. Must be of format MajorNum.MinorNum."},
		{"wrong project", wrong, provider.Token(), "volume 3.0", 400, "The URL project does not match the token's project."},
		{"double encoded project", volumePath + "/" + strings.Replace(encodedProject, "%", "%25", 1) + "/volumes/" + fixtureVolumeID, provider.Token(), "volume 3.0", 400, "The URL project does not match the token's project."},
		{"foreign token mismatched prefix", equivalent, secondary.Token(), "volume 3.0", 400, "The URL project does not match the token's project."},
		{"foreign volume under own encoded prefix", volumePath + "/" + encodedSecond + "/volumes/" + fixtureVolumeID, secondary.Token(), "volume 3.0", 404, "Volume " + fixtureVolumeID + " could not be found."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodGet, test.path, "", map[string]string{
				"X-Auth-Token": test.token, "OpenStack-API-Version": test.version,
			})
			assert.Equal(t, test.status, status, "%s", body)
			if test.message != "" {
				assert.Contains(t, string(body), test.message)
			}
		})
	}
	status, _, body = request(t, instance, http.MethodGet,
		volumePath+"/"+encodedSecond+"/volumes/detail", "",
		map[string]string{"X-Auth-Token": secondary.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"volumes":[]}`, string(body))
}
