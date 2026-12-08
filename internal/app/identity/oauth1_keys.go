package identity

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"math/big"
)

// Keystone samples eight distinct characters after excluding visually ambiguous
// characters. Sampling uses the service's injected entropy reader.
func (s *Service) newOAuth1Verifier() (string, error) {
	remaining := []byte("abcdefghkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789")
	verifier := make([]byte, 8)
	if s.entropy == nil {
		return "", ErrResourceGeneration
	}
	for i := range verifier {
		choice, err := rand.Int(s.entropy, big.NewInt(int64(len(remaining))))
		if err != nil {
			return "", ErrResourceGeneration
		}
		index := int(choice.Int64())
		verifier[i] = remaining[index]
		remaining = append(remaining[:index], remaining[index+1:]...)
	}
	return string(verifier), nil
}

func (s *Service) newOAuth1Key() (string, error) {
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
