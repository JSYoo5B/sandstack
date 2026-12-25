package server_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNovaRebuildUsesCurrentImageRAMAndAcceptsExactFlavorCapacity(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	ctx := t.Context()
	baseline, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", baseline.Status)
	require.Equal(t, fixtureImageID, baseline.Image["id"])
	flavorID, ok := baseline.Flavor["id"].(string)
	require.True(t, ok)
	flavor, err := flavors.Get(ctx, clients.compute, flavorID).Extract()
	require.NoError(t, err)
	require.Positive(t, flavor.RAM)
	auth := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "compute 2.1"}
	detail := computePath + "/servers/" + fixtureServerID
	status, _, body := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var original struct {
		Server map[string]json.RawMessage `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &original))
	originalBody := string(body)
	actionsPath := detail + "/os-instance-actions"
	status, _, body = request(t, instance, http.MethodGet, actionsPath, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	originalActions := string(body)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+fixtureImageID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	updateRAM := func(value int) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPatch, imagesPath+"/"+fixtureImageID,
			fmt.Sprintf(`[{"op":"replace","path":"/min_ram","value":%d}]`, value),
			map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/openstack-images-v2.1-json-patch"})
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	updateRAM(flavor.RAM + 1)
	payload := `{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`
	status, headers, body := request(t, instance, http.MethodPost, detail+"/action", payload, auth)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Flavor's memory is too small for requested image."}}`, string(body))
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, originalBody, string(body))
	status, _, body = request(t, instance, http.MethodGet, actionsPath, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, originalActions, string(body))

	updateRAM(flavor.RAM)
	status, headers, body = request(t, instance, http.MethodPost, detail+"/action", payload, auth)
	require.Equal(t, http.StatusAccepted, status)
	requireJSON(t, headers)
	var response struct {
		Server struct {
			ID    string `json:"id"`
			Image struct {
				ID string `json:"id"`
			} `json:"image"`
			Links []struct {
				Rel  string `json:"rel"`
				Href string `json:"href"`
			} `json:"links"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, fixtureServerID, response.Server.ID)
	assert.Equal(t, fixtureImageID, response.Server.Image.ID)
	require.NotEmpty(t, response.Server.Links)
	assert.Equal(t, response.Server.Links[0].Href, headers.Get("Location"))
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var current struct {
		Server map[string]json.RawMessage `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &current))
	expected := maps.Clone(original.Server)
	expected["updated"] = current.Server["updated"]
	expected["OS-SRV-USG:launched_at"] = current.Server["OS-SRV-USG:launched_at"]
	wanted, err := json.Marshal(map[string]any{"server": expected})
	require.NoError(t, err)
	assert.JSONEq(t, string(wanted), string(body), "successful same-image rebuild retains other server fields")
	status, _, body = request(t, instance, http.MethodGet, imagesPath+"/"+fixtureImageID, "", map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, imagesPath+"/"+fixtureImageID, "", map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	var image struct {
		MinRAM int `json:"min_ram"`
	}
	require.NoError(t, json.Unmarshal(body, &image))
	assert.Equal(t, flavor.RAM, image.MinRAM)
}
