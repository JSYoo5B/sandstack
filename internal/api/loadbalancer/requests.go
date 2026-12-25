package loadbalancer

import (
	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

const (
	defaultConnectionLimit      = -1
	defaultTimeoutClientData    = 50000
	defaultTimeoutMemberConnect = 5000
	defaultTimeoutMemberData    = 50000
	defaultTimeoutTCPInspect    = 0
	defaultWeight               = 1
	defaultMaxRetriesDown       = 3
)

func settings(given object) app.Settings {
	return app.Settings{
		Name: or(given, "name", ""), Description: or(given, "description", ""),
		// A null admin_state_up means false; only a missing one means true.
		Enabled: or(given, "admin_state_up", !given.has("admin_state_up")),
		Tags:    given.texts("tags"),
	}
}

// settingsUpdate leaves the tags alone for a null.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/repositories.py#L105-L117
func settingsUpdate(given object) app.SettingsUpdate {
	update := app.SettingsUpdate{
		Name: changed(given, "name", ""), Description: changed(given, "description", ""),
		Enabled: changed(given, "admin_state_up", false),
	}
	if given["tags"] != nil {
		update.Tags = given.changedTexts("tags", nil)
	}
	return update
}

// l7SettingsUpdate removes the tags for a null, unlike the other resources.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/repositories.py#L1901
func l7SettingsUpdate(given object) app.SettingsUpdate {
	update := settingsUpdate(given)
	update.Tags = given.changedTexts("tags", nil)
	return update
}

func balancerCreateRequest(given object) app.LoadBalancerCreate {
	request := app.LoadBalancerCreate{
		Settings: settings(given), ProjectID: given.project(),
		VIP: app.VIPRequest{
			Address: or(given, "vip_address", ""), PortID: or(given, "vip_port_id", ""),
			SubnetID: or(given, "vip_subnet_id", ""), NetworkID: or(given, "vip_network_id", ""),
			QoSPolicyID:      changed(given, "vip_qos_policy_id", ""),
			SecurityGroupIDs: given.texts("vip_sg_ids"),
		},
		Provider: field[string](given, "provider"), FlavorID: field[string](given, "flavor_id"),
		AvailabilityZone: field[string](given, "availability_zone"),
	}
	for _, vip := range given.objects("additional_vips") {
		request.AdditionalVIPs = append(request.AdditionalVIPs, domain.AdditionalVIP{
			SubnetID: or(vip, "subnet_id", ""), Address: or(vip, "ip_address", ""),
		})
	}
	for _, listener := range given.objects("listeners") {
		request.Listeners = append(request.Listeners, listenerCreateRequest(listener))
	}
	for _, pool := range given.objects("pools") {
		request.Pools = append(request.Pools, poolCreateRequest(pool))
	}
	return request
}

func tlsSettingsOf(given object) domain.TLS {
	return domain.TLS{
		Ciphers: or(given, "tls_ciphers", ""), Versions: given.texts("tls_versions"),
		ALPNProtocols: given.texts("alpn_protocols"),
	}
}

func tlsUpdate(given object) app.TLSUpdate {
	defaults := domain.DefaultTLS()
	return app.TLSUpdate{
		Ciphers:       changed(given, "tls_ciphers", defaults.Ciphers),
		Versions:      given.changedTexts("tls_versions", defaults.Versions),
		ALPNProtocols: given.changedTexts("alpn_protocols", defaults.ALPNProtocols),
	}
}

func listenerCreateRequest(given object) app.ListenerCreate {
	request := app.ListenerCreate{
		Settings:       settings(given),
		LoadBalancerID: or(given, "loadbalancer_id", ""), DefaultPoolID: or(given, "default_pool_id", ""),
		Protocol: or(given, "protocol", ""), ProtocolPort: or(given, "protocol_port", 0),
		ConnectionLimit:      nullable(given, "connection_limit", defaultConnectionLimit),
		InsertHeaders:        or(given, "insert_headers", map[string]string(nil)),
		AllowedCIDRs:         given.texts("allowed_cidrs"),
		TimeoutClientData:    or(given, "timeout_client_data", defaultTimeoutClientData),
		TimeoutMemberConnect: or(given, "timeout_member_connect", defaultTimeoutMemberConnect),
		TimeoutMemberData:    or(given, "timeout_member_data", defaultTimeoutMemberData),
		TimeoutTCPInspect:    or(given, "timeout_tcp_inspect", defaultTimeoutTCPInspect),

		TLS:                      tlsSettingsOf(given),
		DefaultTLSContainerRef:   or(given, "default_tls_container_ref", ""),
		SNIContainerRefs:         given.texts("sni_container_refs"),
		ClientCAContainerRef:     or(given, "client_ca_tls_container_ref", ""),
		ClientCRLContainerRef:    or(given, "client_crl_container_ref", ""),
		ClientAuthentication:     or(given, "client_authentication", domain.ClientAuthNone),
		ClientAuthenticationNull: given.has("client_authentication") && given["client_authentication"] == nil,
		HSTSMaxAge:               given.number("hsts_max_age"),
		HSTSIncludeSubdomains:    nullable(given, "hsts_include_subdomains", false),
		HSTSPreload:              nullable(given, "hsts_preload", false),
	}
	for _, policy := range given.objects("l7policies") {
		request.L7Policies = append(request.L7Policies, l7PolicyCreateRequest(policy))
	}
	request.DefaultPool = inlinePool(given, "default_pool")
	return request
}

// inlinePool returns a pool given inside a listener or an L7 policy.
func inlinePool(given object, name string) *app.PoolCreate {
	pool, ok := given[name].(object)
	if !ok || len(pool) == 0 {
		return nil
	}
	defined := poolCreateRequest(pool)
	// Octavia takes a pool with nothing but these attributes for a reference to
	// one of the request's pools.
	defined.Reference = len(except(attributesOf(pool), "name", "admin_state_up", "tls_enabled")) == 0
	return &defined
}

func l7PolicyCreateRequest(given object) app.L7PolicyCreate {
	request := app.L7PolicyCreate{
		Settings: settings(given), ListenerID: or(given, "listener_id", ""), Action: or(given, "action", ""),
		RedirectPoolID: or(given, "redirect_pool_id", ""), RedirectPool: inlinePool(given, "redirect_pool"),
		RedirectURL: or(given, "redirect_url", ""), RedirectPrefix: or(given, "redirect_prefix", ""),
		RedirectHTTPCode: or(given, "redirect_http_code", 0), Position: or(given, "position", 0),
	}
	for _, rule := range given.objects("rules") {
		request.Rules = append(request.Rules, l7RuleCreateRequest(rule))
	}
	return request
}

func l7PolicyUpdateRequest(given object) app.L7PolicyUpdate {
	return app.L7PolicyUpdate{
		SettingsUpdate: l7SettingsUpdate(given), Action: changed(given, "action", ""),
		RedirectPoolID:   changed(given, "redirect_pool_id", ""),
		RedirectURL:      changed(given, "redirect_url", ""),
		RedirectPrefix:   changed(given, "redirect_prefix", ""),
		RedirectHTTPCode: changed(given, "redirect_http_code", 0),
		Position:         field[int](given, "position"),
	}
}

func l7RuleCreateRequest(given object) app.L7RuleCreate {
	return app.L7RuleCreate{
		Settings: settings(given), Type: or(given, "type", ""), CompareType: or(given, "compare_type", ""),
		Key: or(given, "key", ""), Value: or(given, "value", ""), Invert: or(given, "invert", false),
	}
}

func l7RuleUpdateRequest(given object) app.L7RuleUpdate {
	return app.L7RuleUpdate{
		SettingsUpdate: l7SettingsUpdate(given),
		Type:           changed(given, "type", ""), CompareType: changed(given, "compare_type", ""),
		Key: changed(given, "key", ""), Value: changed(given, "value", ""),
		Invert: changed(given, "invert", false),
	}
}

func attributesOf(given object) []attribute {
	attributes := []attribute{}
	for name := range given {
		attributes = append(attributes, attribute{name: name})
	}
	return attributes
}

func listenerUpdateRequest(given object) app.ListenerUpdate {
	update := app.ListenerUpdate{
		SettingsUpdate:       settingsUpdate(given),
		DefaultPoolID:        changed(given, "default_pool_id", ""),
		ConnectionLimit:      changed(given, "connection_limit", defaultConnectionLimit),
		InsertHeaders:        changed(given, "insert_headers", map[string]string(nil)),
		AllowedCIDRs:         given.changedTexts("allowed_cidrs", nil),
		TimeoutClientData:    changed(given, "timeout_client_data", defaultTimeoutClientData),
		TimeoutMemberConnect: changed(given, "timeout_member_connect", defaultTimeoutMemberConnect),
		TimeoutMemberData:    changed(given, "timeout_member_data", defaultTimeoutMemberData),
		TimeoutTCPInspect:    changed(given, "timeout_tcp_inspect", defaultTimeoutTCPInspect),

		TLS:                    tlsUpdate(given),
		DefaultTLSContainerRef: changed(given, "default_tls_container_ref", ""),
		SNIContainerRefs:       given.changedTexts("sni_container_refs", nil),
		ClientCAContainerRef:   changed(given, "client_ca_tls_container_ref", ""),
		ClientCRLContainerRef:  changed(given, "client_crl_container_ref", ""),
		ClientAuthentication:   changed(given, "client_authentication", ""),
		HSTSIncludeSubdomains:  changed(given, "hsts_include_subdomains", false),
		HSTSPreload:            changed(given, "hsts_preload", false),
	}
	if given.has("hsts_max_age") {
		maxAge := given.number("hsts_max_age")
		update.HSTSMaxAge = &maxAge
	}
	return update
}

func persistenceOf(given object) *domain.SessionPersistence {
	persistence, ok := given["session_persistence"].(object)
	if !ok {
		return nil
	}
	return &domain.SessionPersistence{
		Type: or(persistence, "type", ""), CookieName: or(persistence, "cookie_name", ""),
		Timeout: persistence.number("persistence_timeout"), Granularity: or(persistence, "persistence_granularity", ""),
	}
}

func poolCreateRequest(given object) app.PoolCreate {
	request := app.PoolCreate{
		Settings:       settings(given),
		LoadBalancerID: or(given, "loadbalancer_id", ""), ListenerID: or(given, "listener_id", ""),
		Protocol: or(given, "protocol", ""), Algorithm: or(given, "lb_algorithm", ""),
		SessionPersistence: persistenceOf(given),
		TLS:                tlsSettingsOf(given), TLSEnabled: or(given, "tls_enabled", false),
		TLSContainerRef: or(given, "tls_container_ref", ""),
		CAContainerRef:  or(given, "ca_tls_container_ref", ""),
		CRLContainerRef: or(given, "crl_container_ref", ""),
	}
	for _, member := range given.objects("members") {
		request.Members = append(request.Members, memberCreateRequest(member))
	}
	if monitor, ok := given["healthmonitor"].(object); ok && len(monitor) > 0 {
		defined := monitorCreateRequest(monitor)
		request.Monitor = &defined
	}
	return request
}

func poolUpdateRequest(given object) app.PoolUpdate {
	update := app.PoolUpdate{
		SettingsUpdate: settingsUpdate(given), Algorithm: changed(given, "lb_algorithm", ""),
		TLS: tlsUpdate(given), TLSEnabled: field[bool](given, "tls_enabled"),
		TLSContainerRef: changed(given, "tls_container_ref", ""),
		CAContainerRef:  changed(given, "ca_tls_container_ref", ""),
		CRLContainerRef: changed(given, "crl_container_ref", ""),
	}
	// Octavia leaves a null here as it is, where a listener gets the default.
	// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/pool.py#L478-L481
	update.TLS.ALPNProtocols = given.changedTexts("alpn_protocols", nil)
	if given.has("session_persistence") {
		persistence := persistenceOf(given)
		update.SessionPersistence = &persistence
	}
	return update
}

func memberCreateRequest(given object) app.MemberCreate {
	return app.MemberCreate{
		Settings: settings(given),
		Address:  or(given, "address", ""), ProtocolPort: or(given, "protocol_port", 0),
		Weight: or(given, "weight", defaultWeight), Backup: or(given, "backup", false),
		SubnetID:       or(given, "subnet_id", ""),
		MonitorAddress: or(given, "monitor_address", ""), MonitorPort: or(given, "monitor_port", 0),
		RequestSRIOV: or(given, "request_sriov", false),
		NameGiven:    given.has("name"), SubnetGiven: given.has("subnet_id"), TagsGiven: given["tags"] != nil,
	}
}

func memberUpdateRequest(given object) app.MemberUpdate {
	return app.MemberUpdate{
		SettingsUpdate: settingsUpdate(given),
		Weight:         changed(given, "weight", defaultWeight), Backup: changed(given, "backup", false),
		MonitorAddress: changed(given, "monitor_address", ""), MonitorPort: changed(given, "monitor_port", 0),
	}
}

func monitorCreateRequest(given object) app.MonitorCreate {
	retriesDown := defaultMaxRetriesDown
	if given.has("max_retries_down") {
		retriesDown = or(given, "max_retries_down", 0)
	}
	return app.MonitorCreate{
		Settings: settings(given), PoolID: or(given, "pool_id", ""), Type: or(given, "type", ""),
		Delay: field[int](given, "delay").Value, Timeout: field[int](given, "timeout").Value,
		MaxRetries: or(given, "max_retries", 0), MaxRetriesDown: retriesDown,
		HTTPMethod: or(given, "http_method", ""), URLPath: or(given, "url_path", ""),
		ExpectedCodes: or(given, "expected_codes", ""), HTTPVersion: or(given, "http_version", 0.0),
		DomainName: or(given, "domain_name", ""),
	}
}

func monitorUpdateRequest(given object) app.MonitorUpdate {
	return app.MonitorUpdate{
		SettingsUpdate: settingsUpdate(given),
		Delay:          field[int](given, "delay"), Timeout: field[int](given, "timeout"),
		MaxRetries:     field[int](given, "max_retries"),
		MaxRetriesDown: changed(given, "max_retries_down", defaultMaxRetriesDown),
		HTTPMethod:     changed(given, "http_method", "GET"), URLPath: changed(given, "url_path", "/"),
		ExpectedCodes: changed(given, "expected_codes", "200"),
		HTTPVersion:   changed(given, "http_version", 0.0), DomainName: changed(given, "domain_name", ""),
	}
}

func quotaUpdateRequest(given object) app.QuotaUpdate {
	limit := func(names ...string) *int {
		for _, name := range names {
			if value := changed(given, name, domain.DefaultLimit); value != nil {
				return value
			}
		}
		return nil
	}
	return app.QuotaUpdate{
		LoadBalancer: limit("loadbalancer", "load_balancer"), Listener: limit("listener"),
		Pool: limit("pool"), Member: limit("member"),
		HealthMonitor: limit("healthmonitor", "health_monitor"),
		L7Policy:      limit("l7policy"), L7Rule: limit("l7rule"),
	}
}
