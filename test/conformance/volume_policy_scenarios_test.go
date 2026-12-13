package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/transfers"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func volumePolicyRoles(t *testing.T, env *Env) {
	reader := env.Reader().Volume()
	member := env.Primary().Volume()
	ctx := env.Ctx()

	pages, err := volumes.List(reader, volumes.ListOpts{Name: env.Name("volume")}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)

	assert.Empty(t, listed)

	_, err = volumes.Create(ctx, reader, volumes.CreateOpts{Name: env.Name("volume"), Size: 1}, nil).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = transfers.Accept(ctx, reader, absentVolumeResourceID, transfers.AcceptOpts{
		AuthKey: "0123456789abcdef",
	}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	for _, client := range []*gophercloud.ServiceClient{reader, member} {
		_, err = volumetypes.Create(ctx, client, volumetypes.CreateOpts{Name: env.Name("type")}).Extract()

		assertStatusCode(t, err, http.StatusForbidden)
	}
}

func volumeAdminTypes(t *testing.T, env *Env) {
	admin := env.Admin().Volume()
	primary := env.Primary()
	member := primary.Volume()
	ctx := env.Ctx()
	private := false

	created, err := volumetypes.Create(ctx, admin, volumetypes.CreateOpts{
		Name: env.Name("type"), Description: "conformance type", IsPublic: &private,
		ExtraSpecs: map[string]string{"sscf:tier": "gold"},
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("volume type "+created.ID, func(ctx context.Context) error {
		return volumetypes.Delete(ctx, admin, created.ID).ExtractErr()
	})

	assert.False(t, created.IsPublic)
	assert.Equal(t, map[string]string{"sscf:tier": "gold"}, created.ExtraSpecs)

	_, err = volumetypes.Get(ctx, member, created.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)

	assert.Empty(t, volumeTypeAccessProjects(t, env, admin, created.ID))

	require.NoError(t, volumetypes.AddAccess(ctx, admin, created.ID, volumetypes.AddAccessOpts{
		Project: primary.ProjectID(),
	}).ExtractErr())

	assert.Equal(t, []string{primary.ProjectID()}, volumeTypeAccessProjects(t, env, admin, created.ID))

	visible, err := volumetypes.Get(ctx, member, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, created.Name, visible.Name)

	description := "updated type"
	updated, err := volumetypes.Update(ctx, admin, created.ID, volumetypes.UpdateOpts{
		Description: &description,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, description, updated.Description)

	require.NoError(t, volumetypes.RemoveAccess(ctx, admin, created.ID, volumetypes.RemoveAccessOpts{
		Project: primary.ProjectID(),
	}).ExtractErr())
	err = volumetypes.RemoveAccess(ctx, admin, created.ID, volumetypes.RemoveAccessOpts{
		Project: primary.ProjectID(),
	}).ExtractErr()

	assertStatusCode(t, err, http.StatusNotFound)

	_, err = volumetypes.Get(ctx, member, created.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)

	require.NoError(t, volumetypes.Delete(ctx, admin, created.ID).ExtractErr())
	_, err = volumetypes.Get(ctx, admin, created.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}

func volumeTypeAccessProjects(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) []string {
	t.Helper()
	pages, err := volumetypes.ListAccesses(client, id).AllPages(env.Ctx())
	require.NoError(t, err)
	accesses, err := volumetypes.ExtractAccesses(pages)
	require.NoError(t, err)
	projects := []string{}
	for _, access := range accesses {
		projects = append(projects, access.ProjectID)
	}
	return projects
}

func volumeAdminQuotas(t *testing.T, env *Env) {
	project := env.AdminProject("quota")
	admin := env.Admin().Volume()
	member := env.Primary().Volume()
	ctx := env.Ctx()
	limit := 7

	updated, err := quotasets.Update(ctx, admin, project.ID, quotasets.UpdateOpts{Volumes: &limit}).Extract()
	require.NoError(t, err)
	env.Cleanup("volume quotas of "+project.ID, func(ctx context.Context) error {
		return quotasets.Delete(ctx, admin, project.ID).ExtractErr()
	})

	assert.Equal(t, limit, updated.Volumes)

	read, err := quotasets.Get(ctx, admin, project.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, limit, read.Volumes)

	_, err = quotasets.Get(ctx, member, project.ID).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = quotasets.Update(ctx, member, project.ID, quotasets.UpdateOpts{Volumes: &limit}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	err = quotasets.Delete(ctx, member, project.ID).ExtractErr()

	assertStatusCode(t, err, http.StatusForbidden)

	require.NoError(t, quotasets.Delete(ctx, admin, project.ID).ExtractErr())
	defaults, err := quotasets.GetDefaults(ctx, admin, project.ID).Extract()
	require.NoError(t, err)
	reset, err := quotasets.Get(ctx, admin, project.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, defaults.Volumes, reset.Volumes)
}

func volumeAdminActions(t *testing.T, env *Env) {
	member := env.Primary().Volume()
	admin := env.Admin().Volume()
	ctx := env.Ctx()
	created := createAvailableVolume(t, env, member, volumes.CreateOpts{Name: env.Name("volume"), Size: 1})

	err := volumes.ResetStatus(ctx, member, created.ID, volumes.ResetStatusOpts{Status: "error"}).ExtractErr()

	assertStatusCode(t, err, http.StatusForbidden)

	err = volumes.ResetStatus(ctx, admin, created.ID, volumes.ResetStatusOpts{Status: "sscf-bogus"}).ExtractErr()

	assertStatusCode(t, err, http.StatusBadRequest)

	err = volumes.ResetStatus(ctx, admin, absentVolumeResourceID, volumes.ResetStatusOpts{Status: "error"}).ExtractErr()

	assertStatusCode(t, err, http.StatusNotFound)

	require.NoError(t, volumes.ResetStatus(ctx, admin, created.ID, volumes.ResetStatusOpts{
		Status: "error",
	}).ExtractErr())
	failed, err := volumes.Get(ctx, member, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "error", failed.Status)

	require.NoError(t, volumes.ResetStatus(ctx, admin, created.ID, volumes.ResetStatusOpts{
		Status: "available",
	}).ExtractErr())
	restored, err := volumes.Get(ctx, member, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "available", restored.Status)

	deleteVolume(t, env, member, created.ID)
}
