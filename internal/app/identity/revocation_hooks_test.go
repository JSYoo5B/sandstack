package identity_test

import (
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249:
// revoke/core.py listeners, identity/core.py mutation notifications,
// trust/core.py explicit recursion, resource/core.py domain cleanup ordering,
// and token/provider.py audit and chain revocation selectors.
func revocationHookFixture(t *testing.T) *grantSuite {
	t.Helper()
	f := new(grantSuite)
	f.SetT(t)
	f.SetupTest()
	return f
}

func hookEvents(t *testing.T, service *app.Service, caller string) []domain.RevocationEvent {
	t.Helper()
	events, err := service.ListRevocationEvents(caller, func() (string, error) { return "", nil })
	require.NoError(t, err)
	return events
}

// Native events describe mutations, even when no token was ever issued for
// the selected user. Repeated explicit revocations remain separate events.
func TestRevocationHooksUserChangesWithoutIssuedTokens(t *testing.T) {
	f := revocationHookFixture(t)
	user := f.createUser("event-user", app.DefaultDomainID)
	for _, body := range []map[string]any{
		{"description": "no event"}, {"enabled": true}, {"enabled": nil}, {"password": nil},
	} {
		_, err := f.service.UpdateUser(f.admin, user, map[string]any{"user": body})
		require.NoError(t, err)
	}
	assert.Empty(t, hookEvents(t, f.service, f.admin))

	for _, body := range []map[string]any{
		{"password": grantPassword}, {"enabled": false}, {"enabled": true},
	} {
		_, err := f.service.UpdateUser(f.admin, user, map[string]any{"user": body})
		require.NoError(t, err)
	}
	require.NoError(t, f.service.ChangePassword(user, grantPassword, grantPassword))
	require.NoError(t, f.service.RevokeUserTokens(f.admin, user))
	require.NoError(t, f.service.RevokeUserTokens(f.admin, user))
	require.NoError(t, f.service.DeleteUser(f.admin, user))

	events := hookEvents(t, f.service, f.admin)
	require.Len(t, events, 7)
	for _, event := range events {
		require.NotNil(t, event.UserID)
		assert.Equal(t, user, *event.UserID)
		assert.Equal(t, event.RevokedAt, event.IssuedBefore)
	}
}

func TestRevocationHooksGroupsUseNativeGrantCondition(t *testing.T) {
	f := revocationHookFixture(t)
	user := f.createUser("group-event-user", app.DefaultDomainID)
	group := f.createGroup("ungranted", app.DefaultDomainID)
	require.NoError(t, f.service.AddGroupMember(f.admin, group, user))
	assert.Empty(t, hookEvents(t, f.service, f.admin))
	require.NoError(t, f.service.RemoveGroupMember(f.admin, group, user))
	require.NoError(t, f.service.AddGroupMember(f.admin, group, user))
	require.NoError(t, f.service.DeleteGroup(f.admin, group))
	require.Len(t, hookEvents(t, f.service, f.admin), 1)

	group = f.createGroup("granted", app.DefaultDomainID)
	require.NoError(t, f.service.AddGroupMember(f.admin, group, user))
	require.NoError(t, f.service.CreateGrant(f.admin, app.Grant{
		GroupID: group, ProjectID: "project-id", RoleID: app.MemberRoleID,
	}))
	assert.Len(t, hookEvents(t, f.service, f.admin), 1, "creating a grant is not an event")
	require.NoError(t, f.service.DeleteGroup(f.admin, group))
	events := hookEvents(t, f.service, f.admin)
	require.Len(t, events, 2)
	assert.Equal(t, user, *events[1].UserID)
}

func TestRevocationHooksTokenAuditAndCascadeAreSeparate(t *testing.T) {
	f := revocationHookFixture(t)
	_, login := testIdentity()
	for _, cascade := range []bool{false, true} {
		subject, err := f.service.Authenticate(login)
		require.NoError(t, err)
		require.NoError(t, revokeToken(f.service, f.admin, subject.ID, false, cascade))
	}
	events := hookEvents(t, f.service, f.admin)
	require.Len(t, events, 3)
	require.NotNil(t, events[0].AuditID)
	require.NotNil(t, events[1].AuditID)
	require.NotNil(t, events[2].AuditChainID)
	assert.Equal(t, *events[1].AuditID, *events[2].AuditChainID)
	assert.Nil(t, events[0].AuditChainID)
}

func TestRevocationHooksProjectConsumerAndTrustDeletion(t *testing.T) {
	f := revocationHookFixture(t)
	project := f.createProject("delete-event", app.DefaultDomainID)
	require.NoError(t, f.service.DeleteProject(f.admin, project))
	consumer, err := f.service.CreateConsumer(f.admin, map[string]any{}, nil)
	require.NoError(t, err)
	require.NoError(t, f.service.DeleteConsumer(f.admin, consumer.ID))
	events := hookEvents(t, f.service, f.admin)
	require.Len(t, events, 2)
	assert.Equal(t, project, *events[0].ProjectID)
	assert.Equal(t, consumer.ID, *events[1].ConsumerID)

	trusts := new(trustSuite)
	trusts.SetT(t)
	trusts.SetupTest()
	trust := trusts.createTrust(nil)
	require.NoError(t, trusts.service.DeleteTrust(trusts.trustor, trust.ID))
	events = hookEvents(t, trusts.service, trusts.admin)
	require.Len(t, events, 1)
	assert.Equal(t, trust.ID, *events[0].TrustID)
}

func TestRevocationHooksDoNotInferEventsFromCredentialOrGrantRemoval(t *testing.T) {
	f := revocationHookFixture(t)
	fixture, login := testIdentity()
	owner, err := f.service.Authenticate(login)
	require.NoError(t, err)
	credential, _, err := f.service.CreateApplicationCredential(owner.ID, fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "no-event"})
	require.NoError(t, err)
	require.NoError(t, f.service.DeleteApplicationCredential(owner.ID, fixture.User.ID, credential.ID))
	require.NoError(t, f.service.RevokeGrant(f.admin, app.Grant{
		UserID: fixture.User.ID, ProjectID: fixture.Project.ID, RoleID: app.MemberRoleID,
	}))
	consumer, err := f.service.CreateConsumer(f.admin, map[string]any{}, nil)
	require.NoError(t, err)
	require.True(t, f.resources.CreateOAuth1RequestToken(domain.OAuth1RequestToken{
		ID: "request-without-event", ConsumerID: consumer.ID, UserID: app.AdminUserID,
	}))
	_, created := f.resources.ExchangeOAuth1RequestToken("request-without-event", domain.OAuth1AccessToken{
		ID: "access-without-event",
	})
	require.True(t, created)
	require.NoError(t, f.service.DeleteOAuth1AccessToken(f.admin, app.AdminUserID, "access-without-event"))
	assert.Empty(t, hookEvents(t, f.service, f.admin))
}

