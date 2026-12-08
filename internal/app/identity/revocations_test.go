package identity

import (
	"errors"
	"testing"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func emitTestRevocation(f *mfaFixture, event domain.RevocationEvent) {
	f.service.mu.Lock()
	defer f.service.mu.Unlock()
	f.service.emitRevocation(event)
}

func TestRevocationEmitterDefaultsAndNormalizesDetachedSelectorEvents(t *testing.T) {
	f := newMFAFixture(t)
	userID, domainID := "user", "domain"
	expires := f.now.Add(time.Hour)
	event := domain.RevocationEvent{UserID: &userID, DomainID: &domainID, ExpiresAt: &expires}

	emitTestRevocation(f, event)
	emitTestRevocation(f, event)
	userID = "caller"
	domainID = "caller"
	expires = expires.Add(time.Hour)

	events := f.resources.ListRevocationEvents(nil)
	require.Len(t, events, 2)
	assert.Equal(t, events[0], events[1], "native emits duplicate events even without stored tokens")
	assert.Equal(t, "user", *events[0].UserID)
	assert.Nil(t, events[0].DomainID)
	require.NotNil(t, events[0].DomainScopeID)
	assert.Equal(t, "domain", *events[0].DomainScopeID)
	assert.Equal(t, f.now.Truncate(time.Second), events[0].RevokedAt)
	assert.Equal(t, events[0].RevokedAt, events[0].IssuedBefore)
	require.NotNil(t, events[0].ExpiresAt)
	assert.Equal(t, f.now.Add(time.Hour).Truncate(time.Second), *events[0].ExpiresAt)
	*events[0].UserID = "reader"
	assert.Equal(t, "user", *f.resources.ListRevocationEvents(nil)[0].UserID)
}

func TestRevocationEmitterPreservesExplicitPrecisionAndDomainWithoutExpiry(t *testing.T) {
	f := newMFAFixture(t)
	domainID, ignoredVirtual := "domain", "ignored"
	revoked := f.now.Add(-time.Minute)
	issued := revoked.Add(-time.Second)
	emitTestRevocation(f, domain.RevocationEvent{
		DomainID: &domainID, DomainScopeID: &ignoredVirtual, RevokedAt: revoked, IssuedBefore: issued,
	})
	events := f.resources.ListRevocationEvents(nil)
	require.Len(t, events, 1)
	assert.Equal(t, revoked, events[0].RevokedAt)
	assert.Equal(t, issued, events[0].IssuedBefore)
	assert.Equal(t, &domainID, events[0].DomainID)
	assert.Nil(t, events[0].DomainScopeID, "the virtual selector is derived, not a constructor argument")
	since := revoked.Add(-time.Nanosecond)
	assert.Len(t, f.resources.ListRevocationEvents(&since), 1)
	assert.Empty(t, f.resources.ListRevocationEvents(&revoked))
}

func TestRevocationListPolicyPrecedesSinceParsing(t *testing.T) {
	f := newMFAFixture(t)
	called := false
	read := func() (string, error) {
		called = true
		return "bad", nil
	}
	_, err := f.service.ListRevocationEvents("missing", read)
	assert.ErrorIs(t, err, ErrInvalidToken)
	assert.False(t, called)
	for _, role := range []struct {
		id, name string
		allowed  bool
	}{
		{MemberRoleID, "member", false}, {ServiceRoleID, "service", true},
	} {
		t.Run(role.name, func(t *testing.T) {
			require.True(t, f.resources.CreateUser(domain.UserRecord{
				ID: role.name, Name: role.name, DomainID: DefaultDomainID, Enabled: true,
				Passwords: []domain.Password{newPassword(role.name, "password", f.now, false)},
			}))
			require.True(t, f.resources.AddAssignment(domain.Assignment{
				RoleID: role.id, ActorKind: domain.ActorUser, ActorID: role.name,
				TargetKind: domain.TargetProject, TargetID: AdminProjectID,
			}))
			token, err := f.service.Authenticate(domain.Credentials{
				User: domain.Selector{ID: role.name}, Password: "password",
				Scope: domain.Scope{Project: domain.Selector{ID: AdminProjectID}},
			})
			require.NoError(t, err)
			called = false

			_, err = f.service.ListRevocationEvents(token.ID, read)

			assert.Equal(t, role.allowed, called)
			if role.allowed {
				assert.EqualError(t, err, "invalidate date format bad")
			} else {
				assert.ErrorIs(t, err, ErrForbidden)
			}
		})
	}
	for _, system := range []bool{false, true} {
		admin, err := f.service.IssueAdminToken(system)
		require.NoError(t, err)
		called = false
		_, err = f.service.ListRevocationEvents(admin.ID, read)
		assert.True(t, called)
		assert.EqualError(t, err, "invalidate date format bad")
	}
}

func TestRevocationListRetainsEventsUntilNextEmissionAndResetClears(t *testing.T) {
	f := newMFAFixture(t)
	userID := "user"
	emitTestRevocation(f, domain.RevocationEvent{UserID: &userID})
	f.now = f.now.Add(3 * time.Hour)
	admin, err := f.service.IssueAdminToken(false)
	require.NoError(t, err)
	read := func() (string, error) { return "", nil }

	events, err := f.service.ListRevocationEvents(admin.ID, read)

	require.NoError(t, err)
	require.Len(t, events, 1, "GET does not prune events beyond the TTL+1800-second retention window")
	emitTestRevocation(f, domain.RevocationEvent{UserID: &userID})
	events, err = f.service.ListRevocationEvents(admin.ID, read)
	require.NoError(t, err)
	require.Len(t, events, 1, "new emission prunes the older event")
	assert.Equal(t, f.now.Truncate(time.Second), events[0].RevokedAt)
	expected := errors.New("query")
	_, err = f.service.ListRevocationEvents(admin.ID, func() (string, error) { return "", expected })
	assert.ErrorIs(t, err, expected)

	f.service.Reset()
	assert.Empty(t, f.resources.ListRevocationEvents(nil))
}

func TestRevocationListParsesSinceAfterPolicyAndFiltersStrictly(t *testing.T) {
	f := newMFAFixture(t)
	admin, err := f.service.IssueAdminToken(false)
	require.NoError(t, err)
	at := f.now.Truncate(time.Microsecond)
	userID := "user"
	emitTestRevocation(f, domain.RevocationEvent{UserID: &userID, RevokedAt: at})
	for _, test := range []struct {
		raw   string
		count int
	}{
		{raw: "", count: 1},
		{raw: at.Format(time.RFC3339Nano), count: 0},
		{raw: at.Add(-time.Microsecond).Format(time.RFC3339Nano), count: 1},
		{raw: at.In(time.FixedZone("offset", 3600)).Format(time.RFC3339Nano), count: 0},
		{raw: at.Add(999 * time.Nanosecond).Format(time.RFC3339Nano), count: 0},
	} {
		events, err := f.service.ListRevocationEvents(admin.ID, func() (string, error) { return test.raw, nil })
		require.NoError(t, err)
		assert.Len(t, events, test.count, test.raw)
	}
	_, err = f.service.ListRevocationEvents(admin.ID, func() (string, error) { return " bad ", nil })
	assert.EqualError(t, err, "invalidate date format  bad ")
}

func TestRevocationSinceAcceptsNativeISO8601Forms(t *testing.T) {
	f := newMFAFixture(t)
	f.now = time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC)
	admin, err := f.service.IssueAdminToken(false)
	require.NoError(t, err)
	userID := "user"
	emitTestRevocation(f, domain.RevocationEvent{UserID: &userID, RevokedAt: f.now})
	for _, test := range []struct {
		raw   string
		count int
	}{
		{"2026", 1}, {"2026-1", 1}, {"2026-1-2", 1}, {"20260102", 1},
		{"2026-01-02T03", 1}, {"20260102T030405Z", 1},
		{"20260102T030405.123456Z", 0}, {"2026-1-2T03:04:5,123456789Z", 0},
		{"2026-01-02T04:04:05.123456+01", 0},
		{"2026-01-02T04:04:05.123456+0100", 0},
		{"2026-01-02T03:04:05.123456Z\n", 0},
	} {
		t.Run(test.raw, func(t *testing.T) {
			events, err := f.service.ListRevocationEvents(admin.ID, func() (string, error) { return test.raw, nil })
			require.NoError(t, err)
			assert.Len(t, events, test.count)
		})
	}
	for _, raw := range []string{"202601", "0000", "2026-02-30", "2026-01-02T24:00:00Z", " 2026", "2026 "} {
		_, err := f.service.ListRevocationEvents(admin.ID, func() (string, error) { return raw, nil })
		assert.EqualError(t, err, "invalidate date format "+raw)
	}
}

func TestRevocationSinceUTCNormalizationOverflowUsesUnexpectedError(t *testing.T) {
	f := newMFAFixture(t)
	admin, err := f.service.IssueAdminToken(false)
	require.NoError(t, err)
	for _, raw := range []string{"0001-01-01T00:00:00+01", "9999-12-31T23:00:00-01"} {
		_, err := f.service.ListRevocationEvents(admin.ID, func() (string, error) { return raw, nil })
		assert.ErrorIs(t, err, ErrUnexpected, raw)
	}
	_, err = f.service.ListRevocationEvents(admin.ID, func() (string, error) { return "0001-01-01T00:00:00Z", nil })
	assert.NoError(t, err, "year one is valid when UTC normalization remains in range")
}
