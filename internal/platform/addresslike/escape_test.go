package addresslike_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/JSYoo5B/sandstack/internal/platform/addresslike"
)

func TestEscapeDependsOnDatabase(t *testing.T) {
	for operand, want := range map[string]bool{
		"":            false,
		"10.%":        false,
		"10.+":        false,
		`10\.20`:      true,
		`10\.%`:       true,
		`\d`:          true,
		`fe80\:\:`:    true,
		`10\.\d+`:     false,
		`^10\.20`:     false,
		`10\.20\`:     false,
		`10\%`:        false,
		`10\_`:        false,
		`10\\.20`:     false,
		`10\.x`:       false,
		"10\\.\u00e9": true,
	} {
		assert.Equal(t, want, addresslike.EscapeDependsOnDatabase(operand), operand)
	}
}
