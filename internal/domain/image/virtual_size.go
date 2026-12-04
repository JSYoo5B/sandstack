package image

import (
	"encoding/binary"
	"math"
	"strings"
)

const (
	qcow2Magic       = "QFI\xfb"
	qcow2HeaderBytes = 512
)

// VirtualSize returns the virtual size Glance records for uploaded data, or zero when it records none.
func VirtualSize(containerFormat, diskFormat, data string) int64 {
	if containerFormat != ContainerFormatBare {
		return 0
	}
	if diskFormat == DiskFormatRaw {
		return int64(len(data))
	}
	if diskFormat == DiskFormatQCOW2 && len(data) >= qcow2HeaderBytes && strings.HasPrefix(data, qcow2Magic) {
		size := binary.BigEndian.Uint64([]byte(data[24:32]))
		if size <= math.MaxInt64 {
			return int64(size)
		}
	}
	return 0
}
