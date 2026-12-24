package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sortParameterConflictMessage = "The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used " +
	"with the 'sort' parameter."

type volumePagingWire struct {
	f volumePolicyWireFixture
}

func (w volumePagingWire) page(t *testing.T, target string) (ids []string, next string) {
	t.Helper()
	data := w.f.send(t, http.MethodGet, target, "", w.f.owner, http.StatusOK)
	var listed struct {
		Volumes []struct {
			ID string `json:"id"`
		} `json:"volumes"`
		Links []struct {
			Href string `json:"href"`
		} `json:"volumes_links"`
	}
	require.NoError(t, json.Unmarshal(data, &listed))
	for _, volume := range listed.Volumes {
		ids = append(ids, volume.ID)
	}
	if len(listed.Links) > 0 {
		link, err := url.Parse(listed.Links[0].Href)
		require.NoError(t, err)
		next = link.RequestURI()
	}
	return ids, next
}

// newVolumePagingWire holds the fixture volume, a multiattach volume, a volume
// in a group, and a volume that no backend accepted.
func newVolumePagingWire(t *testing.T) (wire volumePagingWire, shared, grouped, unplaced string) {
	t.Helper()
	f := newVolumePolicyWireFixture(t)
	createWireVolumeType(t, f, `{"volume_type":{"name":"shared","extra_specs":{"multiattach":"<is> True"}}}`)
	createWireVolumeType(t, f, `{"volume_type":{"name":"unplaced","extra_specs":{"volume_backend_name":"elsewhere"}}}`)
	groups := genericGroupWire{f}
	group := groups.group(t, groups.groupType(t, "paging"))
	shared = groups.volume(t, `{"volume":{"size":2,"name":"b","volume_type":"shared"}}`)
	grouped = groups.volume(t, `{"volume":{"size":2,"volume_type":"__DEFAULT__","group_id":"`+group+`"}}`)
	unplaced = groups.volume(t, `{"volume":{"size":3,"name":"a","volume_type":"unplaced"}}`)
	return volumePagingWire{f}, shared, grouped, unplaced
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L160-L162
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/snapshots.py#L123-L124
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/backups.py#L112-L113
func TestVolumeListsCheckPagingAndSortInCinderOrderWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	const limitMessage, offsetMessage = "limit param must be an integer", "offset must be >= 0"

	for _, test := range []struct{ name, path, query, message string }{
		{"volume limit before offset", "/volumes", "offset=-1&limit=few", limitMessage},
		{"snapshot limit before offset", "/snapshots", "offset=-1&limit=few", limitMessage},
		{"backup limit before offset", "/backups", "offset=-1&limit=few", limitMessage},
		{"volume limit before sort", "/volumes/detail", "sort=id&sort_key=id&limit=few", limitMessage},
		{"backup offset before sort", "/backups/detail", "sort=id&sort_dir=asc&offset=-1", offsetMessage},
		{"snapshot sort before limit", "/snapshots", "limit=few&sort=id&sort_key=id", sortParameterConflictMessage},
		{"snapshot sort before offset", "/snapshots/detail", "offset=-1&sort=id&sort_dir=asc",
			sortParameterConflictMessage},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := f.send(t, http.MethodGet, volumePath+"/"+f.project+test.path+"?"+test.query, "", f.owner,
				http.StatusBadRequest)

			assert.JSONEq(t, cinderBadRequest(test.message), string(data))
		})
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/models.py#L326-L397
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/common/sqlalchemyutils.py#L116-L129
func TestVolumeListSortsByPlacementColumnsWire(t *testing.T) {
	wire, shared, grouped, unplaced := newVolumePagingWire(t)
	collection := volumePath + "/" + wire.f.project + "/volumes?limit=1&sort="

	for sort, want := range map[string]string{
		"multiattach:desc": shared,
		"group_id:desc":    grouped,
		"host:asc":         unplaced,
	} {
		ids, _ := wire.page(t, collection+sort)

		assert.Equal(t, []string{want}, ids, sort)
	}
	ids, _ := wire.page(t, collection+"ec2_id:desc")
	assert.Equal(t, []string{unplaced}, ids)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2943-L3016
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/common/sqlalchemyutils.py#L131-L181
func TestVolumeListLinksWalkEverySortOrderWire(t *testing.T) {
	wire, _, _, _ := newVolumePagingWire(t)
	collection := volumePath + "/" + wire.f.project + "/volumes?"

	for _, query := range []string{
		"", "sort_key=size&sort_dir=asc", "sort_key=size", "sort=size:desc,name:asc", "sort=name:asc", "sort=name",
		"sort=status:asc,size", "sort=updated_at:asc", "sort=multiattach", "sort=group_id:asc", "sort=host",
	} {
		t.Run(query, func(t *testing.T) {
			want, _ := wire.page(t, collection+query)
			require.Len(t, want, 4)

			var walked []string
			next := collection + query + "&limit=1"
			for range len(want) + 1 {
				var ids []string
				ids, next = wire.page(t, next)
				walked = append(walked, ids...)
				if next == "" {
					break
				}
			}

			assert.Empty(t, next)
			assert.Equal(t, want, walked)
		})
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go
func TestGophercloudPagesVolumesSortedByMultiattach(t *testing.T) {
	wire, shared, _, _ := newVolumePagingWire(t)
	owner := ownerVolumeClient(t, wire.f)

	pages, err := volumes.List(owner, volumes.ListOpts{Sort: "multiattach:desc", Limit: 1}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)

	require.Len(t, listed, 4)
	assert.Equal(t, shared, listed[0].ID)
	assert.True(t, listed[0].Multiattach)
}
