package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigReadsLoadBalancer(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true, "1": true} {
		t.Run("value "+value, func(t *testing.T) {
			config, err := loadConfig(func(name string) string {
				if name == "SANDSTACK_LOAD_BALANCER" {
					return value
				}
				return ""
			})

			require.NoError(t, err)
			assert.Equal(t, want, config.LoadBalancer)
		})
	}
}

func TestRunRefusesUnreadableLoadBalancer(t *testing.T) {
	t.Setenv("SANDSTACK_LOAD_BALANCER", "yes")

	err := run(t.Context())

	assert.ErrorContains(t, err, "SANDSTACK_LOAD_BALANCER must be a boolean")
}
