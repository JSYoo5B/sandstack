package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudDiscoversEscapedVolumeTypesBeforeCreation(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()

	defaultType, err := volumetypes.Get(ctx, clients.volume, "%64efault").Extract()

	require.NoError(t, err)
	assert.Equal(t, fixtureVolumeTypeID, defaultType.ID)
	assert.Equal(t, "standard", defaultType.Name)
	assert.False(t, defaultType.PublicAccess)
	for _, id := range []string{defaultType.ID, performanceVolumeTypeID} {
		escaped := fmt.Sprintf("%%%02x%s", id[0], id[1:])
		canonical, err := volumetypes.Get(ctx, clients.volume, id).Extract()
		require.NoError(t, err)
		observed, err := volumetypes.Get(ctx, clients.volume, escaped).Extract()
		require.NoError(t, err)
		assert.Equal(t, canonical, observed)
		assert.True(t, observed.PublicAccess)
		created, err := volumes.Create(ctx, clients.volume, volumes.CreateOpts{
			Size: 1, Name: "from-escaped-type", VolumeType: observed.Name,
		}, nil).Extract()
		require.NoError(t, err)
		assert.Equal(t, observed.Name, created.VolumeType)
		status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "",
			map[string]string{"X-SandStack-Admin-Token": adminToken})
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		available, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, "available", available.Status)
		assert.Equal(t, observed.Name, available.VolumeType)
	}
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/types.py#L50-L70
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/volume_types.py#L172-L211
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_type_access.py#L59-L70
func TestCinderVolumeTypeRouteDecodesSelectorOnce(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	base := volumePath + "/" + volumeProjectID(t, provider) + "/types/"
	for _, fixture := range []struct {
		id, escaped, name, description string
		legacy                         bool
	}{
		{"default", "%64efault", "standard", "Standard SandStack volume type", false},
		{fixtureVolumeTypeID, "%33" + fixtureVolumeTypeID[1:], "standard", "Standard SandStack volume type", true},
		{performanceVolumeTypeID, "%36" + performanceVolumeTypeID[1:], "performance", "Performance SandStack volume type", true},
	} {
		t.Run(fixture.id, func(t *testing.T) {
			status, _, canonical := request(t, instance, http.MethodGet, base+fixture.id, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", canonical)
			id := fixture.id
			if id == "default" {
				id = fixtureVolumeTypeID
			}
			legacy := ""
			if fixture.legacy {
				legacy = `,"os-volume-type-access:is_public":true`
			}
			expected := fmt.Sprintf(`{"volume_type":{"id":%q,"name":%q,"description":%q,"is_public":true,"extra_specs":{}%s}}`,
				id, fixture.name, fixture.description, legacy)
			assert.JSONEq(t, expected, string(canonical))

			status, headers, body := request(t, instance, http.MethodGet, base+fixture.escaped, "", auth)

			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			assert.JSONEq(t, expected, string(body))
			assert.JSONEq(t, string(canonical), string(body))
			status, _, body = request(t, instance, http.MethodGet,
				volumePath+"/"+volumeProjectID(t, second)+"/types/"+fixture.escaped, "",
				map[string]string{"X-Auth-Token": second.Token()})
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, expected, string(body))
		})
	}
	for _, unknown := range []string{
		"standard", "performance", "%73tandard", "%70erformance",
		"%2564efault", "%2533" + fixtureVolumeTypeID[1:], "%2536" + performanceVolumeTypeID[1:],
	} {
		status, headers, body := request(t, instance, http.MethodGet, base+unknown, "", auth)
		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
	}
	for _, credentials := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
		status, headers, body := request(t, instance, http.MethodGet, base+"%64efault", "", credentials)
		requireNovaFault(t, http.StatusUnauthorized, "unauthorized", status, headers, body)
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	status, headers, body := request(t, instance, http.MethodGet, base+"%64efault", "",
		map[string]string{"X-Auth-Token": unscoped.Token()})
	requireNovaFault(t, http.StatusForbidden, "forbidden", status, headers, body)
	status, headers, body = request(t, instance, http.MethodGet,
		volumePath+"/"+volumeProjectID(t, second)+"/types/%64efault", "", auth)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
}
