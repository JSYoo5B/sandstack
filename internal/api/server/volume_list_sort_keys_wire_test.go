package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L141-L195
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2960-L3016
func TestVolumeListSortKeysWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.project + "/volumes"
	create := func(body string) string {
		return createdID(t, f.send(t, http.MethodPost, collection, body, f.owner, http.StatusAccepted), "volume")
	}
	large := create(`{"volume":{"size":3,"name":"b"}}`)
	medium := create(`{"volume":{"size":2,"name":"a"}}`)
	list := func(query string) []string {
		var listed struct {
			Volumes []struct {
				ID string `json:"id"`
			} `json:"volumes"`
		}
		data := f.send(t, http.MethodGet, collection+"?"+query, "", f.owner, http.StatusOK)
		require.NoError(t, json.Unmarshal(data, &listed))
		ids := []string{}
		for _, volume := range listed.Volumes {
			ids = append(ids, volume.ID)
		}
		return ids
	}
	fault := func(query string) string {
		return string(f.send(t, http.MethodGet, collection+"?"+query, "", f.owner, http.StatusBadRequest))
	}

	assert.Equal(t, []string{large, medium, fixtureVolumeID}, list("sort=size"))
	assert.Equal(t, []string{fixtureVolumeID, medium, large}, list("sort_key=size&sort_dir=asc"))
	assert.Equal(t, []string{fixtureVolumeID, medium, large}, list("sort=status:asc,size:asc"))
	assert.Equal(t, []string{medium}, list("sort=size:asc&limit=1&marker="+fixtureVolumeID))
	assert.Equal(t, []string{medium, large, fixtureVolumeID}, list("sort_key=name&sort_dir=asc"))
	assert.JSONEq(t, cinderBadRequest("The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be "+
		"used with the 'sort' parameter."), fault("sort=size&sort_dir=asc"))
	assert.JSONEq(t, cinderBadRequest("Invalid input received: Unknown sort direction, must be 'desc' or 'asc'."),
		fault("sort_dir=up"))
	assert.JSONEq(t, cinderBadRequest("Invalid input received: Invalid sort key"), fault("sort_key=volume_size"))
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go
func TestGophercloudVolumeListSortsByMultipleKeys(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owner := ownerVolumeClient(t, f)
	ctx := t.Context()
	large, err := volumes.Create(ctx, owner, volumes.CreateOpts{Size: 2}, nil).Extract()
	require.NoError(t, err)

	pages, err := volumes.List(owner, volumes.ListOpts{Sort: "size:desc,id:asc"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)

	require.Len(t, listed, 2)
	assert.Equal(t, large.ID, listed[0].ID)
}
