package identity_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
)

func TestMappingFormatWidthIsBounded(t *testing.T) {
	assertion := map[string]any{"UserName": "bwilliams"}

	padded, err := app.ProcessMappingRules(rulesFromJSON(t, "1.0", `[
		{"local": [{"user": {"name": "{0:>12}"}}], "remote": [{"type": "UserName"}]}
	]`), assertion)
	require.NoError(t, err)
	require.NotNil(t, padded.User)
	assert.Equal(t, "   bwilliams", padded.User["name"])

	_, err = app.ProcessMappingRules(rulesFromJSON(t, "1.0", `[
		{"local": [{"user": {"name": "{0:>1000000000000000000}"}}], "remote": [{"type": "UserName"}]}
	]`), assertion)
	assert.ErrorIs(t, err, app.ErrUnexpected)
}
