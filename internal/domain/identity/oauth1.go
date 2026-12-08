package identity

import (
	"slices"
	"time"
)

type OAuth1RequestToken struct {
	ID         string
	Secret     string
	ConsumerID string
	ProjectID  string
	UserID     string
	Verifier   string
	RoleIDs    []string
	ExpiresAt  time.Time
}

func (t OAuth1RequestToken) Clone() OAuth1RequestToken {
	t.RoleIDs = slices.Clone(t.RoleIDs)
	return t
}

type OAuth1AccessToken struct {
	ID         string
	Secret     string
	ConsumerID string
	ProjectID  string
	UserID     string
	RoleIDs    []string
	ExpiresAt  time.Time
}

func (t OAuth1AccessToken) Clone() OAuth1AccessToken {
	t.RoleIDs = slices.Clone(t.RoleIDs)
	return t
}

func (t OAuth1AccessToken) WithoutSecret() OAuth1AccessToken {
	t = t.Clone()
	t.Secret = ""
	return t
}

type OAuth1Token struct {
	AccessTokenID string
	ConsumerID    string
}
