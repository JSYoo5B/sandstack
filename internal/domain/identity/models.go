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
	ID                string
	AuditID           string
	AuditChainID      string
	Methods           []string
	IssuedAt          time.Time
	ExpiresAt         time.Time
	User              User
	PasswordExpiresAt *time.Time
	Project           *Project
	Domain            *Domain
	System            bool
	Roles             []Role

	ApplicationCredential *ApplicationCredential
	Trust                 *TokenTrust
	TrustRoles            []RoleRecord
	TrustProject          *Project
	OAuth1                *OAuth1Token
	Federation            *TokenFederation
	FederatedRoles        []RoleRecord
}

type TokenFederation struct {
	IdentityProviderID string
	ProtocolID         string
	GroupIDs           []string
}

type TokenTrust struct {
	ID            string
	TrustorUserID string
	TrusteeUserID string
	Impersonation bool
}

func (t Token) Unscoped() bool {
	return t.Project == nil && t.Domain == nil && !t.System && t.Trust == nil
}

// AllowExpiredTokenWindow matches Keystone's default introspection grace period.
const AllowExpiredTokenWindow = 48 * time.Hour

type TokenRecord struct {
	ID            string
	AuditID       string
	AuditChainID  string
	Methods       []string
	IssuedAt      time.Time
	ExpiresAt     time.Time
	UserID        string
	CredentialID  string
	AccessTokenID string
	ProjectID     string
	DomainID      string
	System        bool
	TrustID       string
	TrustorID     string
	Revoked       bool
	Federation    *TokenFederation
}

func (r TokenRecord) Unscoped() bool {
	return r.ProjectID == "" && r.DomainID == "" && !r.System && r.TrustID == ""
}

type Selector struct {
	ID         string
	Name       string
	DomainID   string
	DomainName string
}

type Scope struct {
	Project  Selector
	Domain   Selector
	System   bool
	TrustID  string
	Unscoped bool
}

func (s Scope) Requested() bool {
	return s.Project != (Selector{}) || s.Domain != (Selector{}) || s.System || s.TrustID != "" || s.Unscoped
}

type Credentials struct {
	User     Selector
	Password string
	Scope    Scope
}

type TokenAuth struct {
	ID    string
	Scope Scope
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
	System       *string
	AccessRules  []AccessRule
	SecretSalt   []byte
	SecretHash   []byte

	// RoleRecords are the current roles behind Roles. The service resolves
	// them for each response; the store does not hold them.
	RoleRecords []RoleRecord
}

func (c ApplicationCredential) Restricted() bool {
	return c.Unrestricted == nil || !*c.Unrestricted
}

type ApplicationCredentialRequest struct {
	Name              string
	Description       *string
	Secret            string
	ExpiresAt         *time.Time
	Unrestricted      *bool
	System            *string
	Roles             []Selector
	AccessRules       []AccessRule
	InvalidExpiration bool

	// IncompleteAccessRules holds the indexes of the AccessRules that omit a
	// service, path, or method. Only a stored rule's ID can complete them.
	IncompleteAccessRules []int
}

type ApplicationCredentialAuth struct {
	ID     string
	Name   string
	User   Selector
	Secret string

	// NamedUser is the name given beside the user's ID. The secret is checked
	// against the credential of this user.
	NamedUser Selector

	// UserNameMissing tells a user without an ID or name from an empty name.
	// Keystone reads the name only after it has found the domain.
	UserNameMissing bool
}
