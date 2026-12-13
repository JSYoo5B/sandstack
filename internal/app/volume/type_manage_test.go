package volume_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func newTypeService() *app.Service {
	id := 0
	return app.New(domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1}, time.Now, func() string {
		id++
		return fmt.Sprintf("%08x-0000-4000-8000-000000000000", id)
	})
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/types_manage.py#L54-L87
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L4314-L4360
func TestCreatedVolumeTypeIsListedFirstAndNamesAreUnique(t *testing.T) {
	service := newTypeService()
	description := "fast disks"

	created, err := service.CreateVolumeType(app.VolumeTypeCreate{
		Name: "fast", Description: &description, Public: true,
		ExtraSpecs: map[string]domain.NullableText{"volume_backend_name": {Value: "lvm", Valid: true}},
	})
	require.NoError(t, err)
	_, duplicate := service.CreateVolumeType(app.VolumeTypeCreate{Name: "fast", Public: true})
	page := service.ListVolumeTypesPage(app.VolumeTypeListOptions{Limit: -1})

	assert.Equal(t, app.VolumeTypeExistsError{Name: "fast"}, duplicate)
	require.Len(t, page.Types, 3)
	assert.Equal(t, created, page.Types[0])
	assert.Equal(t, []string{"volumes", "per_volume_gigabytes", "snapshots", "gigabytes", "backups",
		"backup_gigabytes", "volumes_fast", "gigabytes_fast", "snapshots_fast", "volumes_standard",
		"gigabytes_standard", "snapshots_standard", "volumes___DEFAULT__", "gigabytes___DEFAULT__",
		"snapshots___DEFAULT__", "groups"}, service.QuotaResourceNames())
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L4416-L4450
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L4452-L4490
func TestPrivateVolumeTypeVisibilityFollowsProjectAccess(t *testing.T) {
	service := newTypeService()
	private, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "private"})
	require.NoError(t, err)
	member := app.TypeViewer{ProjectID: "project"}
	admin := app.TypeViewer{ProjectID: "admin-project", Admin: true}
	public, notPublic := true, false

	_, hidden := service.GetVisibleVolumeType(member, private.ID)
	_, createHidden := service.CreateVolume("project", "user", app.CreateRequest{VolumeType: "private", Size: 1})
	require.NoError(t, service.AddVolumeTypeAccess(private.ID, "project"))
	shown, visibleErr := service.GetVisibleVolumeType(member, private.ID)
	memberPage := service.ListVolumeTypesPage(app.VolumeTypeListOptions{Viewer: member, Public: &public, Limit: -1})
	adminDefault := service.ListVolumeTypesPage(app.VolumeTypeListOptions{Viewer: admin, Public: &public, Limit: -1})
	adminPrivate := service.ListVolumeTypesPage(app.VolumeTypeListOptions{Viewer: admin, Public: &notPublic, Limit: -1})
	adminAll := service.ListVolumeTypesPage(app.VolumeTypeListOptions{Viewer: admin, Limit: -1})

	assert.ErrorIs(t, hidden, app.ErrVolumeTypeNotFound)
	assert.ErrorIs(t, createHidden, app.ErrVolumeTypeNotFound)
	require.NoError(t, visibleErr)
	assert.Equal(t, private, shown)
	assert.Len(t, memberPage.Types, 3)
	assert.Len(t, adminDefault.Types, 2)
	assert.Equal(t, []domain.VolumeType{private}, adminPrivate.Types)
	assert.Len(t, adminAll.Types, 3)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L284-L325
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L5291-L5350
func TestVolumeTypeAccessChangesApplyOnlyToPrivateTypes(t *testing.T) {
	service := newTypeService()
	private, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "private"})
	require.NoError(t, err)

	require.NoError(t, service.AddVolumeTypeAccess(private.ID, "first"))
	require.NoError(t, service.AddVolumeTypeAccess(private.ID, "second"))
	duplicate := service.AddVolumeTypeAccess(private.ID, "first")
	public := service.AddVolumeTypeAccess(standardTypeID, "first")
	_, publicList := service.VolumeTypeAccess(standardTypeID)
	missing := service.RemoveVolumeTypeAccess(private.ID, "third")
	require.NoError(t, service.RemoveVolumeTypeAccess(private.ID, "first"))
	access, err := service.VolumeTypeAccess(private.ID)

	assert.ErrorIs(t, duplicate, app.ErrVolumeTypeAccessExists)
	assert.ErrorIs(t, public, app.ErrPublicVolumeTypeAccess)
	assert.ErrorIs(t, publicList, app.ErrPublicVolumeTypeAccess)
	assert.ErrorIs(t, missing, app.ErrVolumeTypeAccessNotFound)
	require.NoError(t, err)
	assert.Equal(t, []string{"second"}, access)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L110-L148
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L5077-L5120
func TestVolumeTypeDeletionRefusesDefaultAndInUseTypes(t *testing.T) {
	service := newTypeService()
	unused, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "unused", Public: true})
	require.NoError(t, err)
	used, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "used", Public: true})
	require.NoError(t, err)
	_, err = service.CreateVolume("project", "user", app.CreateRequest{VolumeType: "used", Size: 1})
	require.NoError(t, err)

	defaultErr := service.DeleteVolumeType(standardTypeID)
	inUse := service.DeleteVolumeType(used.ID)
	specsInUse := service.SetVolumeTypeExtraSpecs(used.ID, map[string]domain.NullableText{"k": {Value: "v", Valid: true}})
	require.NoError(t, service.DeleteVolumeType(unused.ID))
	_, gone := service.GetVolumeType(unused.ID)

	assert.ErrorIs(t, defaultErr, app.ErrDefaultVolumeTypeDeletion)
	assert.ErrorIs(t, inUse, app.ErrVolumeTypeInUse)
	assert.ErrorIs(t, specsInUse, app.ErrVolumeTypeInUse)
	assert.ErrorIs(t, gone, app.ErrVolumeTypeNotFound)
	assert.ErrorIs(t, service.DeleteVolumeType(unused.ID), app.ErrVolumeTypeNotFound)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L5451-L5530
