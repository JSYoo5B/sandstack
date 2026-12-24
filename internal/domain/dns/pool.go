package dns

// Pool is a group of name servers that serve the same zones.
type Pool struct {
	ID          string
	Name        string
	NameServers []NameServer
}
