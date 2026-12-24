package identity

import (
	"errors"
	"slices"
	"strings"
)

type Region struct {
	ID             string
	Description    string
	ParentRegionID string
	Extra          Attributes
}

func (r Region) Clone() Region {
	r.Extra = r.Extra.Clone()
	return r
}

type Service struct {
	ID      string
	Type    string
	Enabled bool
	Extra   Attributes
}

func (s Service) Clone() Service {
	s.Extra = s.Extra.Clone()
	return s
}

func (s Service) Name() string {
	name, _ := s.Extra["name"].(string)
	return name
}

type Endpoint struct {
	ID        string
	Interface string
	// RegionID is nil without a region. A region may have an empty ID.
	RegionID  *string
	ServiceID string
	URL       string
	Enabled   bool
	Extra     Attributes

	HostRelative bool
}

func (e Endpoint) InRegion(regionID string) bool {
	return e.RegionID != nil && *e.RegionID == regionID
}

func (e Endpoint) Clone() Endpoint {
	if e.RegionID != nil {
		regionID := *e.RegionID
		e.RegionID = &regionID
	}
	e.Extra = e.Extra.Clone()
	return e
}

type CatalogEntry struct {
	ServiceID     string
	EndpointID    string
	Type          string
	Name          string
	Path          string
	RegionID      string
	ProjectScoped bool
}

type CatalogService struct {
	ID        string
	Type      string
	Name      string
	Endpoints []Endpoint
}

var (
	ErrMalformedEndpoint = errors.New("endpoint URL is malformed")
	ErrOmittedEndpoint   = errors.New("endpoint URL needs an absent substitution")
)

var EndpointSubstitutions = []string{"tenant_id", "project_id", "user_id", "compute_host", "public_endpoint"}

func FormatEndpointURL(url string, values map[string]string, optional []string) (string, error) {
	text := strings.ReplaceAll(url, "$(", "%(")
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '%' {
			out.WriteByte(text[i])
			continue
		}
		i++
		if i >= len(text) {
			return "", ErrMalformedEndpoint
		}
		if text[i] == '%' {
			out.WriteByte('%')
			continue
		}
		if text[i] != '(' {
			return "", ErrMalformedEndpoint
		}
		end := strings.IndexByte(text[i:], ')')
		if end < 0 {
			return "", ErrMalformedEndpoint
		}
		key := text[i+1 : i+end]
		i += end + 1
		if i >= len(text) || text[i] != 's' || !substitutable(key) {
			return "", ErrMalformedEndpoint
		}
		value, known := values[key]
		if !known {
			if slices.Contains(optional, key) {
				return "", ErrOmittedEndpoint
			}
			return "", ErrMalformedEndpoint
		}
		out.WriteString(value)
	}
	return out.String(), nil
}

func substitutable(key string) bool {
	return slices.Contains(EndpointSubstitutions, key)
}
