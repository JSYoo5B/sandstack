package identity_test

import (
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Expectations follow Keystone f6ee80e153b7309b04bca598846431fe9c4a7249:
// identity/core.py:_handle_shadow_and_local_users and
// identity/shadow_backends/sql.py:get_federated_users.
func TestFederatedUserListSameRowAndComparator(t *testing.T) {
	fixture := newFederatedUserListFixture(t)
	fixture.link("fed-a", "saml", "one", "alpha")
	fixture.link("fed-a", "oidc", "two", "alpha")
	fixture.link("fed-b", "saml", "three", "beta")

	page, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
		federatedFilter("idp_id", "provider"), federatedFilter("protocol_id", "saml"),
		federatedFilter("unique_id", "two"),
	}})

	require.NoError(t, err)
	assert.Empty(t, page.Users, "all tuple predicates must match the same association")
	for _, test := range []struct {
		value    string
		expected []string
	}{
		{"one", []string{"fed-a"}}, {"on", []string{}},
	} {
		page, err = fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
			{Name: "unique_id", Value: test.value, Comparator: "contains", CaseSensitive: false},
		}})
		require.NoError(t, err)
		assert.Equal(t, test.expected, federatedListIDs(page), "shadow ignores comparator suffixes")
	}
}

func TestFederatedUserListJoinedLimitAndIgnoredMarker(t *testing.T) {
	fixture := newFederatedUserListFixture(t)
	fixture.link("fed-a", "saml", "one", "alpha")
	fixture.link("fed-a", "saml", "two", "alpha")
	fixture.link("fed-a", "saml", "three", "alpha")
	fixture.link("fed-b", "saml", "four", "beta")
	filters := []app.ListFilter{federatedFilter("idp_id", "provider")}

	limit := 2
	page, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{
		Filters: filters, Limit: &limit, Marker: "missing-marker",
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a"}, federatedListIDs(page))
	assert.True(t, page.Truncated, "SQL rows are limited before ORM user deduplication")
	assert.Nil(t, page.Users[0].Federated, "list rows do not expose association groups")

	limit = 4
	page, err = fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: filters, Limit: &limit})
	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a", "fed-b"}, federatedListIDs(page))
	assert.False(t, page.Truncated, "shadow truncation compares joined row count strictly to the limit")
}

func TestFederatedUserListNameDuplicatesAndOriginalTruncation(t *testing.T) {
	fixture := newFederatedUserListFixture(t)
	fixture.link("fed-a", "saml", "one", "alpha")
	fixture.link("fed-a", "saml", "two", "alpha")
	filters := []app.ListFilter{federatedFilter("name", "alpha")}

	page, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: filters})

	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a", "fed-a"}, federatedListIDs(page),
		"each SQL branch deduplicates internally, but the manager concatenates branches")
	limit := 1
	page, err = fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: filters, Limit: &limit})
	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a", "fed-a"}, federatedListIDs(page))
	assert.True(t, page.Truncated, "the original local flag prevents a final slice of concatenated rows")

	_, err = fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: filters, Marker: "missing-marker"})
	assert.EqualError(t, err, "Marker missing-marker could not be found.")
}

func TestFederatedUserListQueryOrderAndRemainingHints(t *testing.T) {
	fixture := newFederatedUserListFixture(t)
	fixture.link("fed-a", "saml", "one", "alpha")
	provider, name := federatedFilter("idp_id", "provider"), federatedFilter("name", "alpha")

	shadow, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{provider, name}})
	require.NoError(t, err)
	combined, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{name, provider}})

	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a"}, federatedListIDs(shadow))
	assert.Empty(t, combined.Users, "original federation hints remain unsatisfied on the name-first branch")

	_, err = fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
		provider, {Name: "enabled", Value: "t", Comparator: "contains", CaseSensitive: true},
	}})
	assert.EqualError(t, err, "argument of type 'bool' is not iterable")
}

func TestFederatedUserListDisplayNameDiffersFromLocalName(t *testing.T) {
	fixture := newFederatedUserListFixture(t)
	fixture.link("fed-a", "saml", "one", "alias")

	page, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{
		Filters: []app.ListFilter{federatedFilter("name", "alias")},
	})

	require.NoError(t, err)
	require.Len(t, page.Users, 1)
	assert.Equal(t, "fed-a", page.Users[0].ID)
	assert.Equal(t, "alpha", page.Users[0].Name, "a display-name match still renders the local name")

	page, err = fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
		{Name: "name", Value: "alp", Comparator: "contains", CaseSensitive: true},
	}})
	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a"}, federatedListIDs(page), "the shadow branch compares display name exactly")
}

