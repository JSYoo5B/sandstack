package server_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthenticatedImageV2ResponsesCarryDistinctRequestIDs(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownFixtureImage(t, instance)
	hideFixtureImage(t, instance)
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	seen := map[string]bool{}
	probe := func(method, path, body string, headers map[string]string, want int) (http.Header, []byte) {
		t.Helper()
		if headers == nil {
			headers = auth
		}
		status, responseHeaders, data := request(t, instance, method, path, body, headers)
		require.Equal(t, want, status, "%s", data)
		values := responseHeaders.Values("X-Openstack-Request-Id")
		require.Len(t, values, 1)
		id := values[0]
		require.Regexp(t, `^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, id)
		assert.False(t, seen[id], "each response has a fresh request ID")
		seen[id] = true
		assert.Empty(t, responseHeaders.Get("X-Compute-Request-Id"), "Glance does not expose the Nova alias")
		return responseHeaders, data
	}
	detail := imagesPath + "/" + fixtureImageID
	_, baseline := probe(http.MethodGet, detail, "", nil, http.StatusOK)
	probe(http.MethodGet, imagesPath, "", nil, http.StatusOK)
	probe(http.MethodGet, "/image/v2/schemas/image", "", nil, http.StatusOK)
	probe(http.MethodGet, detail+"/file", "", nil, http.StatusOK)
	ranged := maps.Clone(auth)
	ranged["Range"] = "bytes=1-3"
	probe(http.MethodGet, detail+"/file", "", ranged, http.StatusPartialContent)
	ranged["Range"] = "bytes=" + strconv.Itoa(fixtureImageDataSize+1) + "-"
	probe(http.MethodGet, detail+"/file", "", ranged, http.StatusRequestedRangeNotSatisfiable)
	probe(http.MethodGet, imagesPath+"/"+missingNetworkMarker, "", nil, http.StatusNotFound)
	probe(http.MethodGet, imagesPath+"?limit=-1", "", nil, http.StatusBadRequest)
	probe(http.MethodGet, detail, "", map[string]string{"X-Auth-Token": second.Token()}, http.StatusNotFound)
	patch := maps.Clone(auth)
	patch["Content-Type"] = "application/openstack-images-v2.1-json-patch"
	probe(http.MethodPatch, detail, `[{"op":"replace","path":"/disk_format","value":"qcow2"}]`, patch, http.StatusForbidden)
	patch["Content-Type"] = "application/json"
	probe(http.MethodPatch, detail, `[]`, patch, http.StatusUnsupportedMediaType)
	createHeaders := maps.Clone(auth)
	createHeaders["Content-Type"] = "application/json"
	_, body := probe(http.MethodPost, imagesPath, `{"name":"request trace","container_format":"bare","disk_format":"qcow2"}`, createHeaders, http.StatusCreated)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.NotEmpty(t, created.ID)
	createdPath := imagesPath + "/" + created.ID
	probe(http.MethodGet, createdPath+"/file", "", nil, http.StatusNoContent)
	upload := maps.Clone(auth)
	upload["Content-Type"] = "application/octet-stream"
	payload := qcow2Text("diagnostic-image-payload")
	probe(http.MethodPut, createdPath+"/file", payload, upload, http.StatusNoContent)
	_, download := probe(http.MethodGet, createdPath+"/file", "", nil, http.StatusOK)
	assert.Equal(t, payload, string(download))
	probe(http.MethodDelete, createdPath, "", nil, http.StatusNoContent)
	probe(http.MethodGet, createdPath, "", nil, http.StatusNotFound)
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/image/images/"+fixtureImageID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	probe(http.MethodGet, detail, "", nil, http.StatusServiceUnavailable)
	_, recovered := probe(http.MethodGet, detail, "", nil, http.StatusOK)
	assert.JSONEq(t, string(baseline), string(recovered))
}
