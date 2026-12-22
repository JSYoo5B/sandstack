package identity_test

import (
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	apiidentity "github.com/JSYoo5B/sandstack/internal/api/identity"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

type federatedRescopeSuite struct {
	suite.Suite
	service   *appidentity.Service
	resources *store.Resources
	router    chi.Router
}

func TestFederatedRescope(t *testing.T) {
	suite.Run(t, new(federatedRescopeSuite))
}

func (s *federatedRescopeSuite) SetupTest() {
	namespace := domain.Domain{ID: "default", Name: "Default"}
	sequence := 0
	s.resources = store.NewResources()
	service, err := appidentity.New(appidentity.Bootstrap{
		Fixture: domain.Fixture{
			User:    domain.User{ID: "user-id", Name: "user", Domain: namespace},
			Project: domain.Project{ID: "project-id", Name: "project", Domain: namespace},
			Role:    domain.Role{ID: appidentity.MemberRoleID, Name: "member"},
		},
		FixturePassword: "password",
	}, time.Hour, time.Now, func() string { sequence++; return strings.Repeat("e", sequence) },
		s.resources, store.New(), store.NewApplicationCredentials(), nil)
	require.NoError(s.T(), err)
	s.service = service
	require.True(s.T(), s.resources.CreateIdentityProvider(domain.IdentityProvider{
		ID: "corp", DomainID: "default", Enabled: true,
	}))
	require.True(s.T(), s.resources.CreateProtocol(domain.FederationProtocol{
		ID: "mapped", IdentityProviderID: "corp", MappingID: "rules",
	}))
	require.True(s.T(), s.resources.CreateGroup(domain.GroupRecord{
		ID: "group-id", Name: "operators", DomainID: "default",
	}))
	for _, target := range []domain.Assignment{
		{TargetKind: domain.TargetDomain, TargetID: "default"},
		{TargetKind: domain.TargetSystem, TargetID: domain.SystemAll},
	} {
		target.RoleID, target.ActorKind, target.ActorID = appidentity.MemberRoleID, domain.ActorGroup, "group-id"
		require.True(s.T(), s.resources.AddAssignment(target))
	}
	require.True(s.T(), s.resources.CreateMapping(domain.Mapping{ID: "rules", Rules: []any{map[string]any{
		"remote": []any{map[string]any{"type": "UserName"}},
		"local": []any{
			map[string]any{"user": map[string]any{"name": "{0}"}},
			map[string]any{"group": map[string]any{"id": "group-id"}},
		},
	}}}))
	s.router = chi.NewRouter()
	apiidentity.Register(s.router, s.service,
		func(_ *http.Request, path string) string { return "http://cloud" + path },
		func() string { return "req-test" })
}

func (s *federatedRescopeSuite) signIn() domain.Token {
	token, err := s.service.IssueFederatedToken("corp", "mapped", map[string]any{"UserName": "jane"})
	require.NoError(s.T(), err)
	return token
}

func (s *federatedRescopeSuite) rescope(token, scope string) *httptest.ResponseRecorder {
	if scope != "" {
		scope = `,"scope":` + scope
	}
	request := httptest.NewRequest(http.MethodPost, "/identity/v3/auth/tokens", strings.NewReader(
		`{"auth":{"identity":{"methods":["token"],"token":{"id":"`+token+`"}}`+scope+`}}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	s.router.ServeHTTP(response, request)
	return response
}

func (s *federatedRescopeSuite) call(path, token, subject string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/identity/v3"+path, nil)
	request.Header.Set("X-Auth-Token", token)
	request.Header.Set("X-Subject-Token", subject)
	response := httptest.NewRecorder()
	s.router.ServeHTTP(response, request)
	return response
}

func (s *federatedRescopeSuite) described(response *httptest.ResponseRecorder) map[string]any {
	var body struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(s.T(), json.Unmarshal(response.Body.Bytes(), &body), response.Body.String())
	return body.Token
}

func (s *federatedRescopeSuite) TestDomainScopeKeepsFederation() {
	issued := s.rescope(s.signIn().ID, `{"domain":{"id":"default"}}`)

	s.Require().Equal(http.StatusCreated, issued.Code, issued.Body.String())
	subject := issued.Header().Get("X-Subject-Token")
	validated := s.call("/auth/tokens", subject, subject)
	s.Require().Equal(http.StatusOK, validated.Code, validated.Body.String())
	for _, response := range []*httptest.ResponseRecorder{issued, validated} {
		token := s.described(response)
		s.Contains(token["user"], "OS-FEDERATION")
		s.Len(token["roles"], 2)
		s.Contains(token, "domain")
	}
}

func (s *federatedRescopeSuite) TestSystemScopeDropsFederationAfterIssue() {
	signedIn := s.signIn()
	refused := s.rescope(signedIn.ID, `{"system":{"all":true}}`)
	s.Require().Equal(http.StatusUnauthorized, refused.Code, "expiring memberships are inactive: %s", refused.Body)

	provider, _ := s.resources.GetIdentityProvider("corp")
	provider.AuthorizationTTL = big.NewInt(60)
	s.Require().True(s.resources.UpdateIdentityProvider(provider))
	signedIn = s.signIn()
	issued := s.rescope(signedIn.ID, `{"system":{"all":true}}`)

	s.Require().Equal(http.StatusCreated, issued.Code, issued.Body.String())
	user := s.described(issued)["user"]
	s.Contains(user, "OS-FEDERATION")
	s.NotContains(user, "password_expires_at")
	subject := issued.Header().Get("X-Subject-Token")
	validated := s.call("/auth/tokens", subject, subject)
	s.Require().Equal(http.StatusOK, validated.Code, validated.Body.String())
	user = s.described(validated)["user"]
	s.NotContains(user, "OS-FEDERATION")
	s.Contains(user, "password_expires_at")
}

func (s *federatedRescopeSuite) TestLocalUserTokenIsNotFederated() {
	s.Require().True(s.resources.CreateUser(domain.UserRecord{
		ID: "local-jane", Name: "jane", DomainID: "default", Enabled: true,
	}))
	mapping, _ := s.resources.GetMapping("rules")
	mapping.Rules = []any{map[string]any{
		"remote": []any{map[string]any{"type": "UserName"}},
		"local": []any{map[string]any{"user": map[string]any{
			"type": "local", "name": "{0}", "domain": map[string]any{"id": "default"},
		}}},
	}}
	s.Require().True(s.resources.UpdateMapping(mapping))

	signedIn := s.signIn()
	issued := s.rescope(signedIn.ID, "")

	s.Equal("local-jane", signedIn.User.ID)
	s.Nil(signedIn.Federation)
	s.Require().Equal(http.StatusCreated, issued.Code, issued.Body.String())
	token := s.described(issued)
	s.NotContains(token["user"], "OS-FEDERATION")
	s.Len(token["audit_ids"], 2)
}

func (s *federatedRescopeSuite) TestRemovedDependencies() {
	for _, test := range []struct {
		name   string
		remove func() bool
		status int
		detail string
	}{
		{"mapping", func() bool { return s.resources.DeleteMapping("rules") },
			http.StatusNotFound, "Could not find mapping: rules."},
		{"protocol", func() bool { return s.resources.DeleteProtocol("corp", "mapped") },
			http.StatusNotFound, "Could not find federated protocol mapped for Identity Provider: corp."},
		{"group", func() bool { return s.resources.DeleteGroup("group-id") },
			http.StatusInternalServerError, ""},
		{"provider", func() bool { return s.resources.DeleteIdentityProvider("corp") },
			http.StatusNotFound, "Could not find Identity Provider: corp."},
	} {
		s.Run(test.name, func() {
			s.SetupTest()
			signedIn := s.signIn()
			s.Require().True(test.remove())

			response := s.rescope(signedIn.ID, "")

			s.Equal(test.status, response.Code, response.Body.String())
			assert.Contains(s.T(), response.Body.String(), test.detail)
		})
	}
}

func (s *federatedRescopeSuite) TestDeletedProviderTokenAuthenticatesButDoesNotValidate() {
	signedIn := s.signIn()
	s.Require().True(s.resources.DeleteIdentityProvider("corp"))

	listed := s.call("/auth/projects", signedIn.ID, "")
	validated := s.call("/auth/tokens", signedIn.ID, signedIn.ID)

	s.Equal(http.StatusOK, listed.Code, listed.Body.String())
	s.Equal(http.StatusNotFound, validated.Code, validated.Body.String())
}
