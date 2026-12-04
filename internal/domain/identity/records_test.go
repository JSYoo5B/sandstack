package identity_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestDomainRecordsRoundTripThroughTheirProject(t *testing.T) {
	description := "tenants"
	record := domain.DomainRecord{
		ID: "d0", Name: "tenants", Description: &description, Enabled: true,
		Options: domain.Attributes{domain.ImmutableOption: true},
		Extra:   domain.Attributes{"region": "east"},
	}

	project := record.Project()

	assert.True(t, project.IsDomain)
	assert.Empty(t, project.DomainID)
	assert.Empty(t, project.ParentID)
	assert.True(t, project.Immutable())
	assert.Equal(t, record, project.Domain())
}

func TestProjectCloneDoesNotShareMutableState(t *testing.T) {
	description := "original"
	original := domain.ProjectRecord{
		ID: "p0", Description: &description, Tags: []string{"a"},
		Options: domain.Attributes{domain.ImmutableOption: true},
		Extra:   domain.Attributes{"nested": map[string]any{"list": []any{"x"}}},
	}

	clone := original.Clone()
	*clone.Description = "changed"
	clone.Tags[0] = "b"
	clone.Options[domain.ImmutableOption] = false
	clone.Extra["nested"].(map[string]any)["list"].([]any)[0] = "y"

	assert.Equal(t, "original", *original.Description)
	assert.True(t, original.HasTag("a"))
	assert.True(t, original.Immutable())
	assert.Equal(t, []any{"x"}, original.Extra["nested"].(map[string]any)["list"])
}

func TestUserPasswordExpiryFollowsTheNewestPassword(t *testing.T) {
	created := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	expires := created.Add(24 * time.Hour)
	user := domain.UserRecord{ID: "u0"}

	_, set := user.Password()
	assert.False(t, set)
	assert.Nil(t, user.PasswordExpiresAt())

	user.Passwords = []domain.Password{
		{Hash: []byte{1}, CreatedAt: created},
		{Hash: []byte{2}, CreatedAt: created.Add(time.Hour), ExpiresAt: &expires},
	}
	current, set := user.Password()

	require.True(t, set)
	assert.True(t, current.Set())
	assert.Equal(t, []byte{2}, current.Hash)
	require.NotNil(t, user.PasswordExpiresAt())
	assert.Equal(t, expires, *user.PasswordExpiresAt())
	assert.False(t, domain.Password{}.Set())
}

func TestUserCloneDoesNotSharePasswordHistory(t *testing.T) {
	expires := time.Date(2026, time.December, 2, 0, 0, 0, 0, time.UTC)
	original := domain.UserRecord{
		ID: "u0", Options: domain.Attributes{"lock_password": true},
		Passwords: []domain.Password{{Salt: []byte{1}, Hash: []byte{2}, ExpiresAt: &expires}},
	}

	clone := original.Clone()
	clone.Options["lock_password"] = false
	clone.Passwords[0].Hash[0] = 9
	*clone.Passwords[0].ExpiresAt = expires.Add(time.Hour)

	assert.True(t, original.Options.Flag("lock_password"))
	assert.Equal(t, []byte{2}, original.Passwords[0].Hash)
	assert.Equal(t, expires, *original.Passwords[0].ExpiresAt)
}

func TestRoleRecordsDistinguishGlobalAndImmutableRoles(t *testing.T) {
	global := domain.RoleRecord{ID: "r0", Name: "reader", Options: domain.Attributes{domain.ImmutableOption: true}}
	scoped := domain.RoleRecord{ID: "r1", Name: "auditor", DomainID: "d0"}

	assert.True(t, global.Global())
	assert.True(t, global.Immutable())
	assert.False(t, scoped.Global())
	assert.False(t, scoped.Immutable())
	assert.Equal(t, domain.Role{ID: "r0", Name: "reader"}, global.Reference())
}
