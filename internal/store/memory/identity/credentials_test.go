package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestCredentialsRemoveByIDUserAndProject(t *testing.T) {
	store := NewCredentials()
	own := domain.CredentialRecord{ID: "own", UserID: "user", ProjectID: "project", Type: "ec2", Blob: "{}"}
	shared := domain.CredentialRecord{ID: "shared", UserID: "user", ProjectID: "other-project", Type: "cert"}
	other := domain.CredentialRecord{ID: "other", UserID: "other-user", ProjectID: "project", Type: "totp"}
	require.True(t, store.Add(own))
	require.True(t, store.Add(shared))
	require.True(t, store.Add(other))

	duplicate := store.Add(domain.CredentialRecord{ID: "own", UserID: "another"})

	assert.False(t, duplicate)
	assert.Equal(t, []domain.CredentialRecord{own, shared, other}, store.List())

	store.RemoveProject("other-project")

	assert.Equal(t, []domain.CredentialRecord{own, other}, store.List())

	store.RemoveUser("other-user")

	_, exists := store.Get("other")
	assert.False(t, exists)
	assert.True(t, store.Remove("own"))
	assert.False(t, store.Remove("own"))

	require.True(t, store.Add(own))
	store.Clear()

	assert.Empty(t, store.List())
}

func TestCredentialsUpdateKeepsStoredCopiesIndependent(t *testing.T) {
	store := NewCredentials()
	stored := domain.CredentialRecord{ID: "id", UserID: "user", Type: "cert", Blob: "old", Extra: domain.Attributes{"k": "v"}}
	require.True(t, store.Add(stored))
	stored.Extra["k"] = "changed"

	first, _ := store.Get("id")
	updated := store.Update(domain.CredentialRecord{ID: "id", UserID: "user", Type: "cert", Blob: "new"})
	missing := store.Update(domain.CredentialRecord{ID: "missing"})
	read, found := store.Get("id")

	assert.Equal(t, "v", first.Extra["k"])
	assert.True(t, updated)
	assert.False(t, missing)
	require.True(t, found)
	assert.Equal(t, "new", read.Blob)
}
