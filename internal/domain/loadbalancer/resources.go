package loadbalancer

import (
	"net/netip"
	"time"
)

// Resource holds what every load balancing resource reports. An empty string
// in an optional field stands for null.
type Resource struct {
	ID                 string
	ProjectID          string
	Name               string
	Description        string
	Enabled            bool
	Tags               []string
	ProvisioningStatus ProvisioningStatus
	OperatingStatus    OperatingStatus
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type LoadBalancer struct {
	Resource
	Provider       string
	VIP            VIP
	AdditionalVIPs []AdditionalVIP
}

type VIP struct {
	Address          string
	PortID           string
	SubnetID         string
	NetworkID        string
	QoSPolicyID      string
	SecurityGroupIDs []string
	// OwnsPort is set when the port was created for the load balancer, which
	// then deletes it.
	OwnsPort bool
}

type AdditionalVIP struct {
	SubnetID string
	Address  string
	PortID   string
}

// VIPAddresses returns every address the load balancer listens on.
func (b LoadBalancer) VIPAddresses() []string {
	addresses := []string{b.VIP.Address}
	for _, vip := range b.AdditionalVIPs {
		addresses = append(addresses, vip.Address)
	}
	return addresses
}

// TLS holds the settings listeners and pools share. Container references are
// opaque: nothing looks them up in a key manager.
type TLS struct {
	Ciphers       string
	Versions      []string
	ALPNProtocols []string
}

type Listener struct {
	Resource
	LoadBalancerID       string
	DefaultPoolID        string
	Protocol             string
	ProtocolPort         int
	ConnectionLimit      int
	InsertHeaders        map[string]string
	AllowedCIDRs         []string
	TimeoutClientData    int
	TimeoutMemberConnect int
	TimeoutMemberData    int
	TimeoutTCPInspect    int

	TLS
	DefaultTLSContainerRef string
	SNIContainerRefs       []string
	ClientCAContainerRef   string
	ClientCRLContainerRef  string
	ClientAuthentication   string
	HSTSMaxAge             *int
	HSTSIncludeSubdomains  bool
	HSTSPreload            bool
}

type SessionPersistence struct {
	Type        string
	CookieName  string
	Timeout     *int
	Granularity string
}

type Pool struct {
	Resource
	LoadBalancerID     string
	Protocol           string
	Algorithm          string
	SessionPersistence *SessionPersistence

	TLS
	TLSEnabled      bool
	TLSContainerRef string
	CAContainerRef  string
	CRLContainerRef string
}

type Member struct {
	Resource
	PoolID         string
	Address        string
	ProtocolPort   int
	Weight         int
	Backup         bool
	SubnetID       string
	MonitorAddress string
	MonitorPort    int
}

type HealthMonitor struct {
	Resource
	PoolID         string
	Type           string
	Delay          int
	Timeout        int
	MaxRetries     int
	MaxRetriesDown int
	HTTPMethod     string
	URLPath        string
	ExpectedCodes  string
	HTTPVersion    float64
	DomainName     string
}

// Quota limits one project. Unlimited is -1.
type Quota struct {
	LoadBalancer  int
	Listener      int
	Pool          int
	Member        int
	HealthMonitor int
	L7Policy      int
	L7Rule        int
}

const Unlimited = -1

func DefaultQuota() Quota {
	return Quota{
		LoadBalancer: Unlimited, Listener: Unlimited, Pool: Unlimited, Member: Unlimited,
		HealthMonitor: Unlimited, L7Policy: Unlimited, L7Rule: Unlimited,
	}
}

// IsIPv6 reports whether text is an IPv6 address or prefix.
func IsIPv6(text string) bool {
	if prefix, err := netip.ParsePrefix(text); err == nil {
		return prefix.Addr().Is6()
	}
	address, err := netip.ParseAddr(text)
	return err == nil && address.Is6()
}
