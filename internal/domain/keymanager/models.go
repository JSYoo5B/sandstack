// Package keymanager models the secrets, containers and orders of the Key Manager service.
package keymanager

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"time"
)

const (
	StatusActive  = "ACTIVE"
	StatusPending = "PENDING"
	StatusError   = "ERROR"

	SecretTypeOpaque     = "opaque"
	SecretTypeSymmetric  = "symmetric"
	SecretTypePrivate    = "private"
	SecretTypePublic     = "public"
	SecretTypePassphrase = "passphrase"

	ContainerGeneric     = "generic"
	ContainerRSA         = "rsa"
	ContainerCertificate = "certificate"

	OrderKey        = "key"
	OrderAsymmetric = "asymmetric"
)

// Payload is secret data. Every fmt verb prints a placeholder instead of the
// data, so a payload cannot reach a log or an error message by formatting.
type Payload []byte

func (Payload) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, "[payload]") }

// ACL is the read access list of a secret or container. Without one, the
// members of the owning project have access.
type ACL struct {
	Users         []string
	ProjectAccess bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func (a *ACL) Clone() *ACL {
	if a == nil {
		return nil
	}
	cloned := *a
	cloned.Users = slices.Clone(a.Users)
	return &cloned
}

// ACLChange names the ACL members a request supplies.
type ACLChange struct {
	Users         *[]string
	ProjectAccess *bool
}

type SecretConsumer struct {
	ID           string
	ProjectID    string
	Service      string
	ResourceType string
	ResourceID   string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type Secret struct {
	ID         string
	ProjectID  string
	CreatorID  string
	Name       *string
	Type       string
	Algorithm  *string
	Mode       *string
	BitLength  *int
	Expiration *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time

	// ContentType is empty until a payload is stored.
	ContentType string
	Payload     Payload

	Metadata  map[string]string
	Consumers []SecretConsumer
	ACL       *ACL
}

func (s Secret) Clone() Secret {
	s.Payload = slices.Clone(s.Payload)
	s.Metadata = maps.Clone(s.Metadata)
	s.Consumers = slices.Clone(s.Consumers)
	s.ACL = s.ACL.Clone()
	return s
}

func (s Secret) HasPayload() bool { return s.ContentType != "" }

func (s Secret) Expired(now time.Time) bool { return s.Expiration != nil && !s.Expiration.After(now) }

type SecretReference struct {
	Name     *string
	SecretID string
}

func (r SecretReference) Matches(other SecretReference) bool {
	return r.SecretID == other.SecretID && sameText(r.Name, other.Name)
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

type ContainerConsumer struct {
	ID        string
	ProjectID string
	Name      string
	URL       string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Container struct {
	ID        string
	ProjectID string
	CreatorID string
	Name      *string
	Type      string
	Secrets   []SecretReference
	Consumers []ContainerConsumer
	ACL       *ACL
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (c Container) Clone() Container {
	c.Secrets = slices.Clone(c.Secrets)
	c.Consumers = slices.Clone(c.Consumers)
	c.ACL = c.ACL.Clone()
	return c
}

// KeySpec describes the secrets that an order generates.
type KeySpec struct {
	Name        *string
	Algorithm   string
	BitLength   int
	Mode        *string
	Expiration  *time.Time
	ContentType string

	// CreatorID owns what the order creates, in place of the order's creator.
	// It is empty when nobody does.
	CreatorID *string
	// UnusableCreator marks one that the database cannot store. As with an
	// unusable passphrase, the order is accepted and fails.
	UnusableCreator bool

	// Passphrase encrypts the private key of a key pair.
	Passphrase Payload
	// UnusablePassphrase marks one that is not text. Barbican accepts such an
	// order and fails to process it.
	UnusablePassphrase bool
}

type Order struct {
	ID        string
	ProjectID string
	CreatorID string
	Type      string
	Status    string
	Spec      KeySpec
	// Meta is the validated request metadata, returned as it was sent.
	Meta map[string]any

	// A key order generates a secret, and an asymmetric one a container.
	SecretID         string
	ContainerID      string
	ErrorStatusCode  string
	ErrorReason      string
	SubStatus        string
	SubStatusMessage string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (o Order) Clone() Order {
	o.Meta = maps.Clone(o.Meta)
	return o
}
