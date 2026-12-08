package identity_test

import (
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceProviderStoreDetachesDescriptionAcrossCRUDAndReset(t *testing.T) {
	resources := store.NewResources()
	description := "original"
	supplied := domain.ServiceProvider{
		ID: "provider", AuthURL: "https://auth.example/v3", SPURL: "https://sp.example/saml2",
		RelayStatePrefix: "ss:mem:", Description: &description,
	}
	require.True(t, resources.CreateServiceProvider(supplied))
	assert.False(t, resources.CreateServiceProvider(supplied))
	description = "caller"
	read, found := resources.GetServiceProvider(supplied.ID)
	require.True(t, found)
	assert.Equal(t, "original", *read.Description)
	updated := "updated"
	read.Description = &updated
	read.Enabled = true
	require.True(t, resources.UpdateServiceProvider(read))
	updated = "caller"
	listed := resources.ListServiceProviders()
	require.Len(t, listed, 1)
	assert.Equal(t, "updated", *listed[0].Description)
	assert.True(t, listed[0].Enabled)
	*listed[0].Description = "reader"
	current, found := resources.GetServiceProvider(supplied.ID)
	require.True(t, found)
	assert.Equal(t, "updated", *current.Description)
	require.True(t, resources.DeleteServiceProvider(supplied.ID))
	assert.False(t, resources.UpdateServiceProvider(supplied))
	assert.False(t, resources.DeleteServiceProvider(supplied.ID))
	require.True(t, resources.CreateServiceProvider(supplied))
	resources.Clear()
	assert.Empty(t, resources.ListServiceProviders())
}
