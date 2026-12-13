package volume

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSnapshotVolumeQueryUsesLastLiteralWithoutBroadeningOtherLists(t *testing.T) {
	for _, values := range [][]string{{"not-a-uuid"}, {""}, {"ignored", "eq:literal"}, {"ignored", "https://volume.test/volumes/id"}} {
		options, err := parseDetailListQuery(url.Values{"volume_id": values}.Encode(), "snapshot", minVersion, false)
		require.NoError(t, err)
		require.NotNil(t, options.snapshotFilter.VolumeID)
		assert.Equal(t, values[len(values)-1], *options.snapshotFilter.VolumeID)
	}
	options, err := parseDetailListQuery("", "snapshot", minVersion, false)
	require.NoError(t, err)
	assert.Nil(t, options.snapshotFilter.VolumeID)

	volumeOptions, volumeErr := parseDetailListQuery("volume_id=id", "volume", minVersion, false)
	_, rejectedErr := parseDetailListQuery("volume_id=id", "volume", Version{Major: 3, Minor: 31}, false)
	backupOptions, backupErr := parseDetailListQuery("volume_id=id", "backup", minVersion, false)

	require.NoError(t, volumeErr)
	assert.Zero(t, volumeOptions.filter)
	assert.EqualError(t, rejectedErr, "Invalid filters volume_id are found in query options.")
	require.NoError(t, backupErr)
	require.NotNil(t, backupOptions.backupFilter.VolumeID)
	assert.Equal(t, "id", *backupOptions.backupFilter.VolumeID)
}
