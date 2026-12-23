package volume

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const genericNotFoundBody = `{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`

func TestVersionAllowsWritesGenericNotFoundBelowMinimum(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(versionHeader, "volume 3.39")
	response := httptest.NewRecorder()
	versioned, ok := acceptVersion(response, request, Version{Major: 3, Minor: 44})
	require.True(t, ok)

	allowed := versionAllows(response, versioned, 3, 40)

	assert.False(t, allowed)
	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, genericNotFoundBody, response.Body.String())
	assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
	assert.Equal(t, "volume 3.39", response.Header().Get(versionHeader))
	assert.Equal(t, []string{versionHeader}, response.Header().Values("Vary"))
}

func TestVersionAllowsAcceptsMinimumAndLaterVersions(t *testing.T) {
	for _, requested := range []string{"volume 3.40", "volume 3.44", "volume latest"} {
		t.Run(requested, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.Header.Set(versionHeader, requested)
			response := httptest.NewRecorder()
			versioned, ok := acceptVersion(response, request, Version{Major: 3, Minor: 44})
			require.True(t, ok)

			allowed := versionAllows(response, versioned, 3, 40)

			assert.True(t, allowed)
			assert.Empty(t, response.Body.String())
		})
	}
}

func TestFromVersionRunsAfterAuthenticationNegotiationAndProjectCheck(t *testing.T) {
	handled := 0
	h := handler{
		projectForToken: func(token string) (string, error) {
			if token == "project-token" {
				return "project", nil
			}
			return "", errors.New("invalid token")
		},
		tokenContext: projectTokenContext,
		newRequestID: func() string { return "request" },
		maxVersion:   Version{Major: 3, Minor: 44},
	}
	router := chi.NewRouter()
	router.Get(Path+"/{projectID}/gated", h.withProject(fromVersion(3, 40,
		func(w http.ResponseWriter, _ *http.Request, _ string) {
			handled++
			w.WriteHeader(http.StatusNoContent)
		},
	)))

	for _, test := range []struct {
		name    string
		token   string
		version string
		target  string
		status  int
		body    string
	}{
		{"missing token", "", "volume 3.0", "/project/gated", http.StatusUnauthorized,
			`{"error": {"code": 401, "title": "Unauthorized", ` +
				`"message": "The request you have made requires authentication."}}`},
		{"unsupported version", "project-token", "volume 3.45", "/project/gated", http.StatusNotAcceptable,
			`{"computeFault":{"code":406,"message":"Version 3.45 is not supported by the API. ` +
				`Minimum is 3.0 and maximum is 3.44."}}`},
		{"other project", "project-token", "volume 3.0", "/other/gated", http.StatusBadRequest,
			`{"badRequest":{"code":400,"message":"The URL project does not match the token's project."}}`},
		{"below minimum", "project-token", "volume 3.39", "/project/gated", http.StatusNotFound,
			genericNotFoundBody},
		{"default version", "project-token", "", "/project/gated", http.StatusNotFound,
			genericNotFoundBody},
		{"below minimum with query", "project-token", "volume 3.0", "/project/gated?unknown=1",
			http.StatusNotFound, genericNotFoundBody},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, Path+test.target, nil)
			if test.token != "" {
				request.Header.Set("X-Auth-Token", test.token)
			}
			if test.version != "" {
				request.Header.Set(versionHeader, test.version)
			}
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			assert.Equal(t, test.status, response.Code)
			assert.JSONEq(t, test.body, response.Body.String())
		})
	}
	require.Zero(t, handled)

	request := httptest.NewRequest(http.MethodGet, Path+"/project/gated", nil)
	request.Header.Set("X-Auth-Token", "project-token")
	request.Header.Set(versionHeader, "volume 3.40")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	assert.Equal(t, http.StatusNoContent, response.Code)
	assert.Equal(t, 1, handled)
	assert.Equal(t, "volume 3.40", response.Header().Get(versionHeader))
	assert.Equal(t, "request", response.Header().Get("X-Openstack-Request-Id"))
}

func TestFromVersionNotFoundCarriesVersionAndRequestIDHeaders(t *testing.T) {
	h := handler{
		projectForToken: func(string) (string, error) { return "project", nil },
		tokenContext:    projectTokenContext,
		newRequestID:    func() string { return "request" },
		maxVersion:      Version{Major: 3, Minor: 44},
	}
	router := chi.NewRouter()
	router.Get(Path+"/{projectID}/gated", h.withProject(fromVersion(3, 12,
		func(http.ResponseWriter, *http.Request, string) {},
	)))
	request := httptest.NewRequest(http.MethodGet, Path+"/project/gated", nil)
	request.Header.Set("X-Auth-Token", "project-token")
	request.Header.Set(versionHeader, "volume 3.11")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.Equal(t, "volume 3.11", response.Header().Get(versionHeader))
	assert.Equal(t, []string{versionHeader}, response.Header().Values("Vary"))
	assert.Equal(t, "request", response.Header().Get("X-Openstack-Request-Id"))
	assert.Equal(t, "request", response.Header().Get("X-Compute-Request-Id"))
}

func TestWritePolicyRefusalNamesTheRule(t *testing.T) {
	response := httptest.NewRecorder()

	writePolicyRefusal(response, "clusters:get_all")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t,
		`{"forbidden":{"code":403,"message":"Policy doesn't allow clusters:get_all to be performed."}}`,
		response.Body.String(),
	)
	assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
}
