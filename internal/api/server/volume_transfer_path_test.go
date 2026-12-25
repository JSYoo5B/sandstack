package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/transfers"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/transfer/api.py#L235-L247
func TestGophercloudTransfersVolumeThroughEncodedTransferIDs(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	donor, receiver := staleVolumeClient(t, primary), staleVolumeClient(t, secondary)
	ctx := t.Context()
	cancelled, err := transfers.Create(ctx, donor, transfers.CreateOpts{
		VolumeID: fixtureVolumeID, Name: "cancel%2Dname",
	}).Extract()
	require.NoError(t, err)
	canonical, err := transfers.Get(ctx, donor, cancelled.ID).Extract()
	require.NoError(t, err)
	encoded := strings.Replace(cancelled.ID, "-", "%2D", 1)

	read, err := transfers.Get(ctx, donor, encoded).Extract()
	require.NoError(t, err)
	assert.Equal(t, canonical, read)
	assert.Empty(t, read.AuthKey)
	require.NoError(t, transfers.Delete(ctx, donor, encoded).ExtractErr())
	available, err := volumes.Get(ctx, donor, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", available.Status)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, staleVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	name := "current%2Dvolume"
	_, err = volumes.Update(ctx, donor, fixtureVolumeID, volumes.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	pending, err := transfers.Create(ctx, donor, transfers.CreateOpts{
		VolumeID: fixtureVolumeID, Name: "handoff%2Dname",
	}).Extract()
	require.NoError(t, err)
	encoded = strings.Replace(pending.ID, "-", "%2D", 1)
	status, _, body = request(t, instance, http.MethodPut, unavailableVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = transfers.Get(ctx, donor, encoded).Extract()
	require.NoError(t, err)

	accepted, err := transfers.Accept(ctx, receiver, encoded, transfers.AcceptOpts{AuthKey: pending.AuthKey}).Extract()

	require.NoError(t, err)
	assert.Equal(t, pending.ID, accepted.ID)
	assert.Equal(t, fixtureVolumeID, accepted.VolumeID)
	assert.Equal(t, "handoff%2Dname", accepted.Name)
	assert.Empty(t, accepted.AuthKey)
	assert.Contains(t, accepted.Links, map[string]string{
		"rel": "self", "href": instance.URL + volumePath + "/" + volumeProjectID(t, secondary) + "/os-volume-transfer/" + pending.ID,
	})
	_, err = volumes.Get(ctx, donor, fixtureVolumeID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = volumes.Get(ctx, receiver, fixtureVolumeID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	moved, err := volumes.Get(ctx, receiver, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", moved.Status)
	assert.Equal(t, name, moved.Name)
	assert.Equal(t, volumeProjectID(t, secondary), moved.TenantID)
	assert.Equal(t, fixtureUserID(t, secondary), moved.UserID)
	for _, client := range []*gophercloud.ServiceClient{donor, receiver} {
		_, err := transfers.Get(ctx, client, pending.ID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
}

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_transfer.py#L42-L49
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_transfer.py#L110-L145
func TestEncodedTransferPathsPreserveProofAndOwnershipBoundaries(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primary, secondary := authenticate(t, instance), authenticateSecond(t, instance)
	donor, receiver := staleVolumeClient(t, primary), staleVolumeClient(t, secondary)
	ctx := t.Context()
	donorAuth := map[string]string{"X-Auth-Token": primary.Token()}
	receiverAuth := map[string]string{"X-Auth-Token": secondary.Token()}
	donorRoot := volumePath + "/" + volumeProjectID(t, primary) + "/os-volume-transfer/"
	receiverRoot := volumePath + "/" + volumeProjectID(t, secondary) + "/os-volume-transfer/"
	cancelled, err := transfers.Create(ctx, donor, transfers.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	encoded := strings.Replace(cancelled.ID, "-", "%2D", 1)
	status, _, canonical := request(t, instance, http.MethodGet, donorRoot+cancelled.ID, "", donorAuth)
	require.Equal(t, http.StatusOK, status, "%s", canonical)
	status, _, body := request(t, instance, http.MethodGet, donorRoot+encoded, "", donorAuth)
	if assert.Equal(t, http.StatusOK, status, "%s", body) {
		assert.JSONEq(t, string(canonical), string(body))
	}
	status, _, body = request(t, instance, http.MethodDelete, donorRoot+encoded, "", donorAuth)
	if assert.Equal(t, http.StatusAccepted, status, "%s", body) {
		assert.Empty(t, body)
	} else {
		// Keep the acceptance case independent when the encoded cancel regression fails.
		require.NoError(t, transfers.Delete(ctx, donor, cancelled.ID).ExtractErr())
	}
	pending, err := transfers.Create(ctx, donor, transfers.CreateOpts{VolumeID: fixtureVolumeID, Name: "wire%2Dhandoff"}).Extract()
	require.NoError(t, err)
	encoded = strings.Replace(pending.ID, "-", "%2D", 1)
	proof := fmt.Sprintf(`{"accept":{"auth_key":%q}}`, pending.AuthKey)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		status, _, body := request(t, instance, method, receiverRoot+encoded, "", receiverAuth)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	for _, denied := range []struct {
		token  string
		status int
	}{
		{"", http.StatusUnauthorized}, {"invalid", http.StatusUnauthorized},
		{unscoped.Token(), http.StatusBadRequest}, {secondary.Token(), http.StatusBadRequest},
	} {
		status, _, body := request(t, instance, http.MethodGet, donorRoot+encoded, "",
			map[string]string{"X-Auth-Token": denied.token})
		assert.Equal(t, denied.status, status, "%s", body)
	}
	for _, id := range []string{strings.Replace(pending.ID, "-", "%252D", 1), "missing%2Dtransfer"} {
		status, _, body := request(t, instance, http.MethodGet, donorRoot+id, "", donorAuth)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
		status, _, body = request(t, instance, http.MethodDelete, donorRoot+id, "", donorAuth)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
		status, _, body = request(t, instance, http.MethodPost, receiverRoot+id+"/accept", proof, receiverAuth)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	}
	require.NotEmpty(t, pending.AuthKey)
	literalKey := fmt.Sprintf("%%%02X%s", pending.AuthKey[0], pending.AuthKey[1:])
	status, _, body = request(t, instance, http.MethodPost, receiverRoot+encoded+"/accept",
		fmt.Sprintf(`{"accept":{"auth_key":%q}}`, literalKey), receiverAuth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "Invalid auth key:")
	status, _, body = request(t, instance, http.MethodDelete, donorRoot+encoded, `{}`, donorAuth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, strings.TrimSuffix(donorRoot, "/"),
		fmt.Sprintf(`{"transfer":{"volume_id":%q}}`, strings.Replace(fixtureVolumeID, "-", "%2D", 1)), donorAuth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)

	status, headers, body := request(t, instance, http.MethodPost, receiverRoot+encoded+"/accept", proof, receiverAuth)
	if assert.Equal(t, http.StatusAccepted, status, "%s", body) {
		requireJSON(t, headers)
		var result struct {
			Transfer transfers.Transfer `json:"transfer"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		assert.Equal(t, pending.ID, result.Transfer.ID)
		assert.Equal(t, fixtureVolumeID, result.Transfer.VolumeID)
		assert.Equal(t, "wire%2Dhandoff", result.Transfer.Name)
		assert.Empty(t, result.Transfer.AuthKey)
		assert.Contains(t, result.Transfer.Links, map[string]string{"rel": "self", "href": instance.URL + receiverRoot + pending.ID})
		_, err := volumes.Get(ctx, donor, fixtureVolumeID).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
		moved, err := volumes.Get(ctx, receiver, fixtureVolumeID).Extract()
		require.NoError(t, err)
		assert.Equal(t, volumeProjectID(t, secondary), moved.TenantID)
	}
}
