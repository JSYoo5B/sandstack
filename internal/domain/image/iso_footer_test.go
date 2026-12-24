package image_test

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// https://opendev.org/openstack/oslo.utils/src/tag/10.3.0/oslo_utils/imageutils/format_inspector.py
func TestInspectDataMeasuresISOPrimaryVolumeDescriptors(t *testing.T) {
	header := func(change func(header []byte)) string {
		data := []byte(isoImage(100))
		change(data[32*1024:])
		return string(data)
	}
	for _, test := range []struct {
		name, data string
		want       int64
	}{
		{"UDF NSR02", header(func(h []byte) { copy(h[1:6], "NSR02") }), 100 * 2048},
		{"UDF NSR03", header(func(h []byte) { copy(h[1:6], "NSR03") }), 100 * 2048},
		{"other descriptor type", header(func(h []byte) { h[0] = 0 }), 0},
		{"512-byte blocks", header(func(h []byte) { binary.LittleEndian.PutUint16(h[128:130], 512) }), 100 * 512},
		{"descriptor at the end", isoImage(100)[:34*1024], 100 * 2048},
	} {
		t.Run(test.name, func(t *testing.T) {
			size, err := domain.InspectData("bare", "iso", test.data)

			require.NoError(t, err)
			assert.Equal(t, test.want, size)
		})
	}

	_, err := domain.InspectData("bare", "iso", isoImage(100)[:34*1024-1])
	assert.EqualError(t, err, "Image disk_format iso does not match stream data raw")
}

func TestInspectDataChecksStreamOptimizedVMDKFooter(t *testing.T) {
	valid := streamOptimizedVMDK(1)
	size, err := domain.InspectData("bare", "vmdk", valid)
	require.NoError(t, err)
	assert.EqualValues(t, 2048*512, size)

	footer := len(valid) - 1536
	for _, test := range []struct {
		name   string
		offset int
		value  byte
	}{
		{"footer marker size", footer + 8, 1},
		{"footer marker type", footer + 12, 0},
		{"footer marker padding", footer + 511, 1},
		{"footer signature", footer + 512, 'X'},
		{"footer descriptor location", footer + 512 + 28, 2},
		{"footer descriptor size", footer + 512 + 36, 2},
		{"end marker value", footer + 1024, 1},
		{"end marker size", footer + 1024 + 8, 1},
		{"end marker type", footer + 1024 + 12, 3},
		{"end marker padding", footer + 1535, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := []byte(valid)
			data[test.offset] = test.value

			_, err := domain.InspectData("bare", "vmdk", string(data))

			assert.EqualError(t, err, "Image failed safety checks")
		})
	}

	markerValue := []byte(valid)
	markerValue[footer] = 9
	_, err = domain.InspectData("bare", "vmdk", string(markerValue))
	assert.NoError(t, err)
}
