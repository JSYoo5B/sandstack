package identity_test

import (
	"encoding/json"
	"errors"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *CatalogSuite) TestDomainConfigReplacementMergeSensitivityAndDetachedJSON() {
	owner := s.fixture.User.Domain.ID
	supplied := map[string]any{
		"ldap": map[string]any{
			"url": map[string]any{"nested": []any{"original", nil, true}}, "password": "private-value",
		},
	}
	created, err := s.service.CreateDomainConfig(s.admin, owner, supplied, nil)
	s.Require().NoError(err)
	s.True(created.Created)
	s.NotContains(created.Config["ldap"], "password")
	supplied["ldap"].(map[string]any)["url"].(map[string]any)["nested"].([]any)[0] = "caller"
	created.Config["ldap"].(map[string]any)["url"].(map[string]any)["nested"].([]any)[0] = "response"
	read, err := s.service.GetDomainConfig(s.admin, owner, "ldap", "url")
	s.Require().NoError(err)
	s.Equal(map[string]any{"url": map[string]any{"nested": []any{"original", nil, true}}}, read)
	_, err = s.service.GetDomainConfig(s.admin, owner, "ldap", "password")
	s.ErrorIs(err, app.ErrNotFound)
	merged, err := s.service.UpdateDomainConfig(s.admin, owner, "", "", map[string]any{
		"identity": map[string]any{"list_limit": nil},
	}, nil)
	s.Require().NoError(err)
	s.Contains(merged, "ldap")
	s.Equal(map[string]any{"list_limit": nil}, merged["identity"])
	_, err = s.service.UpdateDomainConfig(s.admin, owner, "identity", "driver", map[string]any{"driver": "ldap"}, nil)
	s.ErrorIs(err, app.ErrNotFound)
	// Full PATCH may add an option; targeted PATCH requires it already to exist.
	_, err = s.service.UpdateDomainConfig(s.admin, owner, "", "", map[string]any{
		"identity": map[string]any{"driver": "ldap"},
	}, nil)
	s.Require().NoError(err)
	_, err = s.service.UpdateDomainConfig(s.admin, owner, "identity", "driver", map[string]any{"driver": "sql"}, nil)
	s.Require().NoError(err)
	_, err = s.service.CreateDomainConfig(s.admin, owner, map[string]any{
		"identity": map[string]any{"driver": "partial"}, "ldap": map[string]any{"unknown": "invalid"},
	}, nil)
	s.ErrorIs(err, app.ErrForbidden)
	unchanged, err := s.service.GetDomainConfig(s.admin, owner, "identity", "driver")
	s.Require().NoError(err)
	s.Equal(map[string]any{"driver": "sql"}, unchanged)
	replacement, err := s.service.CreateDomainConfig(s.admin, owner, map[string]any{
		"identity": map[string]any{"driver": "sql"},
	}, nil)
	s.Require().NoError(err)
	s.False(replacement.Created)
	s.Equal(map[string]any{"identity": map[string]any{"driver": "sql"}}, replacement.Config)
	_, err = s.service.GetDomainConfig(s.admin, owner, "ldap", "")
	s.ErrorIs(err, app.ErrNotFound)
}

func (s *CatalogSuite) TestDomainConfigSensitiveOnlyPatchPersistsDespiteReadFailureAndFalseyDelete() {
	owner := s.fixture.User.Domain.ID
	created, err := s.service.CreateDomainConfig(s.admin, owner, map[string]any{
		"ldap": map[string]any{"password": "first"},
	}, nil)
	s.Require().NoError(err)
	s.True(created.Created)
	s.Empty(created.Config)
	_, err = s.service.UpdateDomainConfig(s.admin, owner, "ldap", "password", map[string]any{"password": "second"}, nil)
	s.ErrorIs(err, app.ErrNotFound)
	// The preceding PATCH mutated the secret even though its response lookup failed.
	s.Require().NoError(s.service.DeleteDomainConfig(s.admin, owner, "ldap", "password"))
	_, err = s.service.UpdateDomainConfig(s.admin, owner, "ldap", "password", map[string]any{"password": "third"}, nil)
	s.ErrorIs(err, app.ErrNotFound)
	for _, value := range []any{nil, false, 0, "", []any{}, map[string]any{}} {
		_, err = s.service.CreateDomainConfig(s.admin, owner, map[string]any{
			"ldap": map[string]any{"page_size": value},
		}, nil)
		s.Require().NoError(err)
		s.ErrorIs(s.service.DeleteDomainConfig(s.admin, owner, "ldap", "page_size"), app.ErrNotFound)
		read, err := s.service.GetDomainConfig(s.admin, owner, "ldap", "page_size")
		s.Require().NoError(err)
		s.Equal(value, read["page_size"])
	}
	s.Require().NoError(s.service.DeleteDomainConfig(s.admin, owner, "", ""))
	s.Require().NoError(s.service.DeleteDomainConfig(s.admin, owner, "", ""))
}

