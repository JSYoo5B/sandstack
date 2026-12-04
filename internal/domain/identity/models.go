package identity

import "time"

type Domain struct {
	ID          string
	Name        string
	Description string
}

type User struct {
	ID     string
	Name   string
	Domain Domain
}

type Project struct {
	ID     string
	Name   string
	Domain Domain
}

type Role struct {
	ID   string
	Name string
}

type Group struct {
	ID       string
	Name     string
	DomainID string
}

type Fixture struct {
	User    User
	Project Project
	Role    Role
}

type Token struct {
	ID           string
	AuditID      string
	AuditChainID string
	Unscoped     bool
	IssuedAt     time.Time
	ExpiresAt    time.Time
	Fixture      Fixture
	Roles        []Role

	ApplicationCredential *ApplicationCredential
}

// AllowExpiredTokenWindow matches Keystone's default introspection grace period.
const AllowExpiredTokenWindow = 48 * time.Hour

type TokenRecord struct {
	ID           string
	AuditID      string
	AuditChainID string
	Unscoped     bool
	IssuedAt     time.Time
	ExpiresAt    time.Time
	UserID       string
	CredentialID string
}

type Selector struct {
	ID         string
	Name       string
	DomainID   string
	DomainName string
}

type Credentials struct {
	User             Selector
	Project          Selector
	Password         string
	UnavailableScope bool
}

type TokenAuth struct {
	ID               string
	Project          Selector
	UnavailableScope bool
}

type ApplicationCredential struct {
	ID           string
	Name         string
	Description  *string
	UserID       string
	ProjectID    string
	Roles        []Role
	ExpiresAt    *time.Time
	Unrestricted *bool
	SecretSalt   []byte
	SecretHash   []byte
}

func (c ApplicationCredential) Restricted() bool {
	return c.Unrestricted == nil || !*c.Unrestricted
}

type ApplicationCredentialRequest struct {
	Name         string
	Description  *string
	Secret       string
	ExpiresAt    *time.Time
	Unrestricted *bool
	Roles        []Selector
}

type ApplicationCredentialAuth struct {
	ID     string
	Name   string
	User   Selector
	Secret string
}