func TestFederatedUserListRemainingHintCanMatchCustomExtra(t *testing.T) {
	fixture := newFederatedUserListFixture(t)
	fixture.link("fed-a", "saml", "one", "alpha")
	user, found := fixture.resources.GetUser("fed-a")
	require.True(t, found)
	user.Extra = domain.Attributes{"idp_id": "custom-provider"}
	require.True(t, fixture.resources.UpdateUser(user))

	page, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
		federatedFilter("name", "alpha"), federatedFilter("idp_id", "custom-provider"),
	}})

	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a"}, federatedListIDs(page),
		"the local result expands the custom extra while copied shadow hints find no association")
}

func TestFederatedUserListPasswordExpiryUsesBranchSpecificHints(t *testing.T) {
	fixture := newFederatedUserListFixture(t)
	fixture.link("fed-a", "saml", "one", "alpha")
	expiry := app.ListFilter{
		Name: "password_expires_at", Value: "gt:2030-01-01T00:00:00Z", Comparator: "equals",
	}

	_, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
		federatedFilter("idp_id", "provider"), expiry,
	}})

	assert.ErrorIs(t, err, app.ErrUnexpected,
		"a translated datetime left by shadow reaches the controller's case-insensitive string operations")
	page, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
		federatedFilter("idp_id", "missing-provider"), expiry,
	}})
	require.NoError(t, err)
	assert.Empty(t, page.Users, "the controller does not evaluate expiry against an empty result")

	page, err = fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
		federatedFilter("name", "alpha"), expiry,
	}})
	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a"}, federatedListIDs(page),
		"local consumes the original expiry hint while copied shadow rows remain unfiltered")

	expiry.CaseSensitive = true
	expiry.Comparator = "contains"
	page, err = fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
		federatedFilter("idp_id", "provider"), expiry,
	}})
	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a"}, federatedListIDs(page),
		"case-sensitive filtering ignores the translated unknown comparator")
}

func TestFederatedUserListBooleanExtraUsesPythonWhitespace(t *testing.T) {
	fixture := newFederatedUserListFixture(t)
	user, found := fixture.resources.GetUser("fed-a")
	require.True(t, found)
	user.Extra = domain.Attributes{"idp_id": false}
	require.True(t, fixture.resources.UpdateUser(user))

	page, err := fixture.service.ListUsers(fixture.admin, app.UserListRequest{Filters: []app.ListFilter{
		federatedFilter("name", "alpha"), federatedFilter("idp_id", "\x1cfalse\x1c"),
	}})

	require.NoError(t, err)
	assert.Equal(t, []string{"fed-a"}, federatedListIDs(page))
}

type federatedUserListFixture struct {
	t         *testing.T
	service   *app.Service
	resources *store.Resources
	admin     string
}

func newFederatedUserListFixture(t *testing.T) federatedUserListFixture {
	t.Helper()
	fixture, credentials := testIdentity()
	resources := store.NewResources()
	service, err := app.New(app.Bootstrap{Fixture: fixture, FixturePassword: credentials.Password},
		time.Hour, func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) },
		func() string { return "entropy" }, resources, store.New(), store.NewApplicationCredentials(), nil)
	require.NoError(t, err)
	token, err := service.IssueAdminToken(false)
	require.NoError(t, err)
	require.True(t, resources.CreateIdentityProvider(domain.IdentityProvider{ID: "provider", DomainID: app.DefaultDomainID}))
	for _, protocol := range []string{"saml", "oidc"} {
		require.True(t, resources.CreateProtocol(domain.FederationProtocol{ID: protocol, IdentityProviderID: "provider"}))
	}
	for _, user := range []domain.UserRecord{
		{ID: "fed-a", Name: "alpha", DomainID: app.DefaultDomainID, Enabled: true},
		{ID: "fed-b", Name: "beta", DomainID: app.DefaultDomainID, Enabled: true},
	} {
		require.True(t, resources.CreateUser(user))
	}
	return federatedUserListFixture{t: t, service: service, resources: resources, admin: token.ID}
}

func (f federatedUserListFixture) link(user, protocol, unique, display string) {
	f.t.Helper()
	require.True(f.t, f.resources.CreateUserFederatedAssociation(domain.UserFederatedAssociation{
		UserID: user, IdentityProviderID: "provider", ProtocolID: protocol, UniqueID: unique, DisplayName: display,
	}))
}

func federatedFilter(name, value string) app.ListFilter {
	return app.ListFilter{Name: name, Value: value, Comparator: "equals", CaseSensitive: true}
}

func federatedListIDs(page app.UserPage) []string {
	ids := []string{}
	for _, user := range page.Users {
		ids = append(ids, user.ID)
	}
	return ids
}
