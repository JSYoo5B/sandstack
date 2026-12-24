package identity_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestFederatedTokenValidationRescopeAndScopeLists(t *testing.T) {
	resources := store.NewResources()
	namespace := domain.Domain{ID: "default", Name: "Default"}
	sequence := 0
	service, err := appidentity.New(appidentity.Bootstrap{
		Fixture: domain.Fixture{
			User:    domain.User{ID: "user-id", Name: "user", Domain: namespace},
			Project: domain.Project{ID: "project-id", Name: "project", Domain: namespace},
			Role:    domain.Role{ID: appidentity.MemberRoleID, Name: "member"},
		},
		FixturePassword: "password",
	}, time.Hour, time.Now, func() string { sequence++; return strings.Repeat("e", sequence) },
		resources, store.New(), store.NewApplicationCredentials(), nil)
	require.NoError(t, err)
	require.True(t, resources.CreateIdentityProvider(domain.IdentityProvider{
		ID: "corp", DomainID: "default", Enabled: true,
	}))
	require.True(t, resources.CreateProtocol(domain.FederationProtocol{
		ID: "mapped", IdentityProviderID: "corp", MappingID: "rules",
	}))
	require.True(t, resources.CreateGroup(domain.GroupRecord{ID: "group-id", Name: "operators", DomainID: "default"}))
	require.True(t, resources.AddAssignment(domain.Assignment{
		RoleID: appidentity.MemberRoleID, ActorKind: domain.ActorGroup, ActorID: "group-id",
		TargetKind: domain.TargetProject, TargetID: "project-id",
	}))
	require.True(t, resources.CreateMapping(domain.Mapping{ID: "rules", Rules: []any{map[string]any{
		"remote": []any{map[string]any{"type": "UserName"}},
		"local": []any{
			map[string]any{"user": map[string]any{"name": "{0}"}},
			map[string]any{"group": map[string]any{"id": "group-id"}},
		},
	}}}))
	router := chi.NewRouter()
	apiidentity.Register(router, service,
		func(_ *http.Request, path string) string { return "http://cloud" + path },
		func() string { return "req-test" })
	call := func(method, path, token, subject, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "/identity/v3"+path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Auth-Token", token)
		if subject != "" {
			request.Header.Set("X-Subject-Token", subject)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	const federation = `{"groups":[{"id":"group-id"}],"identity_provider":{"id":"corp"},"protocol":{"id":"mapped"}}`
	describe := func(response *httptest.ResponseRecorder) (user map[string]json.RawMessage, token map[string]any) {
		var body struct {
			Token map[string]any `json:"token"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body), response.Body.String())
		var users struct {
			Token struct {
				User map[string]json.RawMessage `json:"user"`
			} `json:"token"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &users))
		return users.Token.User, body.Token
	}

	unscoped, err := service.IssueFederatedToken("corp", "mapped", map[string]any{"UserName": "jane"})
	require.NoError(t, err)
	validated := call(http.MethodGet, "/auth/tokens", unscoped.ID, unscoped.ID, "")

	require.Equal(t, http.StatusOK, validated.Code, validated.Body.String())
	user, token := describe(validated)
	assert.JSONEq(t, federation, string(user["OS-FEDERATION"]))
	assert.NotContains(t, user, "password_expires_at")
	assert.NotContains(t, token, "roles")
	assert.Equal(t, []any{"mapped"}, token["methods"])
	for path, expected := range map[string]string{
		"/auth/projects": `"id":"project-id"`, "/OS-FEDERATION/projects": `"id":"project-id"`,
		"/auth/domains": `"domains":[]`,
	} {
		listed := call(http.MethodGet, path, unscoped.ID, "", "")
		require.Equal(t, http.StatusOK, listed.Code, listed.Body.String())
		assert.Contains(t, listed.Body.String(), expected, path)
	}

	rescoped := call(http.MethodPost, "/auth/tokens", "", "",
		`{"auth":{"identity":{"methods":["token"],"token":{"id":"`+unscoped.ID+`"}},`+
			`"scope":{"project":{"id":"project-id"}}}}`)

	require.Equal(t, http.StatusCreated, rescoped.Code, rescoped.Body.String())
	user, token = describe(rescoped)
	assert.JSONEq(t, federation, string(user["OS-FEDERATION"]))
	assert.ElementsMatch(t, []any{"token", "mapped"}, token["methods"])
	assert.Len(t, token["roles"], 2, "member and its implied reader")
	assert.Len(t, token["audit_ids"], 1)
	assert.Equal(t, validatedExpiry(t, validated), token["expires_at"])

	provider, _ := resources.GetIdentityProvider("corp")
	provider.Enabled = false
	require.True(t, resources.UpdateIdentityProvider(provider))
	refused := call(http.MethodPost, "/auth/tokens", "", "",
		`{"auth":{"identity":{"methods":["token"],"token":{"id":"`+unscoped.ID+`"}}}}`)

	assert.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
	assert.Contains(t, refused.Body.String(), "You are not authorized to perform the requested action.")
}

func validatedExpiry(t *testing.T, response *httptest.ResponseRecorder) any {
	t.Helper()
	var body struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body.Token["expires_at"]
}
