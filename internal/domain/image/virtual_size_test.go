package image_test

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func qcow2Header(virtualSize uint64) string {
	header := make([]byte, 512)
	copy(header, "QFI\xfb")
	binary.BigEndian.PutUint32(header[4:8], 3)
	binary.BigEndian.PutUint64(header[24:32], virtualSize)
	return string(header)
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L620-L697
func TestVirtualSizeFollowsGlanceInspection(t *testing.T) {
	qcow2 := qcow2Header(1 << 20)
	for _, test := range []struct {
		name, containerFormat, diskFormat, data string
		want                                    int64
	}{
		{"qcow2 header", "bare", "qcow2", qcow2, 1 << 20},
		{"raw bytes", "bare", "raw", "raw bytes", int64(len("raw bytes"))},
		{"raw claim of qcow2 data", "bare", "raw", qcow2, int64(len(qcow2))},
		{"qcow2 claim of raw data", "bare", "qcow2", strings.Repeat("x", 600), 0},
		{"short qcow2 header", "bare", "qcow2", qcow2[:100], 0},
		{"empty raw", "bare", "raw", "", 0},
		{"non-bare container", "ovf", "qcow2", qcow2, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, domain.VirtualSize(test.containerFormat, test.diskFormat, test.data))
		})
	}
}
