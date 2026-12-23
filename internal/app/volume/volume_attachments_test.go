package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	managedAttachmentID = "00000020-0000-4000-8000-000000000000"
	secondAttachmentID  = "00000021-0000-4000-8000-000000000000"
	thirdAttachmentID   = "00000022-0000-4000-8000-000000000000"
	secondVolumeID      = "00000030-0000-4000-8000-000000000000"
	thirdVolumeID       = "00000031-0000-4000-8000-000000000000"
	foreignVolumeID     = "00000032-0000-4000-8000-000000000000"
	foreignAttachmentID = "00000023-0000-4000-8000-000000000000"
	attachmentServerID  = "1f0c9a46-2fd2-45a8-b0b1-111111111111"
)

func connector(host, mountPoint, mode string) app.AttachmentConnector {
	return app.AttachmentConnector{Host: &host, MountPoint: &mountPoint, Mode: &mode, EnforceMultipath: false}
}

func fakeConnectionInfo(volumeID, attachmentID, accessMode string, enforceMultipath any) map[string]any {
	return map[string]any{
		"driver_volume_type": "sandstack",
		"volume_id":          volumeID,
		"qos_specs":          nil,
		"access_mode":        accessMode,
		"encrypted":          false,
		"cacheable":          false,
		"attachment_id":      attachmentID,
		"enforce_multipath":  enforceMultipath,
	}
}

func availableVolume(t *testing.T, service *app.Service, projectID string) domain.Volume {
	t.Helper()
	volume, err := service.Create(projectID, "user", "", "", 1)
	require.NoError(t, err)
	require.NoError(t, service.CompleteCreation(volume.ID))
	return volume
}

func TestAttachmentsReserveConnectCompleteAndDelete(t *testing.T) {
	start := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	now := start
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateAvailable}
	service := newAttachActionService(t, seed, &now, managedAttachmentID)
	read := func() domain.Volume {
		t.Helper()
		volume, err := service.Get(seed.ProjectID, seed.ID)
		require.NoError(t, err)
		return volume
	}

	created, err := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{
		VolumeID: seed.ID, InstanceUUID: attachmentServerID,
	})
	require.NoError(t, err)
	reserved := read()
	now = start.Add(time.Minute)
	updated, err := service.UpdateAttachment(seed.ProjectID, created.ID, connector("compute-1", "/dev/vdb", "rw"))
	require.NoError(t, err)
	attaching := read()
	shownAttaching, err := service.ShowAttachment(seed.ProjectID, created.ID)
	require.NoError(t, err)
	now = start.Add(2 * time.Minute)
	require.NoError(t, service.CompleteAttachment(seed.ProjectID, created.ID))
	attached := read()
	now = start.Add(3 * time.Minute)
	remaining, err := service.DeleteAttachment(seed.ProjectID, created.ID)
	require.NoError(t, err)
	detached := read()
	_, showErr := service.ShowAttachment(seed.ProjectID, created.ID)

	assert.Equal(t, domain.Attachment{
		ID: managedAttachmentID, VolumeID: seed.ID, ServerID: attachmentServerID, Mode: app.AttachModeUnset,
		Managed: true, Status: domain.AttachStatusReserved, ConnectionInfo: map[string]any{},
		CreatedAt: start, UpdatedAt: start,
	}, created)
	assert.Equal(t, domain.StateReserved, reserved.State)
	assert.Equal(t, []domain.Attachment{created}, reserved.Attachments)
	connection := fakeConnectionInfo(seed.ID, created.ID, "rw", false)
	staleView := created
	staleView.ConnectionInfo = connection
	assert.Equal(t, staleView, updated)
	assert.Equal(t, domain.StateAttaching, attaching.State)
	assert.Equal(t, domain.Attachment{
		ID: managedAttachmentID, VolumeID: seed.ID, ServerID: attachmentServerID, HostName: "compute-1",
		Device: "/dev/vdb", Mode: "rw", Managed: true, Status: domain.AttachStatusAttaching,
		ConnectionInfo: connection, CreatedAt: start, UpdatedAt: start.Add(time.Minute),
		AttachedAt: start.Add(time.Minute),
	}, shownAttaching)
	assert.Equal(t, domain.StateInUse, attached.State)
	assert.Equal(t, domain.AttachStatusAttached, attached.Attachments[0].Status)
	assert.Equal(t, start.Add(2*time.Minute), attached.Attachments[0].UpdatedAt)
	assert.Equal(t, start.Add(2*time.Minute), attached.UpdatedAt)
	assert.Empty(t, remaining)
	assert.Equal(t, domain.StateAvailable, detached.State)
	assert.Empty(t, detached.Attachments)
	assert.Equal(t, start.Add(3*time.Minute), detached.UpdatedAt)
	assert.Equal(t, app.AttachmentNotFoundError{ID: created.ID}, showErr)
}

