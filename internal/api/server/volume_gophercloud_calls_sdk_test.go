package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/apiversions"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/noauth"
	volumesv2 "github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v2/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/attachments"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/availabilityzones"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/limits"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/qos"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/schedulerstats"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/services"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/transfers"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/apiversions/requests.go
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/versions.py
func TestGophercloudListsCinderAPIVersions(t *testing.T) {
	f := newVolumePolicyWireFixture(t)

	pages, err := apiversions.List(ownerVolumeClient(t, f)).AllPages(t.Context())
	require.NoError(t, err)
	version, err := apiversions.ExtractAPIVersion(pages, "v3.0")
	require.NoError(t, err)
	_, missingErr := apiversions.ExtractAPIVersion(pages, "v2.0")

	assert.Equal(t, "CURRENT", version.Status)
	assert.Equal(t, "3.0", version.MinVersion)
	assert.Equal(t, "3.71", version.Version)
	assert.ErrorAs(t, missingErr, &apiversions.ErrVersionNotFound{})
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/attachments/util.go
func TestGophercloudWaitsForAttachmentStatus(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := ownerVolumeClient(t, f)
	client.Microversion = "3.27"
	created, err := attachments.Create(t.Context(), client, attachments.CreateOpts{
		VolumeUUID: fixtureVolumeID, InstanceUUID: fixtureServerID,
	}).Extract()
	require.NoError(t, err)

	reachedErr := attachments.WaitForStatus(t.Context(), client, created.ID, "reserved")
	missingErr := attachments.WaitForStatus(t.Context(), client, fixtureServerID, "reserved")

	assert.NoError(t, reachedErr)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "%v", missingErr)
}

