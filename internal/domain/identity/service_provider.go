package identity

type ServiceProvider struct {
	ID               string
	AuthURL          string
	SPURL            string
	RelayStatePrefix string
	Enabled          bool
	Description      *string
}

func (p ServiceProvider) Clone() ServiceProvider {
	p.Description = cloneString(p.Description)
	return p
}

// ServiceProviderReference is the public endpoint projection used in tokens.
type ServiceProviderReference struct {
	ID      string
	AuthURL string
	SPURL   string
}
