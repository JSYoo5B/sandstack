package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L85-L104
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L6855-L6872
func TestCinderAdministratorListsEveryProjectsTransfersWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	member := map[string]string{"X-Auth-Token": provider.Token()}
	project := volumePath + "/" + volumeProjectID(t, provider)
	token := issueAdminToken(t, instance, "")
	admin := map[string]string{"X-Auth-Token": token.ID}
	adminProject := volumePath + "/" + token.Project.ID
	status, _, body := request(t, instance, http.MethodPost, project+"/volume-transfers",
		`{"transfer":{"volume_id":"`+fixtureVolumeID+`","name":"handoff"}}`, member)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	transferID := decodeComputeObject(t, body, "transfer")["id"]
	id := string(transferID[1 : len(transferID)-1])

	for _, collection := range []string{"/volume-transfers", "/os-volume-transfer"} {
		status, _, body = request(t, instance, http.MethodGet, adminProject+collection, "", admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, `{"transfers":[]}`, string(body))
		status, _, body = request(t, instance, http.MethodGet,
			adminProject+collection+"/detail?all_tenants=1", "", admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Contains(t, string(body), id)
	}
}
