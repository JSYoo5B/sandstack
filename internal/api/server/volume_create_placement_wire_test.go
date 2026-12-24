package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const typeZonesMessage = "Volume type is only supported in these availability zones: ['az1', 'az2']"

func newZonedTypesWire(t *testing.T) volumePolicyWireFixture {
	t.Helper()
	f := newVolumePolicyWireFixture(t)
	for name, zones := range map[string]string{"distant": " az1,,az2 ", "local": "az1, nova"} {
		createWireVolumeType(t, f, `{"volume_type":{"name":"`+name+
			`","extra_specs":{"RESKEY:availability_zones":"`+zones+`"}}}`)
	}
	return f
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L254-L329
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/volume_utils.py#L689-L698
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/exception.py#L202-L208
func TestVolumeCreateHonorsTypeAvailabilityZonesWire(t *testing.T) {
	f := newZonedTypesWire(t)
	collection := volumePath + "/" + f.project + "/volumes"

	for _, test := range []struct{ name, fields, message string }{
		{"no backend in the zones", `"volume_type":"distant"`, typeZonesMessage},
		{"type zones before the requested zone", `"volume_type":"distant","availability_zone":"elsewhere"`,
			typeZonesMessage},
		{"requested zone without a backend", `"volume_type":"local","availability_zone":"az1"`,
			"Availability zone 'az1' is invalid."},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := f.send(t, http.MethodPost, collection, `{"volume":{"size":1,`+test.fields+`}}`, f.owner,
				http.StatusBadRequest)

			assert.JSONEq(t, cinderBadRequest(test.message), string(data))
		})
	}
	for _, fields := range []string{`"volume_type":"local"`, `"volume_type":"local","availability_zone":"nova"`} {
		f.send(t, http.MethodPost, collection, `{"volume":{"size":1,`+fields+`}}`, f.owner, http.StatusAccepted)
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1991-L2000
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/scheduler/manager.py#L333-L368
func TestRetypeKeepsTypeWithoutBackendInItsZonesWire(t *testing.T) {
	f := newZonedTypesWire(t)
	volume := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	retype := func(name string) string {
		f.send(t, http.MethodPost, volume+"/action", `{"os-retype":{"new_type":"`+name+`"}}`, f.owner,
			http.StatusAccepted)
		var shown struct {
			Volume struct {
				Type string `json:"volume_type"`
			} `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, volume, "", f.owner, http.StatusOK), &shown))
		return shown.Volume.Type
	}

	distant, local := retype("distant"), retype("local")

	assert.Equal(t, "standard", distant)
	assert.Equal(t, "local", local)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L419-L467
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L243-L296
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L446-L466
func TestVolumeCreateChecksGroupInCinderOrderWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	groups := genericGroupWire{f}
	groupType := groups.groupType(t, "ordered")
	open, failed := groups.group(t, groupType), groups.group(t, groupType)
	groups.admin(t, http.MethodPost, "/groups/"+failed+"/action", `{"reset_status":{"status":"error"}}`,
		http.StatusAccepted)
	source := groups.volume(t, `{"volume":{"size":2,"volume_type":"__DEFAULT__"}}`)
	completeVolumeControl(t, f, volumeCompleteCreatePath(source))
	const groupStatusMessage = "Invalid Group: Originating group status must be one of 'available, creating' values"

	for _, test := range []struct{ name, fields, message string }{
		{"image lookup before the type", `"size":1,"imageRef":"absent","group_id":"` + open + `"`,
			invalidImageRefMessage},
		{"removed parameter before the type", `"size":1,"multiattach":true,"group_id":"` + open + `"`,
			multiattachRemovedMessage},
		{"missing size before the type", `"group_id":"` + open + `"`, notCompliedCreateMessage},
		{"missing type before the status", `"size":1,"group_id":"` + failed + `"`,
			"Invalid input received: volume_type must be provided when creating a volume in a group."},
		{"source size before the status", `"size":1,"volume_type":"__DEFAULT__","source_volid":"` + source +
			`","group_id":"` + failed + `"`,
			"Invalid input received: Volume size '1'GB cannot be smaller than original volume size  2GB. " +
				"They must be >= original volume size."},
		{"status before the zone", `"size":1,"volume_type":"__DEFAULT__","availability_zone":"elsewhere","group_id":"` +
			failed + `"`, groupStatusMessage},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := f.send(t, http.MethodPost, volumePath+"/"+f.project+"/volumes", `{"volume":{`+test.fields+`}}`,
				withVersion(f.owner, "3.13"), http.StatusBadRequest)

			assert.JSONEq(t, cinderBadRequest(test.message), string(data))
		})
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go
func TestGophercloudCreateRefusesTypeWithoutBackendInItsZones(t *testing.T) {
	f := newZonedTypesWire(t)
	owner := ownerVolumeClient(t, f)

	_, refused := volumes.Create(t.Context(), owner, volumes.CreateOpts{Size: 1, VolumeType: "distant"}, nil).Extract()
	created, err := volumes.Create(t.Context(), owner, volumes.CreateOpts{Size: 1, VolumeType: "local"}, nil).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusBadRequest), "%v", refused)
	require.NoError(t, err)
	assert.Equal(t, "nova", created.AvailabilityZone)
}