// Cinder serves only version 3 and SandStack always checks Keystone tokens.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/etc/cinder/api-paste.ini
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/noauth/requests.go
func TestGophercloudFindsNoVersion2OrUnauthenticatedBlockStorage(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	unauthenticated, err := noauth.NewClient(gophercloud.AuthOptions{})
	require.NoError(t, err)
	noauthV2, err := noauth.NewBlockStorageNoAuthV2(unauthenticated, noauth.EndpointOpts{
		CinderEndpoint: instance.URL + "/volume/v2",
	})
	require.NoError(t, err)
	noauthV3, err := noauth.NewBlockStorageNoAuthV3(unauthenticated, noauth.EndpointOpts{
		CinderEndpoint: instance.URL + volumePath,
	})
	require.NoError(t, err)

	_, version2Err := openstack.NewBlockStorageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	_, noauthV2Err := volumesv2.Get(t.Context(), noauthV2, fixtureVolumeID).Extract()
	_, noauthV3Err := volumes.Get(t.Context(), noauthV3, fixtureVolumeID).Extract()

	var notFound *gophercloud.ErrEndpointNotFound
	assert.ErrorAs(t, version2Err, &notFound)
	assert.Error(t, noauthV2Err)
	assert.True(t, gophercloud.ResponseCodeIs(noauthV3Err, http.StatusUnauthorized), "%v", noauthV3Err)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/types_extra_specs.py#L148-L158
func TestGophercloudReadsOneVolumeTypeExtraSpec(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	volumeType, err := volumetypes.Create(t.Context(), client, volumetypes.CreateOpts{
		Name: "fast", ExtraSpecs: map[string]string{"tier": "gold"},
	}).Extract()
	require.NoError(t, err)

	spec, err := volumetypes.GetExtraSpec(t.Context(), client, volumeType.ID, "tier").Extract()
	require.NoError(t, err)
	missingErr := volumetypes.GetExtraSpec(t.Context(), client, volumeType.ID, "absent").Err

	assert.Equal(t, map[string]string{"tier": "gold"}, spec)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound), "%v", missingErr)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/admin_actions.py
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/volume_actions.py
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/qos_specs_manage.py
func TestGophercloudBlockStorageCallsOnMissingResources(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	const missing = fixtureServerID

	for name, err := range map[string]error{
		"backups.Export": backups.Export(ctx, client, missing).Err,
		"backups.ResetStatus": backups.ResetStatus(ctx, client, missing,
			backups.ResetStatusOpts{Status: "error"}).ExtractErr(),
		"backups.ForceDelete": backups.ForceDelete(ctx, client, missing).ExtractErr(),
		"snapshots.ResetStatus": snapshots.ResetStatus(ctx, client, missing,
			snapshots.ResetStatusOpts{Status: "error"}).ExtractErr(),
		"snapshots.UpdateStatus": snapshots.UpdateStatus(ctx, client, missing,
			snapshots.UpdateStatusOpts{Status: "error"}).ExtractErr(),
		"snapshots.ForceDelete": snapshots.ForceDelete(ctx, client, missing).ExtractErr(),
		"transfers.Create": transfers.Create(ctx, client,
			transfers.CreateOpts{VolumeID: missing}).Err,
		"volumes.InitializeConnection": volumes.InitializeConnection(ctx, client, missing,
			volumes.InitializeConnectionOpts{Host: "compute-1"}).Err,
		"volumes.TerminateConnection": volumes.TerminateConnection(ctx, client, missing,
			volumes.TerminateConnectionOpts{Host: "compute-1"}).ExtractErr(),
		"volumes.Unreserve":   volumes.Unreserve(ctx, client, missing).ExtractErr(),
		"volumes.ForceDelete": volumes.ForceDelete(ctx, client, missing).ExtractErr(),
		"volumes.Unmanage":    volumes.Unmanage(ctx, client, missing).ExtractErr(),
		"volumes.SetBootable": volumes.SetBootable(ctx, client, missing,
			volumes.BootableOpts{Bootable: true}).ExtractErr(),
		"volumes.SetImageMetadata": volumes.SetImageMetadata(ctx, client, missing,
			volumes.ImageMetadataOpts{Metadata: map[string]string{"os": "linux"}}).ExtractErr(),
		"qos.Update": qos.Update(ctx, client, missing,
			qos.UpdateOpts{Consumer: qos.ConsumerBoth}).Err,
		"qos.Delete": qos.Delete(ctx, client, missing, qos.DeleteOpts{}).ExtractErr(),
		"qos.DeleteKeys": qos.DeleteKeys(ctx, client, missing,
			qos.DeleteKeysOpts{"tier"}).ExtractErr(),
		"qos.Associate": qos.Associate(ctx, client, missing,
			qos.AssociateOpts{VolumeTypeID: standardVolumeTypeID}).ExtractErr(),
		"qos.Disassociate": qos.Disassociate(ctx, client, missing,
			qos.DisassociateOpts{VolumeTypeID: standardVolumeTypeID}).ExtractErr(),
		"qos.DisassociateAll": qos.DisassociateAll(ctx, client, missing).ExtractErr(),
	} {
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%s: %v", name, err)
	}
	_, err := qos.ListAssociations(client, missing).AllPages(ctx)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/policies/qos_specs.py
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/policies/quotas.py
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/policies/volume_type.py
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/policies/volume_access.py
func TestGophercloudBlockStorageCallsRefusedToMembers(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := ownerVolumeClient(t, f)
	ctx := t.Context()
	limit := 5
	_, servicesErr := services.List(client, services.ListOpts{}).AllPages(ctx)
	_, poolsErr := schedulerstats.List(client, schedulerstats.ListOpts{}).AllPages(ctx)
	_, specsErr := qos.List(client, qos.ListOpts{}).AllPages(ctx)
	_, accessesErr := volumetypes.ListAccesses(client, standardVolumeTypeID).AllPages(ctx)

	for name, err := range map[string]error{
		"services.List":            servicesErr,
		"schedulerstats.List":      poolsErr,
		"qos.List":                 specsErr,
		"qos.Create":               qos.Create(ctx, client, qos.CreateOpts{Name: "gold"}).Err,
		"volumetypes.ListAccesses": accessesErr,
		"volumetypes.RemoveAccess": volumetypes.RemoveAccess(ctx, client, standardVolumeTypeID,
			volumetypes.RemoveAccessOpts{Project: f.project}).ExtractErr(),
		"volumetypes.CreateExtraSpecs": volumetypes.CreateExtraSpecs(ctx, client, standardVolumeTypeID,
			volumetypes.ExtraSpecsOpts{"tier": "gold"}).Err,
		"volumetypes.UpdateExtraSpec": volumetypes.UpdateExtraSpec(ctx, client, standardVolumeTypeID,
			volumetypes.ExtraSpecsOpts{"tier": "gold"}).Err,
		"volumetypes.DeleteExtraSpec": volumetypes.DeleteExtraSpec(ctx, client, standardVolumeTypeID,
			"tier").ExtractErr(),
		"volumetypes.GetEncryption":     volumetypes.GetEncryption(ctx, client, standardVolumeTypeID).Err,
		"volumetypes.GetEncryptionSpec": volumetypes.GetEncryptionSpec(ctx, client, standardVolumeTypeID, "cipher").Err,
		"volumetypes.UpdateEncryption": volumetypes.UpdateEncryption(ctx, client, standardVolumeTypeID, fixtureServerID,
			volumetypes.UpdateEncryptionOpts{
				KeySize: 256, Provider: "luks", ControlLocation: "front-end", Cipher: "aes-xts-plain64",
			}).Err,
		"quotasets.Get":         quotasets.Get(ctx, client, f.adminProject).Err,
		"quotasets.GetDefaults": quotasets.GetDefaults(ctx, client, f.adminProject).Err,
		"quotasets.GetUsage":    quotasets.GetUsage(ctx, client, f.adminProject).Err,
		"quotasets.Update": quotasets.Update(ctx, client, f.project,
			quotasets.UpdateOpts{Volumes: &limit}).Err,
		"quotasets.Delete":    quotasets.Delete(ctx, client, f.project).ExtractErr(),
		"volumes.ForceDelete": volumes.ForceDelete(ctx, client, fixtureVolumeID).ExtractErr(),
		"volumes.Unmanage":    volumes.Unmanage(ctx, client, fixtureVolumeID).ExtractErr(),
	} {
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%s: %v", name, err)
	}
}

func TestGophercloudBlockStorageCallsNeedAToken(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := ownerVolumeClient(t, f)
	client.ProviderClient.SetToken("invalid-token")

	_, zonesErr := availabilityzones.List(client).AllPages(t.Context())
	limitsErr := limits.Get(t.Context(), client).Err

	assert.True(t, gophercloud.ResponseCodeIs(zonesErr, http.StatusUnauthorized), "%v", zonesErr)
	assert.True(t, gophercloud.ResponseCodeIs(limitsErr, http.StatusUnauthorized), "%v", limitsErr)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/snapshot_actions.py
func TestGophercloudSnapshotStatusUpdateNeedsAPendingSnapshot(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := ownerVolumeClient(t, f)
	snapshot, err := snapshots.Create(t.Context(), client, snapshots.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	completeVolumeResource(t, f, "snapshots", snapshot.ID)

	err = snapshots.UpdateStatus(t.Context(), client, snapshot.ID,
		snapshots.UpdateStatusOpts{Status: "error"}).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
}
