package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageListAttributeFiltersAndSortKeys(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	create := func(name, diskFormat, team string, minDisk int) string {
		t.Helper()
		created, err := images.Create(t.Context(), client, images.CreateOpts{
			Name: name, DiskFormat: diskFormat, ContainerFormat: "bare", MinDisk: minDisk,
		}).Extract()
		require.NoError(t, err)
		_, err = images.Update(t.Context(), client, created.ID, images.UpdateOpts{
			images.UpdateImageProperty{Op: images.AddOp, Name: "team", Value: team},
		}).Extract()
		require.NoError(t, err)
		return created.ID
	}
	small := create("sorted-b", "raw", "blue", 1)
	large := create("sorted-a", "qcow2", "blue", 9)
	other := create("sorted-b", "qcow2", "red", 5)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	list := func(query string) []string {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet,
			imagesPath+"?status=queued&"+query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var page struct {
			Images []struct {
				ID string `json:"id"`
			} `json:"images"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		ids := []string{}
		for _, image := range page.Images {
			ids = append(ids, image.ID)
		}
		return ids
	}

	assert.ElementsMatch(t, []string{small, large}, list("team=blue"))
	assert.Equal(t, []string{large}, list("team=red&team=blue&min_disk=9"))
	assert.ElementsMatch(t, []string{large, other}, list("min_disk_min=5"))
	assert.ElementsMatch(t, []string{small, other}, list("min_disk_max=5"))
	assert.Empty(t, list("min_disk=many"))
	assert.Empty(t, list("checksum="))
	assert.Empty(t, list("unknown_filter=x"))
	assert.Len(t, list("deleted=true"), 3)

	assert.Equal(t, []string{large, small, other}, list("sort=name:asc,disk_format:desc"))
	assert.Equal(t, []string{large, other, small}, list("sort_key=name&sort_key=disk_format&sort_dir=asc"))
	assert.Equal(t, []string{other, large, small}, list("sort_key=disk_format&sort_key=name&sort_dir=asc&sort_dir=desc"))
	assert.Equal(t, []string{small}, list("sort=name:asc,disk_format:desc&limit=1&marker="+large))

	for query, message := range map[string]string{
		"sort_key=name&sort_dir=asc&sort_dir=asc": "Number of sort dirs does not match the number of sort keys",
		"sort_dir=up":                        "Invalid sort direction: up",
		"limit=-1":                           "limit param must be positive",
		"limit=ten":                          "limit param must be an integer",
		"min_ram_min=ab":                     "Unable to filter on a range with a non-numeric value.",
		"changes-since=2020-01-01T00:00:00Z": `The "changes-since" filter is no longer available on v2.`,
	} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+query, "", auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.Contains(t, string(body), message, query)
	}

	pages, err := images.List(client, images.ListOpts{Sort: "size:asc,id:asc", Limit: 1}).AllPages(t.Context())
	require.NoError(t, err)
	rows, err := images.ExtractImages(pages)
	require.NoError(t, err)
	assert.Len(t, rows, 4)
}
