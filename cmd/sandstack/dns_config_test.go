package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigReadsDNSService(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		t.Run("value "+value, func(t *testing.T) {
			config, err := loadConfig(func(name string) string {
				if name == "SANDSTACK_DNS" {
					return value
				}
				return ""
			})

			require.NoError(t, err)
			assert.Equal(t, want, config.DNS)
		})
	}
}

func TestRunRefusesUnreadableDNSService(t *testing.T) {
	t.Setenv("SANDSTACK_DNS", "yes")

	err := run(t.Context())

	assert.ErrorContains(t, err, "SANDSTACK_DNS must be a boolean")
}
