package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestFloatingIPResultsDoNotExposeStoredTags(t *testing.T) {
	for _, tc := range []struct {
		name string
		read func(*testing.T, *app.Service, string, string) domain.FloatingIP
	}{
		{
			name: "detail",
			read: func(t *testing.T, service *app.Service, projectID, id string) domain.FloatingIP {
				floatingIP, err := service.GetFloatingIP(projectID, id)
				require.NoError(t, err)
				return floatingIP
			},
		},
		{
			name: "list",
			read: func(t *testing.T, service *app.Service, projectID, id string) domain.FloatingIP {
				floatingIPs := service.ListFloatingIPs(projectID, app.FloatingIPListFilter{IDs: []string{id}})
				require.Len(t, floatingIPs, 1)
				return floatingIPs[0]
			},
		},
		{
			name: "update",
			read: func(t *testing.T, service *app.Service, projectID, id string) domain.FloatingIP {
				description := "updated"
				floatingIP, err := service.UpdateFloatingIP(projectID, id, app.FloatingIPUpdate{
					Description: &description,
				})
				require.NoError(t, err)
				return floatingIP
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFloatingIPFixture(t, "203.0.113.0/29")
			projectID := f.seed.ProjectID
			created, err := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{NetworkID: f.external.ID})
			require.NoError(t, err)
			require.NoError(t, f.service.ReplaceResourceTags(
				projectID, app.TagFloatingIP, created.ID, []string{"original"},
			))

			result := tc.read(t, f.service, projectID, created.ID)
			require.Equal(t, []string{"original"}, result.Tags)
			result.Tags[0] = "changed"

			stored, err := f.service.ResourceTags(projectID, app.TagFloatingIP, created.ID)
			require.NoError(t, err)
			assert.Equal(t, []string{"original"}, stored)
		})
	}
}
