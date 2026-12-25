package loadbalancer

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

const (
	longText       = 255
	projectLength  = 36
	maxPort        = 65535
	maxWeight      = 256
	maxTimeout     = 24 * 24 * 60 * 60 * 1000
	maxQuota       = 2000000000
	ciphersLength  = 2048
	providerLength = 64

	profileDataLength = 4096
)

var (
	port    = integer(1, maxPort)
	timeout = integer(0, maxTimeout)
	refs    = text(longText)
	tags    = listOf(text(longText))
)

func required(name string, kind kind) attribute {
	return attribute{name: name, kind: kind, required: true}
}

func optional(name string, kind kind) attribute { return attribute{name: name, kind: kind} }

func join(lists ...[]attribute) []attribute { return slices.Concat(lists...) }

func except(attributes []attribute, names ...string) []attribute {
	return slices.DeleteFunc(slices.Clone(attributes), func(known attribute) bool {
		return slices.Contains(names, known.name)
	})
}

func replaced(attributes []attribute, changes ...attribute) []attribute {
	kept := slices.Clone(attributes)
	for _, change := range changes {
		kept[slices.IndexFunc(kept, func(known attribute) bool { return known.name == change.name })] = change
	}
	return kept
}

func relaxed(attributes []attribute) []attribute {
	kept := slices.Clone(attributes)
	for i := range kept {
		kept[i].required = false
	}
	return kept
}

