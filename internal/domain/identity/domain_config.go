package identity

// DomainConfig stores options without applying identity-driver configuration.
type DomainConfig map[string]any

func (c DomainConfig) Clone() DomainConfig {
	return DomainConfig(Attributes(c).Clone())
}
