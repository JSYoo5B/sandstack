package authtoken

import (
	"net/http"
	"net/http/httptest"
	"testing"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/stretchr/testify/assert"
)

func TestMiddlewareAuthorizesTheReceivedPathAsWebObQuotesIt(t *testing.T) {
	var paths []string
	handler := Middleware(func(request appidentity.ServiceRequest) (appidentity.ServiceAuthorization, error) {
		paths = append(paths, request.Path)
		return appidentity.ServiceAuthorization{Token: request.Token}, nil
	}, Service{Type: "image", Mount: "/image", VersionsAreAnonymous: true})(http.NotFoundHandler())
	request := httptest.NewRequest(http.MethodGet, "/image/v2/images/a%20b%2Fc:d%3F.json?x=1", nil)
	request.URL.Path = "/image/v2/rewritten"

	handler.ServeHTTP(httptest.NewRecorder(), request)

	assert.Equal(t, []string{"/image/v2/images/a%20b/c:d%3F.json"}, paths)
}
