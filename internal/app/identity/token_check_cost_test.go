package identity_test

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
)

// Every request to any service checks its token under the one lock of the
// service, so the check must not copy the projects and grants of the cloud.
func TestCheckingATokenDoesNotCopyEveryProjectAndGrant(t *testing.T) {
	const added, checks = 1000, 100
	service, primary, credentials, _ := newMultiFixtureService(t)
	token, err := service.Authenticate(credentials)
	require.NoError(t, err)
	checked := func() uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for range checks {
			_, err := service.TokenContext(token.ID)
			require.NoError(t, err)
		}
		runtime.ReadMemStats(&after)
		return (after.TotalAlloc - before.TotalAlloc) / checks
	}
	small := checked()

	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)
	next := 0
	service.WithResourceIDs(func() string { next++; return fmt.Sprintf("project-%d", next) })
	for i := range added {
		project, err := service.CreateProject(admin.ID, map[string]any{"project": map[string]any{
			"name": fmt.Sprintf("added-%d", i), "domain_id": primary.Project.Domain.ID,
		}})
		require.NoError(t, err)
		require.NoError(t, service.CreateProjectUserGrant(admin.ID, app.ProjectUserGrant{
			ProjectID: project.ID, UserID: primary.User.ID, RoleID: app.MemberRoleID,
		}))
	}
	large := checked()

	// A copy would take about 100 bytes for each project and each grant.
	assert.Less(t, large, small+50*added, "%d bytes with few projects", small)
}
