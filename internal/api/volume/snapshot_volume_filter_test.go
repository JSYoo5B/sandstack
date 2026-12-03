package volume

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSnapshotVolumeQueryUsesLastLiteralWithoutBroadeningOtherLists(t *testing.T) {
	for _, values := range [][]string{{"not-a-uuid"}, {""}, {"ignored", "eq:literal"}, {"ignored", "https://volume.test/volumes/id"}} {
		options, err := parseDetailListQuery(url.Values{"volume_id": values}, "snapshot", minVersion)
		require.NoError(t, err)
		require.NotNil(t, options.snapshotVolumeID)
		assert.Equal(t, values[len(values)-1], *options.snapshotVolumeID)
	}
	options, err := parseDetailListQuery(nil, "snapshot", minVersion)
	require.NoError(t, err)
	assert.Nil(t, options.snapshotVolumeID)
	_, err = parseDetailListQuery(url.Values{"volume_id": {"id"}}, "volume", minVersion)
	assert.Error(t, err)
	// Backup volume_id is handled by its own request parser, rather than this snapshot option.
	_, err = parseDetailListQuery(url.Values{"volume_id": {"id"}}, "backup", minVersion)
	assert.Error(t, err)
}
