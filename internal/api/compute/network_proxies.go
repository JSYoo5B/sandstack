package compute

import (
	"errors"
	"net/http"
	"net/netip"

	"github.com/go-chi/chi/v5"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	floatingIPRulePrefix    = "os_compute_api:os-floating-ips:"
	networkRulePrefix       = "os_compute_api:os-networks:"
	tenantNetworkRulePrefix = "os_compute_api:os-tenant-networks:"
	floatingIPPoolsRule     = "os_compute_api:os-floating-ip-pools"

	networkProxyRemovedVersion     = 36
	floatingIPActionRemovedVersion = 44
)

var floatingIPActions = []string{"addFloatingIp", "removeFloatingIp"}

var adminNetworkFields = []string{
	"created_at", "updated_at", "deleted_at", "deleted", "injected", "bridge", "vlan", "vpn_public_address",
	"vpn_public_port", "vpn_private_address", "dhcp_start", "project_id", "host", "bridge_interface",
	"multi_host", "priority", "rxtx_base", "mtu", "dhcp_server", "enable_dhcp", "share_address",
}

func (h handler) proxyCaller(scope requestScope) appcompute.NetworkProxyCaller {
	return appcompute.NetworkProxyCaller{ProjectID: scope.projectID, Admin: scope.admin}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/routes.py
func (h handler) networkProxy(
	rule string, next func(http.ResponseWriter, *http.Request, requestScope),
) http.HandlerFunc {
	return h.withProject(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if scope.version.atLeast(networkProxyRemovedVersion) {
			if r.Method == http.MethodPost {
				if _, ok := readNovaBody(w, r, "floating IP"); !ok {
					return
				}
			}
			writeFault(w, http.StatusNotFound, "itemNotFound", resourceNotFoundFault)
			return
		}
		if r.Method == http.MethodGet && rule != floatingIPPoolsRule && refuseUndeclaredQuery(w, r) {
			return
		}
		if r.Method != http.MethodPost && !h.authorizeProject(w, scope, rule) {
			return
		}
		next(w, r, scope)
	})
}

func (h handler) registerNetworkProxies(router chi.Router, prefix string) {
	views := map[string]func(networkdomain.Network, requestScope) map[string]any{
		"/os-networks": func(network networkdomain.Network, scope requestScope) map[string]any {
			return networkView(network, scope.admin)
		},
		"/os-tenant-networks": func(network networkdomain.Network, _ requestScope) map[string]any {
			return tenantNetworkView(network)
		},
	}
	rules := map[string]string{"/os-networks": networkRulePrefix, "/os-tenant-networks": tenantNetworkRulePrefix}
	for path, view := range views {
		router.Get(prefix+path, h.networkProxy(rules[path]+"list", h.listProxyNetworks(view)))
		router.Get(prefix+path+"/{id}", h.networkProxy(rules[path]+"show", h.showProxyNetwork(view)))
	}
	router.Get(prefix+"/os-floating-ip-pools", h.networkProxy(floatingIPPoolsRule, h.listFloatingIPPools))
	floatingIPs := prefix + "/os-floating-ips"
	router.Get(floatingIPs, h.networkProxy(floatingIPRulePrefix+"list", h.listFloatingIPs))
	router.Post(floatingIPs, h.networkProxy("", h.createFloatingIP))
	router.Get(floatingIPs+"/{floatingIPID}", h.networkProxy(floatingIPRulePrefix+"show", h.showFloatingIP))
	router.Delete(floatingIPs+"/{floatingIPID}",
		h.networkProxy(floatingIPRulePrefix+"delete", h.deleteFloatingIP))
}

func networkView(network networkdomain.Network, admin bool) map[string]any {
	view := map[string]any{"id": network.ID, "label": network.Name}
	fields := []string{
		"cidr", "netmask", "gateway", "broadcast", "dns1", "dns2", "cidr_v6", "gateway_v6", "netmask_v6",
	}
	if admin {
		fields = append(fields, adminNetworkFields...)
	}
	for _, field := range fields {
		view[field] = nil
	}
	return view
}

