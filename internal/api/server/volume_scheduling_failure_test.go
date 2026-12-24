package server_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/schedulerstats"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type volumeUserMessage struct {
	ID           string `json:"id"`
	EventID      string `json:"event_id"`
	UserMessage  string `json:"user_message"`
	MessageLevel string `json:"message_level"`
	RequestID    string `json:"request_id"`
	ResourceType string `json:"resource_type"`
	ResourceUUID string `json:"resource_uuid"`
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/flows/create_volume.py#L141-L162
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/messages.py
func TestGophercloudVolumeOfUnmetTypeEndsInErrorWithMessage(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	_, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{
		Name: "elsewhere", ExtraSpecs: map[string]string{"volume_backend_name": "lvm"},
	}).Extract()
	require.NoError(t, err)

	created, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1, VolumeType: "elsewhere"}, nil).Extract()
	require.NoError(t, err)
	shown, err := volumes.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	headers := map[string]string{
		"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.48",
	}
	base := volumePath + "/" + f.adminProject
	var detail struct {
		Volume map[string]any `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodGet, base+"/volumes/"+created.ID, "", headers, http.StatusOK), &detail))
	var listed struct {
		Messages []volumeUserMessage `json:"messages"`
		Links    []map[string]string `json:"messages_links"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet,
		base+"/messages?resource_uuid="+created.ID+"&limit=1", "", headers, http.StatusOK), &listed))
	require.Len(t, listed.Messages, 1)
	message := listed.Messages[0]

	assert.Equal(t, "creating", created.Status)
	assert.Equal(t, "error", shown.Status)
	assert.Contains(t, detail.Volume, "os-vol-host-attr:host")
	assert.Nil(t, detail.Volume["os-vol-host-attr:host"])
	assert.Nil(t, detail.Volume["service_uuid"])
	assert.Equal(t, "VOLUME_VOLUME_001_003", message.EventID)
	assert.Equal(t, "schedule allocate volume:Could not find any available weighted backend.", message.UserMessage)
	assert.Equal(t, "ERROR", message.MessageLevel)
	assert.Equal(t, "VOLUME", message.ResourceType)
	assert.Equal(t, created.ID, message.ResourceUUID)
	assert.NotEmpty(t, message.RequestID)
	assert.Len(t, listed.Links, 1)

	path := base + "/messages/" + message.ID
	f.send(t, http.MethodGet, volumePath+"/"+f.project+"/messages/"+message.ID, "",
		map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.3"},
		http.StatusNotFound)
	f.send(t, http.MethodGet, path, "", headers, http.StatusOK)
	f.send(t, http.MethodDelete, path, "", headers, http.StatusNoContent)
	f.send(t, http.MethodGet, path, "", headers, http.StatusNotFound)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L322-L374
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filter_scheduler.py#L151-L171
func TestGophercloudRetypeToUnmetTypeKeepsTheCurrentType(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	_, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{
		Name: "elsewhere", ExtraSpecs: map[string]string{"volume_backend_name": "lvm"},
	}).Extract()
	require.NoError(t, err)
	created, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+created.ID+"/complete-create")

	require.NoError(t, volumes.ChangeType(ctx, client, created.ID,
		volumes.ChangeTypeOpts{NewType: "elsewhere"}).ExtractErr())
	shown, err := volumes.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "standard", shown.VolumeType)
	assert.Equal(t, "available", shown.Status)
	assert.JSONEq(t, `{"messages":[]}`, string(f.send(t, http.MethodGet,
		volumePath+"/"+f.adminProject+"/messages", "",
		map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.3"},
		http.StatusOK)))
}

func createUnmetVolumeType(t *testing.T, client *gophercloud.ServiceClient) {
	t.Helper()
	_, err := volumetypes.Create(t.Context(), client, volumetypes.CreateOpts{
		Name: "elsewhere", ExtraSpecs: map[string]string{"volume_backend_name": "lvm"},
	}).Extract()
	require.NoError(t, err)
}

