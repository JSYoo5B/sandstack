package conformance

import (
	"crypto/tls"
	"fmt"
	"strings"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/config/clouds"
)

const (
	EnvEnable     = "SANDSTACK_CONFORMANCE"
	EnvReportDir  = "SANDSTACK_CONFORMANCE_REPORT_DIR"
	EnvAllowList  = "SANDSTACK_CONFORMANCE_ALLOWLIST"
	EnvScenarios  = "SANDSTACK_CONFORMANCE_SCENARIOS"
	SideSubject   = "subject"
	SideReference = "reference"
)

type TargetConfig struct {
	Side             string
	Cloud            string
	AltCloud         string
	AdminCloud       string
	AdminSystemCloud string
	AdminToken       string
	Scrub            []string
}

func (c TargetConfig) InProcess() bool {
	return c.Cloud == ""
}

func (c TargetConfig) SandStack() bool {
	return c.InProcess() || c.AdminToken != ""
}

func (c TargetConfig) Label() string {
	switch {
	case c.InProcess():
		return "sandstack in-process"
	case c.SandStack():
		return "sandstack cloud " + c.Cloud
	default:
		return "cloud " + c.Cloud
	}
}

func LoadTargetConfig(side string, getenv func(string) string) (TargetConfig, error) {
	prefix := "SANDSTACK_CONFORMANCE_" + strings.ToUpper(side) + "_"
	config := TargetConfig{
		Side:             side,
		Cloud:            getenv(prefix + "CLOUD"),
		AltCloud:         getenv(prefix + "ALT_CLOUD"),
		AdminCloud:       getenv(prefix + "ADMIN_CLOUD"),
		AdminSystemCloud: getenv(prefix + "ADMIN_SYSTEM_CLOUD"),
		AdminToken:       getenv(prefix + "ADMIN_TOKEN"),
	}
	for _, value := range strings.Split(getenv(prefix+"SCRUB"), ",") {
		if value = strings.TrimSpace(value); value != "" {
			config.Scrub = append(config.Scrub, value)
		}
	}
	if !config.InProcess() && !config.SandStack() && config.AltCloud == "" {
		return config, fmt.Errorf("%sALT_CLOUD or %sADMIN_TOKEN is required for cloud %q", prefix, prefix, config.Cloud)
	}
	if config.InProcess() &&
		(config.AltCloud != "" || config.AdminToken != "" || config.AdminCloud != "" || config.AdminSystemCloud != "") {
		return config, fmt.Errorf(
			"%sCLOUD is required when %sALT_CLOUD, %sADMIN_CLOUD, %sADMIN_SYSTEM_CLOUD, or %sADMIN_TOKEN is set",
			prefix, prefix, prefix, prefix, prefix,
		)
	}
	return config, nil
}

type Credentials struct {
	Auth     gophercloud.AuthOptions
	Endpoint gophercloud.EndpointOpts
	TLS      *tls.Config
}

func CloudCredentials(name string) (Credentials, error) {
	auth, endpoint, tlsConfig, err := clouds.Parse(clouds.WithCloudName(name))
	if err != nil {
		return Credentials{}, fmt.Errorf("load cloud %q: %w", name, err)
	}
	auth.AllowReauth = false
	return Credentials{Auth: auth, Endpoint: endpoint, TLS: tlsConfig}, nil
}