func TestAttachmentCreateWithConnectorReturnsReservedView(t *testing.T) {
	now := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "project", State: domain.StateAvailable,
		AdminMetadata: map[string]string{"readonly": "False"},
	}
	service := newAttachActionService(t, seed, &now, managedAttachmentID)
	request := connector("compute-1", "/dev/vdc", "rw")
	request.EnforceMultipath = true

	created, err := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{
		VolumeID: seed.ID, Connector: &request,
	})
	require.NoError(t, err)
	stored, err := service.ShowAttachment(seed.ProjectID, created.ID)
	require.NoError(t, err)
	volume, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	connection := fakeConnectionInfo(seed.ID, created.ID, "rw", true)
	assert.Equal(t, domain.AttachStatusReserved, created.Status)
	assert.Equal(t, app.AttachModeReadOnly, created.Mode)
	assert.True(t, created.AttachedAt.IsZero())
	assert.Equal(t, connection, created.ConnectionInfo)
	assert.Equal(t, domain.AttachStatusAttaching, stored.Status)
	assert.Equal(t, app.AttachModeReadOnly, stored.Mode)
	assert.Equal(t, "compute-1", stored.HostName)
	assert.Equal(t, "/dev/vdc", stored.Device)
	assert.Equal(t, now, stored.AttachedAt)
	assert.Equal(t, connection, stored.ConnectionInfo)
	assert.Equal(t, domain.StateAttaching, volume.State)
	assert.Empty(t, stored.ServerID)
}

func TestAttachmentUpdateUsesConnectorModeOnlyWhenUnset(t *testing.T) {
	now := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "project", State: domain.StateAvailable,
		AdminMetadata: map[string]string{"readonly": "True"},
	}
	service := newAttachActionService(t, seed, &now, managedAttachmentID)
	created, err := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{VolumeID: seed.ID})
	require.NoError(t, err)

	updated, err := service.UpdateAttachment(seed.ProjectID, created.ID, app.AttachmentConnector{})
	require.NoError(t, err)
	stored, err := service.ShowAttachment(seed.ProjectID, created.ID)
	require.NoError(t, err)

	assert.Equal(t, app.AttachModeReadOnly, created.Mode)
	assert.Equal(t, fakeConnectionInfo(seed.ID, created.ID, "ro", nil), updated.ConnectionInfo)
	assert.Equal(t, app.AttachModeReadOnly, stored.Mode)
	assert.Empty(t, stored.HostName)
	assert.Empty(t, stored.Device)
}