func (f volumePolicyWireFixture) adminRequest(t *testing.T, method, path, body string, want int) []byte {
	t.Helper()
	return f.send(t, method, volumePath+"/"+f.adminProject+path, body, map[string]string{
		"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.47",
	}, want)
}

func (f volumePolicyWireFixture) messageResources(t *testing.T, query string) []string {
	t.Helper()
	var listed struct {
		Messages []volumeUserMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(f.adminRequest(t, http.MethodGet, "/messages"+query, "", http.StatusOK), &listed))
	resources := []string{}
	for _, message := range listed.Messages {
		resources = append(resources, message.ResourceUUID)
	}
	return resources
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L807-L854
func TestVolumeSourcesOfUnmetTypeEndInErrorWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	for name, vendor := range map[string]string{"here": "SandStack", "elsewhere": "another"} {
		_, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{
			Name: name, ExtraSpecs: map[string]string{"volume_backend_name": "sandstack", "vendor_name": vendor},
		}).Extract()
		require.NoError(t, err)
	}
	source, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1, VolumeType: "here"}, nil).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+source.ID+"/complete-create")
	snapshot, err := snapshots.Create(ctx, client, snapshots.CreateOpts{VolumeID: source.ID}).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, snapshotControlPath(snapshot.ID, "complete-create"))
	backup, err := backups.Create(ctx, client, backups.CreateOpts{VolumeID: source.ID}).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, backupControlPath(backup.ID, "complete-create"))

	for name, field := range map[string]string{
		"snapshot":      `"snapshot_id":"` + snapshot.ID + `"`,
		"source volume": `"source_volid":"` + source.ID + `"`,
		"backup":        `"backup_id":"` + backup.ID + `"`,
	} {
		t.Run(name, func(t *testing.T) {
			var accepted struct {
				Volume volumes.Volume `json:"volume"`
			}
			require.NoError(t, json.Unmarshal(f.adminRequest(t, http.MethodPost, "/volumes",
				`{"volume":{"volume_type":"elsewhere",`+field+`}}`, http.StatusAccepted), &accepted))

			shown, err := volumes.Get(ctx, client, accepted.Volume.ID).Extract()
			require.NoError(t, err)

			assert.Equal(t, "creating", accepted.Volume.Status)
			assert.Equal(t, "error", shown.Status)
			assert.Equal(t, []string{shown.ID}, f.messageResources(t, "?resource_uuid="+shown.ID))
		})
	}
	restored, err := backups.Get(ctx, client, backup.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", restored.Status)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/messages.py#L78-L110
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py
func TestVolumeMessageListQueriesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	createUnmetVolumeType(t, client)
	ids := make([]string, 3)
	for i := range ids {
		created, err := volumes.Create(t.Context(), client,
			volumes.CreateOpts{Size: 1, VolumeType: "elsewhere"}, nil).Extract()
		require.NoError(t, err)
		ids[i] = created.ID
	}
	ascending := slices.Sorted(slices.Values(ids))
	var listed struct {
		Messages []volumeUserMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(
		f.adminRequest(t, http.MethodGet, "/messages?sort=resource_uuid:asc", "", http.StatusOK), &listed))
	require.Len(t, listed.Messages, 3)
	first := listed.Messages[0]

	assert.Equal(t, ascending, f.messageResources(t, "?sort=resource_uuid:asc"))
	assert.Equal(t, ascending, f.messageResources(t, "?sort_key=resource_uuid&sort_dir=asc"))
	assert.Equal(t, ascending[1:], f.messageResources(t, "?sort=resource_uuid:asc&marker="+first.ID))
	assert.Equal(t, ascending[1:2], f.messageResources(t, "?sort=resource_uuid:asc&offset=1&limit=1"))
	assert.Empty(t, f.messageResources(t, "?limit=0"))
	assert.Empty(t, f.messageResources(t, "?offset=9"))
	assert.Equal(t, []string{first.ResourceUUID}, f.messageResources(t, "?request_id="+first.RequestID))
	assert.Len(t, f.messageResources(t, "?event_id=VOLUME_VOLUME_001_003&message_level=ERROR"), 3)
	assert.Empty(t, f.messageResources(t, "?message_level=INFO"))
	f.adminRequest(t, http.MethodGet, "/messages?marker=missing", "", http.StatusNotFound)
	f.adminRequest(t, http.MethodGet, "/messages?sort=nope", "", http.StatusBadRequest)
	f.send(t, http.MethodGet, volumePath+"/"+f.project+"/messages?sort=nope&marker="+first.ID, "",
		map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.5"},
		http.StatusNotFound)
	assert.JSONEq(t, `{"messages":[]}`, string(f.send(t, http.MethodGet, volumePath+"/"+f.project+"/messages", "",
		map[string]string{"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.3"},
		http.StatusOK)))
}

