package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesVolumeWithEscapedID(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	created, err := volumes.Create(ctx, clients.volume, volumes.CreateOpts{Size: 1, Name: "original"}, nil).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	baseline, err := volumes.Get(ctx, clients.volume, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", baseline.Status)
	escaped := fmt.Sprintf("%%%02x%s", created.ID[0], created.ID[1:])

	observed, err := volumes.Get(ctx, clients.volume, escaped).Extract()

	require.NoError(t, err)
	assert.Equal(t, baseline, observed)
	control := "/_sandstack/volume/volumes/" + created.ID
	for _, suffix := range []string{"/stale-detail", "/unavailable-detail"} {
		status, _, body := request(t, instance, http.MethodPut, control+suffix, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	_, err = volumeattach.Create(ctx, clients.compute, fixtureServerID, volumeattach.CreateOpts{VolumeID: created.ID}).Extract()
	require.NoError(t, err)
	name, description := "literal%31-name", "literal%32-description"
	updated, err := volumes.Update(ctx, clients.volume, escaped, volumes.UpdateOpts{Name: &name, Description: &description}).Extract()
	require.NoError(t, err)
	assert.Equal(t, name, updated.Name)
	assert.Equal(t, description, updated.Description)
	assert.Equal(t, "in-use", updated.Status)
	unchanged, err := volumes.Update(ctx, clients.volume, escaped, volumes.UpdateOpts{}).Extract()
	require.NoError(t, err)
	assert.True(t, unchanged.UpdatedAt.After(updated.UpdatedAt))
	updated.UpdatedAt = unchanged.UpdatedAt
	assert.Equal(t, updated, unchanged)
	_, err = volumes.Get(ctx, clients.volume, escaped).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	frozen, err := volumes.Get(ctx, clients.volume, escaped).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline, frozen)
	pages, err := volumes.List(clients.volume, volumes.ListOpts{Status: "in-use"}).AllPages(ctx)
	require.NoError(t, err)
	live, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	assert.Empty(t, updated.TenantID)
	assert.Equal(t, []volumes.Volume{*withVolumeTenant(updated, baseline.TenantID)}, live)
	err = volumes.Delete(ctx, clients.volume, escaped, nil).ExtractErr()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	require.NoError(t, volumeattach.Delete(ctx, clients.compute, fixtureServerID, created.ID).ExtractErr())
	status, _, body = request(t, instance, http.MethodDelete, control+"/stale-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	empty := ""
	cleared, err := volumes.Update(ctx, clients.volume, escaped, volumes.UpdateOpts{Name: &empty, Description: &empty}).Extract()
	require.NoError(t, err)
	assert.Empty(t, cleared.Name)
	assert.Empty(t, cleared.Description)
	var nullable struct {
		Volume map[string]json.RawMessage `json:"volume"`
	}
	_, err = clients.volume.Put(ctx, clients.volume.ServiceURL("volumes", escaped),
		map[string]any{"volume": map[string]any{"name": nil, "description": nil}}, &nullable,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	assert.JSONEq(t, `null`, string(nullable.Volume["name"]))
	assert.JSONEq(t, `null`, string(nullable.Volume["description"]))
	require.NoError(t, volumes.Delete(ctx, clients.volume, escaped, nil).ExtractErr())
	_, err = volumes.Get(ctx, clients.volume, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L68-L107
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L478-L515
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/openstack/wsgi.py#L1310-L1340
func TestCinderVolumeRoutesDecodeIDOnce(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			provider, second := authenticate(t, instance), authenticateSecond(t, instance)
			unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
			prefix := volumePath + "/" + volumeProjectID(t, provider) + "/volumes/"
			canonical, encoded := prefix+fixtureVolumeID, prefix+"%37"+fixtureVolumeID[1:]
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			payload, expected := "", http.StatusOK
			if method == http.MethodPut {
				payload = `{"volume":{"name":"wire%31-name","description":"literal%32"}}`
			}
			if method == http.MethodDelete {
				expected = http.StatusAccepted
			}
			status, _, baseline := request(t, instance, http.MethodGet, canonical, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", baseline)
			for _, denied := range []struct {
				path, token, kind string
				status            int
			}{
				{encoded, "invalid-token", "error", http.StatusUnauthorized},
				{encoded, "", "error", http.StatusUnauthorized},
				{volumePath + "/" + volumeProjectID(t, second) + "/volumes/%37" + fixtureVolumeID[1:], second.Token(), "itemNotFound", http.StatusNotFound},
				{encoded, unscoped.Token(), "badRequest", http.StatusBadRequest},
				{prefix + "%2537" + fixtureVolumeID[1:], provider.Token(), "itemNotFound", http.StatusNotFound},
			} {
				status, headers, body := request(t, instance, method, denied.path, payload, map[string]string{"X-Auth-Token": denied.token})
				requireNovaFault(t, denied.status, denied.kind, status, headers, body)
			}
			if method == http.MethodPut {
				status, headers, body := request(t, instance, method, encoded, `{"volume":{"name":1}}`, auth)
				requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
			}

			status, headers, body := request(t, instance, method, encoded, payload, auth)

			require.Equal(t, expected, status, "%s", body)
			assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
			assert.Equal(t, "no-store", headers.Get("Cache-Control"))
			if method == http.MethodDelete {
				assert.Empty(t, body)
				status, headers, body = request(t, instance, http.MethodGet, canonical, "", auth)
				requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
				return
			}
			requireJSON(t, headers)
			if method == http.MethodGet {
				assert.JSONEq(t, string(baseline), string(body))
				var detail struct {
					Volume map[string]json.RawMessage `json:"volume"`
				}
				require.NoError(t, json.Unmarshal(body, &detail))
				assert.JSONEq(t, fmt.Sprintf("%q", fixtureVolumeID), string(detail.Volume["id"]))
				assert.JSONEq(t, fmt.Sprintf(`[{"rel":"self","href":%q},{"rel":"bookmark","href":%q}]`,
					instance.URL+canonical,
					instance.URL+"/volume/"+volumeProjectID(t, provider)+"/volumes/"+fixtureVolumeID),
					string(detail.Volume["links"]))
				return
			}
			var changed struct {
				Volume map[string]json.RawMessage `json:"volume"`
			}
			require.NoError(t, json.Unmarshal(body, &changed))
			assert.JSONEq(t, fmt.Sprintf("%q", fixtureVolumeID), string(changed.Volume["id"]))
			assert.JSONEq(t, `"wire%31-name"`, string(changed.Volume["name"]))
			assert.JSONEq(t, `"literal%32"`, string(changed.Volume["description"]))
		})
	}
}
