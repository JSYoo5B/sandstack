package identity

import "crypto/subtle"

const bcryptPasswordLimit = 72

func (s *Service) ChangePassword(userID, originalPassword, newPassword string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.accounts {
		current := &s.accounts[i]
		if current.fixture.User.ID != userID {
			continue
		}
		if !passwordMatches(originalPassword, current.password) {
			return ErrInvalidCredentials
		}
		current.password = newPassword
		s.store.RemoveUser(userID)
		return nil
	}
	return ErrInvalidCredentials
}

func passwordMatches(provided, stored string) bool {
	providedKey := bcryptPasswordKey(provided)
	storedKey := bcryptPasswordKey(stored)
	return subtle.ConstantTimeCompare(providedKey[:], storedKey[:]) == 1
}

// Bcrypt expands the NUL-terminated password cyclically into a 72-byte key.
// An input of at least 72 bytes fills the key before its terminator is read.
func bcryptPasswordKey(password string) [bcryptPasswordLimit]byte {
	var key [bcryptPasswordLimit]byte
	copy(key[:], password)
	period := len(password) + 1
	for i := period; i < len(key); i++ {
		key[i] = key[i%period]
	}
	return key
}
