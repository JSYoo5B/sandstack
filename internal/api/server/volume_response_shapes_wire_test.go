package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An administrator's responses were compared with Cinder's API samples, whose fake services leave
// some values null. A stated type may therefore differ from the sample's null.
//
// https://github.com/openstack/cinder/tree/b6b0b13f4b7d62ca15f0464160c85976522270b8/api-ref/source/v3/samples
func TestCinderResponseShapesWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	call := func(version, method, path, content string, want int) map[string]any {
		t.Helper()
		status, _, body := request(t, w.instance, method, w.adminProject+path, content,
			map[string]string{"X-Auth-Token": w.admin, "OpenStack-API-Version": "volume " + version})
		require.Equal(t, want, status, "%s %s %s: %s", version, method, path, body)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(body, &decoded), "%s", body)
		return decoded
	}
	create := func(path, key, content string, want int) string {
		t.Helper()
		return call("3.68", http.MethodPost, path, content, want)[key].(map[string]any)["id"].(string)
	}
	typeID := create("/types", "volume_type",
		`{"volume_type":{"name":"fast","extra_specs":{"k":"v"}}}`, http.StatusOK)
	call("3.0", http.MethodPost, "/types/"+typeID+"/encryption", `{"encryption":{"provider":"luks",`+
		`"control_location":"front-end","cipher":"aes-xts-plain64","key_size":256}}`, http.StatusOK)
	volumeID := create("/volumes", "volume",
		`{"volume":{"size":1,"name":"data","metadata":{"role":"web"}}}`, http.StatusAccepted)
	snapshotID := create("/snapshots", "snapshot", `{"snapshot":{"volume_id":"`+volumeID+`"}}`, http.StatusAccepted)
	backupID := create("/backups", "backup", `{"backup":{"volume_id":"`+volumeID+`"}}`, http.StatusAccepted)
	attachmentID := create("/attachments", "attachment",
		`{"attachment":{"volume_uuid":"`+volumeID+`"}}`, http.StatusOK)
	offered := create("/volumes", "volume", `{"volume":{"size":1}}`, http.StatusAccepted)
	transferID := create("/volume-transfers", "transfer",
		`{"transfer":{"volume_id":"`+offered+`"}}`, http.StatusAccepted)
	groupTypeID := create("/group_types", "group_type", `{"group_type":{"name":"plain"}}`, http.StatusAccepted)
	groupID := create("/groups", "group",
		`{"group":{"group_type":"`+groupTypeID+`","volume_types":["__DEFAULT__"]}}`, http.StatusAccepted)
	create("/volumes", "volume",
		`{"volume":{"size":1,"group_id":"`+groupID+`","volume_type":"__DEFAULT__"}}`, http.StatusAccepted)
	groupSnapshotID := create("/group_snapshots", "group_snapshot",
		`{"group_snapshot":{"group_id":"`+groupID+`"}}`, http.StatusAccepted)
	// No backend offers the type's extra spec, so this volume leaves a message.
	create("/volumes", "volume", `{"volume":{"size":1,"volume_type":"fast"}}`, http.StatusAccepted)

	names := strings.NewReplacer(typeID, "id", volumeID, "id", snapshotID, "id", backupID, "id", attachmentID, "id",
		transferID, "id", groupTypeID, "id", groupID, "id", groupSnapshotID, "id", "/", " ")
	for _, test := range []struct {
		version, path, want string
	}{
		{"3.0", "/volumes/" + volumeID,
			`{volume:{attachments:[] availability_zone:string bootable:string consistencygroup_id:null ` +
				`created_at:string description:null encrypted:bool id:string links:[{href:string rel:string}] ` +
				`metadata:{role:string} migration_status:null multiattach:bool name:string ` +
				`os-vol-host-attr:host:string os-vol-mig-status-attr:migstat:null ` +
				`os-vol-mig-status-attr:name_id:null os-vol-tenant-attr:tenant_id:string replication_status:null ` +
				`size:number snapshot_id:null source_volid:null status:string updated_at:string user_id:string ` +
				`volume_type:string}}`},
		{"3.13", "/volumes/" + volumeID,
			`{volume:{attachments:[] availability_zone:string bootable:string consistencygroup_id:null ` +
				`created_at:string description:null encrypted:bool group_id:null id:string links:[{href:string ` +
				`rel:string}] metadata:{role:string} migration_status:null multiattach:bool name:string ` +
				`os-vol-host-attr:host:string os-vol-mig-status-attr:migstat:null ` +
				`os-vol-mig-status-attr:name_id:null os-vol-tenant-attr:tenant_id:string replication_status:null ` +
				`size:number snapshot_id:null source_volid:null status:string updated_at:string user_id:string ` +
				`volume_type:string}}`},
		{"3.69", "/volumes/" + volumeID,
			`{volume:{attachments:[] availability_zone:string bootable:string cluster_name:null ` +
				`consistencygroup_id:null consumes_quota:bool created_at:string description:null encrypted:bool ` +
				`group_id:null id:string links:[{href:string rel:string}] metadata:{role:string} ` +
				`migration_status:null multiattach:bool name:string os-vol-host-attr:host:string ` +
				`os-vol-mig-status-attr:migstat:null os-vol-mig-status-attr:name_id:null ` +
				`os-vol-tenant-attr:tenant_id:string provider_id:null replication_status:null service_uuid:string ` +
				`shared_targets:bool size:number snapshot_id:null source_volid:null status:string ` +
				`updated_at:string user_id:string volume_type:string volume_type_id:string}}`},
		{"3.65", "/snapshots/" + snapshotID,
			`{snapshot:{consumes_quota:bool created_at:string description:null group_snapshot_id:null ` +
				`id:string metadata:{} name:null os-extended-snapshot-attributes:progress:string ` +
				`os-extended-snapshot-attributes:project_id:string size:number status:string updated_at:string ` +
				`user_id:string volume_id:string}}`},
		{"3.0", "/backups/" + backupID,
			`{backup:{availability_zone:string container:null created_at:string data_timestamp:string ` +
				`description:null fail_reason:null has_dependent_backups:bool id:string is_incremental:bool ` +
				`links:[{href:string rel:string}] name:null object_count:number size:number snapshot_id:null ` +
				`status:string updated_at:string volume_id:string}}`},
		{"3.56", "/backups/" + backupID,
			`{backup:{availability_zone:string container:null created_at:string data_timestamp:string ` +
				`description:null fail_reason:null has_dependent_backups:bool id:string is_incremental:bool ` +
				`links:[{href:string rel:string}] metadata:{} name:null object_count:number ` +
				`os-backup-project-attr:project_id:string size:number snapshot_id:null status:string ` +
				`updated_at:string user_id:string volume_id:string}}`},
		{"3.45", "/backups?with_count=true",
			`{backups:[{id:string links:[{href:string rel:string}] name:null}] count:number}`},
		{"3.27", "/attachments/" + attachmentID,
			`{attachment:{attach_mode:string attached_at:string connection_info:{} detached_at:string ` +
				`id:string instance:null status:string volume_id:string}}`},
		{"3.0", "/os-volume-transfer/" + transferID,
			`{transfer:{created_at:string id:string links:[{href:string rel:string}] name:null ` +
				`volume_id:string}}`},
		{"3.57", "/volume-transfers/" + transferID,
			`{transfer:{accepted:bool created_at:string destination_project_id:null id:string ` +
				`links:[{href:string rel:string}] name:null no_snapshots:bool source_project_id:string ` +
				`volume_id:string}}`},
		{"3.13", "/groups/" + groupID,
			`{group:{availability_zone:string created_at:string description:null group_type:string id:string ` +
				`name:null status:string volume_types:[string]}}`},
		{"3.58", "/groups/" + groupID + "?list_volume=true",
			`{group:{availability_zone:string created_at:string description:null group_snapshot_id:null ` +
				`group_type:string id:string name:null project_id:string replication_status:string ` +
				`source_group_id:null status:string volume_types:[string] volumes:[string]}}`},
		{"3.58", "/group_snapshots/" + groupSnapshotID,
			`{group_snapshot:{created_at:string description:null group_id:string group_type_id:string ` +
				`id:string name:null project_id:string status:string}}`},
		{"3.0", "/cgsnapshots/" + groupSnapshotID,
			`{cgsnapshot:{consistencygroup_id:string created_at:string description:null id:string name:null ` +
				`status:string}}`},
		{"3.0", "/types/" + typeID,
			`{volume_type:{description:null extra_specs:{k:string} id:string is_public:bool name:string ` +
				`os-volume-type-access:is_public:bool qos_specs_id:null}}`},
		{"3.0", "/types/" + typeID + "/encryption",
			`{cipher:string control_location:string created_at:string deleted:bool deleted_at:null ` +
				`encryption_id:string key_size:number provider:string updated_at:null volume_type_id:string}`},
		{"3.11", "/group_types/" + groupTypeID,
			`{group_type:{description:null group_specs:{} id:string is_public:bool name:string}}`},
		{"3.3", "/messages",
			`{messages:[{created_at:string event_id:string guaranteed_until:string id:string ` +
				`links:[{href:string rel:string}] message_level:string request_id:string resource_type:string ` +
				`resource_uuid:string user_message:string}]}`},
		{"3.8", "/manageable_volumes/detail?host=sandstack@sandstack",
			`{manageable-volumes:[{cinder_id:string extra_info:null reason_not_safe:string ` +
				`reference:{source-name:string} safe_to_manage:bool size:number}]}`},
		{"3.8", "/manageable_snapshots?host=sandstack@sandstack",
			`{manageable-snapshots:[{reference:{source-name:string} safe_to_manage:bool size:number ` +
				`source_reference:{source-name:string}}]}`},
		{"3.0", "/os-services?binary=cinder-volume",
			`{services:[{active_backend_id:null binary:string disabled_reason:null frozen:bool host:string ` +
				`replication_status:string state:string status:string updated_at:string zone:string}]}`},
		{"3.49", "/os-services?binary=cinder-volume",
			`{services:[{active_backend_id:null backend_state:string binary:string cluster:null ` +
				`disabled_reason:null frozen:bool host:string replication_status:string state:string ` +
				`status:string updated_at:string zone:string}]}`},
		{"3.0", "/scheduler-stats/get_pools",
			`{pools:[{name:string}]}`},
		{"3.36", "/volumes/summary",
			`{volume-summary:{metadata:{role:[string]} total_count:number total_size:number}}`},
		{"3.0", "/limits",
			`{limits:{absolute:{maxTotalBackupGigabytes:number maxTotalBackups:number ` +
				`maxTotalSnapshots:number maxTotalVolumeGigabytes:number maxTotalVolumes:number ` +
				`totalBackupGigabytesUsed:number totalBackupsUsed:number totalGigabytesUsed:number ` +
				`totalSnapshotsUsed:number totalVolumesUsed:number} rate:[]}}`},
	} {
		t.Run(test.version+names.Replace(test.path), func(t *testing.T) {
			response := call(test.version, http.MethodGet, test.path, "", http.StatusOK)

			assert.Equal(t, test.want, jsonShape(response))
		})
	}
}
