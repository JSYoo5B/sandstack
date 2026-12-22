package identity

import (
	"slices"
	"time"
)

type UserRecord struct {
	ID               string
	Name             string
	DomainID         string
	Enabled          bool
	DefaultProjectID string
	Options          Attributes
	Extra            Attributes
	Passwords        []Password
	CreatedAt        time.Time
	LastActiveAt     *time.Time
	FailedAuthCount  int
	FailedAuthAt     *time.Time
	Federated        []FederatedIdentity
	Shadow           bool
}

type Password struct {
	Salt        []byte
	Hash        []byte
	CreatedAt   time.Time
	ExpiresAt   *time.Time
	SelfService bool
}

func (p Password) Clone() Password {
	p.Salt = slices.Clone(p.Salt)
	p.Hash = slices.Clone(p.Hash)
	p.ExpiresAt = cloneTime(p.ExpiresAt)
	return p
}

func (p Password) Set() bool {
	return p.Hash != nil
}

func (u UserRecord) Clone() UserRecord {
	if u.Federated != nil {
		groups := make([]FederatedIdentity, len(u.Federated))
		for i, group := range u.Federated {
			groups[i] = group.Clone()
		}
		u.Federated = groups
	}
	u.Options = u.Options.Clone()
	u.Extra = u.Extra.Clone()
	if u.Passwords != nil {
		passwords := make([]Password, len(u.Passwords))
		for i, password := range u.Passwords {
			passwords[i] = password.Clone()
		}
		u.Passwords = passwords
	}
	u.LastActiveAt = cloneTime(u.LastActiveAt)
	u.FailedAuthAt = cloneTime(u.FailedAuthAt)
	return u
}

func (u UserRecord) Password() (Password, bool) {
	if len(u.Passwords) == 0 {
		return Password{}, false
	}
	return u.Passwords[len(u.Passwords)-1].Clone(), true
}

func (u UserRecord) PasswordExpiresAt() *time.Time {
	password, ok := u.Password()
	if !ok {
		return nil
	}
	return password.ExpiresAt
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}

const (
	LockPasswordOption = "lock_password"

	UniqueLastPasswordCount = 0
)

func (u *UserRecord) SetPassword(password Password, now time.Time) {
	keep := UniqueLastPasswordCount
	if keep == 0 {
		keep = 1
	}
	if len(u.Passwords) > keep {
		u.Passwords = slices.Clone(u.Passwords[len(u.Passwords)-keep:])
	}
	for i := range u.Passwords {
		if expiresAt := u.Passwords[i].ExpiresAt; expiresAt == nil || expiresAt.After(now) {
			expired := now
			u.Passwords[i].ExpiresAt = &expired
		}
	}
	u.Passwords = append(u.Passwords, password)
}
