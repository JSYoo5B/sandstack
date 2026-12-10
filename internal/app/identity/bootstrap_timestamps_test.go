package identity_test

import (
	"fmt"
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBootstrapResetPreservesInitialTimestampsAndKeepsRuntimeClockLive(t *testing.T) {
	for _, initial := range []time.Time{time.Time{}, time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)} {
		t.Run(initial.String(), func(t *testing.T) {
			fixture, credentials := testIdentity()
			resources := store.NewResources()
			initialReads := []time.Time{initial, initial.Add(time.Second)}
			reads := 0
			now := initial.Add(time.Hour)
			clock := func() time.Time {
				if reads < len(initialReads) {
					value := initialReads[reads]
					reads++
					return value
				}
				return now
			}
			service, err := app.New(app.Bootstrap{
				AdminPassword: bootstrapAdminPassword, Fixture: fixture, FixturePassword: credentials.Password,
			}, time.Hour, clock, func() string { return "entropy" },
				resources, store.New(), store.NewApplicationCredentials(), nil)
			require.NoError(t, err)
			originalAdmin, found := resources.GetUser(app.AdminUserID)
			require.True(t, found)
			originalFixture, found := resources.GetUser(fixture.User.ID)
			require.True(t, found)
			require.Len(t, originalAdmin.Passwords, 1)
			require.Len(t, originalFixture.Passwords, 1)
			assert.Equal(t, initialReads[0], originalAdmin.CreatedAt)
			assert.Equal(t, initialReads[0], originalAdmin.Passwords[0].CreatedAt)
			assert.Equal(t, initialReads[1], originalFixture.CreatedAt)
			assert.Equal(t, initialReads[1], originalFixture.Passwords[0].CreatedAt)

			dynamic := createIdentity(t, service, "runtime-user", "runtime-password", "runtime-project",
				fixture.User.Domain, fixture.Project.Domain, "runtime-project-id", "runtime-user-id")
			runtimeUser, found := resources.GetUser(dynamic.User.ID)
			require.True(t, found)
			assert.Equal(t, now, runtimeUser.CreatedAt)
			assert.Equal(t, now, runtimeUser.Passwords[0].CreatedAt)
			issued, err := service.Authenticate(domain.Credentials{
				User: domain.Selector{ID: dynamic.User.ID}, Password: "runtime-password",
				Scope: projectScope(domain.Selector{ID: dynamic.Project.ID}),
			})
			require.NoError(t, err)
			assert.Equal(t, now, issued.IssuedAt)
			admin, err := service.IssueAdminToken(false)
			require.NoError(t, err)
			_, err = service.UpdateUser(admin.ID, fixture.User.ID, map[string]any{"user": map[string]any{
				"name": "changed-fixture", "password": "changed-fixture-password",
			}})
			require.NoError(t, err)
			require.NoError(t, service.ChangePassword(app.AdminUserID, bootstrapAdminPassword, "changed-admin-password"))

			for reset := range 2 {
				now = now.Add(10 * time.Minute)
				service.Reset()

				restoredAdmin, found := resources.GetUser(app.AdminUserID)
				require.True(t, found)
				assert.Equal(t, originalAdmin.Name, restoredAdmin.Name)
				assert.Equal(t, originalAdmin.CreatedAt, restoredAdmin.CreatedAt)
				require.Len(t, restoredAdmin.Passwords, 1)
				assert.Equal(t, originalAdmin.Passwords[0].CreatedAt, restoredAdmin.Passwords[0].CreatedAt)
				assert.Equal(t, originalAdmin.Passwords[0].SelfService, restoredAdmin.Passwords[0].SelfService)
				restoredFixture, found := resources.GetUser(fixture.User.ID)
				require.True(t, found)
				assert.Equal(t, originalFixture.Name, restoredFixture.Name)
				assert.Equal(t, originalFixture.CreatedAt, restoredFixture.CreatedAt)
				require.Len(t, restoredFixture.Passwords, 1)
				assert.Equal(t, originalFixture.Passwords[0].CreatedAt, restoredFixture.Passwords[0].CreatedAt)
				assert.Equal(t, originalFixture.Passwords[0].SelfService, restoredFixture.Passwords[0].SelfService)
				_, found = resources.GetUser(dynamic.User.ID)
				assert.False(t, found, "runtime identities do not become reset fixtures")
				_, found = resources.GetProject(dynamic.Project.ID)
				assert.False(t, found)
				assert.ErrorIs(t, service.Validate(issued.ID), app.ErrInvalidToken)
				admin, err = service.Authenticate(adminCredentials(projectScope(domain.Selector{ID: app.AdminProjectID})))
				require.NoError(t, err)
				assert.Equal(t, now, admin.IssuedAt)
				_, err = service.Authenticate(credentials)
				require.NoError(t, err)
				service.WithResourceIDs(idSequence(fmt.Sprintf("new-user-%d", reset)))
				created, err := service.CreateUser(admin.ID, map[string]any{"user": map[string]any{
					"name": "new-user", "domain_id": fixture.User.Domain.ID, "password": "new-password",
				}})
				require.NoError(t, err)
				assert.Equal(t, now, created.CreatedAt)
				assert.Equal(t, now, created.Passwords[0].CreatedAt)
				now = now.Add(time.Minute)
				require.NoError(t, service.ChangePassword(created.ID, "new-password", "newer-password"))
				changed, found := resources.GetUser(created.ID)
				require.True(t, found)
				assert.Equal(t, created.CreatedAt, changed.CreatedAt)
				assert.Equal(t, now, changed.Passwords[len(changed.Passwords)-1].CreatedAt)
				live, err := service.Authenticate(domain.Credentials{
					User: domain.Selector{ID: created.ID}, Password: "newer-password",
				})
				require.NoError(t, err)
				assert.Equal(t, now, live.IssuedAt)
			}
		})
	}
}
