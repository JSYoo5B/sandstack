package identity

import (
	"math"
	"sync"
	"testing"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	memory "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mfaFixture struct {
	service   *Service
	resources *memory.Resources
	now       time.Time
	generated int
}

func newMFAFixture(t *testing.T) *mfaFixture {
	t.Helper()
	f := &mfaFixture{resources: memory.NewResources(), now: time.Date(2026, 12, 8, 1, 2, 3, 987654321, time.UTC)}
	var err error
	f.service, err = New(Bootstrap{}, time.Hour, func() time.Time { return f.now },
		func() string { f.generated++; return "seed" }, f.resources, memory.New(), memory.NewApplicationCredentials(), nil)
	require.NoError(t, err)
	return f
}

func (f *mfaFixture) options(t *testing.T, options domain.Attributes) {
	t.Helper()
	user, found := f.resources.GetUser(AdminUserID)
	require.True(t, found)
	user.Options = options
	require.True(t, f.resources.UpdateUser(user))
}

func (f *mfaFixture) check(methods ...string) error {
	f.service.mu.Lock()
	defer f.service.mu.Unlock()
	return f.service.checkUserMFA(AdminUserID, methods)
}

func (f *mfaFixture) validate(id, userID string) (domain.AuthReceiptRecord, error) {
	f.service.mu.Lock()
	defer f.service.mu.Unlock()
	return f.service.validateAuthReceipt(id, userID)
}

func TestMFARulesUseLoadedMethodsAndAlternativeSubsetsWithoutIssuingReceipts(t *testing.T) {
	cases := []struct {
		name         string
		rules        any
		enabled      any
		setEnabled   bool
		methods      []string
		insufficient bool
	}{
		{name: "missing"},
		{name: "invalid top level", rules: "password"},
		{name: "invalid inner", rules: []any{[]any{"password", 1}, "token"}},
		{name: "inactive plugins", rules: [][]string{{"totp"}, {"unknown"}}},
		{name: "inactive member removed", rules: [][]string{{"password", "totp"}}, methods: []string{"password"}},
		{name: "disabled", rules: [][]string{{"password", "token"}}, enabled: false, setEnabled: true},
		{name: "alternative", rules: [][]string{{"password", "token"}, {"application_credential"}}, methods: []string{"application_credential"}},
		{name: "partial", rules: [][]string{{"password", "token"}}, methods: []string{"password"}, insufficient: true},
		{name: "loaded external remains active", rules: [][]string{{"password", "external"}}, methods: []string{"password"}, insufficient: true},
		{name: "deduplicated rule", rules: [][]string{{"password", "password"}}, methods: []string{"password"}},
		{
			name: "truthy string enabled", rules: [][]string{{"password", "token"}},
			enabled: "false", setEnabled: true, methods: []string{"password"}, insufficient: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newMFAFixture(t)
			options := domain.Attributes{multiFactorAuthRulesOption: tc.rules}
			if tc.setEnabled {
				options[multiFactorAuthEnabledOption] = tc.enabled
			}
			f.options(t, options)

			err := f.check(tc.methods...)

			if tc.insufficient {
				var insufficient InsufficientAuthMethodsError
				require.ErrorAs(t, err, &insufficient)
				assert.Equal(t, AdminUserID, insufficient.UserID)
				assert.Equal(t, tc.methods, insufficient.Methods)
				assert.Equal(t, "Insufficient auth methods received for "+AdminUserID+". Auth Methods Provided: [password].", err.Error())
			} else {
				assert.NoError(t, err)
			}
			assert.Zero(t, f.generated)
		})
	}
	expected := []string{"external", "password", "token", "oauth1", "mapped", "application_credential", "ec2credential"}
	methods := DefaultAuthMethods()
	assert.Equal(t, expected, methods)
	methods[0] = "caller"
	assert.Equal(t, expected, DefaultAuthMethods())
}

