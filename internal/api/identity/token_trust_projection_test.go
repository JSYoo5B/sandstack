package identity

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	memory "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Keystone render_token.py uses trust_project for ID/name but project_domain
// from the raw project scope. EC2 can supply these projects independently.
func TestTrustTokenProjectionPreservesRawProjectDomain(t *testing.T) {
	service, err := appidentity.New(appidentity.Bootstrap{}, time.Hour, time.Now,
		func() string { return "unused" }, memory.NewResources(), memory.New(),
		memory.NewApplicationCredentials(), nil)
	require.NoError(t, err)
	token := domain.Token{
		Project: &domain.Project{
			ID: "credential-project", Name: "Credential project",
			Domain: domain.Domain{ID: "credential-domain", Name: "Credential domain"},
		},
		Trust: &domain.TokenTrust{ID: "trust"},
		TrustProject: &domain.Project{
			ID: "trust-project", Name: "Trust project",
			Domain: domain.Domain{ID: "trust-domain", Name: "Trust domain"},
		},
	}
	request := httptest.NewRequest(http.MethodGet, "/identity/v3/auth/tokens?nocatalog", nil)

	response := (handler{service: service}).describeToken(request, token, false)

	require.NotNil(t, response.Token.Project)
	assert.Equal(t, "trust-project", response.Token.Project.ID)
	assert.Equal(t, "Trust project", response.Token.Project.Name)
	assert.Equal(t, namedResource{ID: "credential-domain", Name: "Credential domain"}, response.Token.Project.Domain)
	assert.Nil(t, response.Token.IsDomain)
	assert.Equal(t, "credential-project", token.Project.ID)
}