func TestAttachmentChangesRespectVolumeState(t *testing.T) {
	now := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	managed := domain.Attachment{
		ID: managedAttachmentID, VolumeID: fixtureID, Managed: true, Status: domain.AttachStatusAttached,
	}
	for _, tc := range []struct {
		name     string
		state    domain.State
		updateIs error
		updated  domain.State
	}{
		{name: "error extending", state: domain.StateErrorExtending, updateIs: app.AttachmentErrorStateError{
			Operation: "updated", VolumeID: fixtureID, State: domain.StateErrorExtending,
		}, updated: domain.StateErrorExtending},
		{name: "backing up", state: domain.StateBackingUp, updated: domain.StateAttaching},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := domain.Volume{
				ID: fixtureID, ProjectID: "project", State: tc.state, Attachments: []domain.Attachment{managed},
			}
			service := newAttachActionService(t, seed, &now)

			_, updateErr := service.UpdateAttachment(seed.ProjectID, managed.ID, connector("h", "/dev/vdb", "rw"))
			updated, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			completeErr := service.CompleteAttachment(seed.ProjectID, managed.ID)
			completed, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			_, deleteErr := service.DeleteAttachment(seed.ProjectID, managed.ID)
			detached, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)

			assert.Equal(t, tc.updateIs, updateErr)
			assert.Equal(t, tc.updated, updated.State)
			assert.NoError(t, completeErr)
			assert.Equal(t, domain.StateInUse, completed.State)
			assert.NoError(t, deleteErr)
			assert.Equal(t, domain.StateAvailable, detached.State)
			assert.Empty(t, detached.Attachments)
		})
	}
}

func TestAttachmentCreateRejectsUnavailableVolumes(t *testing.T) {
	now := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateError}
	service := newAttachActionService(t, seed, &now, managedAttachmentID, secondAttachmentID)

	_, missingErr := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{VolumeID: secondVolumeID})
	_, foreignErr := service.CreateAttachment("other", app.AttachmentCreateRequest{VolumeID: seed.ID})
	_, errorErr := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{VolumeID: seed.ID})
	require.NoError(t, service.SetFailed(seed.ID, false))
	_, err := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{
		VolumeID: seed.ID, InstanceUUID: attachmentServerID,
	})
	require.NoError(t, err)
	_, secondErr := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{VolumeID: seed.ID})
	_, sameServerErr := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{
		VolumeID: seed.ID, InstanceUUID: attachmentServerID,
	})

	assert.ErrorIs(t, missingErr, app.ErrVolumeNotFound)
	assert.ErrorIs(t, foreignErr, app.ErrVolumeNotFound)
	assert.Equal(t, app.AttachmentErrorStateError{
		Operation: "created", VolumeID: seed.ID, State: domain.StateError,
	}, errorErr)
	assert.Equal(t, "Volume attachments can not be created if the volume is in an error state. "+
		"The Volume "+seed.ID+" currently has a status of: error ", errorErr.Error())
	assert.Equal(t, app.AttachmentReserveError{VolumeID: seed.ID, State: domain.StateReserved}, secondErr)
	assert.Equal(t, "Volume "+seed.ID+" status must be available or downloading to reserve, "+
		"but the current status is reserved.", secondErr.Error())
	assert.NoError(t, sameServerErr)
}

