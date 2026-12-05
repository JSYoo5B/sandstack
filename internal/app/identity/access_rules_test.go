package identity_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var serversRule = domain.AccessRule{Service: "compute", Path: "/v2.1/servers", Method: "GET"}

func (s *credentialSuite) createWithRules(token, userID, name string, rules ...domain.AccessRule) domain.ApplicationCredential {
	created, _, err := s.service.CreateApplicationCredential(token, userID, domain.ApplicationCredentialRequest{
		Name: name, AccessRules: rules,
	})
	s.Require().NoError(err)
	return created
}

func (s *credentialSuite) TestAccessRulesAreCreatedAndReused() {
	named := serversRule
	named.ID = "chosen-rule"

	first := s.createWithRules(s.owner, s.fixture.User.ID, "first", serversRule)
	same := s.createWithRules(s.owner, s.fixture.User.ID, "same", serversRule)
	byID := s.createWithRules(s.owner, s.fixture.User.ID, "by-id", domain.AccessRule{ID: first.AccessRules[0].ID})
	chosen := s.createWithRules(s.owner, s.fixture.User.ID, "chosen",
		domain.AccessRule{ID: "new-rule", Service: "image", Path: "/v2/images", Method: "GET"}, named)
	_, _, foreignErr := s.service.CreateApplicationCredential(s.other, s.otherID, domain.ApplicationCredentialRequest{
		Name: "foreign", AccessRules: []domain.AccessRule{{ID: "new-rule"}},
	})
	listed, listErr := s.service.ListAccessRules(s.owner, s.fixture.User.ID, app.AccessRuleFilter{})

	s.Equal([]domain.AccessRule{{
		ID: "generated-02", UserID: s.fixture.User.ID, Service: "compute", Path: "/v2.1/servers", Method: "GET",
	}}, first.AccessRules)
	s.Equal(first.AccessRules, same.AccessRules)
	s.Equal(first.AccessRules, byID.AccessRules)
	s.Equal([]string{"new-rule", "generated-02"}, ruleIDs(chosen.AccessRules))
	s.Equal(app.NotFoundError{Kind: "Access Rule", ID: "new-rule"}, foreignErr)
	s.Require().NoError(listErr)
	s.Equal([]string{"generated-02", "new-rule"}, ruleIDs(listed))
}

func ruleIDs(rules []domain.AccessRule) []string {
	ids := make([]string, 0, len(rules))
	for _, rule := range rules {
		ids = append(ids, rule.ID)
	}
	return ids
}

func (s *credentialSuite) TestAccessRuleReadsFiltersAndPolicy() {
	s.createWithRules(s.owner, s.fixture.User.ID, "rules", serversRule,
		domain.AccessRule{Service: "image", Path: "/v2/images", Method: "POST"})

	filtered, filterErr := s.service.ListAccessRules(s.owner, s.fixture.User.ID, app.AccessRuleFilter{Service: "image"})
	read, readErr := s.service.GetAccessRule(s.owner, s.fixture.User.ID, filtered[0].ID)
	_, foreignErr := s.service.ListAccessRules(s.other, s.fixture.User.ID, app.AccessRuleFilter{})
	_, wrongUserErr := s.service.GetAccessRule(s.admin, s.otherID, filtered[0].ID)
	_, adminErr := s.service.ListAccessRules(s.admin, s.fixture.User.ID, app.AccessRuleFilter{})

	s.Require().NoError(filterErr)
	s.Len(filtered, 1)
	s.Require().NoError(readErr)
	s.Equal("POST", read.Method)
	s.Equal(app.ForbiddenActionError{Action: "identity:list_access_rules"}, foreignErr)
	s.Equal(app.ForbiddenActionError{Action: "identity:get_access_rule"}, wrongUserErr)
	s.Equal(app.ForbiddenActionError{Action: "identity:list_access_rules"}, adminErr)
}

func (s *credentialSuite) TestAccessRulesInUseCannotBeDeleted() {
	credential := s.createWithRules(s.owner, s.fixture.User.ID, "rules", serversRule)
	ruleID := credential.AccessRules[0].ID

	inUseErr := s.service.DeleteAccessRule(s.owner, s.fixture.User.ID, ruleID)
	s.Require().NoError(s.service.DeleteApplicationCredential(s.owner, s.fixture.User.ID, credential.ID))
	deleteErr := s.service.DeleteAccessRule(s.owner, s.fixture.User.ID, ruleID)
	_, missingErr := s.service.GetAccessRule(s.owner, s.fixture.User.ID, ruleID)

	s.Equal(app.RefusedError{Message: "May not delete access rule in use"}, inUseErr)
	s.Require().NoError(deleteErr)
	s.Equal(app.NotFoundError{Kind: "Access Rule", ID: ruleID}, missingErr)
}

