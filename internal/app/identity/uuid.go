package identity

import (
	"encoding/hex"
	"io"
)

func (s *Service) newUUID4Hex() (string, error) {
	if s.entropy == nil {
		return "", ErrResourceGeneration
	}
	var bytes [16]byte
	if _, err := io.ReadFull(s.entropy, bytes[:]); err != nil {
		return "", ErrResourceGeneration
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	return hex.EncodeToString(bytes[:]), nil
}
