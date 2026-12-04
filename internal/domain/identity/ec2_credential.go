package identity

import (
	"crypto/sha256"
	"encoding/hex"
)

type EC2Credential struct {
	Access    string
	Secret    string
	UserID    string
	ProjectID string
}

// CredentialID is the Identity credential ID Keystone derives from the access key.
func (c EC2Credential) CredentialID() string {
	digest := sha256.Sum256([]byte(c.Access))
	return hex.EncodeToString(digest[:])
}

type CredentialFilter struct {
	UserIDs []string
	Types   []string
}

const EC2CredentialType = "ec2"

func (f CredentialFilter) Matches(credential EC2Credential) bool {
	for _, userID := range f.UserIDs {
		if userID != credential.UserID {
			return false
		}
	}
	for _, credentialType := range f.Types {
		if credentialType != EC2CredentialType {
			return false
		}
	}
	return true
}
