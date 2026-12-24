package loadbalancer

import "slices"

const (
	ProtocolTCP             = "TCP"
	ProtocolHTTP            = "HTTP"
	ProtocolHTTPS           = "HTTPS"
	ProtocolTerminatedHTTPS = "TERMINATED_HTTPS"
	ProtocolUDP             = "UDP"
	ProtocolSCTP            = "SCTP"
	ProtocolPrometheus      = "PROMETHEUS"
	ProtocolPROXY           = "PROXY"
	ProtocolPROXYV2         = "PROXYV2"
)

const (
	MonitorHTTP       = "HTTP"
	MonitorHTTPS      = "HTTPS"
	MonitorPING       = "PING"
	MonitorTCP        = "TCP"
	MonitorTLSHello   = "TLS-HELLO"
	MonitorUDPConnect = "UDP-CONNECT"
	MonitorSCTP       = "SCTP"
)

const (
	PersistenceSourceIP   = "SOURCE_IP"
	PersistenceHTTPCookie = "HTTP_COOKIE"
	PersistenceAppCookie  = "APP_COOKIE"
)

const (
	AlgorithmRoundRobin       = "ROUND_ROBIN"
	AlgorithmLeastConnections = "LEAST_CONNECTIONS"
	AlgorithmSourceIP         = "SOURCE_IP"
	AlgorithmSourceIPPort     = "SOURCE_IP_PORT"
)

const ClientAuthNone = "NONE"

var (
	ListenerProtocols = []string{
		ProtocolTCP, ProtocolHTTPS, ProtocolHTTP, ProtocolTerminatedHTTPS,
		ProtocolUDP, ProtocolSCTP, ProtocolPrometheus,
	}
	PoolProtocols = []string{
		ProtocolTCP, ProtocolHTTP, ProtocolHTTPS, ProtocolPROXY, ProtocolPROXYV2, ProtocolUDP, ProtocolSCTP,
	}
	PoolAlgorithms = []string{
		AlgorithmRoundRobin, AlgorithmLeastConnections, AlgorithmSourceIP, AlgorithmSourceIPPort,
	}
	MonitorTypes = []string{
		MonitorHTTP, MonitorHTTPS, MonitorPING, MonitorTCP, MonitorTLSHello, MonitorUDPConnect, MonitorSCTP,
	}
	PersistenceTypes  = []string{PersistenceSourceIP, PersistenceHTTPCookie, PersistenceAppCookie}
	ClientAuthModes   = []string{ClientAuthNone, "OPTIONAL", "MANDATORY"}
	MonitorHTTPMethod = []string{"GET", "HEAD", "POST", "PUT", "DELETE", "TRACE", "OPTIONS", "CONNECT", "PATCH"}
	TLSVersions       = []string{"SSLv3", "TLSv1", "TLSv1.1", "TLSv1.2", "TLSv1.3"}
	ALPNProtocols     = []string{"h2", "http/1.1", "http/1.0"}
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/common/constants.py
var poolProtocolsByListener = map[string][]string{
	ProtocolTCP:             {ProtocolHTTP, ProtocolHTTPS, ProtocolPROXY, ProtocolPROXYV2, ProtocolTCP},
	ProtocolHTTP:            {ProtocolHTTP, ProtocolPROXY, ProtocolPROXYV2},
	ProtocolTerminatedHTTPS: {ProtocolHTTP, ProtocolPROXY, ProtocolPROXYV2},
	ProtocolHTTPS:           {ProtocolHTTPS, ProtocolPROXY, ProtocolPROXYV2, ProtocolTCP},
	ProtocolUDP:             {ProtocolUDP},
	ProtocolSCTP:            {ProtocolSCTP},
}

// Compatible reports whether a listener can send its traffic to a pool.
func Compatible(listenerProtocol, poolProtocol string) bool {
	return slices.Contains(poolProtocolsByListener[listenerProtocol], poolProtocol)
}

// Datagram reports whether the protocol is served by LVS and not by HAProxy.
func Datagram(protocol string) bool { return protocol == ProtocolUDP || protocol == ProtocolSCTP }

// Transport is the L4 protocol whose ports a listener protocol occupies.
func Transport(protocol string) string {
	if Datagram(protocol) {
		return protocol
	}
	return ProtocolTCP
}

// ChecksHTTP reports whether a monitor type sends HTTP requests.
func ChecksHTTP(monitorType string) bool {
	return monitorType == MonitorHTTP || monitorType == MonitorHTTPS
}

const defaultCiphers = "TLS_AES_128_GCM_SHA256:TLS_AES_256_GCM_SHA384:TLS_CHACHA20_POLY1305_SHA256:" +
	"ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256:" +
	"ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384:" +
	"ECDHE-ECDSA-CHACHA20-POLY1305:ECDHE-RSA-CHACHA20-POLY1305:" +
	"DHE-RSA-AES128-GCM-SHA256:DHE-RSA-AES256-GCM-SHA384:DHE-RSA-CHACHA20-POLY1305"

// DefaultTLS returns the settings Octavia applies where TLS is in use and the
// request gives none.
func DefaultTLS() TLS {
	return TLS{
		Ciphers:       defaultCiphers,
		Versions:      []string{"TLSv1.2", "TLSv1.3"},
		ALPNProtocols: slices.Clone(ALPNProtocols),
	}
}

// WithDefaults fills the settings a request left out.
func (t TLS) WithDefaults() TLS {
	defaults := DefaultTLS()
	if t.Ciphers == "" {
		t.Ciphers = defaults.Ciphers
	}
	if t.Versions == nil {
		t.Versions = defaults.Versions
	}
	if t.ALPNProtocols == nil {
		t.ALPNProtocols = defaults.ALPNProtocols
	}
	return t
}