func tenantNetworkView(network networkdomain.Network) map[string]any {
	return map[string]any{"id": network.ID, "cidr": "None", "label": network.Name}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/networks.py#L34-L97
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/tenant_networks.py#L40-L108
func (h handler) listProxyNetworks(
	view func(networkdomain.Network, requestScope) map[string]any,
) func(http.ResponseWriter, *http.Request, requestScope) {
	return func(w http.ResponseWriter, _ *http.Request, scope requestScope) {
		views := []map[string]any{}
		for _, network := range h.servers.Networks(h.proxyCaller(scope)) {
			views = append(views, view(network, scope))
		}
		writeJSON(w, http.StatusOK, map[string]any{"networks": views})
	}
}

func (h handler) showProxyNetwork(
	view func(networkdomain.Network, requestScope) map[string]any,
) func(http.ResponseWriter, *http.Request, requestScope) {
	return func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		network, found := h.servers.Network(h.proxyCaller(scope), pathParam(r, "id"))
		if !found {
			writeFault(w, http.StatusNotFound, "itemNotFound", "Network not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"network": view(network, scope)})
	}
}

func (h handler) listFloatingIPPools(w http.ResponseWriter, _ *http.Request, scope requestScope) {
	pools := []map[string]string{}
	for _, name := range h.servers.FloatingIPPools(h.proxyCaller(scope)) {
		pools = append(pools, map[string]string{"name": name})
	}
	writeJSON(w, http.StatusOK, map[string]any{"floating_ip_pools": pools})
}

type floatingIPView struct {
	FixedIP    *netip.Addr `json:"fixed_ip"`
	ID         string      `json:"id"`
	InstanceID *string     `json:"instance_id"`
	IP         netip.Addr  `json:"ip"`
	Pool       string      `json:"pool"`
}

func viewFloatingIP(floatingIP appcompute.ProxyFloatingIP) floatingIPView {
	view := floatingIPView{
		ID: floatingIP.ID, InstanceID: floatingIP.InstanceID, IP: floatingIP.Address, Pool: floatingIP.Pool,
	}
	if floatingIP.FixedIP.IsValid() {
		view.FixedIP = &floatingIP.FixedIP
	}
	return view
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/floating_ips.py#L93-L217
func (h handler) listFloatingIPs(w http.ResponseWriter, _ *http.Request, scope requestScope) {
	views := []floatingIPView{}
	for _, floatingIP := range h.servers.ListFloatingIPs(h.proxyCaller(scope)) {
		views = append(views, viewFloatingIP(floatingIP))
	}
	writeJSON(w, http.StatusOK, map[string]any{"floating_ips": views})
}

func (h handler) showFloatingIP(w http.ResponseWriter, r *http.Request, scope requestScope) {
	floatingIP, err := h.servers.GetFloatingIP(h.proxyCaller(scope), pathParam(r, "floatingIPID"))
	if err != nil {
		writeFloatingIPFault(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"floating_ip": viewFloatingIP(floatingIP)})
}

func (h handler) createFloatingIP(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "floating IP")
	rules := schema{
		typeRule("object", "null"),
		propertiesRule(property{"pool", schema{typeRule("string", "null")}}),
	}
	if !ok || !validateNovaBody(w, body, rules) ||
		!h.authorizeProject(w, scope, floatingIPRulePrefix+"create") {
		return
	}
	var pool string
	if body.kind == pyDict {
		pool = body.fields["pool"].text
	}
	floatingIP, err := h.servers.CreateFloatingIP(h.proxyCaller(scope), pool)
	if err != nil {
		writeFloatingIPFault(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"floating_ip": viewFloatingIP(floatingIP)})
}

func (h handler) deleteFloatingIP(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if err := h.servers.DeleteFloatingIP(h.proxyCaller(scope), pathParam(r, "floatingIPID")); err != nil {
		writeFloatingIPFault(w, r, err)
		return
	}
	writeEmpty(w, http.StatusAccepted)
}

func ipAddressRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString {
			return nil
		}
		if _, err := netip.ParseAddr(value.text); err == nil {
			return nil
		}
		return invalid(value, path, "%s is not valid under any of the given schemas", value.repr())
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/floating_ips.py#L22-L56
func (h handler) changeServerFloatingIP(
	w http.ResponseWriter, r *http.Request, scope requestScope, action string, data []byte,
) {
	if scope.version.atLeast(floatingIPActionRemovedVersion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", resourceNotFoundFault)
		return
	}
	body, err := decodePython(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	address := property{"address", schema{typeRule("string"), ipAddressRule()}}
	properties, names := []property{address}, []string{"address"}
	if action == "addFloatingIp" {
		properties = append(properties, property{"fixed_address", address.schema})
		names = append(names, "fixed_address")
	}
	rules := envelopeSchema(action, schema{
		typeRule("object"), propertiesRule(properties...), requiredRule("address"), closedRule(names...),
	})
	if !validateNovaBody(w, body, rules) {
		return
	}
	fields := body.fields[action]
	serverID := pathParam(r, "serverID")
	if action == "removeFloatingIp" {
		allowed := true
		err = h.servers.RemoveFloatingIP(h.proxyCaller(scope), serverID, fields.fields["address"].text,
			func(projectID string) bool {
				allowed = h.authorize(w, scope, floatingIPRulePrefix+"remove", policy.Target{"project_id": projectID})
				return allowed
			})
		if !allowed {
			return
		}
	} else {
		caller := h.proxyCaller(scope)
		scope, allowed := h.authorizeServer(w, r, scope, floatingIPRulePrefix+"add")
		if !allowed {
			return
		}
		if owner, found := h.service.Owner(serverID); !found || owner.ProjectID != scope.projectID {
			writeServerNotFound(w, r)
			return
		}
		var fixed *string
		if value, ok := fields.field("fixed_address"); ok {
			fixed = &value.text
		}
		err = h.servers.AddFloatingIP(caller, scope.projectID, serverID, fields.fields["address"].text, fixed)
	}
	if err != nil {
		writeFloatingIPFault(w, r, err)
		return
	}
	writeEmpty(w, http.StatusAccepted)
}

func writeFloatingIPFault(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrFloatingIPNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", err.Error())
	case errors.Is(err, appcompute.ErrFloatingIPRequest):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, appcompute.ErrFloatingIPOverQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, appcompute.ErrFloatingIPConflict):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrFloatingIPUnexpected):
		writeFault(w, http.StatusInternalServerError, "computeFault", missingHostFault)
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to process the floating IP request.")
	}
}