func (s *credentialSuite) TestApplicationCredentialAdministrationFollowsPolicy() {
	credential := s.createWithRules(s.other, s.otherID, "other")

	listed, listErr := s.service.ListApplicationCredentials(s.admin, s.otherID, "")
	read, readErr := s.service.GetApplicationCredential(s.admin, s.otherID, credential.ID)
	_, foreignErr := s.service.ListApplicationCredentials(s.owner, s.otherID, "")
	_, _, createErr := s.service.CreateApplicationCredential(s.admin, s.otherID,
		domain.ApplicationCredentialRequest{Name: "for-other"})
	deleteErr := s.service.DeleteApplicationCredential(s.admin, s.fixture.User.ID, credential.ID)

	s.Require().NoError(listErr)
	s.Len(listed, 1)
	s.Require().NoError(readErr)
	s.Equal(credential.ID, read.ID)
	s.Equal(app.ForbiddenActionError{Action: "identity:list_application_credentials"}, foreignErr)
	s.Equal(app.ForbiddenActionError{Action: "identity:create_application_credential"}, createErr)
	s.Require().NoError(deleteErr)
}

func (s *credentialSuite) TestTrustTokensCannotManageApplicationCredentials() {
	trust, err := s.service.CreateTrust(s.owner, map[string]any{"trust": map[string]any{
		"trustor_user_id": s.fixture.User.ID, "trustee_user_id": s.otherID, "impersonation": false,
		"project_id": s.fixture.Project.ID, "roles": []any{map[string]any{"name": "member"}},
	}})
	s.Require().NoError(err)
	trustToken, err := s.service.Authenticate(domain.Credentials{
		User: domain.Selector{ID: s.otherID}, Password: credentialUserPassword,
		Scope: domain.Scope{TrustID: trust.ID},
	})
	s.Require().NoError(err)

	_, _, createErr := s.service.CreateApplicationCredential(trustToken.ID, s.otherID,
		domain.ApplicationCredentialRequest{Name: "escalated"})
	_, listErr := s.service.ListAccessRules(trustToken.ID, s.otherID, app.AccessRuleFilter{})

	s.Equal(app.RefusedError{Message: "You are not authorized to perform the requested action."}, createErr)
	s.Equal(app.RefusedError{Message: "You are not authorized to perform the requested action."}, listErr)
}

func (s *credentialSuite) TestDisablingAUserRemovesApplicationCredentialsAndRules() {
	s.createWithRules(s.other, s.otherID, "other", serversRule)

	_, err := s.service.UpdateUser(s.admin, s.otherID, map[string]any{"user": map[string]any{"enabled": false}})
	s.Require().NoError(err)
	system, err := s.service.IssueAdminToken(true)
	s.Require().NoError(err)
	credentials, listErr := s.service.ListApplicationCredentials(system.ID, s.otherID, "")
	rules, rulesErr := s.service.ListAccessRules(system.ID, s.otherID, app.AccessRuleFilter{})

	s.Require().NoError(listErr)
	s.Empty(credentials)
	s.Require().NoError(rulesErr)
	s.Empty(rules)
}

func (s *credentialSuite) TestAccessRuleTokensNeedTheAccessRulesHeader() {
	unrestricted := true
	credential, secret, err := s.service.CreateApplicationCredential(s.owner, s.fixture.User.ID,
		domain.ApplicationCredentialRequest{Name: "ruled", Unrestricted: &unrestricted, AccessRules: []domain.AccessRule{serversRule}})
	s.Require().NoError(err)
	token, err := s.service.AuthenticateApplicationCredential(domain.ApplicationCredentialAuth{
		ID: credential.ID, Secret: secret,
	})
	s.Require().NoError(err)
	request := app.SubjectTokenRequest{Caller: s.owner, Subject: &token.ID, Action: "identity:validate_token"}

	_, missingErr := s.service.GetToken(request)
	request.AccessRules = "0.9"
	_, oldErr := s.service.GetToken(request)
	request.AccessRules = "1.0"
	read, readErr := s.service.GetToken(request)

	s.ErrorIs(missingErr, app.ErrSubjectTokenNotFound)
	s.ErrorIs(oldErr, app.ErrSubjectTokenNotFound)
	s.Require().NoError(readErr)
	s.Equal(credential.AccessRules, read.ApplicationCredential.AccessRules)
}
