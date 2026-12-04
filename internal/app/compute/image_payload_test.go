package compute_test

import "encoding/binary"

func qcow2Data(content string) string {
	header := make([]byte, 512)
	copy(header, "QFI\xfb")
	binary.BigEndian.PutUint32(header[4:8], 3)
	binary.BigEndian.PutUint64(header[24:32], 1<<20)
	return string(header) + content
}
