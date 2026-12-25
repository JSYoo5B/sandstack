package identity_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

func TestIssuedTokenDoesNotStartWithADash(t *testing.T) {
	fixture, credentials := testIdentity()
	service := newService(fixture, credentials.Password, time.Hour, time.Now,
		func() string { return "-_entropy" }, store.New(), store.NewApplicationCredentials(), nil)

	token, err := service.Authenticate(credentials)

	require.NoError(t, err)
	assert.Equal(t, "gAAAAA", token.ID[:6])
	assert.NoError(t, service.Validate(token.ID))
}
