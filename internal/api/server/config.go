package server

import (
	"errors"
	"net/url"
	"strings"
	"time"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

// Config describes the primary project-scoped fixture and the control
// endpoint. PublicURL, if set, is the externally reachable HTTP or HTTPS origin.
// LoadBalancer serves Octavia and adds it to the catalog. DNS does so for
// Designate, Placement for the Placement service, and BareMetal for Ironic.
type Config struct {
	Username      string
	Password      string
	ProjectName   string
	AdminToken    string
	AdminPassword string
	PublicURL     string

	CompleteVolumeOperations bool
	ReclaimInstanceInterval  time.Duration
	KeyManager               bool
	LoadBalancer             bool
	DNS                      bool
	Placement                bool
	BareMetal                bool
}

func (c Config) validate() error {
	if strings.TrimSpace(c.Username) == "" || strings.TrimSpace(c.ProjectName) == "" {
		return errors.New("fixture username and project name are required")
	}
	if c.Password == "" || strings.TrimSpace(c.AdminToken) == "" {
		return errors.New("fixture password and SandStack admin token are required")
	}
	if c.AdminToken != strings.TrimSpace(c.AdminToken) || strings.ContainsAny(c.AdminToken, "\r\n") {
		return errors.New("SandStack admin token must be valid as an HTTP header value")
	}
	if c.AdminToken == c.Password {
		return errors.New("SandStack admin token must differ from the fixture password")
	}
	if c.ReclaimInstanceInterval < 0 {
		return errors.New("reclaim instance interval must not be negative")
	}
	if c.AdminPassword != "" && c.AdminPassword == c.AdminToken {
		return errors.New("SandStack admin token must differ from the bootstrap admin password")
	}
	if c.Username == appidentity.AdminUsername || c.ProjectName == appidentity.AdminProjectName {
		return errors.New("fixture username and project name must differ from the bootstrap admin's")
	}
	return nil
}

func publicOrigin(rawURL string) (*url.URL, error) {
	if rawURL == "" {
		return nil, nil
	}

	origin, err := url.Parse(rawURL)
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") ||
		origin.Hostname() == "" || origin.User != nil || origin.ForceQuery ||
		origin.RawQuery != "" || strings.Contains(rawURL, "#") ||
		(origin.EscapedPath() != "" && origin.EscapedPath() != "/") {
		return nil, errors.New("public URL must be an HTTP or HTTPS origin such as http://127.0.0.1:8080")
	}
	return origin, nil
}
