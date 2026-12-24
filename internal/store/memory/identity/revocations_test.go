package identity_test

import (
	"testing"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	memory "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRevocationLedgerPreservesDuplicateEventsWithoutIdentityOrTokenState(t *testing.T) {
	resources := memory.NewResources()
	at := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	event := domain.RevocationEvent{RevokedAt: at, IssuedBefore: at.Add(-time.Hour)}

	resources.AddRevocationEvent(event, at.Add(-time.Hour))
	resources.AddRevocationEvent(event, at.Add(-time.Hour))

	assert.Equal(t, []domain.RevocationEvent{event, event}, resources.ListRevocationEvents(nil))
}

func TestRevocationLedgerListsChronologicallyWithStableTiesAndStrictSince(t *testing.T) {
	resources := memory.NewResources()
	at := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	first := domain.RevocationEvent{RevokedAt: at, IssuedBefore: at.Add(-time.Hour)}
	tiedFirst := domain.RevocationEvent{RevokedAt: at.Add(time.Second), IssuedBefore: at.Add(-2 * time.Hour)}
	tiedSecond := domain.RevocationEvent{RevokedAt: at.Add(time.Second), IssuedBefore: at.Add(-3 * time.Hour)}
	last := domain.RevocationEvent{RevokedAt: at.Add(2 * time.Second), IssuedBefore: at.Add(-4 * time.Hour)}
	for _, event := range []domain.RevocationEvent{last, tiedFirst, first, tiedSecond} {
		resources.AddRevocationEvent(event, at.Add(-time.Hour))
	}

	assert.Equal(t, []domain.RevocationEvent{first, tiedFirst, tiedSecond, last}, resources.ListRevocationEvents(nil))
	atTie := at.Add(time.Second)
	assert.Equal(t, []domain.RevocationEvent{last}, resources.ListRevocationEvents(&atTie))
	beforeTie := atTie.Add(-time.Microsecond)
	assert.Equal(t, []domain.RevocationEvent{tiedFirst, tiedSecond, last}, resources.ListRevocationEvents(&beforeTie))
	atLast := last.RevokedAt
	assert.Empty(t, resources.ListRevocationEvents(&atLast))

	// Stable ordering for equal timestamps is a local store guarantee; the
	// upstream SQL API only promises chronological ordering.
	assert.Equal(t, []domain.RevocationEvent{first, tiedFirst, tiedSecond, last}, resources.ListRevocationEvents(nil))
}

func TestRevocationLedgerPrunesOnlyOnAppendAndRetainsTheExactCutoff(t *testing.T) {
	resources := memory.NewResources()
	cutoff := time.Date(2020, time.January, 1, 12, 0, 0, 0, time.UTC)
	old := domain.RevocationEvent{RevokedAt: cutoff.Add(-time.Microsecond), IssuedBefore: cutoff}
	boundary := domain.RevocationEvent{RevokedAt: cutoff, IssuedBefore: cutoff}
	newer := domain.RevocationEvent{RevokedAt: cutoff.Add(time.Microsecond), IssuedBefore: cutoff}
	for _, event := range []domain.RevocationEvent{old, boundary, newer} {
		resources.AddRevocationEvent(event, cutoff.Add(-time.Hour))
	}

	assert.Equal(t, []domain.RevocationEvent{old, boundary, newer}, resources.ListRevocationEvents(nil),
		"reads retain historical events until a subsequent append supplies a newer cutoff")
	since := old.RevokedAt
	assert.Equal(t, []domain.RevocationEvent{boundary, newer}, resources.ListRevocationEvents(&since))
	assert.Equal(t, []domain.RevocationEvent{old, boundary, newer}, resources.ListRevocationEvents(nil),
		"filtered reads must not prune stored events")

	trigger := domain.RevocationEvent{RevokedAt: cutoff.Add(time.Hour), IssuedBefore: cutoff}
	resources.AddRevocationEvent(trigger, cutoff)

	expected := []domain.RevocationEvent{boundary, newer, trigger}
	assert.Equal(t, expected, resources.ListRevocationEvents(nil))
	resources.AddRevocationEvent(old, cutoff)
	assert.Equal(t, expected, resources.ListRevocationEvents(nil),
		"the same cutoff applies to an expired event supplied by the append itself")
}

