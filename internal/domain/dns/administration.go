package dns

import "time"

type TLD struct {
	ID          string
	Name        string
	Description *string
	CreatedAt   time.Time
	UpdatedAt   *time.Time
}

// Blacklist refuses zone names that match its regular expression.
type Blacklist struct {
	ID          string
	Pattern     string
	Description *string
	CreatedAt   time.Time
	UpdatedAt   *time.Time
}

type TSIGScope string

const (
	ScopePool TSIGScope = "POOL"
	ScopeZone TSIGScope = "ZONE"
)

type TSIGKey struct {
	ID         string
	Name       string
	Algorithm  string
	Secret     string
	Scope      TSIGScope
	ResourceID string
	CreatedAt  time.Time
	UpdatedAt  *time.Time
}
