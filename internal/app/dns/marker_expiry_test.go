package dns_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/dns"
)

func TestDeletedZoneMarkerExpiresAfterSevenDays(t *testing.T) {
	box, owner := newSandbox(t), member("one")
	deleted := box.zone(owner, "a.example.").ID
	_, err := box.DeleteZone(owner, deleted)
	require.NoError(t, err)
	query := dns.ListQuery{Limit: 2, Marker: &deleted}

	box.clock = box.clock.Add(7 * 24 * time.Hour)
	_, keptErr := box.ListZones(owner, query)
	box.clock = box.clock.Add(time.Second)
	_, expiredErr := box.ListZones(owner, query)

	assert.NoError(t, keptErr)
	assert.Error(t, expiredErr)
}
