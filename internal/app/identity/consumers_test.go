package identity_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (s *grantSuite) TestConsumerGeneratedKeysRedactionAndDetachedExtras() {
	nested := map[string]any{"items": []any{"original", nil, true}}
	created, err := s.service.CreateConsumer(s.admin, map[string]any{
		"id": "client-id", "secret": "client-secret", "description": nil,
		"extra": map[string]any{"discarded": true}, "label": nested,
	}, nil)
	s.Require().NoError(err)
	s.Regexp(`^[0-9a-f]{12}4[0-9a-f]{3}[89ab][0-9a-f]{15}$`, created.ID)
	s.Regexp(`^[0-9a-f]{12}4[0-9a-f]{3}[89ab][0-9a-f]{15}$`, created.Secret)
	s.NotEqual(created.ID, created.Secret)
	s.Nil(created.Description)
	s.NotContains(created.Extra, "extra")
	nested["items"].([]any)[0] = "caller"
	created.Extra["label"].(map[string]any)["items"].([]any)[0] = "response"
	read, err := s.service.GetConsumer(s.admin, created.ID)
	s.Require().NoError(err)
	s.Empty(read.Secret)
	s.Equal("original", read.Extra["label"].(map[string]any)["items"].([]any)[0])
	listed, err := s.service.ListConsumers(s.admin)
	s.Require().NoError(err)
	s.Equal([]domain.Consumer{read}, listed)
	stored, found := s.resources.GetConsumer(created.ID)
	s.Require().True(found)
	s.Equal(created.Secret, stored.Secret)
	patched, err := s.service.UpdateConsumer(s.admin, created.ID, map[string]any{
		"id": nil, "description": "changed", "label": map[string]any{"replacement": true},
		"note": nil, "extra": map[string]any{"discarded": true},
	}, nil)
	s.Require().NoError(err)
	s.Equal(created.ID, patched.ID)
	s.Empty(patched.Secret)
	s.Equal("changed", *patched.Description)
	s.Equal(map[string]any{"replacement": true}, patched.Extra["label"])
	s.Contains(patched.Extra, "note")
	s.NotContains(patched.Extra, "extra")
	current, found := s.resources.GetConsumer(created.ID)
	s.Require().True(found)
	s.Equal(created.Secret, current.Secret)
	s.service.Reset()
	s.Empty(s.resources.ListConsumers())
}

func (s *grantSuite) TestConsumerCallbackLookupAndUnicodeStorageBounds() {
	description := strings.Repeat("界", 64)
	created, err := s.service.CreateConsumer(s.admin, map[string]any{"description": description}, nil)
	s.Require().NoError(err)
	s.Equal(description, *created.Description)
	tooLong := description + "界"
	_, err = s.service.UpdateConsumer(s.admin, created.ID, map[string]any{
		"description": tooLong, "annotation": "must not commit",
	}, nil)
	s.EqualError(err, "String length exceeded. The length of string '"+tooLong+
		"' exceeds the limit of column description(CHAR(64)).")
	current, err := s.service.GetConsumer(s.admin, created.ID)
	s.Require().NoError(err)
	s.Equal(description, *current.Description)
	s.NotContains(current.Extra, "annotation")
	_, err = s.service.UpdateConsumer(s.admin, "missing", map[string]any{"description": tooLong}, nil)
	s.EqualError(err, "Consumer not found")
	_, err = s.service.UpdateConsumer(s.admin, "missing", map[string]any{"id": []any{"different"}}, nil)
	s.EqualError(err, "Cannot change ID")
	rejected := errors.New("schema rejected before lookup")
	_, err = s.service.UpdateConsumer(s.admin, "missing", nil, func() error { return rejected })
	s.ErrorIs(err, rejected)
	// A failed create's oversized description must not publish a second record.
	_, err = s.service.CreateConsumer(s.admin, map[string]any{"description": tooLong}, nil)
	s.ErrorIs(err, app.ErrValidation)
	listed, err := s.service.ListConsumers(s.admin)
	s.Require().NoError(err)
	s.Len(listed, 1)
	cleared, err := s.service.UpdateConsumer(s.admin, created.ID, map[string]any{"description": nil}, nil)
	s.Require().NoError(err)
	s.Nil(cleared.Description)
	s.Require().NoError(s.service.DeleteConsumer(s.admin, created.ID))
	s.EqualError(s.service.DeleteConsumer(s.admin, created.ID), "Consumer not found")
}

func (s *grantSuite) TestConsumerPoliciesUseSystemProjectDomainAndUnscopedTokens() {
	user := s.createUser("consumer-reader", app.DefaultDomainID)
	project := s.createProject("consumer-project", app.DefaultDomainID)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		ProjectID: project, UserID: user, RoleID: app.MemberRoleID,
	}))
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		System: true, UserID: user, RoleID: app.ReaderRoleID,
	}))
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		DomainID: app.DefaultDomainID, UserID: user, RoleID: app.AdminRoleID,
	}))
	reader, err := s.authenticate(user, domain.Scope{System: true})
	s.Require().NoError(err)
	member, err := s.authenticate(user, domain.Scope{Project: domain.Selector{ID: project}})
	s.Require().NoError(err)
	domainAdmin, err := s.authenticate(user, domain.Scope{Domain: domain.Selector{ID: app.DefaultDomainID}})
	s.Require().NoError(err)
	unscoped, err := s.authenticate(user, domain.Scope{})
	s.Require().NoError(err)
	system, err := s.service.IssueAdminToken(true)
	s.Require().NoError(err)
	created, err := s.service.CreateConsumer(system.ID, map[string]any{}, nil)
	s.Require().NoError(err)
	read, err := s.service.GetConsumer(reader.ID, created.ID)
	s.Require().NoError(err)
	s.Empty(read.Secret)
	_, err = s.service.GetConsumer(reader.ID, "missing")
	s.ErrorIs(err, app.ErrNotFound)
	listed, err := s.service.ListConsumers(reader.ID)
	s.Require().NoError(err)
	s.Equal([]domain.Consumer{read}, listed)
	for _, token := range []string{member.ID, domainAdmin.ID, unscoped.ID} {
		_, err = s.service.GetConsumer(token, "missing")
		s.ErrorIs(err, app.ErrForbidden)
		_, err = s.service.ListConsumers(token)
		s.ErrorIs(err, app.ErrForbidden)
		checked := false
		_, err = s.service.CreateConsumer(token, nil, func() error { checked = true; return nil })
		s.ErrorIs(err, app.ErrForbidden)
		s.False(checked)
	}
	_, err = s.service.UpdateConsumer(reader.ID, created.ID, map[string]any{"description": "forbidden"}, nil)
	s.ErrorIs(err, app.ErrForbidden)
	s.ErrorIs(s.service.DeleteConsumer(reader.ID, created.ID), app.ErrForbidden)
	s.Require().NoError(s.service.DeleteConsumer(system.ID, created.ID))
}

func TestConsumerEntropyFailureDoesNotPublishPartialState(t *testing.T) {
	fixture, credentials := testIdentity()
	resources := store.NewResources()
	service, err := app.New(app.Bootstrap{
		AdminPassword: bootstrapAdminPassword, Fixture: fixture, FixturePassword: credentials.Password,
	}, time.Hour, time.Now, func() string { return "entropy" },
		resources, store.New(), store.NewApplicationCredentials(), bytes.NewReader(make([]byte, 16)))
	require.NoError(t, err)
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)
	_, err = service.CreateConsumer(admin.ID, map[string]any{}, nil)
	assert.ErrorIs(t, err, app.ErrResourceGeneration)
	assert.Empty(t, resources.ListConsumers())
}
