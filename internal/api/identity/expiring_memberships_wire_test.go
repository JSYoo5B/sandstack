package identity_test

import (
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiidentity "github.com/JSYoo5B/sandstack/internal/api/identity"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

func TestUserGroupsCarryMembershipExpiry(t *testing.T) {
	resources := store.NewResources()
	namespace := domain.Domain{ID: "default", Name: "Default"}
	service, err := appidentity.New(appidentity.Bootstrap{
		Fixture: domain.Fixture{
			User:    domain.User{ID: "user-id", Name: "user", Domain: namespace},
			Project: domain.Project{ID: "project-id", Name: "project", Domain: namespace},
			Role:    domain.Role{ID: appidentity.MemberRoleID, Name: "member"},
		},
		FixturePassword: "password",
	}, time.Hour, func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) },
		func() string { return "entropy" }, resources, store.New(), store.NewApplicationCredentials(), nil)
	require.NoError(t, err)
	token, err := service.IssueAdminToken(false)
	require.NoError(t, err)
	require.True(t, resources.CreateIdentityProvider(domain.IdentityProvider{
		ID: "corp", DomainID: "default", Enabled: true, AuthorizationTTL: big.NewInt(90),
	}))
	require.True(t, resources.CreateProtocol(domain.FederationProtocol{
		ID: "saml2", IdentityProviderID: "corp", MappingID: "rules",
	}))
	require.True(t, resources.CreateGroup(domain.GroupRecord{ID: "group-id", Name: "operators", DomainID: "default"}))
	require.True(t, resources.CreateMapping(domain.Mapping{ID: "rules", Rules: []any{map[string]any{
		"remote": []any{map[string]any{"type": "UserName"}},
		"local": []any{
			map[string]any{"user": map[string]any{"name": "{0}"}},
			map[string]any{"group": map[string]any{"id": "group-id"}},
		},
	}}}))
	signedIn, err := service.AuthenticateFederatedUser("corp", "saml2", map[string]any{"UserName": "jane"})
	require.NoError(t, err)
	router := chi.NewRouter()
	apiidentity.Register(router, service,
		func(_ *http.Request, path string) string { return "http://cloud" + path },
		func() string { return "req-test" })

	request := httptest.NewRequest(http.MethodGet, "/identity/v3/users/"+signedIn.User.ID+"/groups", nil)
	request.Header.Set("X-Auth-Token", token.ID)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"membership_expires_at":"2026-12-08T01:30:00.000000"`)
}
