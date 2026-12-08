package identity_test

import (
	"fmt"
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOAuth1ExchangeIsAtomicAndConsumerDeletionCascadesDetachedCredentials(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateConsumer(domain.Consumer{ID: "consumer", Secret: "client-secret"}))
	request := domain.OAuth1RequestToken{
		ID: "request", ConsumerID: "consumer", Secret: "request-secret", ProjectID: "project",
		UserID: "user", Verifier: "verifier", RoleIDs: []string{"role"},
	}
	require.True(t, resources.CreateOAuth1RequestToken(request))
	request.RoleIDs[0] = "caller"
	current, found := resources.GetOAuth1RequestToken(request.ID)
	require.True(t, found)
	assert.Equal(t, []string{"role"}, current.RoleIDs)
	current.RoleIDs[0] = "reader"
	current, found = resources.GetOAuth1RequestToken(request.ID)
	require.True(t, found)
	assert.Equal(t, []string{"role"}, current.RoleIDs)
	const attempts = 16
	start := make(chan struct{})
	results := make(chan bool, attempts)
	for i := range attempts {
		go func() {
			<-start
			_, exchanged := resources.ExchangeOAuth1RequestToken(request.ID, domain.OAuth1AccessToken{
				ID: fmt.Sprint(i), Secret: "access-secret", ProjectID: "must not replace request scope",
				UserID: "must not replace authorizer", RoleIDs: []string{"must not replace delegated roles"},
			})
			results <- exchanged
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
	_, found = resources.GetOAuth1RequestToken(request.ID)
	assert.False(t, found)
	access := resources.ListOAuth1AccessTokens("user")
	require.Len(t, access, 1)
	assert.Equal(t, "project", access[0].ProjectID)
	assert.Equal(t, []string{"role"}, access[0].RoleIDs)
	access[0].RoleIDs[0] = "reader"
	again, found := resources.GetOAuth1AccessToken(access[0].ID)
	require.True(t, found)
	assert.Equal(t, []string{"role"}, again.RoleIDs)
	request.ID = "another"
	require.True(t, resources.CreateOAuth1RequestToken(request))
	require.True(t, resources.DeleteConsumer("consumer"))
	_, found = resources.GetOAuth1RequestToken(request.ID)
	assert.False(t, found)
	assert.Empty(t, resources.ListOAuth1AccessTokens("user"))
}
