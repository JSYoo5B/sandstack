package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
)

const EC2CredentialType = "ec2"

type CredentialRecord struct {
	ID        string
	UserID    string
	ProjectID string
	// EmptyProjectID tells a project ID given as "" from an absent one.
	EmptyProjectID bool
	Type           string
	Blob           string
	Extra          Attributes
}

func (c CredentialRecord) Clone() CredentialRecord {
	c.Extra = c.Extra.Clone()
	return c
}

type EC2Credential struct {
	Access    string
	Secret    string
	UserID    string
	ProjectID string
}

func (c EC2Credential) CredentialID() string {
	return EC2CredentialID(c.Access)
}

func EC2CredentialID(access string) string {
	digest := sha256.Sum256([]byte(access))
	return hex.EncodeToString(digest[:])
}

type CredentialFilter struct {
	UserIDs []string
	Types   []string
}

func (f CredentialFilter) Matches(credential CredentialRecord) bool {
	return !slices.ContainsFunc(f.UserIDs, func(userID string) bool { return userID != credential.UserID }) &&
		!slices.ContainsFunc(f.Types, func(kind string) bool { return kind != credential.Type })
}

type AccessRule struct {
	ID      string
	UserID  string
	Service string
	Path    string
	Method  string
}

func (r AccessRule) SameRule(other AccessRule) bool {
	return r.UserID == other.UserID && r.Service == other.Service && r.Path == other.Path && r.Method == other.Method
}
