package identity_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// Keystone bootstrap implies reader from member, and token and application
// credential roles include implied roles.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/cmd/bootstrap.py#L182-L199
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L704-L739
func TestRoleImplicationsExpandTokenAndApplicationCredentialRoles(t *testing.T) {
	f := newCredentialFixture(t, sequentialBytes(512))
	reader := domain.Role{ID: "reader-id", Name: "reader"}
	f.service.WithRoleImplications(domain.RoleImplications{f.fixture.Role.ID: {reader}})
	owned := []domain.Role{f.fixture.Role, reader}

	token, err := f.service.GetToken(f.password.ID, f.password.ID, false)
	require.NoError(t, err)
	defaulted, _, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "default"})
	require.NoError(t, err)
	byMember, _, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "member", Roles: []domain.Selector{{Name: "member"}}})
	require.NoError(t, err)
	readerOnly, secret, err := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "reader", Roles: []domain.Selector{{ID: reader.ID}}})
	require.NoError(t, err)
	delegated, err := f.service.AuthenticateApplicationCredential(
		domain.ApplicationCredentialAuth{ID: readerOnly.ID, Secret: secret})
	require.NoError(t, err)
	_, _, unassigned := f.service.CreateApplicationCredential(f.password.ID, f.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "unassigned", Roles: []domain.Selector{{ID: "admin-id"}}})

	assert.Equal(t, owned, token.Roles)
	assert.Equal(t, owned, defaulted.Roles)
	assert.Equal(t, owned, byMember.Roles)
	assert.Equal(t, []domain.Role{reader}, readerOnly.Roles)
	assert.Equal(t, []domain.Role{reader}, delegated.Roles)
	assert.ErrorIs(t, unassigned, app.ErrInvalidApplicationCredential)
}

func TestRoleImplicationsAreTransitiveAndDeduplicated(t *testing.T) {
	admin := domain.Role{ID: "admin", Name: "admin"}
	manager := domain.Role{ID: "manager", Name: "manager"}
	member := domain.Role{ID: "member", Name: "member"}
	reader := domain.Role{ID: "reader", Name: "reader"}
	implications := domain.RoleImplications{
		admin.ID:   {manager},
		manager.ID: {member},
		member.ID:  {reader},
	}

	effective := implications.Effective(admin, reader)

	assert.Equal(t, []domain.Role{admin, reader, manager, member}, effective)
}
