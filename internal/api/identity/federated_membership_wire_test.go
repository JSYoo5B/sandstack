package identity_test

import (
	"encoding/json"
	"fmt"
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

type federatedWorld struct {
	t         *testing.T
	now       time.Time
	service   *appidentity.Service
	resources *store.Resources
	router    chi.Router
	admin     string
}

func newFederatedWorld(t *testing.T) *federatedWorld {
	t.Helper()
	world := &federatedWorld{
		t: t, now: time.Date(2026, time.December, 25, 0, 0, 0, 0, time.UTC), resources: store.NewResources(),
	}
	namespace := domain.Domain{ID: "default", Name: "Default"}
	sequence := 0
	service, err := appidentity.New(appidentity.Bootstrap{
		Fixture: domain.Fixture{
			User:    domain.User{ID: "user-id", Name: "user", Domain: namespace},
			Project: domain.Project{ID: "project-id", Name: "project", Domain: namespace},
			Role:    domain.Role{ID: appidentity.MemberRoleID, Name: "member"},
		},
		FixturePassword: "password",
	}, time.Hour, func() time.Time { return world.now },
		func() string { sequence++; return strings.Repeat("e", sequence) },
		world.resources, store.New(), store.NewApplicationCredentials(), nil)
	require.NoError(t, err)
	world.service = service
	require.True(t, world.resources.CreateIdentityProvider(domain.IdentityProvider{
		ID: "corp", DomainID: "default", Enabled: true,
	}))
	require.True(t, world.resources.CreateMapping(domain.Mapping{ID: "rules", Rules: ephemeralRules()}))
	require.True(t, world.resources.CreateProtocol(domain.FederationProtocol{
		ID: "mapped", IdentityProviderID: "corp", MappingID: "rules",
	}))
	for _, name := range []string{"operators", "auditors"} {
		require.True(t, world.resources.CreateGroup(domain.GroupRecord{ID: name, Name: name, DomainID: "default"}))
	}
	admin, err := service.IssueAdminToken(false)
	require.NoError(t, err)
	world.admin = admin.ID
	world.router = chi.NewRouter()
	apiidentity.Register(world.router, service,
		func(_ *http.Request, path string) string { return "http://cloud" + path },
		func() string { return "req-test" })
	return world
}

func ephemeralRules(groups ...string) []any {
	local := []any{map[string]any{"user": map[string]any{"name": "{0}"}}}
	for _, id := range groups {
		local = append(local, map[string]any{"group": map[string]any{"id": id}})
	}
	return []any{map[string]any{"remote": []any{map[string]any{"type": "UserName"}}, "local": local}}
}

func (w *federatedWorld) mapTo(rules []any) {
	w.t.Helper()
	require.True(w.t, w.resources.UpdateMapping(domain.Mapping{ID: "rules", Rules: rules}))
}

func (w *federatedWorld) signIn(name string) domain.Token {
	w.t.Helper()
	token, err := w.service.IssueFederatedToken("corp", "mapped", map[string]any{"UserName": name})
	require.NoError(w.t, err)
	return token
}

func (w *federatedWorld) call(method, path, token, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "/identity/v3"+path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Auth-Token", token)
	request.Header.Set("X-Subject-Token", token)
	response := httptest.NewRecorder()
	w.router.ServeHTTP(response, request)
	return response
}

func (w *federatedWorld) usable(token domain.Token) bool {
	return w.call(http.MethodGet, "/auth/projects", token.ID, "").Code == http.StatusOK
}

func (w *federatedWorld) events(userID string) []map[string]any {
	w.t.Helper()
	response := w.call(http.MethodGet, "/OS-REVOKE/events", w.admin, "")
	require.Equal(w.t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		Events []map[string]any `json:"events"`
	}
	require.NoError(w.t, json.Unmarshal(response.Body.Bytes(), &body))
	matching := []map[string]any{}
	for _, event := range body.Events {
		if event["user_id"] == userID {
			matching = append(matching, event)
		}
	}
	return matching
}

func (w *federatedWorld) described(response *httptest.ResponseRecorder) map[string]any {
	w.t.Helper()
	var body struct {
		Token map[string]any `json:"token"`
	}
	require.NoError(w.t, json.Unmarshal(response.Body.Bytes(), &body), response.Body.String())
	return body.Token
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/identity/core.py#L1767-L1828
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/assignment/core.py#L1270-L1293
func TestMappedGroupChangeRevokesEarlierTokens(t *testing.T) {
	for _, test := range []struct {
		name          string
		before, after []string
		revoked       bool
	}{
		{"group added", nil, []string{"operators"}, true},
		{"group removed", []string{"operators"}, nil, true},
		{"group replaced", []string{"operators"}, []string{"auditors"}, true},
		{"groups unchanged", []string{"operators"}, []string{"operators"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			world := newFederatedWorld(t)
			world.mapTo(ephemeralRules(test.before...))
			earlier := world.signIn("jane")
			bystander := world.signIn("john")
			require.Empty(t, world.events(earlier.User.ID), "creating the user is not a change")
			world.now = world.now.Add(2*time.Second + 300*time.Millisecond)
			sameSecond := world.signIn("jane")
			world.mapTo(ephemeralRules(test.after...))

			world.now = world.now.Add(500 * time.Millisecond)
			latest := world.signIn("jane")

			assert.Equal(t, !test.revoked, world.usable(earlier))
			assert.True(t, world.usable(sameSecond))
			assert.True(t, world.usable(latest))
			assert.True(t, world.usable(bystander))
			if !test.revoked {
				assert.Empty(t, world.events(earlier.User.ID))
				return
			}
			assert.Equal(t, []map[string]any{{
				"user_id":       earlier.User.ID,
				"issued_before": "2026-12-25T00:00:01.000000Z",
				"revoked_at":    "2026-12-25T00:00:02.000000Z",
			}}, world.events(earlier.User.ID))
		})
	}
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/_shared/authentication.py#L34-L56
func TestOnlyLocalMappedUsersGetTheirDefaultProject(t *testing.T) {
	world := newFederatedWorld(t)
	useProject := func(userID string) {
		user, found := world.resources.GetUser(userID)
		require.True(t, found)
		user.DefaultProjectID = "project-id"
		require.True(t, world.resources.UpdateUser(user))
		world.resources.AddAssignment(domain.Assignment{
			RoleID: appidentity.MemberRoleID, ActorKind: domain.ActorUser, ActorID: userID,
			TargetKind: domain.TargetProject, TargetID: "project-id",
		})
	}
	useProject(world.signIn("jane").User.ID)
	useProject("user-id")

	ephemeral := world.signIn("jane")
	rescoped := world.call(http.MethodPost, "/auth/tokens", "",
		fmt.Sprintf(`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}}}}`, ephemeral.ID))
	world.mapTo([]any{map[string]any{
		"remote": []any{map[string]any{"type": "UserName"}},
		"local": []any{map[string]any{"user": map[string]any{
			"type": "local", "name": "{0}", "domain": map[string]any{"id": "default"},
		}}},
	}})
	local := world.signIn("user")

	read := world.call(http.MethodGet, "/auth/tokens", ephemeral.ID, "")
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	assert.NotContains(t, world.described(read), "project")
	require.Equal(t, http.StatusCreated, rescoped.Code, rescoped.Body.String())
	assert.NotContains(t, world.described(rescoped), "project")
	read = world.call(http.MethodGet, "/auth/tokens", local.ID, "")
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	assert.Contains(t, world.described(read), "project")
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/models/token_model.py#L353-L404
func TestScopedFederatedTokenRendersWholeRoles(t *testing.T) {
	world := newFederatedWorld(t)
	world.mapTo(ephemeralRules("operators"))
	require.True(t, world.resources.AddAssignment(domain.Assignment{
		RoleID: appidentity.ReaderRoleID, ActorKind: domain.ActorGroup, ActorID: "operators",
		TargetKind: domain.TargetProject, TargetID: "project-id",
	}))

	issued := world.call(http.MethodPost, "/auth/tokens", "", fmt.Sprintf(
		`{"auth":{"identity":{"methods":["token"],"token":{"id":%q}},"scope":{"project":{"id":"project-id"}}}}`,
		world.signIn("jane").ID))

	require.Equal(t, http.StatusCreated, issued.Code, issued.Body.String())
	read := world.call(http.MethodGet, "/auth/tokens", issued.Header().Get("X-Subject-Token"), "")
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	for _, response := range []*httptest.ResponseRecorder{issued, read} {
		roles, _ := world.described(response)["roles"].([]any)
		require.Len(t, roles, 1)
		role, _ := roles[0].(map[string]any)
		assert.Equal(t, appidentity.ReaderRoleID, role["id"])
		assert.Equal(t, "reader", role["name"])
		for _, field := range []string{"domain_id", "description", "options"} {
			assert.Contains(t, role, field)
		}
	}
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L215-L249
func TestDisabledShadowUserSignsInButCannotUseTheToken(t *testing.T) {
	world := newFederatedWorld(t)
	userID := world.signIn("jane").User.ID
	disabled := world.call(http.MethodPatch, "/users/"+userID, world.admin, `{"user":{"enabled":false}}`)
	require.Equal(t, http.StatusOK, disabled.Code, disabled.Body.String())
	world.now = world.now.Add(time.Second)

	token := world.signIn("jane")
	recorded := len(world.events(userID))
	first, second := world.usable(token), world.usable(token)

	assert.Equal(t, userID, token.User.ID)
	assert.Equal(t, 1, recorded)
	assert.False(t, first)
	assert.False(t, second)
	assert.Len(t, world.events(userID), 2, "the first use records a revocation")
}
