package identity

import "slices"

// Clone returns a credential whose mutable fields are independent of the original.
func (c ApplicationCredential) Clone() ApplicationCredential {
	c.Roles = slices.Clone(c.Roles)
	c.AccessRules = slices.Clone(c.AccessRules)
	c.SecretSalt = slices.Clone(c.SecretSalt)
	c.SecretHash = slices.Clone(c.SecretHash)
	if c.Description != nil {
		description := *c.Description
		c.Description = &description
	}
	if c.ExpiresAt != nil {
		expiresAt := *c.ExpiresAt
		c.ExpiresAt = &expiresAt
	}
	if c.Unrestricted != nil {
		unrestricted := *c.Unrestricted
		c.Unrestricted = &unrestricted
	}
	if c.System != nil {
		system := *c.System
		c.System = &system
	}
	return c
}
