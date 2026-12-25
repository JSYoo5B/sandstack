package loadbalancer_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/config.py#L683-L685
func TestDeletedLoadBalancerMarkerExpiresAfterSevenDays(t *testing.T) {
	policy, err := app.NewPolicy()
	require.NoError(t, err)
	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	service := app.New(&fakeNetworking{ports: make(map[string]app.Port)}, fakeHosting{}, nil, policy,
		func() time.Time { return clock }, func() string { return "balancer" })
	created := createBalancer(t, service)
	require.NoError(t, service.DeleteLoadBalancer(member, created.ID, false))

	clock = clock.Add(7 * 24 * time.Hour)
	_, kept := service.MarkedLoadBalancer(created.ID)
	clock = clock.Add(time.Second)
	_, expired := service.MarkedLoadBalancer(created.ID)

	assert.True(t, kept)
	assert.False(t, expired)
}