// https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py
func TestServerBootVolumeOfUnmetTypeFailsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	createUnmetVolumeType(t, client)
	headers := map[string]string{
		"X-Auth-Token": f.owner["X-Auth-Token"], "OpenStack-API-Version": "compute 2.67",
	}
	status, _, body := request(t, f.instance, http.MethodPost, computePath+"/servers",
		`{"server":{"name":"web","flavorRef":"1","networks":"none","block_device_mapping_v2":[{"boot_index":0,`+
			`"source_type":"image","destination_type":"volume","volume_size":1,"volume_type":"elsewhere",`+
			`"uuid":"`+fixtureImageID+`"}]}}`, headers)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &created))

	_, _, shown := request(t, f.instance, http.MethodGet, computePath+"/servers/"+created.Server.ID, "", headers)

	assert.Contains(t, string(shown), `"status":"ERROR"`)
	assert.Len(t, f.messageResources(t, ""), 1)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filters/capacity_filter.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/sched_utils.py
func TestVolumeBeyondPoolCapacityEndsInErrorWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	_, err := quotasets.Update(ctx, client, f.adminProject, quotasets.UpdateOpts{
		Gigabytes: gophercloud.IntToPointer(-1),
	}).Extract()
	require.NoError(t, err)
	create := func(size int) *volumes.Volume {
		created, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: size}, nil).Extract()
		require.NoError(t, err)
		shown, err := volumes.Get(ctx, client, created.ID).Extract()
		require.NoError(t, err)
		return shown
	}
	free := func() float64 {
		pages, err := schedulerstats.List(client, schedulerstats.ListOpts{Detail: true}).AllPages(ctx)
		require.NoError(t, err)
		pools, err := schedulerstats.ExtractStoragePools(pages)
		require.NoError(t, err)
		return pools[0].Capabilities.FreeCapacityGB
	}
	available := int(free())

	oversized := create(available + 1)
	exact := create(available)
	full := create(1)

	assert.Equal(t, "error", oversized.Status)
	assert.Equal(t, "creating", exact.Status)
	assert.Equal(t, "error", full.Status)
	assert.Zero(t, free())
	assert.ElementsMatch(t, []string{oversized.ID, full.ID},
		f.messageResources(t, "?event_id=VOLUME_VOLUME_001_003"))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L456-L487
