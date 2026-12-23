package identity

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

func TestTokenRequestBodyBoundaries(t *testing.T) {
	const valid = `{
		"auth": {
			"identity": {
				"methods": ["password"],
				"password": {"user": {"id": "fixture-user", "password": "fixture-password"}}
			},
			"scope": {"project": {"id": "fixture-project"}}
		}
	}`
	limit := valid + strings.Repeat(" ", maxTokenRequestBytes-len(valid))

	t.Run("at size limit", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(limit))

		grant, err := readTokenRequest(httptest.NewRecorder(), r)

		require.NoError(t, err)
		require.NotNil(t, grant.password)
		assert.Equal(t, "fixture-user", grant.password.User.ID)
		assert.Equal(t, "fixture-project", grant.password.Scope.Project.ID)
	})

	t.Run("padding exceeds size limit", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(limit+" "))

		_, err := readTokenRequest(httptest.NewRecorder(), r)

		var tooLarge *http.MaxBytesError
		require.ErrorAs(t, err, &tooLarge)
		assert.EqualValues(t, maxTokenRequestBytes, tooLarge.Limit)
	})

	t.Run("second JSON value", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(valid+`{}`))

		_, err := readTokenRequest(httptest.NewRecorder(), r)

		var invalid appidentity.ValidationError
		assert.ErrorAs(t, err, &invalid)
	})
}

func TestTokenRequestPreservesProofOrderAndIgnoresUnselectedPayloads(t *testing.T) {
	body := `{"auth":{"identity":{"methods":["token","password","token"],` +
		`"token":{"id":"existing-token"},"password":{"user":{"id":"user-id","password":"secret"}},` +
		`"oauth1":{"unused":true}},"scope":"unscoped"}}`
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	grant, err := readTokenRequest(httptest.NewRecorder(), request)
	require.NoError(t, err)
	assert.Equal(t, []string{"token", "password"}, grant.methods)
	require.NotNil(t, grant.token)
	require.NotNil(t, grant.password)
	assert.Equal(t, "existing-token", grant.token.ID)
	assert.Equal(t, "user-id", grant.password.User.ID)
	assert.True(t, grant.scope.Unscoped)
	assert.Equal(t, grant.scope, grant.password.Scope)
	assert.Equal(t, grant.scope, grant.token.Scope)
	assert.False(t, grant.oauth1)
}

func TestTokenRequestDoesNotAuthenticateThroughReceiptMethod(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"auth":{"identity":{"methods":[]}}}`))
	grant, err := readTokenRequest(httptest.NewRecorder(), request)
	require.NoError(t, err)
	assert.Empty(t, grant.methods)
	request = httptest.NewRequest(http.MethodPost, "/",
		strings.NewReader(`{"auth":{"identity":{"methods":["receipt"],"receipt":{}}}}`))
	_, err = readTokenRequest(httptest.NewRecorder(), request)
	var unsupported unsupportedAuthMethodError
	assert.ErrorAs(t, err, &unsupported)
}
