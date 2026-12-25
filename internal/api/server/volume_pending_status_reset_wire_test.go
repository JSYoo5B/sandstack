package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Cinder's services write the result of their work without reading what an
// administrator set meanwhile. Work that has ended stays ended.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/manager/create_volume.py#L1328-L1340
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1281-L1327
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2706-L2757
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3036-L3061
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L5459-L5479
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L595-L626
func TestPendingVolumeWorkOverwritesAStatusResetWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	for _, test := range []struct {
		name, action     string
		reset            string
		finish, opposite string
		status           string
		size             int
	}{
		{"create", "", `{"status":"error"}`, "complete-create", "", "available", 2},
		{"extend", `{"os-extend":{"new_size":3}}`, `{"status":"available"}`,
			"complete-extend", "fail-extend", "available", 3},
		{"failed extend", `{"os-extend":{"new_size":3}}`, `{"status":"available"}`,
			"fail-extend", "complete-extend", "error_extending", 2},
		{"re-image", `{"os-reimage":{"image_id":"` + fixtureImageID + `"}}`, `{"status":"error"}`,
			"complete-reimage", "fail-reimage", "available", 2},
		{"failed re-image", `{"os-reimage":{"image_id":"` + fixtureImageID + `"}}`, `{"status":"available"}`,
			"fail-reimage", "complete-reimage", "error", 2},
		{"migrate", `{"os-migrate_volume":{"host":"sandstack@sandstack","lock_volume":true}}`,
			`{"status":"error","migration_status":"none"}`, "complete-migrate", "fail-migrate", "available", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			volume := wire.volume(t, `{"volume":{"size":2}}`)
			path := "/volumes/" + volume
			control := "/_sandstack/volume" + path + "/"
			if test.action != "" {
				completeVolumeControl(t, wire.f, control+"complete-create")
				started, _, data := request(t, wire.f.instance, http.MethodPost,
					volumePath+"/"+wire.f.adminProject+path+"/action", test.action, map[string]string{
						"X-Auth-Token": wire.f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.68",
					})
				require.Equal(t, http.StatusAccepted, started, "%s", data)
			}
			wire.admin(t, http.MethodPost, path+"/action", `{"os-reset_status":`+test.reset+`}`, http.StatusAccepted)

			finished, _, data := request(t, wire.f.instance, http.MethodPut, control+test.finish, "", adminHeaders)

			assert.Equal(t, http.StatusNoContent, finished, "%s", data)
			var shown struct {
				Volume struct {
					Status string `json:"status"`
					Size   int    `json:"size"`
				} `json:"volume"`
			}
			require.NoError(t, json.Unmarshal(wire.member(t, http.MethodGet, path, "", http.StatusOK), &shown))
			assert.Equal(t, test.status, shown.Volume.Status)
			assert.Equal(t, test.size, shown.Volume.Size)
			assert.Zero(t, wire.reservedGigabytes(t))
			if test.opposite != "" {
				repeated, _, _ := request(t, wire.f.instance, http.MethodPut, control+test.opposite, "", adminHeaders)
				assert.Equal(t, http.StatusConflict, repeated)
			}
		})
	}
}

func (w genericGroupWire) reservedGigabytes(t *testing.T) int {
	t.Helper()
	_, reserved := w.gigabytes(t)
	return reserved
}

func (w genericGroupWire) gigabytes(t *testing.T) (used, reserved int) {
	t.Helper()
	var quota struct {
		Set struct {
			Gigabytes struct {
				Used     int `json:"in_use"`
				Reserved int `json:"reserved"`
			} `json:"gigabytes"`
		} `json:"quota_set"`
	}
	data := w.member(t, http.MethodGet, "/os-quota-sets/"+w.f.project+"?usage=true", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(data, &quota))
	return quota.Set.Gigabytes.Used, quota.Set.Gigabytes.Reserved
}