func TestRevocationLedgerDetachesSuppliedEventsAndListedSnapshots(t *testing.T) {
	resources := memory.NewResources()
	at := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	supplied := revocationEventWithSelectors(at)
	expected := revocationEventWithSelectors(at)

	resources.AddRevocationEvent(supplied, at.Add(-time.Hour))
	mutateRevocationSnapshot(&supplied, "caller mutation")

	listed := resources.ListRevocationEvents(nil)
	require.Len(t, listed, 1)
	require.Equal(t, expected, listed[0])
	mutateRevocationSnapshot(&listed[0], "list mutation")
	assert.Equal(t, []domain.RevocationEvent{expected}, resources.ListRevocationEvents(nil))

	since := at.Add(-time.Second)
	filtered := resources.ListRevocationEvents(&since)
	require.Len(t, filtered, 1)
	require.Equal(t, expected, filtered[0])
	mutateRevocationSnapshot(&filtered[0], "filtered list mutation")
	assert.Equal(t, []domain.RevocationEvent{expected}, resources.ListRevocationEvents(nil))
}

func TestRevocationLedgerClearRemovesEventsAndAllowsFreshAppends(t *testing.T) {
	resources := memory.NewResources()
	at := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	old := revocationEventWithSelectors(at)
	resources.AddRevocationEvent(old, at.Add(-time.Hour))
	require.Len(t, resources.ListRevocationEvents(nil), 1)

	resources.Clear()

	assert.Empty(t, resources.ListRevocationEvents(nil))
	fresh := domain.RevocationEvent{RevokedAt: at, IssuedBefore: at.Add(time.Second)}
	resources.AddRevocationEvent(fresh, at.Add(-time.Hour))
	assert.Equal(t, []domain.RevocationEvent{fresh}, resources.ListRevocationEvents(nil))
}

func revocationEventWithSelectors(at time.Time) domain.RevocationEvent {
	pointer := func(value string) *string { return &value }
	expiresAt := at.Add(time.Hour)
	return domain.RevocationEvent{
		UserID: pointer("user"), ProjectID: pointer("project"), DomainID: pointer("domain"),
		DomainScopeID: pointer("domain-scope"), RoleID: pointer("role"), TrustID: pointer("trust"),
		ConsumerID: pointer("consumer"), AccessTokenID: pointer("access-token"),
		AuditID: pointer("audit"), AuditChainID: pointer("audit-chain"), ExpiresAt: &expiresAt,
		IssuedBefore: at.Add(-time.Hour), RevokedAt: at,
	}
}

func mutateRevocationSnapshot(event *domain.RevocationEvent, value string) {
	for _, selector := range []*string{
		event.UserID, event.ProjectID, event.DomainID, event.DomainScopeID, event.RoleID,
		event.TrustID, event.ConsumerID, event.AccessTokenID, event.AuditID, event.AuditChainID,
	} {
		*selector = value
	}
	*event.ExpiresAt = event.ExpiresAt.Add(time.Hour)
	event.IssuedBefore = event.IssuedBefore.Add(time.Minute)
	event.RevokedAt = event.RevokedAt.Add(time.Minute)
}

func TestRevocationEventsFromFindsEventsBehindOneWithAnEarlierIssueLimit(t *testing.T) {
	resources := memory.NewResources()
	at := time.Date(2026, time.December, 25, 0, 0, 0, 0, time.UTC)
	userTokens := domain.RevocationEvent{RevokedAt: at, IssuedBefore: at}
	groupChange := domain.RevocationEvent{RevokedAt: at, IssuedBefore: at.Add(-time.Second)}

	resources.AddRevocationEvent(userTokens, at.Add(-time.Hour))
	resources.AddRevocationEvent(groupChange, at.Add(-time.Hour))

	assert.Equal(t, []domain.RevocationEvent{userTokens}, resources.RevocationEventsFrom(at))
}