func TestVolumeTypeExtraSpecsAreSetAndDeleted(t *testing.T) {
	service := newTypeService()
	created, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "specs", Public: true})
	require.NoError(t, err)

	require.NoError(t, service.SetVolumeTypeExtraSpecs(created.ID, map[string]domain.NullableText{
		"a": {Value: "1", Valid: true}, "b": {},
	}))
	require.NoError(t, service.DeleteVolumeTypeExtraSpec(created.ID, "a"))
	missing := service.DeleteVolumeTypeExtraSpec(created.ID, "a")
	current, err := service.GetVolumeType(created.ID)

	assert.ErrorIs(t, missing, app.ErrVolumeTypeExtraSpecNotFound)
	require.NoError(t, err)
	assert.Equal(t, map[string]domain.NullableText{"b": {}}, current.ExtraSpecs)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L73-L108
func TestVolumeTypeRenameMovesStoredQuotas(t *testing.T) {
	service := newTypeService()
	created, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "old", Public: true})
	require.NoError(t, err)
	require.NoError(t, service.UpdateQuotas("project", []app.QuotaChange{{Resource: "volumes_old", Limit: 4}}))
	newName := "new"

	renamed, err := service.UpdateVolumeType(created.ID, app.VolumeTypeUpdate{Name: &newName})
	require.NoError(t, err)
	_, taken := service.UpdateVolumeType(created.ID, app.VolumeTypeUpdate{Name: ptr(app.StandardVolumeTypeName)})

	assert.Equal(t, "new", renamed.Name)
	assert.Equal(t, app.VolumeTypeExistsError{Name: "standard"}, taken)
	assert.Contains(t, service.Quotas("project"), app.QuotaItem{Resource: "volumes_new", Limit: 4})
}

func TestResetRemovesRuntimeTypesAndQuotas(t *testing.T) {
	service := newTypeService()
	created, err := service.CreateVolumeType(app.VolumeTypeCreate{Name: "runtime", Public: true})
	require.NoError(t, err)
	require.NoError(t, service.UpdateQuotas("project", []app.QuotaChange{{Resource: "volumes", Limit: 2}}))

	service.Reset()

	_, err = service.GetVolumeType(created.ID)
	assert.ErrorIs(t, err, app.ErrVolumeTypeNotFound)
	assert.Equal(t, app.DefaultQuotaVolumes, service.Limits("project").MaxVolumes)
	assert.Len(t, service.QuotaResourceNames(), 13)
}

func ptr[T any](value T) *T { return &value }
