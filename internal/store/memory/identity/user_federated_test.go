package identity_test

import (
	"fmt"
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserFederatedNameSetterPreservesLocalNameAndRawUpdatesLeaveDisplayNameAlone(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateIdentityProvider(domain.IdentityProvider{ID: "provider"}))
	require.True(t, resources.CreateProtocol(domain.FederationProtocol{ID: "protocol", IdentityProviderID: "provider"}))
	require.True(t, resources.CreateUser(domain.UserRecord{ID: "user", Name: "local", DomainID: "domain"}))
	require.True(t, resources.CreateUser(domain.UserRecord{ID: "other", Name: "taken", DomainID: "domain"}))
	require.True(t, resources.CreateUserFederatedAssociation(domain.UserFederatedAssociation{
		UserID: "user", IdentityProviderID: "provider", ProtocolID: "protocol", UniqueID: "unique", DisplayName: "local",
	}))
	user, found := resources.GetUser("user")
	require.True(t, found)
	user.Name = "taken"
	require.True(t, resources.UpdateUserWithFederatedName(user))
	user, found = resources.GetUser("user")
	require.True(t, found)
	assert.Equal(t, "local", user.Name)
	assert.Equal(t, "taken", resources.ListUserFederatedAssociations("user")[0].DisplayName)
	require.True(t, resources.UpdateUser(user))
	assert.Equal(t, "taken", resources.ListUserFederatedAssociations("user")[0].DisplayName)
	require.True(t, resources.UpdateUserWithFederatedName(user))
	assert.Equal(t, "local", resources.ListUserFederatedAssociations("user")[0].DisplayName)
	require.True(t, resources.DeleteUser("user"))
	assert.Empty(t, resources.ListUserFederatedAssociations("user"))
}

func TestUserFederatedTupleUniquenessIsGlobalAndRowsAreDetached(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateIdentityProvider(domain.IdentityProvider{ID: "provider"}))
	require.True(t, resources.CreateProtocol(domain.FederationProtocol{ID: "protocol", IdentityProviderID: "provider"}))
	const attempts = 16
	for i := range attempts {
		require.True(t, resources.CreateUser(domain.UserRecord{ID: fmt.Sprint(i), Name: fmt.Sprint(i)}))
	}
	start := make(chan struct{})
	results := make(chan bool, attempts)
	for i := range attempts {
		go func() {
			<-start
			results <- resources.CreateUserFederatedAssociation(domain.UserFederatedAssociation{
				UserID: fmt.Sprint(i), IdentityProviderID: "provider", ProtocolID: "protocol", UniqueID: "same",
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
	rows := resources.ListFederatedAssociations()
	require.Len(t, rows, 1)
	rows[0].UniqueID = "caller"
	assert.Equal(t, "same", resources.ListFederatedAssociations()[0].UniqueID)
	resources.Clear()
	assert.Empty(t, resources.ListFederatedAssociations())
}
