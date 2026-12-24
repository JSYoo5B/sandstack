package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/quotasets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func computeAdminQuotas(t *testing.T, env *Env) {
	project := env.AdminProject("quota")
	admin := env.Admin().Compute()
	member := env.Primary().Compute()
	ctx := env.Ctx()
	instances := 3
	cores := 6

	defaults, err := quotasets.Get(ctx, admin, project.ID).Extract()
	require.NoError(t, err)
	updated, err := quotasets.Update(ctx, admin, project.ID, quotasets.UpdateOpts{
		Instances: &instances, Cores: &cores,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("compute quotas of "+project.ID, func(ctx context.Context) error {
		return quotasets.Delete(ctx, admin, project.ID).Err
	})

	assert.Equal(t, instances, updated.Instances)
	assert.Equal(t, defaults.RAM, updated.RAM)

	detail, err := quotasets.GetDetail(ctx, admin, project.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, cores, detail.Cores.Limit)
	assert.Zero(t, detail.Cores.InUse)

	_, err = quotasets.Get(ctx, member, project.ID).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	_, err = quotasets.Update(ctx, member, project.ID, quotasets.UpdateOpts{Cores: &cores}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	require.NoError(t, quotasets.Delete(ctx, admin, project.ID).Err)
	reset, err := quotasets.Get(ctx, admin, project.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, defaults, reset)
}
