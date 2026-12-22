package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func attachFixtureVolumeToServer(t *testing.T, provider *gophercloud.ProviderClient) {
	t.Helper()
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	_, err = volumeattach.Create(t.Context(), compute, fixtureServerID, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()
	require.NoError(t, err)
}

type listedTransfers struct {
	Transfers []map[string]any `json:"transfers"`
	Links     []struct {
		Href string `json:"href"`
		Rel  string `json:"rel"`
	} `json:"transfers_links"`
}

func (l listedTransfers) ids() []string {
	ids := make([]string, len(l.Transfers))
	for i, transfer := range l.Transfers {
		ids[i] = transfer["id"].(string)
	}
	return ids
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volume_transfer.py#L34-L69
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L63-L187
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L258-L350
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L6796-L6902
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_transfer.py#L52-L84
func TestTransferListPaginationByMicroversionWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)
	transfers := project + "/volume-transfers"
	legacy := project + "/os-volume-transfer"
	var ids []string
	for range 3 {
		body := `{"transfer":{"volume_id":"` + wire.availableVolume() + `"}}`
		status, created, data := wire.sendAt(http.MethodPost, transfers, body, "3.0")
		require.Equal(t, http.StatusAccepted, status, "%s", data)
		ids = append(ids, created["transfer"].(map[string]any)["id"].(string))
	}
	list := func(t *testing.T, path, version string) listedTransfers {
		t.Helper()
		status, _, data := wire.sendAt(http.MethodGet, path, "", version)
		require.Equal(t, http.StatusOK, status, "%s", data)
		var listed listedTransfers
		require.NoError(t, json.Unmarshal(data, &listed))
		return listed
	}

	for _, test := range []struct {
		name, query, version string
		ids                  []int
		marker               int
		byID                 bool
	}{
		{"limit is a filter before 3.59", "?limit=1", "3.58", nil, -1, false},
		{"oldest first before 3.59", "", "3.58", []int{0, 1, 2}, -1, false},
		{"newest first", "", "3.59", []int{2, 1, 0}, -1, false},
		{"limited page", "?limit=1", "3.59", []int{2}, 2, false},
		{"after a marker", "?limit=1&marker={newest}", "3.59", []int{1}, 1, false},
		{"offset applied twice", "?sort=created_at:asc&offset=1&limit=2", "3.59", []int{2}, 2, false},
		{"sort key and direction", "?sort_key=id&sort_dir=asc", "3.59", nil, -1, true},
		{"project filter ignored", "?project_id=other", "3.59", []int{2, 1, 0}, -1, false},
		{"unknown filter", "?bogus=1&sort=name", "3.59", nil, -1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := transfers + "/detail" + strings.ReplaceAll(test.query, "{newest}", ids[2])

			listed := list(t, path, test.version)

			want := []string{}
			for _, index := range test.ids {
				want = append(want, ids[index])
			}
			if test.byID {
				want = slices.Sorted(slices.Values(ids))
			}
			assert.Equal(t, want, listed.ids())
			if test.marker < 0 {
				assert.Empty(t, listed.Links)
				return
			}
			require.Len(t, listed.Links, 1)
			assert.Equal(t, "next", listed.Links[0].Rel)
			assert.Contains(t, listed.Links[0].Href, legacy+"?")
			assert.Contains(t, listed.Links[0].Href, "marker="+ids[test.marker])
		})
	}

	summary := list(t, transfers+"?limit=1", "3.59")
	assert.Equal(t, []string{ids[2]}, summary.ids())
	assert.NotContains(t, summary.Transfers[0], "created_at")
	assert.Len(t, summary.Links, 1)

	for _, query := range []string{"?limit=1", "?offset=1", "?sort=id", "?sort_key=id", "?marker=" + ids[2]} {
		t.Run("legacy route filters on "+query, func(t *testing.T) {
			listed := list(t, legacy+query, "3.70")

			assert.Empty(t, listed.ids())
			assert.Empty(t, listed.Links)
		})
	}
	assert.Equal(t, ids, list(t, legacy+"/detail", "3.70").ids())
	status, _, data := wire.sendAt(http.MethodGet, legacy+"?limit=x", "", "3.70")
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, cinderBadRequest("limit param must be an integer"), string(data))

	for query, fault := range map[string]string{
		"?marker=missing":          "Transfer missing could not be found.",
		"?sort=name":               "Invalid input received: Invalid sort key",
		"?sort=id:up":              "Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.",
		"?sort=salt":               "the transfer list cannot sort by salt or crypt_hash",
		"?sort=id&sort_key=id":     "The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter.",
		"?limit=x":                 "limit param must be an integer",
		"?marker=missing&sort=bad": "Transfer missing could not be found.",
	} {
		t.Run(query, func(t *testing.T) {
			status, _, data := wire.sendAt(http.MethodGet, transfers+query, "", "3.59")

			if strings.HasPrefix(fault, "Transfer ") {
				assert.Equal(t, http.StatusNotFound, status)
				assert.JSONEq(t, faultBody("itemNotFound", http.StatusNotFound, fault), string(data))
				return
			}
			assert.Equal(t, http.StatusBadRequest, status)
			assert.JSONEq(t, cinderBadRequest(fault), string(data))
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py#L209-L225
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/snapshots.py#L24-L37
func TestVolumeDetailFieldsFrom361To365Wire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	memberVolume := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	adminVolume := volumePath + "/" + f.adminProject + "/volumes/detail?all_tenants=true"
	created := f.send(t, http.MethodPost, volumePath+"/"+f.project+"/snapshots",
		fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, fixtureVolumeID), f.owner, http.StatusAccepted)
	var snapshot struct {
		Snapshot struct {
			ID string `json:"id"`
		} `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal(created, &snapshot))
	memberSnapshot := volumePath + "/" + f.project + "/snapshots/" + snapshot.Snapshot.ID

	for _, test := range []struct {
		name, version, path string
		headers             map[string]string
		present, absent     map[string]any
	}{
		{"admin before 3.61", "3.60", adminVolume, f.admin, nil, map[string]any{"cluster_name": nil}},
		{"admin at 3.61", "3.61", adminVolume, f.admin, map[string]any{"cluster_name": nil}, nil},
		{"member at 3.61", "3.61", memberVolume, f.owner, nil, map[string]any{"cluster_name": nil}},
		{"type ID before 3.63", "3.62", memberVolume, f.owner, map[string]any{"volume_type": "standard"},
			map[string]any{"volume_type_id": nil}},
		{"type ID at 3.63", "3.63", memberVolume, f.owner,
			map[string]any{"volume_type": "standard", "volume_type_id": standardVolumeTypeID}, nil},
		{"volume quota before 3.65", "3.64", memberVolume, f.owner, nil,
			map[string]any{"consumes_quota": nil, "encryption_key_id": nil}},
		{"volume quota at 3.65", "3.65", memberVolume, f.owner, map[string]any{"consumes_quota": true},
			map[string]any{"encryption_key_id": nil}},
		{"snapshot quota before 3.65", "3.64", memberSnapshot, f.owner, nil, map[string]any{"consumes_quota": nil}},
		{"snapshot quota at 3.65", "3.65", memberSnapshot, f.owner, map[string]any{"consumes_quota": true}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := f.send(t, http.MethodGet, test.path, "", withVersion(test.headers, test.version), http.StatusOK)

			var decoded map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(data, &decoded))
			var views []map[string]any
			for key, raw := range decoded {
				var view map[string]any
				if json.Unmarshal(raw, &view) == nil && key != "volumes_links" {
					views = append(views, view)
					continue
				}
				var list []map[string]any
				require.NoError(t, json.Unmarshal(raw, &list), key)
				views = append(views, list...)
			}
			require.NotEmpty(t, views)
			for _, view := range views {
				for key, value := range test.present {
					require.Contains(t, view, key)
					assert.Equal(t, value, view[key], key)
				}
				for key := range test.absent {
					assert.NotContains(t, view, key)
				}
			}
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L39-L44
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L183-L233
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L983-L1010
func TestSnapshotOfInUseVolumeByMicroversionWire(t *testing.T) {
	wire, provider, project := newCreateSourcesWire(t)
	attachFixtureVolumeToServer(t, provider)
	snapshots := project + "/snapshots"
	inUseFault := "Invalid volume: Volume " + fixtureVolumeID +
		" status must be available, but current status is: in-use."
	flagFault := "Since microversion 3.66 the 'force' flag is invalid for this request.  " +
		"For backward compatability, however, when the 'force' flag is passed with a value evaluating to True, " +
		"it is silently ignored."

	for _, test := range []struct {
		name, version, volumeID, force string
		status                         int
		fault                          string
	}{
		{"in-use without force before 3.66", "3.65", fixtureVolumeID, "", http.StatusBadRequest, inUseFault},
		{"in-use without force", "3.66", fixtureVolumeID, "", http.StatusAccepted, ""},
		{"true force", "3.66", fixtureVolumeID, `,"force":"yes"`, http.StatusAccepted, ""},
		{"false force", "3.66", fixtureVolumeID, `,"force":false`, http.StatusBadRequest, flagFault},
		{"false force before 3.66", "3.65", fixtureVolumeID, `,"force":false`, http.StatusBadRequest, inUseFault},
		{"false force for a missing volume", "3.66", "00000000-0000-4000-8000-0000000000ff", `,"force":false`,
			http.StatusNotFound, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := `{"snapshot":{"volume_id":"` + test.volumeID + `"` + test.force + `}}`

			status, created, data := wire.sendAt(http.MethodPost, snapshots, body, test.version)

			require.Equal(t, test.status, status, "%s", data)
			if test.fault != "" {
				assert.JSONEq(t, cinderBadRequest(test.fault), string(data))
			}
			if status == http.StatusAccepted {
				assert.Equal(t, "creating", created["snapshot"].(map[string]any)["status"])
				assert.Equal(t, true, created["snapshot"].(map[string]any)["consumes_quota"])
			}
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/default_types.py#L42-L111
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/api_utils.py#L238-L266
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/default_types.py#L20-L93
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L110-L240
func TestProjectDefaultTypesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	gold := createWireVolumeType(t, f, `{"volume_type":{"name":"gold"}}`)
	adminTypes := volumePath + "/" + f.adminProject + "/default-types"
	memberTypes := volumePath + "/" + f.project + "/default-types"
	at := func(headers map[string]string) map[string]string { return withVersion(headers, "3.62") }
	setGold := `{"default_type":{"volume_type":"gold"}}`
	goldDefault := fmt.Sprintf(`{"project_id":%q,"volume_type_id":%q}`, f.project, gold)

	before := f.send(t, http.MethodGet, adminTypes, "", withVersion(f.admin, "3.61"), http.StatusNotFound)
	set := f.send(t, http.MethodPut, adminTypes+"/"+f.project, setGold, at(f.admin), http.StatusOK)
	byID := f.send(t, http.MethodPut, adminTypes+"/"+f.project,
		`{"default_type":{"volume_type":"`+gold+`"}}`, at(f.admin), http.StatusOK)
	shown := f.send(t, http.MethodGet, adminTypes+"/"+f.project, "", at(f.admin), http.StatusOK)
	listed := f.send(t, http.MethodGet, adminTypes, "", at(f.admin), http.StatusOK)
	memberDefault := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/types/default", "", f.owner, http.StatusOK)
	volume := f.send(t, http.MethodPost, volumePath+"/"+f.project+"/volumes", `{"volume":{"size":1}}`,
		withVersion(f.owner, "3.63"), http.StatusAccepted)
	adminDefault := f.send(t, http.MethodGet, volumePath+"/"+f.adminProject+"/types/default", "", f.admin, http.StatusOK)
	deleteType := f.send(t, http.MethodDelete, volumePath+"/"+f.adminProject+"/types/"+gold, "", f.admin,
		http.StatusBadRequest)

	assert.JSONEq(t, faultBody("itemNotFound", http.StatusNotFound, "The resource could not be found."), string(before))
	assert.JSONEq(t, `{"default_type":`+goldDefault+`}`, string(set))
	assert.JSONEq(t, string(set), string(byID))
	assert.JSONEq(t, string(set), string(shown))
	assert.JSONEq(t, `{"default_types":[`+goldDefault+`]}`, string(listed))
	assert.Contains(t, string(memberDefault), `"id":"`+gold+`"`)
	assert.Contains(t, string(volume), `"volume_type":"gold"`)
	assert.Contains(t, string(volume), `"volume_type_id":"`+gold+`"`)
	assert.Contains(t, string(adminDefault), `"name":"standard"`)
	assert.JSONEq(t, cinderBadRequest("The volume type "+gold+" is a default volume type and cannot be deleted."),
		string(deleteType))

	missingProject := "00000000-0000-4000-8000-0000000000ff"
	for _, test := range []struct {
		name, method, path, body string
		headers                  map[string]string
		status                   int
		fault                    string
	}{
		{"unknown type name", http.MethodPut, adminTypes + "/" + f.project,
			`{"default_type":{"volume_type":"bronze"}}`, f.admin, http.StatusBadRequest,
			cinderBadRequest("Volume type with name bronze could not be found.")},
		{"unknown type ID", http.MethodPut, adminTypes + "/" + f.project,
			`{"default_type":{"volume_type":"` + missingProject + `"}}`, f.admin, http.StatusBadRequest,
			cinderBadRequest("Volume type " + missingProject + " could not be found.")},
		{"missing volume type", http.MethodPut, adminTypes + "/" + f.project, `{"default_type":{}}`, f.admin,
			http.StatusBadRequest, cinderBadRequest(
				"Invalid input for field/attribute default_type. Value: {}. 'volume_type' is a required property")},
		{"missing default type", http.MethodPut, adminTypes + "/" + f.project, `{}`, f.admin,
			http.StatusInternalServerError, ""},
		{"missing project", http.MethodPut, adminTypes + "/" + missingProject, setGold, f.admin,
			http.StatusNotFound, faultBody("itemNotFound", http.StatusNotFound,
				"Project with id "+missingProject+" not found.")},
		{"project without a default", http.MethodGet, adminTypes + "/" + f.adminProject, "", f.admin,
			http.StatusNotFound, faultBody("itemNotFound", http.StatusNotFound,
				"Default type for project "+f.adminProject+" not found.")},
		{"member reads its project", http.MethodGet, memberTypes + "/" + f.project, "", f.owner,
			http.StatusForbidden, faultBody("forbidden", http.StatusForbidden,
				"You are not authorized to perform this operation.")},
		{"member lists", http.MethodGet, memberTypes, "", f.owner, http.StatusForbidden,
			faultBody("forbidden", http.StatusForbidden, "You are not authorized to perform this operation.")},
		{"member sets another project", http.MethodPut, memberTypes + "/" + f.adminProject, setGold, f.owner,
			http.StatusInternalServerError, ""},
		{"member unsets its project", http.MethodDelete, memberTypes + "/" + f.project, "", f.owner,
			http.StatusForbidden, faultBody("forbidden", http.StatusForbidden,
				"You are not authorized to perform this operation.")},
		{"member unsets a missing project", http.MethodDelete, memberTypes + "/" + missingProject, "", f.owner,
			http.StatusNoContent, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, data := request(t, f.instance, test.method, test.path, test.body, at(test.headers))

			require.Equal(t, test.status, status, "%s", data)
			if test.fault != "" {
				assert.JSONEq(t, test.fault, string(data))
			}
		})
	}

	f.send(t, http.MethodDelete, adminTypes+"/"+f.project, "", at(f.admin), http.StatusNoContent)
	unset := f.send(t, http.MethodGet, adminTypes, "", at(f.admin), http.StatusOK)
	standard := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/types/default", "", f.owner, http.StatusOK)

	assert.JSONEq(t, `{"default_types":[]}`, string(unset))
	assert.Contains(t, string(standard), `"id":"`+standardVolumeTypeID+`"`)
}
