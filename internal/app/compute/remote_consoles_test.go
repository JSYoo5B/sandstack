package compute_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L4828-L4850
func TestConsoleTokensExpireAndReset(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := domain.Server{ID: "server", ProjectID: "project", Placed: true}
	service := app.New(seed, func() time.Time { return now }, nil)
	issue := func() string {
		t.Helper()
		url, err := service.RemoteConsole(seed.ProjectID, seed.ID, "vnc", "novnc")
		require.NoError(t, err)
		_, token, found := strings.Cut(url, "%3D")
		require.True(t, found, url)
		return token
	}
	valid := func(token string) bool {
		_, found := service.ConsoleConnection(token)
		return found
	}

	first := issue()
	now = now.Add(599 * time.Second)
	second := issue()
	beforeExpiry := valid(first)
	now = now.Add(time.Second)
	atExpiry := valid(first)
	younger := valid(second)
	service.Reset()
	afterReset := valid(second)

	assert.NotEqual(t, first, second)
	assert.True(t, beforeExpiry)
	assert.False(t, atExpiry)
	assert.True(t, younger)
	assert.False(t, afterReset)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L215-L231
func TestConsoleRequiresAHost(t *testing.T) {
	seed := domain.Server{ID: "server", ProjectID: "project"}
	service := app.New(seed, time.Now, nil)

	_, err := service.RemoteConsole(seed.ProjectID, seed.ID, "vnc", "novnc")

	var notReady *app.NotReadyError
	assert.ErrorAs(t, err, &notReady)
}
