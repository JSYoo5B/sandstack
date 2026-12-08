package identity

import (
	"crypto/pbkdf2"
	"crypto/sha512"
	"crypto/subtle"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const (
	passwordSelfServiceDisabledMessage = "You cannot change your password at this time due to password policy " +
		"disallowing password changes. Please contact your administrator to reset your password."

	bcryptPasswordLimit = 72
	passwordHashRounds  = 1000
)

func (s *Service) ChangePassword(userID, originalPassword, replacement string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	user, found := s.resources.GetUser(userID)
	if !found || !passwordMatches(user, originalPassword) {
		return ErrInvalidCredentials
	}
	if !user.Enabled {
		return UserDisabledError{UserID: userID}
	}
	if user.Options.Flag(domain.LockPasswordOption) {
		return ValidationError{Message: passwordSelfServiceDisabledMessage}
	}
	now := s.now()
	user.SetPassword(newPassword(user.ID, replacement, now, true), now)
	if !s.resources.UpdateUser(user) {
		return ErrInvalidCredentials
	}
	s.store.RemoveUser(userID)
	s.emitRevocation(domain.RevocationEvent{UserID: &userID})
	return nil
}

type UserDisabledError struct {
	UserID string
}

func (e UserDisabledError) Error() string {
	return "The account is disabled for user: " + e.UserID + "."
}

func newPassword(userID, password string, now time.Time, selfService bool) domain.Password {
	salt := []byte(userID)
	return domain.Password{Salt: salt, Hash: hashPassword(password, salt), CreatedAt: now, SelfService: selfService}
}

func passwordMatches(user domain.UserRecord, provided string) bool {
	current, found := user.Password()
	if !found || !current.Set() {
		return false
	}
	return subtle.ConstantTimeCompare(hashPassword(provided, current.Salt), current.Hash) == 1
}

func hashPassword(password string, salt []byte) []byte {
	key := bcryptPasswordKey(password)
	hash, err := pbkdf2.Key(sha512.New, string(key[:]), salt, passwordHashRounds, sha512.Size)
	if err != nil {
		return nil
	}
	return hash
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
