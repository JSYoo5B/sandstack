package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVolumeBackupRefusalMessagesWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	volume := wire.volume(t, `{"volume":{"size":2}}`)
	create := fmt.Sprintf(`{"backup":{"volume_id":%q}}`, volume)
	creatingVolume := wire.member(t, http.MethodPost, "/backups", create, http.StatusBadRequest)
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+volume+"/complete-create")
	unparented := wire.member(t, http.MethodPost, "/backups",
		fmt.Sprintf(`{"backup":{"volume_id":%q,"incremental":true}}`, volume), http.StatusBadRequest)
	backup := createdResourceID(t, "backup", wire.member(t, http.MethodPost, "/backups", create, http.StatusAccepted))
	deleting := wire.member(t, http.MethodDelete, "/backups/"+backup, "", http.StatusBadRequest)
	restoring := wire.member(t, http.MethodPost, "/backups/"+backup+"/restore",
		`{"restore":{}}`, http.StatusBadRequest)
	completeVolumeControl(t, wire.f, "/_sandstack/volume/backups/"+backup+"/complete-create")
	small := wire.volume(t, `{"volume":{"size":1}}`)
	target := fmt.Sprintf(`{"restore":{"volume_id":%q}}`, small)
	unready := wire.member(t, http.MethodPost, "/backups/"+backup+"/restore", target, http.StatusBadRequest)
	completeVolumeControl(t, wire.f, "/_sandstack/volume/volumes/"+small+"/complete-create")
	tooSmall := wire.member(t, http.MethodPost, "/backups/"+backup+"/restore", target, http.StatusBadRequest)
	child := createdResourceID(t, "backup", wire.member(t, http.MethodPost, "/backups",
		fmt.Sprintf(`{"backup":{"volume_id":%q,"incremental":true}}`, volume), http.StatusAccepted))
	completeVolumeControl(t, wire.f, "/_sandstack/volume/backups/"+child+"/complete-create")
	parent := wire.member(t, http.MethodDelete, "/backups/"+backup, "", http.StatusBadRequest)
	wire.admin(t, http.MethodDelete, "/backups/"+backup, "", http.StatusAccepted)

	for body, message := range map[string]string{
		string(creatingVolume): `Invalid volume: Volume to be backed up must be available or in-use, ` +
			`but the current status is \"creating\".`,
		string(unparented): "Invalid backup: No backups available to do an incremental backup.",
		string(deleting):   "Invalid backup: Backup status must be available or error",
		string(restoring):  "Invalid backup: Backup status must be available",
		string(unready):    "Invalid volume: Volume to be restored to must be available",
		string(tooSmall):   "Invalid volume: volume size 1 is too small to restore backup of size 2.",
		string(parent):     "Invalid backup: Incremental backups exist for this backup.",
	} {
		assert.JSONEq(t, `{"badRequest":{"code":400,"message":"`+message+`"}}`, body)
	}
}
