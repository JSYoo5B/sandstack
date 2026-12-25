package loadbalancer

import (
	"slices"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

type body = map[string]any

const timeFormat = "2006-01-02T15:04:05"

func orNull[T comparable](value T) any {
	var zero T
	if value == zero {
		return nil
	}
	return value
}

func valueOrNull[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

func listOrNull(values []string) any {
	if len(values) == 0 {
		return nil
	}
	return values
}

func list(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func timestamp(at time.Time) any {
	if at.IsZero() {
		return nil
	}
	return at.UTC().Format(timeFormat)
}

func references(ids ...string) []body {
	bodies := []body{}
	for _, id := range ids {
		bodies = append(bodies, body{"id": id})
	}
	return bodies
}

func resourceBody(resource domain.Resource) body {
	return body{
		"id": resource.ID, "name": resource.Name,
		"provisioning_status": string(resource.ProvisioningStatus),
		"operating_status":    string(resource.OperatingStatus),
		"admin_state_up":      resource.Enabled, "tags": list(resource.Tags),
		"project_id": resource.ProjectID, "tenant_id": resource.ProjectID,
		"created_at": timestamp(resource.CreatedAt), "updated_at": timestamp(resource.UpdatedAt),
	}
}

func balancerBody(balancer app.LoadBalancerView) body {
	response := resourceBody(balancer.Resource)
	additional := []body{}
	for _, vip := range balancer.AdditionalVIPs {
		additional = append(additional, body{
			"subnet_id": vip.SubnetID, "ip_address": orNull(vip.Address), "port_id": vip.PortID,
		})
	}
	listeners, pools := []string{}, []string{}
	for _, listener := range balancer.Listeners {
		listeners = append(listeners, listener.ID)
	}
	for _, pool := range balancer.Pools {
		pools = append(pools, pool.ID)
	}
	response["description"] = balancer.Description
	response["vip_address"] = balancer.VIP.Address
	response["vip_port_id"] = balancer.VIP.PortID
	response["vip_subnet_id"] = balancer.VIP.SubnetID
	response["vip_network_id"] = balancer.VIP.NetworkID
	response["vip_qos_policy_id"] = orNull(balancer.VIP.QoSPolicyID)
	response["vip_sg_ids"] = list(balancer.VIP.SecurityGroupIDs)
	response["vip_vnic_type"] = vnicType(balancer.VIP.Direct)
	response["additional_vips"] = additional
	response["listeners"] = references(listeners...)
	response["pools"] = references(pools...)
	response["provider"] = balancer.Provider
	response["flavor_id"] = orNull(balancer.FlavorID)
	response["availability_zone"] = orNull(balancer.AvailabilityZone)
	return response
}

// fullBalancerBody is the create response, which spells the children out.
func fullBalancerBody(balancer app.LoadBalancerView) body {
	response := balancerBody(balancer)
	listeners, pools := []body{}, []body{}
	for _, listener := range balancer.Listeners {
		child := listenerBody(listener)
		delete(child, "loadbalancers")
		policies := []body{}
		for _, policy := range listener.L7Policies {
			full := l7PolicyBody(policy)
			full["rules"] = bodies(policy.Rules, l7RuleBody)
			policies = append(policies, full)
		}
		child["l7policies"] = policies
		listeners = append(listeners, child)
	}
	for _, pool := range balancer.Pools {
		child := poolBody(pool)
		delete(child, "loadbalancers")
		delete(child, "healthmonitor_id")
		if pool.Monitor != nil {
			monitor := monitorBody(*pool.Monitor)
			delete(monitor, "pools")
			child["healthmonitor"] = monitor
		}
		members := []body{}
		for _, member := range pool.Members {
			members = append(members, memberBody(member))
		}
		child["members"] = members
		pools = append(pools, child)
	}
	response["listeners"], response["pools"] = listeners, pools
	return response
}

func listenerBody(listener app.ListenerView) body {
	response := resourceBody(listener.Resource)
	headers := listener.InsertHeaders
	if headers == nil {
		headers = map[string]string{}
	}
	policies := []string{}
	for _, policy := range listener.L7Policies {
		policies = append(policies, policy.ID)
	}
	response["description"] = listener.Description
	response["protocol"] = listener.Protocol
	response["protocol_port"] = listener.ProtocolPort
	response["connection_limit"] = valueOrNull(listener.ConnectionLimit)
	response["default_tls_container_ref"] = orNull(listener.DefaultTLSContainerRef)
	response["sni_container_refs"] = list(slices.Sorted(slices.Values(listener.SNIContainerRefs)))
	response["default_pool_id"] = orNull(listener.DefaultPoolID)
	response["l7policies"] = references(policies...)
	response["insert_headers"] = headers
	response["loadbalancers"] = references(listener.LoadBalancerID)
	response["timeout_client_data"] = listener.TimeoutClientData
	response["timeout_member_connect"] = listener.TimeoutMemberConnect
	response["timeout_member_data"] = listener.TimeoutMemberData
	response["timeout_tcp_inspect"] = listener.TimeoutTCPInspect
	response["client_ca_tls_container_ref"] = orNull(listener.ClientCAContainerRef)
	response["client_authentication"] = listener.ClientAuthentication
	response["client_crl_container_ref"] = orNull(listener.ClientCRLContainerRef)
	response["allowed_cidrs"] = listOrNull(listener.AllowedCIDRs)
	addTLS(response, listener.TLS)
	response["hsts_max_age"] = valueOrNull(listener.HSTSMaxAge)
	response["hsts_include_subdomains"] = valueOrNull(listener.HSTSIncludeSubdomains)
	response["hsts_preload"] = valueOrNull(listener.HSTSPreload)
	return response
}

func l7PolicyBody(policy app.L7PolicyView) body {
	response := resourceBody(policy.Resource)
	rules := []string{}
	for _, rule := range policy.Rules {
		rules = append(rules, rule.ID)
	}
	response["description"] = policy.Description
	response["listener_id"] = policy.ListenerID
	response["action"] = policy.Action
	response["redirect_pool_id"] = orNull(policy.RedirectPoolID)
	response["redirect_url"] = orNull(policy.RedirectURL)
	response["redirect_prefix"] = orNull(policy.RedirectPrefix)
	response["redirect_http_code"] = orNull(policy.RedirectHTTPCode)
	response["position"] = policy.Position
	response["rules"] = references(rules...)
	return response
}

func l7RuleBody(rule domain.L7Rule) body {
	response := resourceBody(rule.Resource)
	delete(response, "name")
	response["type"] = rule.Type
	response["compare_type"] = rule.CompareType
	response["key"] = orNull(rule.Key)
	response["value"] = rule.Value
	response["invert"] = rule.Invert
	return response
}

func addTLS(response body, settings domain.TLS) {
	response["tls_ciphers"] = orNull(settings.Ciphers)
	response["tls_versions"] = listOrNull(settings.Versions)
	response["alpn_protocols"] = listOrNull(settings.ALPNProtocols)
}

func poolBody(pool app.PoolView) body {
	response := resourceBody(pool.Resource)
	var persistence any
	if current := pool.SessionPersistence; current != nil {
		var timeout any
		if current.Timeout != nil {
			timeout = *current.Timeout
		}
		persistence = body{
			"type": current.Type, "cookie_name": orNull(current.CookieName),
			"persistence_timeout": timeout, "persistence_granularity": orNull(current.Granularity),
		}
	}
	members := []string{}
	for _, member := range pool.Members {
		members = append(members, member.ID)
	}
	response["description"] = pool.Description
	response["protocol"] = pool.Protocol
	response["lb_algorithm"] = pool.Algorithm
	response["session_persistence"] = persistence
	response["loadbalancers"] = references(pool.LoadBalancerID)
	response["listeners"] = references(pool.ListenerIDs...)
	response["members"] = references(members...)
	if pool.Monitor != nil {
		response["healthmonitor_id"] = pool.Monitor.ID
	}
	response["tls_enabled"] = pool.TLSEnabled
	response["tls_container_ref"] = orNull(pool.TLSContainerRef)
	response["ca_tls_container_ref"] = orNull(pool.CAContainerRef)
	response["crl_container_ref"] = orNull(pool.CRLContainerRef)
	addTLS(response, pool.TLS)
	return response
}

func memberBody(member domain.Member) body {
	response := resourceBody(member.Resource)
	response["address"] = member.Address
	response["protocol_port"] = member.ProtocolPort
	response["weight"] = member.Weight
	response["backup"] = member.Backup
	response["subnet_id"] = orNull(member.SubnetID)
	response["monitor_address"] = orNull(member.MonitorAddress)
	response["monitor_port"] = orNull(member.MonitorPort)
	response["vnic_type"] = vnicType(member.Direct)
	return response
}

func monitorBody(monitor domain.HealthMonitor) body {
	response := resourceBody(monitor.Resource)
	response["type"] = monitor.Type
	response["delay"] = monitor.Delay
	response["timeout"] = monitor.Timeout
	response["max_retries"] = monitor.MaxRetries
	response["max_retries_down"] = monitor.MaxRetriesDown
	response["http_method"] = orNull(monitor.HTTPMethod)
	response["url_path"] = orNull(monitor.URLPath)
	response["expected_codes"] = orNull(monitor.ExpectedCodes)
	response["http_version"] = orNull(monitor.HTTPVersion)
	response["domain_name"] = orNull(monitor.DomainName)
	response["pools"] = references(monitor.PoolID)
	return response
}

func quotaBody(quota app.ProjectQuota) body {
	limit := func(value int) any {
		if value == domain.DefaultLimit {
			return nil
		}
		return value
	}
	return body{
		"project_id": quota.ProjectID, "tenant_id": quota.ProjectID,
		"loadbalancer": limit(quota.LoadBalancer), "load_balancer": limit(quota.LoadBalancer),
		"listener": limit(quota.Listener), "pool": limit(quota.Pool), "member": limit(quota.Member),
		"healthmonitor": limit(quota.HealthMonitor), "health_monitor": limit(quota.HealthMonitor),
		"l7policy": limit(quota.L7Policy), "l7rule": limit(quota.L7Rule),
	}
}

func statusBody(resource domain.Resource) body {
	return body{
		"id": resource.ID, "name": resource.Name,
		"provisioning_status": string(resource.ProvisioningStatus),
		"operating_status":    string(resource.OperatingStatus),
	}
}

// statusTree lists pools under the listeners that use them, so a pool that no
// listener uses does not appear.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/types/load_balancer.py
func statusTree(balancer app.LoadBalancerView) body {
	pools := make(map[string]body)
	for _, pool := range balancer.Pools {
		members := []body{}
		for _, member := range pool.Members {
			status := statusBody(member.Resource)
			status["address"], status["protocol_port"] = member.Address, member.ProtocolPort
			members = append(members, status)
		}
		status := statusBody(pool.Resource)
		status["members"] = members
		if pool.Monitor != nil {
			monitor := statusBody(pool.Monitor.Resource)
			monitor["type"] = pool.Monitor.Type
			status["health_monitor"] = monitor
		}
		pools[pool.ID] = status
	}
	listeners := []body{}
	for _, listener := range balancer.Listeners {
		status := statusBody(listener.Resource)
		used := []body{}
		for _, id := range listener.PoolIDs {
			used = append(used, pools[id])
		}
		status["pools"] = used
		listeners = append(listeners, status)
	}
	tree := statusBody(balancer.Resource)
	tree["listeners"] = listeners
	return body{"loadbalancer": tree}
}

func vnicType(direct bool) string {
	if direct {
		return "direct"
	}
	return "normal"
}

func statsBody(statistics domain.Statistics) body {
	return body{
		"bytes_in": statistics.BytesIn, "bytes_out": statistics.BytesOut,
		"active_connections": statistics.ActiveConnections, "total_connections": statistics.TotalConnections,
		"request_errors": statistics.RequestErrors,
	}
}
