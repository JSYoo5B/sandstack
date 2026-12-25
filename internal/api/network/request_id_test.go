package network

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func TestNetworkRequestIDFactoryRunsAfterIdentityBeforeScopePolicy(t *testing.T) {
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
		tokenContext: func(string) (appidentity.TokenContext, error) {
			return appidentity.TokenContext{}, nil
		},
		newRequestID: func() string {
			generated++
			return fmt.Sprintf("injected-request-%d", generated)
		},
	}
	next := func(w http.ResponseWriter, r *http.Request, projectID string) {
		handled++
		assert.Equal(t, fmt.Sprintf("injected-request-%d", generated),
			w.Header().Get("X-Openstack-Request-Id"))
		if r.Header.Get("X-Auth-Token") == "unscoped-token" {
			assert.Equal(t, app.NoProject, projectID)
		} else {
			assert.Equal(t, "project", projectID)
		}
		writeError(w, http.StatusBadRequest, "BadRequest", "handler failure")
	}
	for _, tokens := range [][]string{nil, {"invalid-token"}, {"project-token", "project-token"}} {
		request := httptest.NewRequest(http.MethodGet, Path+"/networks", nil)
		request.Header["X-Auth-Token"] = tokens
		response := httptest.NewRecorder()

		h.withIdentity(next).ServeHTTP(response, request)

		assert.Equal(t, http.StatusUnauthorized, response.Code)
		assert.Empty(t, response.Header().Values("X-Openstack-Request-Id"))
	}
	require.Zero(t, generated)
	require.Zero(t, handled)
	for _, test := range []struct {
		token   string
		project bool
		status  int
	}{
		{"project-token", false, http.StatusBadRequest},
		{"unscoped-token", false, http.StatusBadRequest},
		{"project-token", true, http.StatusBadRequest},
		{"unscoped-token", true, http.StatusBadRequest},
	} {
		request := httptest.NewRequest(http.MethodGet, Path+"/networks", nil)
		request.Header.Set("X-Auth-Token", test.token)
		response := httptest.NewRecorder()
		before := generated
		beforeHandled := handled
		handler := h.withIdentity(next)
		if test.project {
			handler = h.withProject(next)
		}

		handler.ServeHTTP(response, request)

		assert.Equal(t, test.status, response.Code)
		assert.Equal(t, before+1, generated)
		assert.Equal(t, []string{fmt.Sprintf("injected-request-%d", generated)},
			response.Header().Values("X-Openstack-Request-Id"))
		assert.Empty(t, response.Header().Get("X-Compute-Request-Id"))
		assert.Equal(t, beforeHandled+1, handled)
	}
}