// The attributes follow the declaration order of Octavia's request types.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/types
var (
	common = []attribute{
		optional("name", text(longText)),
		optional("description", text(longText)),
		optional("admin_state_up", boolean),
	}
	owner = []attribute{
		optional("project_id", text(projectLength)),
		optional("tenant_id", text(projectLength)),
	}
	tlsSettings = []attribute{
		optional("tls_ciphers", text(ciphersLength)),
		optional("tls_versions", listOf(text(32))),
		optional("alpn_protocols", listOf(alpnProtocol)),
	}

	listenerUpdate = join(common, []attribute{
		optional("connection_limit", integer(-1, noMaximum)),
		optional("default_tls_container_ref", refs),
		optional("sni_container_refs", listOf(refs)),
		optional("default_pool_id", identifier),
		optional("insert_headers", textMap(longText)),
		optional("timeout_client_data", timeout),
		optional("timeout_member_connect", timeout),
		optional("timeout_member_data", timeout),
		optional("timeout_tcp_inspect", timeout),
		optional("tags", tags),
		optional("client_ca_tls_container_ref", refs),
		optional("client_authentication", oneOf(domain.ClientAuthModes...)),
		optional("client_crl_container_ref", refs),
		optional("allowed_cidrs", listOf(cidr)),
	}, tlsSettings, []attribute{
		optional("hsts_max_age", integer(0, noMaximum)),
		optional("hsts_include_subdomains", boolean),
		optional("hsts_preload", boolean),
	})
	listenerSingleCreate = join(common, []attribute{
		required("protocol", oneOf(domain.ListenerProtocols...)),
		required("protocol_port", port),
	}, replaced(listenerUpdate[len(common):],
		optional("hsts_max_age", integer(-noMaximum, noMaximum))), []attribute{
		optional("default_pool", nested(poolSingleCreate)),
		optional("l7policies", listOf(nested(l7PolicySingleCreate))),
	})
	listenerCreate = join(replaced(listenerSingleCreate,
		optional("hsts_max_age", integer(0, noMaximum))), owner, []attribute{required("loadbalancer_id", identifier)})

	l7RuleCreate = join([]attribute{
		required("type", oneOf(domain.L7RuleTypes...)),
		required("compare_type", oneOf(domain.L7RuleCompareTypes...)),
		optional("key", matching(longText, singleLinePattern, singleLine.MatchString)),
		required("value", matching(longText, singleLinePattern, singleLine.MatchString)),
		optional("invert", boolean),
		optional("admin_state_up", boolean),
	}, owner, []attribute{optional("tags", tags)})
	l7RuleSingleCreate = replaced(except(l7RuleCreate, "project_id", "tenant_id"),
		optional("key", text(longText)), required("value", text(longText)))
	l7RuleUpdate = relaxed(except(l7RuleCreate, "project_id", "tenant_id"))

	l7Redirect = []attribute{
		optional("redirect_url", redirectURL),
		optional("redirect_prefix", redirectURL),
		optional("position", integer(1, domain.MaxL7PolicyPosition)),
	}
	l7PolicyCreate = join(common, owner, []attribute{
		required("action", oneOf(domain.L7PolicyActions...)),
		optional("redirect_pool_id", identifier),
	}, l7Redirect, []attribute{
		required("listener_id", identifier),
	}, l7PolicyTail)
	l7PolicySingleCreate = join(common, []attribute{
		required("action", oneOf(domain.L7PolicyActions...)),
		optional("redirect_pool", nested(poolSingleCreate)),
	}, l7Redirect, l7PolicyTail)
	l7PolicyTail = []attribute{
		optional("rules", listOf(nested(l7RuleSingleCreate))),
		optional("tags", tags),
		optional("redirect_http_code", redirectCode),
	}
	l7PolicyUpdate = relaxed(except(l7PolicyCreate, "project_id", "tenant_id", "listener_id", "rules"))

	persistenceUpdate = []attribute{
		optional("type", oneOf(domain.PersistenceTypes...)),
		optional("cookie_name", matching(longText, cookieNamePattern, cookieName.MatchString)),
		optional("persistence_timeout", integer(-noMaximum, noMaximum)),
		optional("persistence_granularity", address),
	}
	persistenceCreate = join(
		[]attribute{required("type", oneOf(domain.PersistenceTypes...))}, persistenceUpdate[1:])

	poolTLS = join([]attribute{
		optional("tls_container_ref", refs),
		optional("ca_tls_container_ref", refs),
		optional("crl_container_ref", refs),
		optional("tls_enabled", boolean),
	}, tlsSettings)
	poolCreate = join(common, []attribute{
		optional("listener_id", identifier),
		optional("loadbalancer_id", identifier),
		required("protocol", oneOf(domain.PoolProtocols...)),
		required("lb_algorithm", oneOf(domain.PoolAlgorithms...)),
		optional("session_persistence", nested(persistenceCreate)),
	}, owner, []attribute{
		optional("healthmonitor", nested(monitorSingleCreate)),
		optional("members", listOf(nested(memberSingleCreate))),
		optional("tags", tags),
	}, poolTLS)
	poolSingleCreate = relaxed(except(poolCreate, "listener_id", "loadbalancer_id", "project_id", "tenant_id"))
	poolUpdate       = join(common, []attribute{
		optional("lb_algorithm", oneOf(domain.PoolAlgorithms...)),
		optional("session_persistence", nested(persistenceUpdate)),
		optional("tags", tags),
	}, poolTLS)

	memberCreate = join([]attribute{
		optional("name", text(longText)),
		optional("admin_state_up", boolean),
		required("address", address),
		required("protocol_port", port),
		optional("weight", integer(0, maxWeight)),
		optional("backup", boolean),
		optional("subnet_id", identifier),
	}, owner, []attribute{
		optional("monitor_port", port),
		optional("monitor_address", address),
		optional("tags", tags),
		optional("request_sriov", boolean),
	})
	memberSingleCreate = except(memberCreate, "project_id", "tenant_id")
	memberUpdate       = except(memberCreate,
		"address", "protocol_port", "subnet_id", "project_id", "tenant_id", "request_sriov")

	monitorSingleCreate = []attribute{
		optional("name", text(longText)),
		required("type", oneOf(domain.MonitorTypes...)),
		required("delay", integer(0, noMaximum)),
		required("timeout", integer(0, noMaximum)),
		optional("max_retries_down", integer(1, 10)),
		required("max_retries", integer(1, 10)),
		optional("http_method", oneOf(domain.MonitorHTTPMethod...)),
		optional("url_path", urlPath),
		optional("expected_codes", matching(0, expectedCodesPattern, expectedCodes.MatchString)),
		optional("admin_state_up", boolean),
		optional("tags", tags),
		optional("http_version", httpVersion),
		optional("domain_name", domainName),
	}
	monitorCreate = join(monitorSingleCreate, owner, []attribute{required("pool_id", identifier)})
	monitorUpdate = relaxed(except(monitorSingleCreate, "type"))

	balancerUpdate = join([]attribute{
		optional("name", text(longText)),
		optional("description", text(longText)),
		optional("vip_qos_policy_id", identifier),
		optional("admin_state_up", boolean),
		optional("vip_sg_ids", listOf(identifier)),
		optional("tags", tags),
	})
	balancerCreate = join(common, []attribute{
		optional("vip_address", address),
		optional("vip_port_id", identifier),
		optional("vip_subnet_id", identifier),
		optional("vip_network_id", identifier),
		optional("vip_qos_policy_id", identifier),
		optional("vip_sg_ids", listOf(identifier)),
		optional("additional_vips", listOf(nested([]attribute{
			required("subnet_id", identifier),
			optional("ip_address", address),
			optional("port_id", identifier),
		}))),
	}, owner, []attribute{
		optional("listeners", listOf(nested(listenerSingleCreate))),
		optional("pools", listOf(nested(poolSingleCreate))),
		optional("provider", text(providerLength)),
		optional("tags", tags),
		optional("flavor_id", identifier),
		optional("availability_zone", text(longText)),
	})

	flavorUpdate = []attribute{
		optional("name", text(longText)),
		optional("description", text(longText)),
		optional("enabled", boolean),
	}
	flavorCreate = []attribute{
		required("name", text(longText)),
		optional("description", text(longText)),
		optional("enabled", boolean),
		required("flavor_profile_id", identifier),
	}
	zoneUpdate = except(flavorUpdate, "name")
	zoneCreate = join(flavorCreate[:3], []attribute{required("availability_zone_profile_id", identifier)})

	quotaUpdate = quotaAttributes(
		"loadbalancer", "load_balancer", "listener", "member", "pool",
		"healthmonitor", "health_monitor", "l7policy", "l7rule")
)

func profileCreate(dataName string) []attribute {
	return []attribute{
		required("name", text(longText)),
		required("provider_name", text(longText)),
		required(dataName, text(profileDataLength)),
	}
}

func quotaAttributes(names ...string) []attribute {
	attributes := []attribute{}
	for _, name := range names {
		attributes = append(attributes, optional(name, integer(domain.Unlimited, maxQuota)))
	}
	return attributes
}

func alpnProtocol(value any, path string) (any, string, error) {
	return checked(func(given string) bool { return slices.Contains(domain.ALPNProtocols, given) },
		"Value should be a valid ALPN protocol ID")(value, path)
}

func domainName(value any, path string) (any, string, error) {
	if value == "" {
		return nil, "Value should have a minimum character requirement of 1", nil
	}
	return matching(longText, domainNamePattern, isDomainName)(value, path)
}