// A second extension after a reset has its own reservation, which Cinder adds to
// the usage when that extension finishes, whatever the volume's size is by then.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1577-L1650
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3036-L3061
func TestOverlappingExtensionsFinishInOrderWire(t *testing.T) {
	type outcome struct {
		finish, status       string
		size, used, reserved int
	}
	for _, test := range []struct {
		name     string
		outcomes []outcome
	}{
		{"both complete", []outcome{
			{"complete-extend", "available", 5, 5, 2}, {"complete-extend", "available", 4, 7, 0},
		}},
		{"the first fails", []outcome{
			{"fail-extend", "error_extending", 2, 2, 2}, {"complete-extend", "available", 4, 4, 0},
		}},
		{"the second fails", []outcome{
			{"complete-extend", "available", 5, 5, 2}, {"fail-extend", "error_extending", 5, 5, 0},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			wire := genericGroupWire{newVolumePolicyWireFixture(t)}
			before, _ := wire.gigabytes(t)
			volume := wire.volume(t, `{"volume":{"size":2}}`)
			path := "/volumes/" + volume
			control := "/_sandstack/volume" + path + "/"
			completeVolumeControl(t, wire.f, control+"complete-create")
			wire.member(t, http.MethodPost, path+"/action", `{"os-extend":{"new_size":5}}`, http.StatusAccepted)
			wire.admin(t, http.MethodPost, path+"/action", `{"os-reset_status":{"status":"available"}}`,
				http.StatusAccepted)
			wire.member(t, http.MethodPost, path+"/action", `{"os-extend":{"new_size":4}}`, http.StatusAccepted)
			require.Equal(t, 5, wire.reservedGigabytes(t))

			for _, want := range test.outcomes {
				completeVolumeControl(t, wire.f, control+want.finish)

				var shown struct {
					Volume struct {
						Status string `json:"status"`
						Size   int    `json:"size"`
					} `json:"volume"`
				}
				require.NoError(t, json.Unmarshal(wire.member(t, http.MethodGet, path, "", http.StatusOK), &shown))
				used, reserved := wire.gigabytes(t)
				assert.Equal(t, want, outcome{
					want.finish, shown.Volume.Status, shown.Volume.Size, used - before, reserved,
				})
			}

			repeated, _, _ := request(t, wire.f.instance, http.MethodPut, control+"complete-extend", "", adminHeaders)
			assert.Equal(t, http.StatusConflict, repeated)
		})
	}
}

func TestPendingCopiesOverwriteAStatusResetWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	volume := wire.volume(t, `{"volume":{"size":2}}`)
	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(volume))
	status := func(kind, path string) string {
		var shown map[string]struct {
			Status string `json:"status"`
		}
		require.NoError(t, json.Unmarshal(wire.member(t, http.MethodGet, path, "", http.StatusOK), &shown))
		return shown[kind].Status
	}
	reset := func(path, value string) {
		wire.admin(t, http.MethodPost, path+"/action", `{"os-reset_status":{"status":"`+value+`"}}`, http.StatusAccepted)
	}

	for _, kind := range []string{"snapshot", "backup"} {
		for _, test := range []struct{ reset, finish, opposite, status string }{
			{"error", "/complete-create", "/fail-create", "available"},
			{"available", "/complete-create", "/fail-create", "available"},
			{"available", "/fail-create", "/complete-create", "error"},
			{"error", "/fail-create", "/complete-create", "error"},
		} {
			path := "/" + kind + "s/" + createdResourceID(t, kind, wire.member(t, http.MethodPost, "/"+kind+"s",
				`{"`+kind+`":{"volume_id":"`+volume+`"}}`, http.StatusAccepted))
			reset(path, test.reset)
			if kind == "backup" {
				reset("/volumes/"+volume, "error")
			}
			control := "/_sandstack/volume" + path

			finished, _, data := request(t, wire.f.instance, http.MethodPut, control+test.finish, "", adminHeaders)

			assert.Equal(t, http.StatusNoContent, finished, "%s %+v: %s", kind, test, data)
			assert.Equal(t, test.status, status(kind, path), "%s %+v", kind, test)
			assert.Equal(t, "available", status("volume", "/volumes/"+volume), "%s %+v", kind, test)
			repeated, _, _ := request(t, wire.f.instance, http.MethodPut, control+test.opposite, "", adminHeaders)
			assert.Equal(t, http.StatusConflict, repeated, "%s %+v", kind, test)
		}
	}

	backup := createdResourceID(t, "backup", wire.member(t, http.MethodPost, "/backups",
		`{"backup":{"volume_id":"`+volume+`"}}`, http.StatusAccepted))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/backups/"+backup+"/complete-create")
	restored := wire.volume(t, `{"volume":{"backup_id":"`+backup+`"}}`)
	reset("/volumes/"+restored, "error")

	completeVolumeControl(t, wire.f, volumeCompleteCreatePath(restored))

	assert.Equal(t, "available", status("volume", "/volumes/"+restored))
	assert.Equal(t, "available", status("backup", "/backups/"+backup))
	repeated, _, _ := request(t, wire.f.instance, http.MethodPut,
		"/_sandstack/volume/backups/"+backup+"/complete-restore", "", adminHeaders)
	assert.Equal(t, http.StatusConflict, repeated)
}