func TestAttachmentRecordsCoverComputeAndLegacyAttachments(t *testing.T) {
	start := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	now := start
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateAvailable}
	service := newAttachActionService(t, seed, &now,
		secondVolumeID, thirdVolumeID, foreignVolumeID,
		managedAttachmentID, secondAttachmentID, thirdAttachmentID, foreignAttachmentID)
	second := availableVolume(t, service, seed.ProjectID)
	third := availableVolume(t, service, seed.ProjectID)
	foreign := availableVolume(t, service, "other")

	nova, err := service.Attach(seed.ProjectID, attachmentServerID, seed.ID, "")
	require.NoError(t, err)
	now = start.Add(time.Minute)
	legacy, err := service.LegacyAttach(seed.ProjectID, second.ID, app.AttachRequest{
		InstanceUUID: attachmentServerID, MountPoint: "/dev/vdc", Mode: app.AttachModeReadOnly,
	})
	require.NoError(t, err)
	now = start.Add(2 * time.Minute)
	managed, err := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{VolumeID: third.ID})
	require.NoError(t, err)
	_, err = service.CreateAttachment("other", app.AttachmentCreateRequest{VolumeID: foreign.ID})
	require.NoError(t, err)
	list := func(options app.AttachmentListOptions) []string {
		t.Helper()
		if options.Limit == 0 {
			options.Limit = 1000
		}
		records, err := service.ListProjectAttachments(seed.ProjectID, options)
		require.NoError(t, err)
		ids := []string{}
		for _, record := range records {
			ids = append(ids, record.ID)
		}
		return ids
	}

	records, err := service.ListProjectAttachments(seed.ProjectID, app.AttachmentListOptions{
		SortKeys: []string{"created_at"}, SortDirs: []string{"desc"}, Limit: 1000,
	})
	require.NoError(t, err)
	byVolume := list(app.AttachmentListOptions{Filters: map[string]string{"volume_id": second.ID}})
	byInstance := list(app.AttachmentListOptions{Filters: map[string]string{"instance_uuid": attachmentServerID}})
	byStatus := list(app.AttachmentListOptions{Filters: map[string]string{"attach_status": "reserved"}})
	byVolumeStatus := list(app.AttachmentListOptions{Filters: map[string]string{"status": "reserved"}})
	byInstanceID := list(app.AttachmentListOptions{Filters: map[string]string{"instance_id": ""}})
	ascending := list(app.AttachmentListOptions{SortKeys: []string{"volume_id"}, SortDirs: []string{"asc"}})
	afterMarker := list(app.AttachmentListOptions{
		SortKeys: []string{"volume_id"}, SortDirs: []string{"asc"}, Marker: &nova.ID,
	})
	paged := list(app.AttachmentListOptions{
		SortKeys: []string{"volume_id"}, SortDirs: []string{"asc"}, Limit: 1, Offset: 1,
	})
	foreignMarker := foreignAttachmentID
	_, markerErr := service.ListProjectAttachments(seed.ProjectID, app.AttachmentListOptions{Marker: &foreignMarker})
	_, sortKeyErr := service.ListProjectAttachments(seed.ProjectID, app.AttachmentListOptions{
		SortKeys: []string{"status"}, SortDirs: []string{"asc"},
	})
	_, sortDirErr := service.ListProjectAttachments(seed.ProjectID, app.AttachmentListOptions{
		SortKeys: []string{"id"}, SortDirs: []string{"up"}, Marker: &foreignMarker,
	})

	require.Len(t, records, 3)
	assert.Equal(t, managed, records[0])
	assert.Equal(t, domain.Attachment{
		ID: legacy.ID, VolumeID: second.ID, ServerID: attachmentServerID, Device: "/dev/vdc",
		Mode: app.AttachModeReadOnly, Legacy: true, Status: domain.AttachStatusAttached,
		CreatedAt: start.Add(time.Minute), AttachedAt: start.Add(time.Minute),
	}, records[1])
	assert.Equal(t, domain.Attachment{
		ID: nova.ID, VolumeID: seed.ID, ServerID: attachmentServerID, Device: "/dev/vdb",
		Mode: app.AttachModeReadWrite, Status: domain.AttachStatusAttached,
		ConnectionInfo: fakeConnectionInfo(seed.ID, nova.ID, "rw", false),
		CreatedAt:      start, AttachedAt: start,
	}, records[2])
	assert.Equal(t, []string{legacy.ID}, byVolume)
	assert.Equal(t, []string{nova.ID, legacy.ID}, byInstance)
	assert.Equal(t, []string{managed.ID}, byStatus)
	assert.Empty(t, byVolumeStatus)
	assert.Empty(t, byInstanceID)
	assert.Equal(t, []string{nova.ID, legacy.ID, managed.ID}, ascending)
	assert.Equal(t, []string{legacy.ID, managed.ID}, afterMarker)
	assert.Equal(t, []string{legacy.ID}, paged)
	assert.Equal(t, app.AttachmentNotFoundError{ID: foreignAttachmentID}, markerErr)
	assert.ErrorIs(t, sortKeyErr, app.ErrInvalidSortKey)
	assert.ErrorIs(t, sortDirErr, app.ErrInvalidSortDirection)
}

