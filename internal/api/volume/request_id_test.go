package volume

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

func TestVolumeRequestIDFactoryRunsBeforeAuthenticationVersionAndProjectGuards(t *testing.T) {
	generated, handled := 0, 0
	h := handler{
		projectForToken: func(token string) (string, error) {
			switch token {
			case "project-token":
				return "project", nil
			case "unscoped-token":
				return "", appidentity.ErrProjectScopeRequired
			default:
				return "", errors.New("invalid token")
			}
		},
		newRequestID: func() string {
			generated++
			return fmt.Sprintf("injected-request-%d", generated)
		},
		tokenContext: projectTokenContext,
		maxVersion:   MaxVersion,
	}
	router := chi.NewRouter()
	router.Get(Path+"/{projectID}/volumes/detail", h.withProject(
		func(w http.ResponseWriter, r *http.Request, projectID string) {
			handled++
			assert.Equal(t, "project", projectID)
			assert.Equal(t, fmt.Sprintf("injected-request-%d", generated),
				w.Header().Get("X-Openstack-Request-Id"))
			writeFault(w, http.StatusBadRequest, "badRequest", "handler failure")
		},
	))
	const refusals = 7
	for i, test := range []struct {
		tokens  []string
		version string
		project string
		status  int
	}{
		{nil, "", "project", http.StatusUnauthorized},
		{[]string{"invalid-token"}, "", "project", http.StatusUnauthorized},
		{[]string{"unscoped-token"}, "", "project", http.StatusBadRequest},
		{[]string{"project-token", "project-token"}, "", "project", http.StatusUnauthorized},
		{[]string{"project-token"}, "volume invalid", "project", http.StatusBadRequest},
		{[]string{"project-token"}, "volume 3.72", "project", http.StatusNotAcceptable},
		{[]string{"project-token"}, "volume 3.0", "other", http.StatusBadRequest},
	} {
		request := httptest.NewRequest(http.MethodGet, Path+"/"+test.project+"/volumes/detail", nil)
		request.Header["X-Auth-Token"] = test.tokens
		if test.version != "" {
			request.Header.Set(versionHeader, test.version)
		}
		response := httptest.NewRecorder()

		router.ServeHTTP(response, request)

		assert.Equal(t, test.status, response.Code)
		want := []string{fmt.Sprintf("injected-request-%d", i+1)}
		assert.Equal(t, want, response.Header().Values("X-Openstack-Request-Id"))
		assert.Equal(t, want, response.Header().Values("X-Compute-Request-Id"))
	}
	require.Equal(t, refusals, generated)
	require.Zero(t, handled)
	for i, version := range []string{"", "volume 3.0", "volume latest"} {
		request := httptest.NewRequest(http.MethodGet, Path+"/project/volumes/detail", nil)
		request.Header.Set("X-Auth-Token", "project-token")
		if version != "" {
			request.Header.Set(versionHeader, version)
		}
		response := httptest.NewRecorder()

		router.ServeHTTP(response, request)

		assert.Equal(t, http.StatusBadRequest, response.Code)
		assert.Equal(t, []string{fmt.Sprintf("injected-request-%d", refusals+i+1)},
			response.Header().Values("X-Openstack-Request-Id"))
		assert.Equal(t, []string{fmt.Sprintf("injected-request-%d", refusals+i+1)},
			response.Header().Values("X-Compute-Request-Id"))
		assert.Equal(t, refusals+i+1, generated)
		assert.Equal(t, i+1, handled)
	}
}

func projectTokenContext(string) (appidentity.TokenContext, error) {
	return appidentity.TokenContext{ProjectID: "project"}, nil
}
