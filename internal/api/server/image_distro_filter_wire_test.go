package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageDistroFilterLiteralValuesLinksAndVisibility(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	private := images.ImageVisibilityPrivate
	create := func(client *gophercloud.ServiceClient, distro *string) string {
		t.Helper()
		image, err := images.Create(t.Context(), client, images.CreateOpts{Name: "distro wire", Visibility: &private}).Extract()
		require.NoError(t, err)
		if distro != nil {
			_, err = images.Update(t.Context(), client, image.ID, images.UpdateOpts{
				images.UpdateImageProperty{Op: images.AddOp, Name: "os_distro", Value: *distro},
			}).Extract()
			require.NoError(t, err)
		}
		return image.ID
	}
	var ubuntu []string
	for range 2 {
		value := "ubuntu"
		ubuntu = append(ubuntu, create(clients[0], &value))
	}
	values := []string{"", "Ubuntu", " ubuntu ", "eq:ubuntu", "in:ubuntu,alpine", "fedora%2Fraw+v1"}
	ids := map[string]string{}
	for _, value := range values {
		ids[value] = create(clients[0], &value)
	}
	create(clients[0], nil)
	foreignValue := "ubuntu"
	foreignID := create(clients[1], &foreignValue)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	type pageBody struct {
		Images []images.Image `json:"images"`
		First  string         `json:"first"`
		Next   string         `json:"next"`
		Schema string         `json:"schema"`
	}
	read := func(target string) pageBody {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, target, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page pageBody
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Images)
		require.NotEmpty(t, page.First)
		assert.Equal(t, "/v2/schemas/images", page.Schema)
		return page
	}
	base := func(value string) url.Values {
		return url.Values{"os_distro": {value}, "name": {"distro wire"}, "status": {"queued"}}
	}
	imageIDs := func(page pageBody) []string {
		result := make([]string, 0, len(page.Images))
		for _, image := range page.Images {
			result = append(result, image.ID)
		}
		return result
	}
	assert.ElementsMatch(t, ubuntu, imageIDs(read(imagesPath+"?"+base("ubuntu").Encode())))
	for _, value := range values {
		assert.Equal(t, []string{ids[value]}, imageIDs(read(imagesPath+"?"+base(value).Encode())), value)
	}
	query := base("ubuntu")
	query["os_distro"] = []string{"eq:ubuntu", "ubuntu"}
	query.Set("limit", "1")
	next := imagesPath + "?" + query.Encode()
	all := []string{}
	for attempt := 0; ; attempt++ {
		require.Less(t, attempt, 4, "pagination must terminate")
		page := read(next)
		all = append(all, imageIDs(page)...)
		first, err := url.Parse(page.First)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", first.Path)
		assert.Equal(t, []string{"ubuntu"}, first.Query()["os_distro"])
		assert.Empty(t, first.Query().Get("marker"))
		if page.Next == "" {
			break
		}
		nextURL, err := url.Parse(page.Next)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", nextURL.Path)
		assert.Equal(t, []string{"ubuntu"}, nextURL.Query()["os_distro"])
		require.NotEmpty(t, page.Images)
		assert.Equal(t, page.Images[len(page.Images)-1].ID, nextURL.Query().Get("marker"))
		next = "/image" + nextURL.RequestURI()
	}
	assert.ElementsMatch(t, ubuntu, all)
	query = base("")
	query["os_distro"] = []string{"ubuntu", ""}
	assert.Equal(t, []string{ids[""]}, imageIDs(read(imagesPath+"?"+query.Encode())))

	_, err := images.Update(t.Context(), clients[0], ubuntu[0], images.UpdateOpts{images.UpdateVisibility{Visibility: images.ImageVisibilityShared}}).Extract()
	require.NoError(t, err)
	primaryID, secondaryID := tokenProjectID(t, provider), tokenProjectID(t, second)
	sharedQuery := base("ubuntu")
	sharedQuery.Set("owner", primaryID)
	consumerRead := func() []images.Image {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+sharedQuery.Encode(), "", map[string]string{"X-Auth-Token": second.Token()})
		require.Equal(t, http.StatusOK, status, "%s", body)
		var page pageBody
		require.NoError(t, json.Unmarshal(body, &page))
		return page.Images
	}
	assert.Empty(t, consumerRead())
	status, _, body := request(t, instance, http.MethodPost, imagesPath+"/"+ubuntu[0]+"/members", `{"member":"`+secondaryID+`"}`,
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Empty(t, consumerRead(), "pending membership remains excluded")
	status, _, body = request(t, instance, http.MethodPut, imagesPath+"/"+ubuntu[0]+"/members/"+secondaryID, `{"status":"accepted"}`,
		map[string]string{"X-Auth-Token": second.Token(), "Content-Type": "application/json"})
	require.Equal(t, http.StatusOK, status, "%s", body)
	shared := consumerRead()
	require.Len(t, shared, 1)
	assert.Equal(t, ubuntu[0], shared[0].ID)
	assert.Equal(t, "ubuntu", shared[0].Properties["os_distro"])

	status, _, body = request(t, instance, http.MethodPut, "/_sandstack/image/projects/"+primaryID+"/unavailable-list", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, test := range []struct {
		query  string
		status int
	}{
		{"os_distro=ubuntu&role=guest", http.StatusBadRequest},
		{"os_distro_min=ubuntu", http.StatusBadRequest},
		{"os_distro=%zz", http.StatusBadRequest},
		{"os_distro=ubuntu&marker=" + missingNetworkMarker, http.StatusBadRequest},
		{"os_distro=ubuntu&marker=" + foreignID, http.StatusForbidden},
	} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+test.query, "", auth)
		require.Equal(t, test.status, status, "%s", body)
	}
	missingQuery := imagesPath + "?" + base("not-present").Encode()
	status, headers, body := request(t, instance, http.MethodGet, missingQuery, "", auth)
	require.Equal(t, http.StatusServiceUnavailable, status, "%s", body)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Equal(t, "Image list is temporarily unavailable.", glanceErrorMessage(t, body))
	assert.Empty(t, read(missingQuery).Images)
}
