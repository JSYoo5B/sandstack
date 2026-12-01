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