func TestRevocationHooksUserCleanupDoesNotEmitTrustEvents(t *testing.T) {
	f := new(trustSuite)
	f.SetT(t)
	f.SetupTest()
	trust := f.createTrust(nil)
	require.NoError(t, f.service.DeleteUser(f.admin, f.trustee))
	events := hookEvents(t, f.service, f.admin)
	require.Len(t, events, 1)
	assert.Equal(t, f.trustee, *events[0].UserID)
	assert.Nil(t, events[0].TrustID)
	_, err := f.service.GetTrust(f.trustor, trust.ID)
	assert.Error(t, err)
}

func TestRevocationHooksDomainCleanupExcludesRemovedProjectGrants(t *testing.T) {
	f := revocationHookFixture(t)
	domainID := f.createDomain("event-domain")
	project := f.createProject("event-project", domainID)
	user := f.createUser("event-user", domainID)
	group := f.createGroup("event-group", domainID)
	require.NoError(t, f.service.AddGroupMember(f.admin, group, user))
	require.NoError(t, f.service.CreateGrant(f.admin, app.Grant{
		GroupID: group, ProjectID: project, RoleID: app.MemberRoleID,
	}))
	_, err := f.service.UpdateDomain(f.admin, domainID, map[string]any{"domain": map[string]any{"enabled": false}})
	require.NoError(t, err)
	assert.Empty(t, hookEvents(t, f.service, f.admin), "domain disable itself emits no event")
	require.NoError(t, f.service.DeleteDomain(f.admin, domainID))
	events := hookEvents(t, f.service, f.admin)
	require.Len(t, events, 3, "project grants disappear before group cleanup")
	assert.Equal(t, project, *events[0].ProjectID)
	assert.Equal(t, user, *events[1].UserID)
	assert.Equal(t, domainID, *events[2].ProjectID)
}

func TestRevocationHooksDomainCleanupPreservesSeparateGroupAndUserEvents(t *testing.T) {
	f := revocationHookFixture(t)
	domainID := f.createDomain("granted-event-domain")
	user := f.createUser("event-user", domainID)
	group := f.createGroup("event-group", domainID)
	require.NoError(t, f.service.AddGroupMember(f.admin, group, user))
	require.NoError(t, f.service.CreateGrant(f.admin, app.Grant{
		GroupID: group, DomainID: domainID, RoleID: app.MemberRoleID,
	}))
	_, err := f.service.UpdateDomain(f.admin, domainID,
		map[string]any{"domain": map[string]any{"enabled": false}})
	require.NoError(t, err)

	require.NoError(t, f.service.DeleteDomain(f.admin, domainID))
	events := hookEvents(t, f.service, f.admin)
	require.Len(t, events, 3)
	assert.Equal(t, user, *events[0].UserID, "group deletion event")
	assert.Equal(t, user, *events[1].UserID, "user deletion event is not deduplicated")
	assert.Equal(t, domainID, *events[2].ProjectID)
}

func TestRevocationHooksExplicitTrustCascadeEmitsEachTrust(t *testing.T) {
	f := revocationHookFixture(t)
	first := f.createUser("first-trustee", app.DefaultDomainID)
	second := f.createUser("second-trustee", app.DefaultDomainID)
	require.True(t, f.resources.CreateTrust(domain.TrustRecord{
		ID: "parent", TrustorUserID: app.AdminUserID, TrusteeUserID: first,
		ProjectID: app.AdminProjectID, RedelegationCount: 3,
	}))
	require.True(t, f.resources.CreateTrust(domain.TrustRecord{
		ID: "child", TrustorUserID: app.AdminUserID, TrusteeUserID: second,
		ProjectID: app.AdminProjectID, RedelegatedTrustID: "parent", RedelegationCount: 2,
	}))

	require.NoError(t, f.service.DeleteTrust(f.admin, "parent"))
	events := hookEvents(t, f.service, f.admin)
	require.Len(t, events, 2)
	assert.Equal(t, "child", *events[0].TrustID)
	assert.Equal(t, "parent", *events[1].TrustID)
}
