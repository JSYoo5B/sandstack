package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestEC2CredentialsRemoveByAccessUserAndProject(t *testing.T) {
	store := NewEC2Credentials()
	own := domain.EC2Credential{Access: "own", Secret: "s1", UserID: "user", ProjectID: "project"}
	shared := domain.EC2Credential{Access: "shared", Secret: "s2", UserID: "user", ProjectID: "other-project"}
	other := domain.EC2Credential{Access: "other", Secret: "s3", UserID: "other-user", ProjectID: "project"}
	require.True(t, store.Add(own))
	require.True(t, store.Add(shared))
	require.True(t, store.Add(other))

	duplicate := store.Add(domain.EC2Credential{Access: "own", UserID: "another"})

	assert.False(t, duplicate)
	assert.Equal(t, []domain.EC2Credential{own, shared}, store.ListForUser("user"))
	assert.Equal(t, []domain.EC2Credential{}, store.ListForUser("missing"))

	store.RemoveProject("other-project")

	assert.Equal(t, []domain.EC2Credential{own}, store.ListForUser("user"))

	store.RemoveUser("other-user")

	_, exists := store.Get("other")
	assert.False(t, exists)
	assert.True(t, store.Remove("own"))
	assert.False(t, store.Remove("own"))

	require.True(t, store.Add(own))
	store.Clear()

	assert.Empty(t, store.ListForUser("user"))
}
