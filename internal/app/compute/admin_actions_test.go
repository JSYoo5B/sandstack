package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

func TestInjectNetworkInfoChecksLockThenHost(t *testing.T) {
	start := time.Date(2026, time.November, 25, 1, 2, 3, 0, time.UTC)
	for _, test := range []struct {
		name          string
		locked, admin bool
		placed        bool
		wantErr       error
	}{
		{name: "placed", placed: true},
		{name: "locked", locked: true, placed: true, wantErr: app.ErrServerLocked},
		{name: "locked admin", locked: true, admin: true, placed: true},
		{name: "no host", wantErr: app.ErrServerWithoutHost},
	} {
		t.Run(test.name, func(t *testing.T) {
			seed := domain.Server{
				ID: "server", ProjectID: "project", CreatedAt: start, UpdatedAt: start,
				Locked: test.locked, Placed: test.placed,
			}
			service := app.New(seed, func() time.Time { return start }, seededAttachments{})

			err := service.InjectNetworkInfo(app.ActionRequest{ProjectID: seed.ProjectID, Admin: test.admin}, seed.ID)

			require.ErrorIs(t, err, test.wantErr)
			actions, err := service.ListActions(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			assert.Empty(t, actions)
		})
	}
}
