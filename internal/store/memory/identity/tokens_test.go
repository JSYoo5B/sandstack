package identity

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestSaveSweepsTokensOutsideGraceWithoutEvictingRetrievableTokens(t *testing.T) {
	store := New()
	start := time.Date(2026, time.November, 25, 0, 0, 0, 0, time.UTC)
	expired := domain.TokenRecord{ID: "expired", IssuedAt: start, ExpiresAt: start.Add(time.Second), UserID: "user"}
	grace := domain.TokenRecord{ID: "grace", IssuedAt: start, ExpiresAt: start.Add(2 * time.Hour), UserID: "user"}
	active := domain.TokenRecord{
		ID: "active", AuditID: "audit", IssuedAt: start, ExpiresAt: start.Add(72 * time.Hour),
		UserID: "user", CredentialID: "credential",
	}
	store.Save(expired)
	store.Save(grace)
	store.Save(active)
	current := expired.ExpiresAt.Add(domain.AllowExpiredTokenWindow)
	fresh := domain.TokenRecord{ID: "new", IssuedAt: current, ExpiresAt: current.Add(time.Hour), UserID: "user"}

	store.Save(fresh)

	assert.NotContains(t, store.tokens, expired.ID)
	read, valid := store.Lookup(active.ID, current, 0)
	require.True(t, valid)
	assert.Equal(t, active, read)
	_, live := store.Lookup(grace.ID, current, 0)
	assert.False(t, live)
	assert.Contains(t, store.tokens, grace.ID)
	read, retrievable := store.Lookup(grace.ID, current, domain.AllowExpiredTokenWindow)
	require.True(t, retrievable)
	assert.Equal(t, grace, read)
	read, valid = store.Lookup(fresh.ID, current, 0)
	require.True(t, valid)
	assert.Equal(t, fresh, read)
}

func TestLookupPreservesTokenMetadataUntilGraceDeadline(t *testing.T) {
	store := New()
	start := time.Date(2026, time.November, 25, 0, 0, 0, 0, time.UTC)
	record := domain.TokenRecord{
		ID: "subject", AuditID: "audit", IssuedAt: start, ExpiresAt: start.Add(time.Hour),
		UserID: "owner", CredentialID: "credential",
	}
	store.Save(record)

	read, valid := store.Lookup(record.ID, record.ExpiresAt.Add(-time.Nanosecond), 0)
	require.True(t, valid)
	assert.Equal(t, record, read)
	_, valid = store.Lookup(record.ID, record.ExpiresAt, 0)
	assert.False(t, valid)
	assert.Contains(t, store.tokens, record.ID)
	read, valid = store.Lookup(record.ID, record.ExpiresAt.Add(domain.AllowExpiredTokenWindow-time.Nanosecond),
		domain.AllowExpiredTokenWindow)
	require.True(t, valid)
	assert.Equal(t, record, read)
	_, valid = store.Lookup(record.ID, record.ExpiresAt.Add(domain.AllowExpiredTokenWindow), domain.AllowExpiredTokenWindow)
	assert.False(t, valid)
	assert.NotContains(t, store.tokens, record.ID)
}

func TestRemoveAndClearCannotBeBypassedWithGraceLookup(t *testing.T) {
	store := New()
	start := time.Date(2026, time.November, 25, 0, 0, 0, 0, time.UTC)
	record := domain.TokenRecord{ID: "subject", IssuedAt: start, ExpiresAt: start.Add(time.Hour), UserID: "owner"}
	store.Save(record)

	store.Remove(record.ID)
	_, found := store.Lookup(record.ID, record.ExpiresAt, domain.AllowExpiredTokenWindow)
	assert.False(t, found)
	store.Save(record)
	store.Clear()
	_, found = store.Lookup(record.ID, record.ExpiresAt, domain.AllowExpiredTokenWindow)
	assert.False(t, found)
	assert.Empty(t, store.tokens)
	assert.True(t, store.nextSweep.IsZero())
}

func TestRemoveUserDeletesLiveAndRetainedTokensOnlyForTheOwner(t *testing.T) {
	store := New()
	start := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	records := []domain.TokenRecord{
		{ID: "owner-live", IssuedAt: start, ExpiresAt: start.Add(time.Hour), UserID: "owner"},
		{ID: "owner-expired", IssuedAt: start, ExpiresAt: start.Add(time.Minute), UserID: "owner"},
		{
			ID: "owner-application-credential", IssuedAt: start, ExpiresAt: start.Add(time.Hour),
			UserID: "owner", CredentialID: "credential",
		},
		{ID: "other-user", IssuedAt: start, ExpiresAt: start.Add(time.Hour), UserID: "other"},
	}
	for _, record := range records {
		store.Save(record)
	}
	current := start.Add(2 * time.Minute)

	store.RemoveUser("owner")
	store.RemoveUser("unknown-user")

	for _, record := range records[:3] {
		_, found := store.Lookup(record.ID, current, domain.AllowExpiredTokenWindow)
		assert.False(t, found, record.ID)
		assert.NotContains(t, store.tokens, record.ID)
	}
	remaining, found := store.Lookup(records[3].ID, current, 0)
	require.True(t, found)
	assert.Equal(t, records[3], remaining)
}

func TestRemoveAuditUsesRootChainIDsAndPreservesIndependentTokens(t *testing.T) {
	start := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	records := []domain.TokenRecord{
		{ID: "root", AuditID: "root-audit", IssuedAt: start, ExpiresAt: start.Add(time.Hour), UserID: "owner"},
		{
			ID: "child", AuditID: "child-audit", AuditChainID: "root-audit", IssuedAt: start,
			ExpiresAt: start.Add(time.Hour), UserID: "owner",
		},
		{
			ID: "grandchild", AuditID: "grandchild-audit", AuditChainID: "root-audit", IssuedAt: start,
			ExpiresAt: start.Add(time.Hour), UserID: "owner",
		},
		{
			ID: "expired-descendant", AuditID: "expired-audit", AuditChainID: "root-audit", IssuedAt: start,
			ExpiresAt: start.Add(time.Minute), UserID: "owner",
		},
		{
			ID: "independent", AuditID: "independent-audit", IssuedAt: start,
			ExpiresAt: start.Add(time.Hour), UserID: "owner",
		},
		{ID: "other-user", AuditID: "other-audit", IssuedAt: start, ExpiresAt: start.Add(time.Hour), UserID: "other"},
	}
	for _, test := range []struct {
		name    string
		auditID string
		cascade bool
		removed []string
	}{
		{name: "root without cascade", auditID: "root-audit", removed: []string{"root"}},
		{
			name: "root with cascade", auditID: "root-audit", cascade: true,
			removed: []string{"root", "child", "grandchild", "expired-descendant"},
		},
		{name: "child with cascade", auditID: "child-audit", cascade: true, removed: []string{"child"}},
		{name: "unknown audit", auditID: "missing-audit", cascade: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := New()
			for _, record := range records {
				store.Save(record)
			}

			store.RemoveAudit(test.auditID, test.cascade)

			for _, record := range records {
				_, found := store.Lookup(record.ID, start.Add(2*time.Minute), domain.AllowExpiredTokenWindow)
				if slices.Contains(test.removed, record.ID) {
					assert.False(t, found, record.ID)
					assert.NotContains(t, store.tokens, record.ID)
				} else {
					assert.True(t, found, record.ID)
				}
			}
		})
	}
}
