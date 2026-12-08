package identity_test

import (
	"errors"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func mappingBody(version, remoteType string) map[string]any {
	return map[string]any{
		"schema_version": version,
		"rules": []any{map[string]any{
			"local": []any{map[string]any{"user": map[string]any{"name": "{0}"}}},
			"remote": []any{map[string]any{
				"type": remoteType, "any_one_of": []any{"literal +% value", "other"},
			}},
		}},
	}
}

func (s *CatalogSuite) TestMappingPathIDReplacementAndDetachedRuleTrees() {
	const id = "caller: mapping +% value"
	body := mappingBody("3.0", "HTTP_REMOTE_USER")
	body["id"], body["ignored"] = "body-id", map[string]any{"extra": true}
	created, err := s.service.CreateMapping(s.admin, id, body, nil)
	s.Require().NoError(err)
	s.Equal(id, created.ID)
	s.Equal("3.0", created.SchemaVersion)
	expected := created.Clone()
	supplied := body["rules"].([]any)[0].(map[string]any)["remote"].([]any)[0].(map[string]any)
	supplied["any_one_of"].([]any)[0] = "caller mutation"
	created.Rules[0].(map[string]any)["local"].([]any)[0].(map[string]any)["user"] = nil
	current, err := s.service.GetMapping(s.admin, id)
	s.Require().NoError(err)
	s.Equal(expected, current)
	replacement := mappingBody("1.0", "HTTP_REPLACEMENT")
	updated, err := s.service.UpdateMapping(s.admin, id, replacement, nil)
	s.Require().NoError(err)
	s.Equal("1.0", updated.SchemaVersion)
	s.NotEqual(expected.Rules, updated.Rules)
	s.Require().Len(updated.Rules, 1)
	s.Equal("HTTP_REPLACEMENT", updated.Rules[0].(map[string]any)["remote"].([]any)[0].(map[string]any)["type"])
	s.Equal("HTTP_REMOTE_USER", expected.Rules[0].(map[string]any)["remote"].([]any)[0].(map[string]any)["type"])
	listed, err := s.service.ListMappings(s.admin)
	s.Require().NoError(err)
	s.Equal([]domain.Mapping{updated}, listed)
	listed[0].Rules[0].(map[string]any)["remote"] = nil
	current, err = s.service.GetMapping(s.admin, id)
	s.Require().NoError(err)
	s.Equal(updated, current)
	s.Require().NoError(s.service.DeleteMapping(s.admin, id))
	_, err = s.service.GetMapping(s.admin, id)
	s.EqualError(err, "Could not find mapping: "+id+".")
}

func (s *CatalogSuite) TestMappingValidationPrecedesConflictAndLookupWhileStorageBoundsFollowLookup() {
	id := strings.Repeat("界", 64)
	created, err := s.service.CreateMapping(s.admin, id, mappingBody("1.0", "HTTP_USER"), nil)
	s.Require().NoError(err)
	s.Equal(id, created.ID)
	rejected := errors.New("mapping rules rejected")
	checked := false
	check := func() error { checked = true; return rejected }
	_, err = s.service.CreateMapping(s.member, id, nil, check)
	s.ErrorIs(err, app.ErrForbidden)
	s.False(checked)
	_, err = s.service.CreateMapping(s.admin, id, nil, check)
	s.ErrorIs(err, rejected)
	_, err = s.service.CreateMapping(s.admin, id, mappingBody("1.0", "HTTP_USER"), nil)
	s.ErrorIs(err, app.ErrConflict)
	_, err = s.service.UpdateMapping(s.admin, "missing", nil, check)
	s.ErrorIs(err, rejected)
	tooLong := id + "界"
	_, err = s.service.CreateMapping(s.admin, tooLong, mappingBody("1.0", "HTTP_USER"), nil)
	s.EqualError(err, "String length exceeded. The length of string '"+tooLong+
		"' exceeds the limit of column id(CHAR(64)).")
	_, err = s.service.UpdateMapping(s.admin, tooLong, mappingBody("1.0", "HTTP_USER"), nil)
	s.EqualError(err, "Could not find mapping: "+tooLong+".")
	_, err = s.service.UpdateMapping(s.admin, id, mappingBody("2.0", "partial"), check)
	s.ErrorIs(err, rejected)
	current, err := s.service.GetMapping(s.admin, id)
	s.Require().NoError(err)
	s.Equal(created, current)
}

func (s *grantSuite) TestMappingPoliciesAndResetUseStoredState() {
	system, err := s.service.IssueAdminToken(true)
	s.Require().NoError(err)
	created, err := s.service.CreateMapping(system.ID, "mapping", mappingBody("1.0", "HTTP_USER"), nil)
	s.Require().NoError(err)
	user := s.createUser("mapping-reader", app.DefaultDomainID)
	project := s.createProject("mapping-project", app.DefaultDomainID)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		System: true, UserID: user, RoleID: app.ReaderRoleID,
	}))
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		ProjectID: project, UserID: user, RoleID: app.MemberRoleID,
	}))
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		DomainID: app.DefaultDomainID, UserID: user, RoleID: app.AdminRoleID,
	}))
	reader, err := s.authenticate(user, domain.Scope{System: true})
	s.Require().NoError(err)
	read, err := s.service.GetMapping(reader.ID, created.ID)
	s.Require().NoError(err)
	s.Equal(created, read)
	listed, err := s.service.ListMappings(reader.ID)
	s.Require().NoError(err)
	s.Equal([]domain.Mapping{created}, listed)
	_, err = s.service.GetMapping(reader.ID, "missing")
	s.ErrorIs(err, app.ErrNotFound)
	_, err = s.service.UpdateMapping(reader.ID, created.ID, mappingBody("1.0", "HTTP_USER"), nil)
	s.ErrorIs(err, app.ErrForbidden)
	member, err := s.authenticate(user, domain.Scope{Project: domain.Selector{ID: project}})
	s.Require().NoError(err)
	domainAdmin, err := s.authenticate(user, domain.Scope{Domain: domain.Selector{ID: app.DefaultDomainID}})
	s.Require().NoError(err)
	unscoped, err := s.authenticate(user, domain.Scope{})
	s.Require().NoError(err)
	for _, actor := range []string{member.ID, domainAdmin.ID, unscoped.ID} {
		_, err = s.service.GetMapping(actor, "missing")
		s.ErrorIs(err, app.ErrForbidden)
		_, err = s.service.ListMappings(actor)
		s.ErrorIs(err, app.ErrForbidden)
		s.ErrorIs(s.service.DeleteMapping(actor, created.ID), app.ErrForbidden)
	}
	s.service.Reset()
	s.Empty(s.resources.ListMappings())
}
