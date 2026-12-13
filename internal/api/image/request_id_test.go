package image

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

func TestImageRequestIDFactoryRunsOnlyAfterProjectAuthentication(t *testing.T) {
	generated, handled := 0, 0
	h := handler{
		tokenContext: func(token string) (appidentity.TokenContext, error) {
			switch token {
			case "project-token":
				return appidentity.TokenContext{ProjectID: "project"}, nil
			case "unscoped-token":
				return appidentity.TokenContext{UserID: "user"}, nil
			default:
				return appidentity.TokenContext{}, errors.New("invalid token")
			}
		},
		newRequestID: func() string {
			generated++
			return fmt.Sprintf("injected-request-%d", generated)
		},
	}
	next := h.withProject(func(w http.ResponseWriter, r *http.Request, caller app.Caller) {
		handled++
		assert.Equal(t, "project", caller.ProjectID)
		assert.Equal(t, fmt.Sprintf("injected-request-%d", generated), w.Header().Get("X-Openstack-Request-Id"))
		http.Error(w, "handler failure", http.StatusBadRequest)
	})
	for _, test := range []struct {
		tokens []string
		status int
	}{
		{nil, http.StatusUnauthorized},
		{[]string{"invalid-token"}, http.StatusUnauthorized},
		{[]string{"unscoped-token"}, http.StatusForbidden},
		{[]string{"project-token", "project-token"}, http.StatusUnauthorized},
	} {
		request := httptest.NewRequest(http.MethodGet, imageListPath, nil)
		request.Header["X-Auth-Token"] = test.tokens
		response := httptest.NewRecorder()

		next.ServeHTTP(response, request)

		assert.Equal(t, test.status, response.Code)
		assert.Empty(t, response.Header().Values("X-Openstack-Request-Id"))
	}
	require.Zero(t, generated)
	require.Zero(t, handled)
	for expected := 1; expected <= 2; expected++ {
		request := httptest.NewRequest(http.MethodGet, imageListPath, nil)
		request.Header.Set("X-Auth-Token", "project-token")
		response := httptest.NewRecorder()

		next.ServeHTTP(response, request)

		assert.Equal(t, http.StatusBadRequest, response.Code)
		assert.Equal(t, []string{fmt.Sprintf("injected-request-%d", expected)}, response.Header().Values("X-Openstack-Request-Id"))
		assert.Empty(t, response.Header().Get("X-Compute-Request-Id"))
		assert.Equal(t, expected, generated)
		assert.Equal(t, expected, handled)
	}
}