func TestAttachmentDeletionFollowsAttachmentOwner(t *testing.T) {
	now := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateAvailable}
	service := newAttachActionService(t, seed, &now, secondVolumeID, thirdVolumeID,
		managedAttachmentID, secondAttachmentID, thirdAttachmentID)
	second := availableVolume(t, service, seed.ProjectID)
	third := availableVolume(t, service, seed.ProjectID)
	nova, err := service.ReserveRoot(seed.ProjectID, attachmentServerID, seed.ID, "")
	require.NoError(t, err)
	legacy, err := service.LegacyAttach(seed.ProjectID, second.ID, app.AttachRequest{
		InstanceUUID: attachmentServerID, MountPoint: "/dev/vdc", Mode: app.AttachModeReadWrite,
	})
	require.NoError(t, err)
	managed, err := service.CreateAttachment(seed.ProjectID, app.AttachmentCreateRequest{
		VolumeID: third.ID, InstanceUUID: attachmentServerID,
	})
	require.NoError(t, err)
	require.NoError(t, service.CompleteAttachment(seed.ProjectID, managed.ID))

	reservedRoot, err := service.ShowAttachment(seed.ProjectID, nova.ID)
	require.NoError(t, err)
	computeView := service.ListAttachments(seed.ProjectID, attachmentServerID)
	require.NoError(t, service.CompleteReservation(seed.ProjectID, attachmentServerID, seed.ID))
	_, novaErr := service.DeleteAttachment(seed.ProjectID, nova.ID)
	_, updateErr := service.UpdateAttachment(seed.ProjectID, legacy.ID, connector("h", "/dev/vdb", "rw"))
	_, legacyErr := service.DeleteAttachment(seed.ProjectID, legacy.ID)
	legacyVolume, err := service.Get(seed.ProjectID, second.ID)
	require.NoError(t, err)
	_, foreignErr := service.DeleteAttachment("other", managed.ID)
	managedDetachErr := service.LegacyDetach(seed.ProjectID, third.ID, managed.ID)
	managedVolume, err := service.Get(seed.ProjectID, third.ID)
	require.NoError(t, err)
	require.NoError(t, service.CompleteAttachment(seed.ProjectID, nova.ID))
	rootVolume, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.Equal(t, domain.AttachStatusReserved, reservedRoot.Status)
	assert.Equal(t, app.AttachModeUnset, reservedRoot.Mode)
	assert.Equal(t, map[string]any{}, reservedRoot.ConnectionInfo)
	assert.True(t, reservedRoot.AttachedAt.IsZero())
	assert.Equal(t, []domain.Attachment{nova}, computeView)
	assert.Equal(t, app.ComputeAttachmentError{ServerID: attachmentServerID}, novaErr)
	assert.ErrorIs(t, updateErr, app.ErrUnmanagedAttachmentUpdate)
	assert.NoError(t, legacyErr)
	assert.Equal(t, domain.StateAvailable, legacyVolume.State)
	assert.Equal(t, map[string]string{"readonly": "False"}, legacyVolume.AdminMetadata)
	assert.Equal(t, app.AttachmentNotFoundError{ID: managed.ID}, foreignErr)
	assert.NoError(t, managedDetachErr)
	assert.Equal(t, domain.StateAvailable, managedVolume.State)
	assert.Equal(t, domain.StateInUse, rootVolume.State)
	nova.Status = domain.AttachStatusAttached
	assert.Equal(t, []domain.Attachment{nova}, rootVolume.Attachments)
}

func TestAttachmentDeletionRemovesAReservedComputeAttachment(t *testing.T) {
	now := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{ID: fixtureID, ProjectID: "project", State: domain.StateAvailable}
	service := newAttachActionService(t, seed, &now, managedAttachmentID)
	nova, err := service.ReserveRoot(seed.ProjectID, attachmentServerID, seed.ID, "")
	require.NoError(t, err)

	remaining, err := service.DeleteAttachment(seed.ProjectID, nova.ID)
	require.NoError(t, err)
	volume, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)

	assert.Empty(t, remaining)
	assert.Equal(t, domain.StateAvailable, volume.State)
	assert.Empty(t, volume.Attachments)
}
