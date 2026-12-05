package identity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestApplicationCredentialsDoNotShareMutableStateWithCallers(t *testing.T) {
	for _, boundary := range []string{"input", "detail", "list"} {
		t.Run(boundary, func(t *testing.T) {
			store := NewApplicationCredentials()
			credential := applicationCredentialFixture()
			want := applicationCredentialFixture()
			require.True(t, store.Add(credential))
			result := credential
			if boundary == "detail" {
				var exists bool
				result, exists = store.Get(credential.ID)
				require.True(t, exists)
			}
			if boundary == "list" {
				listed := store.List(credential.UserID, credential.Name)
				require.Len(t, listed, 1)
				result = listed[0]
			}

			result.Roles[0].Name = "changed role"
			result.SecretSalt[0] = 9
			result.SecretHash[0] = 8
			*result.Description = "changed description"
			*result.ExpiresAt = result.ExpiresAt.Add(time.Hour)
			*result.Unrestricted = false

			stored, exists := store.Get(credential.ID)
			require.True(t, exists)
			assert.Equal(t, want, stored)
			assert.Equal(t, []domain.ApplicationCredential{want}, store.List(credential.UserID, credential.Name))
		})
	}
}

func applicationCredentialFixture() domain.ApplicationCredential {
	description := "fixture credential"
	expiresAt := time.Date(2026, time.December, 2, 0, 0, 0, 0, time.UTC)
	unrestricted := true
	return domain.ApplicationCredential{
		ID: "credential", Name: "fixture", UserID: "user", ProjectID: "project",
		Description: &description, ExpiresAt: &expiresAt, Unrestricted: &unrestricted,
		Roles:      []domain.Role{{ID: "member", Name: "member"}},
		SecretSalt: []byte{1, 2}, SecretHash: []byte{3, 4},
	}
}

func TestAccessRulesAreUniquePerUserAndRemovable(t *testing.T) {
	store := NewApplicationCredentials()
	rule := domain.AccessRule{ID: "rule", UserID: "user", Service: "compute", Path: "/servers", Method: "GET"}
	require.True(t, store.AddAccessRule(rule))

	sameID := store.AddAccessRule(domain.AccessRule{ID: "rule", UserID: "other"})
	sameRule := store.AddAccessRule(domain.AccessRule{ID: "copy", UserID: "user", Service: "compute",
		Path: "/servers", Method: "GET"})
	read, found := store.GetAccessRule("rule")

	assert.False(t, sameID)
	assert.False(t, sameRule)
	require.True(t, found)
	assert.Equal(t, rule, read)
	assert.Equal(t, []domain.AccessRule{rule}, store.ListAccessRules("user"))
	assert.Equal(t, []domain.AccessRule{}, store.ListAccessRules("other"))
	assert.True(t, store.RemoveAccessRule("rule"))
	assert.False(t, store.RemoveAccessRule("rule"))
	require.True(t, store.AddAccessRule(rule))
	store.Clear()
	assert.Empty(t, store.ListAccessRules("user"))
}
