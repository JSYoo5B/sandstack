package image

const (
	qcow2Magic       = "QFI\xfb"
	qcow2HeaderBytes = 512
)

// VirtualSize returns the virtual size Glance records for uploaded data, or zero when it records none.
func VirtualSize(containerFormat, diskFormat, data string) int64 {
	size, err := InspectData(containerFormat, diskFormat, data)
	if err != nil {
		return 0
	}
	return size
}