func TestGophercloudExtendBeyondPoolCapacityKeepsTheVolume(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	_, err := quotasets.Update(ctx, client, f.adminProject, quotasets.UpdateOpts{
		Gigabytes: gophercloud.IntToPointer(-1),
	}).Extract()
	require.NoError(t, err)
	created, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	control := "/_sandstack/volume/volumes/" + created.ID
	completeVolumeControl(t, f, control+"/complete-create")
	pages, err := schedulerstats.List(client, schedulerstats.ListOpts{Detail: true}).AllPages(ctx)
	require.NoError(t, err)
	pools, err := schedulerstats.ExtractStoragePools(pages)
	require.NoError(t, err)
	fits := created.Size + int(pools[0].Capabilities.FreeCapacityGB)
	before, err := quotasets.GetUsage(ctx, client, f.adminProject).Extract()
	require.NoError(t, err)

	require.NoError(t, volumes.ExtendSize(ctx, client, created.ID,
		volumes.ExtendSizeOpts{NewSize: fits + 1}).ExtractErr())
	refused, err := volumes.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	after, err := quotasets.GetUsage(ctx, client, f.adminProject).Extract()
	require.NoError(t, err)
	status, _, body := request(t, f.instance, http.MethodPut, control+"/complete-extend", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})

	assert.Equal(t, "available", refused.Status)
	assert.Equal(t, 1, refused.Size)
	assert.Equal(t, before.Gigabytes, after.Gigabytes)
	assert.Equal(t, http.StatusConflict, status, "%s", body)
	assert.Equal(t, []string{created.ID}, f.messageResources(t, "?event_id=VOLUME_VOLUME_007_003"))

	require.NoError(t, volumes.ExtendSize(ctx, client, created.ID,
		volumes.ExtendSizeOpts{NewSize: fits}).ExtractErr())
	accepted, err := volumes.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "extending", accepted.Status)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L371-L413
