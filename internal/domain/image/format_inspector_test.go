package image_test

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func patched(data string, offset int, value ...byte) string {
	bytes := []byte(data)
	copy(bytes[offset:], value)
	return string(bytes)
}

func mbrDisk(entry []byte) string {
	disk := make([]byte, 1024)
	copy(disk[446:], entry)
	binary.LittleEndian.PutUint16(disk[510:512], 0xAA55)
	return string(disk)
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L597-L697
func TestInspectDataRejectsMismatchedFormats(t *testing.T) {
	qcow2 := qcow2Header(1 << 20)
	for _, test := range []struct {
		name, diskFormat, data, message string
	}{
		{"raw bytes", "qcow2", "hello", "Image disk_format qcow2 does not match stream data raw"},
		{"short qcow2 header", "qcow2", qcow2[:200], "Image disk_format qcow2 does not match stream data raw"},
		{"vmdk", "qcow2", "KDMV" + strings.Repeat("\x00", 1020), "Image disk_format qcow2 does not match stream data vmdk"},
		{"mbr", "qcow2", mbrDisk(nil), "Image disk_format qcow2 does not match stream data gpt"},
		{"backing file", "qcow2", patched(qcow2, 15, 1), "Image failed safety checks"},
		{"data file", "qcow2", patched(qcow2, 0x4f, 0x04), "Image failed safety checks"},
		{"unknown feature", "qcow2", patched(qcow2, 0x4f, 0x10), "Image failed safety checks"},
		{"version 4", "qcow2", patched(qcow2, 7, 4), "Image failed safety checks"},
		{"raw claim of unsafe qcow2", "raw", patched(qcow2, 15, 1), "Image failed safety checks"},
		{"mbr without partitions", "raw", mbrDisk(nil), "Image failed safety checks"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := domain.InspectData("bare", test.diskFormat, test.data)

			require.Error(t, err)
			assert.Equal(t, test.message, err.Error())
		})
	}
}

func TestInspectDataAcceptsMatchingFormats(t *testing.T) {
	qcow2 := qcow2Header(1 << 20)
	for _, test := range []struct {
		name, containerFormat, diskFormat, data string
		want                                    int64
	}{
		{"qcow2", "bare", "qcow2", qcow2, 1 << 20},
		{"qcow2 version 2", "bare", "qcow2", patched(qcow2, 7, 2), 1 << 20},
		{"raw", "bare", "raw", "hello", 5},
		{"raw claim of qcow2", "bare", "raw", qcow2, int64(len(qcow2))},
		{"mbr partition", "bare", "raw", mbrDisk([]byte{0x80, 1, 1, 0, 0x83}), 1024},
		{"uninspected disk format", "bare", "ami", "hello", 0},
		{"non-bare container", "ovf", "qcow2", "hello", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			size, err := domain.InspectData(test.containerFormat, test.diskFormat, test.data)

			require.NoError(t, err)
			assert.Equal(t, test.want, size)
		})
	}
}