func (s *CatalogSuite) TestDomainConfigValidationPrecedenceAndPinnedDefaults() {
	owner := s.fixture.User.Domain.ID
	rejected := errors.New("body rejected")
	check := func() error { return rejected }
	_, err := s.service.CreateDomainConfig(s.member, "missing", true, check)
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.CreateDomainConfig(s.admin, "missing", true, check)
	s.ErrorIs(err, app.ErrNotFound)
	_, err = s.service.CreateDomainConfig(s.admin, owner, true, check)
	s.ErrorIs(err, rejected)
	for _, value := range []any{nil, false, 0, "", []any{}, map[string]any{}} {
		_, err = s.service.CreateDomainConfig(s.admin, owner, value, nil)
		s.EqualError(err, "Invalid domain specific configuration: No options specified.")
	}
	_, err = s.service.CreateDomainConfig(s.admin, owner, []any{"ldap"}, nil)
	s.EqualError(err, "list indices must be integers or slices, not str")
	for _, test := range []struct {
		value   any
		message string
	}{
		{true, "'bool' object is not iterable"},
		{json.Number("1"), "'int' object is not iterable"},
		{json.Number("1.0"), "'float' object is not iterable"},
		{"ldap", "string indices must be integers, not 'str'"},
		{[]any{nil}, "list indices must be integers or slices, not NoneType"},
	} {
		_, err = s.service.CreateDomainConfig(s.admin, owner, test.value, nil)
		s.ErrorIs(err, app.ErrValidation)
		s.EqualError(err, test.message)
	}
	for _, value := range []any{json.Number("-0"), json.Number("0e0"), json.Number("0.00")} {
		_, err = s.service.CreateDomainConfig(s.admin, owner, value, nil)
		s.EqualError(err, "Invalid domain specific configuration: No options specified.")
	}
	_, err = s.service.CreateDomainConfig(s.admin, owner, []any{0}, nil)
	s.EqualError(err, "Invalid domain specific configuration: "+
		"The value of group 0 specified in the config should be a dictionary of options.")
	_, err = s.service.CreateDomainConfig(s.admin, owner, []any{1}, nil)
	s.ErrorIs(err, app.ErrUnexpected)
	_, err = s.service.GetDomainConfig(s.admin, "missing", "unsupported", "")
	s.EqualError(err, "Invalid domain specific configuration: "+
		"Group unsupported is not supported for domain specific configurations.")
	_, err = s.service.GetDomainConfig(s.admin, "missing", "", "")
	s.EqualError(err, "Could not find any options in domain configuration for domain missing.")
	defaults, err := s.service.GetDomainConfigDefault(s.admin, "", "")
	s.Require().NoError(err)
	s.Len(defaults["ldap"], 49)
	s.Equal(map[string]any{"driver": "sql", "list_limit": nil}, defaults["identity"])
	ldap := defaults["ldap"].(map[string]any)
	s.Equal("True", ldap["user_enabled_default"])
	s.Equal(0.1, ldap["pool_retry_delay"])
	s.Nil(ldap["debug_level"])
	s.NotContains(ldap, "password")
	ldap["user_attribute_ignore"].([]any)[0] = "caller"
	option, err := s.service.GetDomainConfigDefault(s.admin, "ldap", "user_attribute_ignore")
	s.Require().NoError(err)
	s.Equal([]any{"default_project_id"}, option["user_attribute_ignore"])
	_, err = s.service.GetDomainConfigDefault(s.admin, "ldap", "password")
	s.ErrorIs(err, app.ErrForbidden)
}

func (s *grantSuite) TestDomainConfigSystemReaderAndPublicSecurityDefaults() {
	user := s.createUser("configuration-reader", app.DefaultDomainID)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		System: true, UserID: user, RoleID: app.ReaderRoleID,
	}))
	reader, err := s.authenticate(user, domain.Scope{System: true})
	s.Require().NoError(err)
	_, err = s.service.CreateDomainConfig(s.admin, app.DefaultDomainID, map[string]any{
		"identity": map[string]any{"driver": "sql"},
	}, nil)
	s.Require().NoError(err)
	_, err = s.service.GetDomainConfig(reader.ID, app.DefaultDomainID, "", "")
	s.Require().NoError(err)
	_, err = s.service.GetDomainConfigDefault(reader.ID, "identity", "driver")
	s.Require().NoError(err)
	s.ErrorIs(s.service.DeleteDomainConfig(reader.ID, app.DefaultDomainID, "", ""), app.ErrForbidden)
	s.Require().NoError(s.service.CreateGrant(s.admin, app.Grant{
		DomainID: app.DefaultDomainID, UserID: user, RoleID: app.AdminRoleID,
	}))
	domainAdmin, err := s.authenticate(user, domain.Scope{Domain: domain.Selector{ID: app.DefaultDomainID}})
	s.Require().NoError(err)
	_, err = s.service.GetDomainConfig(domainAdmin.ID, app.DefaultDomainID, "", "")
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.CreateDomainConfig(domainAdmin.ID, app.DefaultDomainID, map[string]any{
		"identity": map[string]any{"driver": "sql"},
	}, nil)
	s.ErrorIs(err, app.ErrForbidden)
	unscoped, err := s.authenticate(user, domain.Scope{})
	s.Require().NoError(err)
	security, err := s.service.GetDomainConfig(unscoped.ID, app.DefaultDomainID, "security_compliance", "")
	s.Require().NoError(err)
	s.Equal(map[string]any{"security_compliance": map[string]any{
		"password_regex": nil, "password_regex_description": nil,
	}}, security)
	_, err = s.service.GetDomainConfig(unscoped.ID, app.DefaultDomainID, "", "")
	s.ErrorIs(err, app.ErrForbidden)
	_, err = s.service.GetDomainConfig(unscoped.ID, "missing", "security_compliance", "")
	s.ErrorIs(err, app.ErrForbidden)
}