func TestAuthReceiptChallengeRetainsFullIntersectingRulesAndDetachedProofs(t *testing.T) {
	f := newMFAFixture(t)
	f.options(t, domain.Attributes{multiFactorAuthRulesOption: [][]string{
		{"password", "token"}, {"password", "application_credential", "unknown"}, {"oauth1", "token"}, {"totp"},
	}})
	methods := []string{"password"}

	challenge, err := f.service.IssueAuthReceipt(AdminUserID, methods)

	require.NoError(t, err)
	assert.Equal(t, AdminUserID, challenge.User.ID)
	assert.Equal(t, DefaultDomainID, challenge.Domain.ID)
	assert.Equal(t, f.now.Truncate(time.Second), challenge.Receipt.IssuedAt)
	assert.Equal(t, f.now.Add(5*time.Minute).Truncate(time.Second), challenge.Receipt.ExpiresAt)
	assert.Equal(t, [][]string{{"password", "token"}, {"password", "application_credential"}}, challenge.RequiredAuthMethods)
	methods[0] = "caller"
	challenge.Receipt.Methods[0] = "caller"
	challenge.User.Options[multiFactorAuthRulesOption] = nil
	for range 2 {
		record, err := f.validate(challenge.Receipt.ID, AdminUserID)
		require.NoError(t, err)
		assert.Equal(t, []string{"password"}, record.Methods)
		record.Methods[0] = "changed"
	}
	assert.Error(t, f.check("password"))
}

// Default SecurityError rendering ignores custom Unauthorized explanations.
// ReceiptNotFound retains its own message format for invalid and mismatched IDs.
func TestAuthReceiptLookupExpiryPrecedenceAndIndependentLifecycle(t *testing.T) {
	f := newMFAFixture(t)
	challenge, err := f.service.IssueAuthReceipt(AdminUserID, []string{"password"})
	require.NoError(t, err)
	id := challenge.Receipt.ID
	_, err = f.validate("", AdminUserID)
	assert.EqualError(t, err, "Could not find auth receipt: .")
	_, err = f.validate("missing", AdminUserID)
	assert.EqualError(t, err, "Could not find auth receipt: missing.")
	_, err = f.validate(id, "other")
	assert.EqualError(t, err, "Could not find auth receipt: "+id+".")

	require.True(t, f.resources.DeleteUser(AdminUserID))
	f.service.store.RemoveUser(AdminUserID)
	_, err = f.validate(id, AdminUserID)
	require.NoError(t, err)
	f.now = challenge.Receipt.ExpiresAt.Add(-time.Nanosecond)
	_, err = f.validate(id, AdminUserID)
	require.NoError(t, err)
	f.now = challenge.Receipt.ExpiresAt
	_, err = f.validate(id, "other")
	assert.EqualError(t, err, "Could not find auth receipt: "+id+".")

	f.service.Reset()
	_, err = f.validate(id, AdminUserID)
	assert.Error(t, err)
	next, err := f.service.IssueAuthReceipt(AdminUserID, []string{"password"})
	require.NoError(t, err)
	assert.NotEqual(t, id, next.Receipt.ID)
}

func TestAuthReceiptConcurrentIssuanceAndGenerationFailures(t *testing.T) {
	f := newMFAFixture(t)
	const count = 16
	ids := make(chan string, count)
	failures := make(chan error, count)
	var group sync.WaitGroup
	for range count {
		group.Go(func() {
			challenge, err := f.service.IssueAuthReceipt(AdminUserID, []string{"password"})
			failures <- err
			ids <- challenge.Receipt.ID
		})
	}
	group.Wait()
	close(ids)
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
	seen := map[string]bool{}
	for id := range ids {
		assert.False(t, seen[id])
		seen[id] = true
	}
	assert.Len(t, seen, count)

	f.service.sequence = math.MaxUint64
	_, err := f.service.IssueAuthReceipt(AdminUserID, nil)
	assert.ErrorIs(t, err, ErrAuthReceiptGeneration)
	f.service.sequence = 0
	f.service.generate = func() string { return "" }
	_, err = f.service.IssueAuthReceipt(AdminUserID, nil)
	assert.ErrorIs(t, err, ErrAuthReceiptGeneration)
	f.service.generate = func() string { return "seed" }
	original, found := f.resources.GetAuthReceipt("seed.receipt.1")
	require.True(t, found)
	_, err = f.service.IssueAuthReceipt(AdminUserID, []string{"token"})
	assert.ErrorIs(t, err, ErrAuthReceiptGeneration)
	after, found := f.resources.GetAuthReceipt(original.ID)
	require.True(t, found)
	assert.Equal(t, original, after)
}
