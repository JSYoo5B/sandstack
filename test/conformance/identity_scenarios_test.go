package conformance

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/catalog"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityTokenCatalog(t *testing.T, env *Env) {
	primary := env.Primary()
	identity := primary.Identity()
	credentials := primary.Credentials()

	issued := tokens.Create(env.Ctx(), identity, &credentials.Auth)
	require.NoError(t, issued.Err)
	tokenID, err := issued.ExtractTokenID()
	require.NoError(t, err)
	user, err := issued.ExtractUser()
	require.NoError(t, err)
	project, err := issued.ExtractProject()
	require.NoError(t, err)

	assert.NotEmpty(t, tokenID)
	assert.Equal(t, primary.UserID(), user.ID)
	assert.Equal(t, primary.ProjectID(), project.ID)

	pages, err := catalog.List(identity).AllPages(env.Ctx())
	require.NoError(t, err)
	entries, err := catalog.ExtractServiceCatalog(pages)
	require.NoError(t, err)

	types := map[string]bool{}
	for _, entry := range entries {
		types[entry.Type] = true
	}
	for _, required := range []string{"identity", "compute", "image", "network"} {
		assert.True(t, types[required], "catalog lacks %s", required)
	}

	pages, err = projects.ListAvailable(identity).AllPages(env.Ctx())
	require.NoError(t, err)
	available, err := projects.ExtractProjects(pages)
	require.NoError(t, err)

	var projectIDs []string
	for _, listed := range available {
		projectIDs = append(projectIDs, listed.ID)
	}
	assert.Contains(t, projectIDs, primary.ProjectID())
}
