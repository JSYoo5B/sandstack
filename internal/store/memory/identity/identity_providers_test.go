package identity_test

import (
	"fmt"
	"math/big"
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFederationStoreDetachesHintPointersAndMaintainsRemoteIDUniqueness(t *testing.T) {
	resources := store.NewResources()
	description := "original"
	provider := domain.IdentityProvider{
		ID: "first", DomainID: "domain", RemoteIDs: []string{"z", "a"},
		Description: &description, AuthorizationTTL: big.NewInt(100),
	}
	require.True(t, resources.CreateIdentityProvider(provider))
	provider.RemoteIDs[0] = "caller"
	provider.AuthorizationTTL.SetInt64(0)
	description = "caller"
	current, found := resources.GetIdentityProvider(provider.ID)
	require.True(t, found)
	assert.Equal(t, []string{"a", "z"}, current.RemoteIDs)
	assert.Equal(t, "original", *current.Description)
	assert.Equal(t, big.NewInt(100), current.AuthorizationTTL)
	current.AuthorizationTTL.SetInt64(200)
	current.RemoteIDs = []string{"b", "a"}
	require.True(t, resources.UpdateIdentityProvider(current))
	current.AuthorizationTTL.SetInt64(300)
	again := resources.ListIdentityProviders()
	require.Len(t, again, 1)
	assert.Equal(t, big.NewInt(200), again[0].AuthorizationTTL)
	require.True(t, resources.CreateIdentityProvider(domain.IdentityProvider{ID: "second", RemoteIDs: []string{"free"}}))
	assert.False(t, resources.UpdateIdentityProvider(domain.IdentityProvider{ID: "second", RemoteIDs: []string{"a"}}))
	unchanged, found := resources.GetIdentityProvider("second")
	require.True(t, found)
	assert.Equal(t, []string{"free"}, unchanged.RemoteIDs)
	require.True(t, resources.DeleteIdentityProvider("first"))
	assert.True(t, resources.UpdateIdentityProvider(domain.IdentityProvider{ID: "second", RemoteIDs: []string{"a"}}))
	resources.Clear()
	assert.Empty(t, resources.ListIdentityProviders())
}

func TestFederationStoreDomainCascadeKeepsMappingsAndDetachesProtocolAttributes(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateDomain(domain.DomainRecord{ID: "domain", Name: "domain"}))
	require.True(t, resources.CreateIdentityProvider(domain.IdentityProvider{ID: "provider", DomainID: "domain"}))
	require.True(t, resources.CreateMapping(domain.Mapping{ID: "mapping"}))
	attribute := "original"
	require.True(t, resources.CreateProtocol(domain.FederationProtocol{
		ID: "protocol", IdentityProviderID: "provider", MappingID: "mapping", RemoteIDAttribute: &attribute,
	}))
	attribute = "caller"
	protocol, found := resources.GetProtocol("provider", "protocol")
	require.True(t, found)
	assert.Equal(t, "original", *protocol.RemoteIDAttribute)
	*protocol.RemoteIDAttribute = "reader"
	assert.Equal(t, "original", *resources.ListProtocols("provider")[0].RemoteIDAttribute)
	require.True(t, resources.DeleteMapping("mapping"))
	_, found = resources.GetProtocol("provider", "protocol")
	assert.True(t, found)
	require.True(t, resources.CreateMapping(domain.Mapping{ID: "unrelated"}))
	require.True(t, resources.DeleteDomain("domain"))
	_, found = resources.GetMapping("unrelated")
	assert.True(t, found)
	assert.Empty(t, resources.ListIdentityProviders())
	assert.Empty(t, resources.ListProtocols("provider"))
}

func TestConcurrentIdentityProviderCreatesHaveOneGlobalRemoteIDWinner(t *testing.T) {
	resources := store.NewResources()
	const attempts = 16
	start := make(chan struct{})
	results := make(chan bool, attempts)
	for i := range attempts {
		go func() {
			<-start
			results <- resources.CreateIdentityProvider(domain.IdentityProvider{
				ID: fmt.Sprint(i), RemoteIDs: []string{"global-remote"},
			})
		}()
	}
	close(start)
	wins := 0
	for range attempts {
		if <-results {
			wins++
		}
	}
	assert.Equal(t, 1, wins)
	assert.Len(t, resources.ListIdentityProviders(), 1)
}
