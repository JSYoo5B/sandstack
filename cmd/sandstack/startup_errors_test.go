package main

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setRequiredVariables(t *testing.T) {
	t.Helper()
	t.Setenv("SANDSTACK_USERNAME", "fixture-user")
	t.Setenv("SANDSTACK_PASSWORD", "fixture-password")
	t.Setenv("SANDSTACK_PROJECT", "fixture-project")
	t.Setenv("SANDSTACK_ADMIN_TOKEN", "fixture-admin-token")
}

func TestRunNamesEveryMissingVariable(t *testing.T) {
	setRequiredVariables(t)
	t.Setenv("SANDSTACK_USERNAME", "")
	t.Setenv("SANDSTACK_ADMIN_TOKEN", "")

	err := run(t.Context())

	assert.EqualError(t, err,
		"required environment variables are not set: SANDSTACK_USERNAME, SANDSTACK_ADMIN_TOKEN")
}

func TestRunNamesTheListenVariableWhenTheAddressIsTaken(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = taken.Close() })
	setRequiredVariables(t)
	t.Setenv("SANDSTACK_LISTEN_ADDR", taken.Addr().String())

	err = run(t.Context())

	assert.ErrorContains(t, err, "SANDSTACK_LISTEN_ADDR")
	assert.ErrorContains(t, err, taken.Addr().String())
}
