package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/JSYoo5B/sandstack/internal/domain/compute"
)

func TestClearFaultKeepsTheLatestRecordedFault(t *testing.T) {
	earlier := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	server := compute.Server{
		Fault:     &compute.Fault{Message: "earlier", CreatedAt: earlier},
		PastFault: &compute.Fault{Message: "later", CreatedAt: earlier.Add(time.Second)},
	}

	server.ClearFault()

	assert.Nil(t, server.Fault)
	assert.Equal(t, "later", server.LatestFault().Message)
}
