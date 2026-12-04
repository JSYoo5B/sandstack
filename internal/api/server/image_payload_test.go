package server_test

import "encoding/binary"

const qcow2VirtualSize = 1 << 20

func qcow2Bytes(tail ...byte) []byte {
	header := make([]byte, 512)
	copy(header, "QFI\xfb")
	binary.BigEndian.PutUint32(header[4:8], 3)
	binary.BigEndian.PutUint64(header[24:32], qcow2VirtualSize)
	return append(header, tail...)
}

func qcow2Text(tail string) string {
	return string(qcow2Bytes([]byte(tail)...))
}
