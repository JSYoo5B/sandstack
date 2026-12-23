package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/types.py#L76-L123
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2960-L3016
func TestVolumeTypeListSortWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	types := volumePath + "/" + f.adminProject + "/types"
	createWireVolumeType(t, f, `{"volume_type":{"name":"alpha"}}`)
	createWireVolumeType(t, f, `{"volume_type":{"name":"zulu","os-volume-type-access:is_public":false}}`)
	names := func(query string) []string {
		data := f.send(t, http.MethodGet, types+"?is_public=None&"+query, "", f.admin, http.StatusOK)
		var page struct {
			Types []struct {
				Name string `json:"name"`
			} `json:"volume_types"`
		}
		require.NoError(t, json.Unmarshal(data, &page))
		result := []string{}
		for _, volumeType := range page.Types {
			result = append(result, volumeType.Name)
		}
		return result
	}

	assert.Equal(t, []string{"zulu", "alpha", "standard", "__DEFAULT__"}, names(""))
	assert.Equal(t, []string{"__DEFAULT__", "standard", "alpha", "zulu"}, names("sort=created_at:asc"))
	assert.Equal(t, []string{"__DEFAULT__", "alpha", "standard", "zulu"}, names("sort_key=name&sort_dir=asc"))
	assert.Equal(t, []string{"zulu", "standard", "alpha", "__DEFAULT__"}, names("sort=name"))
	assert.Equal(t, "zulu", names("sort=is_public:asc")[0])
	assert.Empty(t, names("bogus=1&sort_key=bogus"))

	for query, message := range map[string]string{
		"sort=name&sort_key=id": "The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be " +
			"used with the 'sort' parameter.",
		"sort_dir=up":          "Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.",
		"sort_key=extra_specs": "Invalid input received: Invalid sort key",
	} {
		data := f.send(t, http.MethodGet, types+"?"+query, "", f.admin, http.StatusBadRequest)

		assert.JSONEq(t, cinderBadRequest(message), string(data), query)
	}
}

func TestGophercloudVolumeTypeListSort(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)

	pages, err := volumetypes.List(client, volumetypes.ListOpts{Sort: "name:asc"}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := volumetypes.ExtractVolumeTypes(pages)

	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, "__DEFAULT__", listed[0].Name)
	assert.Equal(t, "standard", listed[1].Name)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L4662-L4712
func TestGroupTypeListSortsByVisibilityWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	groupTypes := volumePath + "/" + f.adminProject + "/group_types"
	headers := map[string]string{
		"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.11",
	}
	for _, body := range []string{
		`{"group_type":{"name":"hidden","is_public":false}}`, `{"group_type":{"name":"shown"}}`,
	} {
		f.send(t, http.MethodPost, groupTypes, body, headers, http.StatusAccepted)
	}

	data := f.send(t, http.MethodGet, groupTypes+"?is_public=None&sort=is_public:asc&limit=1", "", headers,
		http.StatusOK)

	var page struct {
		Types []struct {
			Name string `json:"name"`
		} `json:"group_types"`
	}
	require.NoError(t, json.Unmarshal(data, &page))
	require.Len(t, page.Types, 1)
	assert.Equal(t, "hidden", page.Types[0].Name)
}