func TestGophercloudRestoreToNewVolumeBeyondPoolCapacityFails(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	_, err := quotasets.Update(ctx, client, f.adminProject, quotasets.UpdateOpts{
		Gigabytes: gophercloud.IntToPointer(-1),
	}).Extract()
	require.NoError(t, err)
	source, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+source.ID+"/complete-create")
	backup, err := backups.Create(ctx, client, backups.CreateOpts{VolumeID: source.ID}).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/backups/"+backup.ID+"/complete-create")
	pages, err := schedulerstats.List(client, schedulerstats.ListOpts{Detail: true}).AllPages(ctx)
	require.NoError(t, err)
	pools, err := schedulerstats.ExtractStoragePools(pages)
	require.NoError(t, err)
	_, err = volumes.Create(ctx, client, volumes.CreateOpts{Size: int(pools[0].Capabilities.FreeCapacityGB)}, nil).Extract()
	require.NoError(t, err)

	_, restoreErr := backups.RestoreFromBackup(ctx, client, backup.ID, backups.RestoreOpts{Name: "copy"}).Extract()
	listed, err := volumes.List(client, volumes.ListOpts{Name: "copy"}).AllPages(ctx)
	require.NoError(t, err)
	targets, err := volumes.ExtractVolumes(listed)
	require.NoError(t, err)
	require.Len(t, targets, 1)
	shown, err := backups.Get(ctx, client, backup.ID).Extract()
	require.NoError(t, err)

	var fault gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, restoreErr, &fault)
	assert.Equal(t, http.StatusBadRequest, fault.Actual)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid volume: Error while creating volume `+
		targets[0].ID+` for restoring backup `+backup.ID+`."}}`, string(fault.Body))
	assert.Equal(t, "error", targets[0].Status)
	assert.Equal(t, "available", shown.Status)
	assert.Equal(t, []string{targets[0].ID}, f.messageResources(t, "?event_id=VOLUME_VOLUME_001_003"))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/host_manager.py#L684-L690
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L417-L465
func TestGophercloudFrozenOrDisabledBackendWire(t *testing.T) {
	const frozenFault = `{"badRequest":{"code":400,"message":"Invalid input received: ` +
		`Modification operations are not allowed on frozen storage backends."}}`
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	services := volumePath + "/" + f.adminProject + "/os-services/"
	backend := `{"host":"sandstack","binary":"cinder-volume"`
	_, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{Name: "other"}).Extract()
	require.NoError(t, err)
	created, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+created.ID+"/complete-create")
	snapshot, err := snapshots.Create(ctx, client, snapshots.CreateOpts{VolumeID: created.ID}).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/snapshots/"+snapshot.ID+"/complete-create")
	refused := func(err error) {
		var fault gophercloud.ErrUnexpectedResponseCode
		require.ErrorAs(t, err, &fault)
		assert.JSONEq(t, frozenFault, string(fault.Body))
	}
	operate := func() {
		placed, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1}, nil).Extract()
		require.NoError(t, err)
		shown, err := volumes.Get(ctx, client, placed.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, "error", shown.Status)

		require.NoError(t, volumes.ExtendSize(ctx, client, created.ID,
			volumes.ExtendSizeOpts{NewSize: 2}).ExtractErr())
		require.NoError(t, volumes.ChangeType(ctx, client, created.ID,
			volumes.ChangeTypeOpts{NewType: "other"}).ExtractErr())
		kept, err := volumes.Get(ctx, client, created.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, "available", kept.Status)
		assert.Equal(t, 1, kept.Size)
		assert.Equal(t, "standard", kept.VolumeType)

		require.NoError(t, volumes.Delete(ctx, client, placed.ID, nil).ExtractErr())
	}

	f.send(t, http.MethodPut, services+"freeze", `{"host":"sandstack"}`, f.admin, http.StatusOK)
	operate()
	_, err = snapshots.Create(ctx, client, snapshots.CreateOpts{VolumeID: created.ID}).Extract()
	refused(err)
	refused(snapshots.Delete(ctx, client, snapshot.ID).ExtractErr())
	refused(snapshots.ForceDelete(ctx, client, snapshot.ID).ExtractErr())
	refused(volumes.Delete(ctx, client, created.ID, volumes.DeleteOpts{Cascade: true}).ExtractErr())
	refused(volumes.ForceDelete(ctx, client, created.ID).ExtractErr())
	f.send(t, http.MethodPut, services+"thaw", `{"host":"sandstack"}`, f.admin, http.StatusOK)

	f.send(t, http.MethodPut, services+"disable-log-reason",
		backend+`,"disabled_reason":"maintenance"}`, f.admin, http.StatusOK)
	operate()
	unplaced, err := snapshots.Create(ctx, client, snapshots.CreateOpts{VolumeID: created.ID}).Extract()
	require.NoError(t, err)
	shown, err := snapshots.Get(ctx, client, unplaced.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "error", shown.Status)
	require.NoError(t, snapshots.Delete(ctx, client, snapshot.ID).ExtractErr())
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py#L254-L273
func TestGophercloudSnapshotsVolumeBackedServerOnFrozenBackend(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	admin := issueAdminToken(t, instance, "")
	require.NotNil(t, admin.Project)
	status, _, body := request(t, instance, http.MethodPut,
		volumePath+"/"+admin.Project.ID+"/os-services/freeze", `{"host":"sandstack"}`,
		map[string]string{"X-Auth-Token": admin.ID})
	require.Equal(t, http.StatusOK, status, "%s", body)

	_, err = servers.CreateImage(ctx, clients.compute, created.ID,
		servers.CreateImageOpts{Name: "db-snap"}).ExtractImageID()

	var fault gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &fault)
	assert.Equal(t, http.StatusBadRequest, fault.Actual)
	assert.Contains(t, string(fault.Body), "Invalid input received: Invalid input received: "+
		"Modification operations are not allowed on frozen storage backends. (HTTP 400) (Request-ID: req-")
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L232-L254
func TestGophercloudSnapshotBeyondPoolCapacityEndsInError(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	_, err := quotasets.Update(ctx, client, f.adminProject, quotasets.UpdateOpts{
		Gigabytes: gophercloud.IntToPointer(-1),
	}).Extract()
	require.NoError(t, err)
	free := func() int {
		pages, err := schedulerstats.List(client, schedulerstats.ListOpts{Detail: true}).AllPages(ctx)
		require.NoError(t, err)
		pools, err := schedulerstats.ExtractStoragePools(pages)
		require.NoError(t, err)
		return int(pools[0].Capabilities.FreeCapacityGB)
	}
	created, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: free()/2 + 1}, nil).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+created.ID+"/complete-create")
	before := free()

	accepted, err := snapshots.Create(ctx, client, snapshots.CreateOpts{VolumeID: created.ID}).Extract()
	require.NoError(t, err)
	shown, err := snapshots.Get(ctx, client, accepted.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "creating", accepted.Status)
	assert.Equal(t, "error", shown.Status)
	assert.Equal(t, before, free())
}
