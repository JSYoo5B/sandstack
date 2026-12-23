package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const segmentsPath = networkPath + "/v2.0/segments"

type wireSegment struct {
	ID              string   `json:"id"`
	NetworkID       string   `json:"network_id"`
	Name            *string  `json:"name"`
	Description     string   `json:"description"`
	PhysicalNetwork *string  `json:"physical_network"`
	NetworkType     string   `json:"network_type"`
	SegmentationID  *int     `json:"segmentation_id"`
	Revision        int      `json:"revision_number"`
	Tags            []string `json:"tags"`
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/segments/db.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/segment.py
func TestSegmentRequestsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	send := func(method, path, body, token string) (int, []byte) {
		return networkPolicySend(t, instance, method, path, body, token)
	}
	status, body := send(http.MethodPost, networkPath+"/v2.0/networks", `{"network":{"name":"segmented"}}`, admin)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var network struct {
		Network struct {
			ID string `json:"id"`
		} `json:"network"`
	}
	require.NoError(t, json.Unmarshal(body, &network))
	networkID := network.Network.ID

	status, body = send(http.MethodPost, segmentsPath, `{"segment":{"network_id":"`+networkID+
		`","network_type":"vlan","physical_network":"public","segmentation_id":"7","name":"blue"}}`, admin)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Segment wireSegment `json:"segment"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	assert.Equal(t, 7, *created.Segment.SegmentationID)
	assert.Equal(t, "blue", *created.Segment.Name)
	assert.Zero(t, created.Segment.Revision)

	_, body = send(http.MethodGet, segmentsPath+"?sort_key=network_type&sort_dir=asc&network_id="+networkID, "", admin)
	var listed struct {
		Segments []wireSegment `json:"segments"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Segments, 2)
	assert.Equal(t, "geneve", listed.Segments[0].NetworkType)
	assert.Nil(t, listed.Segments[0].Name)

	_, body = send(http.MethodGet, networkPath+"/v2.0/networks/"+networkID, "", admin)
	assert.Contains(t, string(body), `"segments":[`)
	assert.Contains(t, string(body), `"mtu":1442`)

	path := segmentsPath + "/" + created.Segment.ID
	missing := "00000000-0000-0000-0000-000000000000"
	hidden := neutronError("HTTPNotFound", "The resource could not be found.")
	for _, test := range []struct {
		name, method, path, body, token string
		status                          int
		want                            string
	}{
		{"member list", http.MethodGet, segmentsPath, "", member, http.StatusOK, `{"segments":[]}`},
		{"member show", http.MethodGet, path, "", member, http.StatusNotFound, hidden},
		{"member delete", http.MethodDelete, path, "", member, http.StatusNotFound, hidden},
		{"missing show", http.MethodGet, segmentsPath + "/" + missing, "", admin, http.StatusNotFound,
			neutronError("SegmentNotFound", "Segment "+missing+" could not be found.")},
		{"missing network", http.MethodPost, segmentsPath,
			`{"segment":{"network_id":"` + missing + `","network_type":"geneve"}}`, admin, http.StatusNotFound,
			neutronError("NetworkNotFound", "Network "+missing+" could not be found.")},
		{"network type required", http.MethodPost, segmentsPath, `{"segment":{"network_id":"` + networkID + `"}}`,
			admin, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Failed to parse request. Required attribute 'network_type' not specified")},
		{"read only", http.MethodPut, path, `{"segment":{"network_type":"flat"}}`, admin, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Cannot update read-only attribute network_type")},
		{"vlan in use", http.MethodPost, segmentsPath, `{"segment":{"network_id":"` + networkID +
			`","network_type":"vlan","physical_network":"public","segmentation_id":7}}`, admin, http.StatusConflict,
			neutronError("VlanIdInUse",
				"Unable to create the network. The VLAN 7 on physical network public is in use.")},
		{"tag", http.MethodPut, path + "/tags/edge", "", admin, http.StatusCreated, ""},
		{"tag filter", http.MethodGet, segmentsPath + "?tags=edge&fields=id", "", admin, http.StatusOK,
			`{"segments":[{"id":"` + created.Segment.ID + `"}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := send(test.method, test.path, test.body, test.token)

			assert.Equal(t, test.status, status, "%s", body)
			if test.want != "" {
				assert.JSONEq(t, test.want, string(body))
			}
		})
	}

	status, body = send(http.MethodPut, path, `{"segment":{"name":null,"description":"d"}}`, admin)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var updated struct {
		Segment wireSegment `json:"segment"`
	}
	require.NoError(t, json.Unmarshal(body, &updated))
	assert.Nil(t, updated.Segment.Name)
	assert.Equal(t, "d", updated.Segment.Description)
	assert.Equal(t, 2, updated.Segment.Revision)
	assert.Equal(t, []string{"edge"}, updated.Segment.Tags)

	status, body = send(http.MethodDelete, path, "", admin)
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	_, body = send(http.MethodGet, networkPath+"/v2.0/networks/"+networkID, "", admin)
	assert.Contains(t, string(body), `"provider:network_type":"geneve"`)
}
