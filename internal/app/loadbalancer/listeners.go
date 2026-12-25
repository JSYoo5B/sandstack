package loadbalancer

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

type ListenerCreate struct {
	Settings
	LoadBalancerID string
	DefaultPoolID  string
	// DefaultPool names or defines a pool of a fully populated create.
	DefaultPool *PoolCreate
	// L7Policies are accepted in a fully populated create only.
	L7Policies           []L7PolicyCreate
	Protocol             string
	ProtocolPort         int
	ConnectionLimit      *int
	InsertHeaders        map[string]string
	AllowedCIDRs         []string
	TimeoutClientData    int
	TimeoutMemberConnect int
	TimeoutMemberData    int
	TimeoutTCPInspect    int

	domain.TLS
	DefaultTLSContainerRef string
	SNIContainerRefs       []string
	ClientCAContainerRef   string
	ClientCRLContainerRef  string
	ClientAuthentication   string
	// ClientAuthenticationNull marks a null, which stands for NONE but needs a
	// client CA like the other settings.
	ClientAuthenticationNull bool
	HSTSMaxAge               *int
	HSTSIncludeSubdomains    *bool
	HSTSPreload              *bool
}

// ListenerUpdate changes a listener; nil leaves a field alone and an empty
// reference clears it.
type ListenerUpdate struct {
	SettingsUpdate
	DefaultPoolID        *string
	ConnectionLimit      *int
	InsertHeaders        *map[string]string
	AllowedCIDRs         *[]string
	TimeoutClientData    *int
	TimeoutMemberConnect *int
	TimeoutMemberData    *int
	TimeoutTCPInspect    *int

	TLS                    TLSUpdate
	DefaultTLSContainerRef *string
	SNIContainerRefs       *[]string
	ClientCAContainerRef   *string
	ClientCRLContainerRef  *string
	// ClientAuthentication is empty for a null, which stands for NONE but
	// needs a client CA like the other settings.
	ClientAuthentication  *string
	HSTSMaxAge            **int
	HSTSIncludeSubdomains *bool
	HSTSPreload           *bool
}

type TLSUpdate struct {
	Ciphers       *string
	Versions      *[]string
	ALPNProtocols *[]string
}

func (u TLSUpdate) apply(settings *domain.TLS) {
	set(&settings.Ciphers, u.Ciphers)
	set(&settings.Versions, u.Versions)
	set(&settings.ALPNProtocols, u.ALPNProtocols)
}

func (u TLSUpdate) check() error {
	if u.Ciphers != nil {
		if err := checkCiphers(*u.Ciphers); err != nil {
			return err
		}
	}
	if u.Versions != nil {
		if err := checkTLSVersions(*u.Versions); err != nil {
			return err
		}
	}
	if u.ALPNProtocols != nil {
		return checkALPNProtocols(*u.ALPNProtocols)
	}
	return nil
}

func (s *Service) ListListeners(caller Credentials, projectID string) ([]ListenerView, error) {
	scope, err := s.policy.listScope(caller, listenerPolicy, projectID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	views := []ListenerView{}
	for _, listener := range inOrder(s, s.listeners, func(l *domain.Listener) bool {
		return scope == "" || l.ProjectID == scope
	}) {
		views = append(views, s.viewListener(listener))
	}
	return views, nil
}

func (s *Service) GetListener(caller Credentials, id string) (ListenerView, error) {
	return s.readListener(caller, id, actionGetOne)
}

func (s *Service) ListenerStats(caller Credentials, id string) (domain.Statistics, error) {
	listener, err := s.readListener(caller, id, actionStats)
	return listener.Statistics, err
}

func (s *Service) readListener(caller Credentials, id, action string) (ListenerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	listener, err := s.listenerFor(caller, id, action)
	if err != nil {
		return ListenerView{}, err
	}
	return s.viewListener(listener), nil
}

func (s *Service) listenerFor(caller Credentials, id, action string) (*domain.Listener, error) {
	listener, found := s.listeners[id]
	if !found {
		return nil, notFound(listenerResource, id)
	}
	return listener, s.policy.authorize(caller, listenerPolicy+action, listener.ProjectID)
}

func (s *Service) CreateListener(caller Credentials, request ListenerCreate) (ListenerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	balancer, found := s.balancers[request.LoadBalancerID]
	if !found {
		return ListenerView{}, notFound(balancerResource, request.LoadBalancerID)
	}
	if err := s.policy.authorize(caller, listenerPolicy+actionPost, balancer.ProjectID); err != nil {
		return ListenerView{}, err
	}
	if err := s.checkQuota(balancer.ProjectID, listenerResource, 1); err != nil {
		return ListenerView{}, err
	}
	if err := s.checkDefaultPool(balancer.ID, request.DefaultPoolID, request.Protocol); err != nil {
		return ListenerView{}, err
	}
	if err := s.mutableBalancer(balancer.ID); err != nil {
		return ListenerView{}, err
	}
	listener, err := s.addListener(s.newTLSCheck(caller), balancer, request)
	if err != nil {
		return ListenerView{}, err
	}
	if len(request.L7Policies) > 0 || request.DefaultPool != nil {
		s.removeListener(listener)
		return ListenerView{}, inlineChildren()
	}
	if err := s.lockBalancer(balancer.ID); err != nil {
		return ListenerView{}, err
	}
	// Octavia rewrites every listener for a new one, so a failure breaks them all.
	// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/listener_flows.py#L33-L35
	targets := []*domain.Resource{}
	for _, each := range s.listenersOf(balancer.ID) {
		targets = append(targets, &each.Resource)
	}
	s.start(balancer.ID, targets...)
	view := s.viewListener(listener)
	s.settle(balancer.ID)
	return view, nil
}

func (s *Service) checkDefaultPool(balancerID, poolID, protocol string) error {
	if poolID == "" {
		return nil
	}
	if protocol == domain.ProtocolPrometheus {
		return noChildren()
	}
	pool, found := s.pools[poolID]
	if !found || pool.LoadBalancerID != balancerID {
		return notFound(poolResource, poolID)
	}
	return checkProtocols(protocol, pool.Protocol)
}

func noChildren() error {
	return refuse(KindInvalid, "Protocol %s listeners cannot have child objects.", domain.ProtocolPrometheus)
}

func checkProtocols(listenerProtocol, poolProtocol string) error {
	if !domain.Compatible(listenerProtocol, poolProtocol) {
		return invalid("The pool protocol '%s' is invalid while the listener protocol is '%s'.",
			poolProtocol, listenerProtocol)
	}
	return nil
}

func (s *Service) addListener(
	tls *tlsCheck, balancer *domain.LoadBalancer, request ListenerCreate,
) (*domain.Listener, error) {
	if request.ClientAuthentication == "" {
		request.ClientAuthentication = domain.ClientAuthNone
	}
	if request.Protocol == domain.ProtocolTerminatedHTTPS {
		request.TLS = request.WithDefaults()
	}
	if err := s.checkListener(tls, balancer, request); err != nil {
		return nil, err
	}
	listener := &domain.Listener{
		Resource:       s.newResource(balancer.ProjectID, request.Settings),
		LoadBalancerID: balancer.ID, DefaultPoolID: request.DefaultPoolID,
		Protocol: request.Protocol, ProtocolPort: request.ProtocolPort,
		ConnectionLimit: request.ConnectionLimit, InsertHeaders: request.InsertHeaders,
		AllowedCIDRs:      request.AllowedCIDRs,
		TimeoutClientData: request.TimeoutClientData, TimeoutMemberConnect: request.TimeoutMemberConnect,
		TimeoutMemberData: request.TimeoutMemberData, TimeoutTCPInspect: request.TimeoutTCPInspect,
		TLS: request.TLS, DefaultTLSContainerRef: request.DefaultTLSContainerRef,
		SNIContainerRefs: request.SNIContainerRefs, ClientCAContainerRef: request.ClientCAContainerRef,
		ClientCRLContainerRef: request.ClientCRLContainerRef, ClientAuthentication: request.ClientAuthentication,
		HSTSMaxAge: request.HSTSMaxAge, HSTSIncludeSubdomains: request.HSTSIncludeSubdomains,
		HSTSPreload: request.HSTSPreload,
	}
	if listenerFits(listener.ConnectionLimit, listener.HSTSMaxAge) != nil {
		return nil, invalidOption(listener.Protocol, "protocol")
	}
	s.listeners[listener.ID] = listener
	s.children.listeners.add(balancer.ID, listener)
	return listener, nil
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/listener.py
func (s *Service) checkListener(
	tls *tlsCheck, balancer *domain.LoadBalancer, request ListenerCreate,
) error {
	// Octavia looks for the client CA under a key that a request never has, so
	// it refuses only server certificates on a plain listener.
	// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/listener.py#L137-L140
	hasCertificate := request.DefaultTLSContainerRef != "" || len(request.SNIContainerRefs) > 0
	offloads := request.Protocol == domain.ProtocolTerminatedHTTPS ||
		request.Protocol == domain.ProtocolPrometheus && hasCertificate
	if len(request.InsertHeaders) > 0 {
		if err := checkInsertHeaders(request.InsertHeaders, request.Protocol); err != nil {
			return err
		}
	}
	if domain.Datagram(request.Protocol) && hasCertificate {
		return invalid("%s protocol listener does not support TLS.", request.Protocol)
	}
	if !offloads && hasCertificate {
		return invalid("Certificate container references are not allowed on %s protocol listeners.", request.Protocol)
	}
	if request.ClientCAContainerRef != "" && !hasCertificate {
		return invalid("An SNI or default certificate container reference must " +
			"be provided with a client CA container reference.")
	}
	if offloads && !hasCertificate {
		return invalid("An SNI or default certificate container reference must "+
			"be provided for %s protocol listeners.", request.Protocol)
	}
	if request.ClientCAContainerRef == "" {
		if request.ClientAuthenticationNull {
			return missingClientCA("None")
		}
		if request.ClientAuthentication != domain.ClientAuthNone {
			return missingClientCA(request.ClientAuthentication)
		}
	}
	if request.ClientCRLContainerRef != "" && request.ClientCAContainerRef == "" {
		return missingRevocationCA()
	}
	if err := checkCiphers(request.Ciphers); err != nil {
		return err
	}
	if err := tls.serverCertificates(request.DefaultTLSContainerRef, request.SNIContainerRefs); err != nil {
		return err
	}
	if err := tls.clientCA(request.ClientCAContainerRef, request.ClientCRLContainerRef); err != nil {
		return err
	}
	for _, listener := range s.children.listeners[balancer.ID] {
		if listener.ProtocolPort == request.ProtocolPort &&
			domain.Transport(listener.Protocol) == domain.Transport(request.Protocol) {
			return refuse(KindConflict, "Another Listener on this Load Balancer is already using "+
				"protocol %s and protocol_port %d", listener.Protocol, request.ProtocolPort)
		}
	}
	if err := checkAllowedCIDRs(balancer, request.AllowedCIDRs); err != nil {
		return err
	}
	if offloads {
		if err := checkTLSVersions(request.Versions); err != nil {
			return err
		}
		if err := checkALPNProtocols(request.ALPNProtocols); err != nil {
			return err
		}
	}
	if (enables(request.HSTSIncludeSubdomains) || enables(request.HSTSPreload)) && request.HSTSMaxAge == nil {
		return invalid("HSTS configuration options hsts_include_subdomains and " +
			"hsts_preload only make sense if hsts_max_age is set as well.")
	}
	if err := checkHSTSProtocol(request.HSTSMaxAge, request.Protocol); err != nil {
		return err
	}
	// Octavia blames the protocol for a null in either column.
	if request.Protocol == "" {
		return invalidOption("None", "protocol")
	}
	if request.ProtocolPort == 0 {
		return invalidOption(request.Protocol, "protocol")
	}
	return nil
}

func enables(value *bool) bool { return value != nil && *value }

func missingClientCA(mode string) error {
	return invalid("Client authentication setting %s requires a client CA container reference.", mode)
}

func missingRevocationCA() error {
	return invalid("A client authentication CA reference is required to " +
		"specify a client authentication revocation list.")
}

func checkHSTSProtocol(maxAge *int, protocol string) error {
	if maxAge != nil && protocol != domain.ProtocolTerminatedHTTPS {
		return invalid("The HSTS feature can only be used for listeners using the TERMINATED_HTTPS protocol.")
	}
	return nil
}

var (
	httpHeaders = []string{
		"X-Forwarded-For", "X-Forwarded-Port", "X-Forwarded-Proto", "X-Forwarded-IP", "X-Client-IP", "X-Real-IP",
	}
	certificateHeaders = []string{
		"X-SSL-Client-Verify", "X-SSL-Client-Has-Cert", "X-SSL-Client-DN", "X-SSL-Client-CN",
		"X-SSL-Issuer", "X-SSL-Client-SHA1", "X-SSL-Client-Not-Before", "X-SSL-Client-Not-After",
	}
)

// checkInsertHeaders reports the headers in name order, where Octavia uses the
// order of the request.
func checkInsertHeaders(headers map[string]string, protocol string) error {
	if protocol != domain.ProtocolHTTP && protocol != domain.ProtocolTerminatedHTTPS {
		return invalidOption("insert-headers", fmt.Sprintf("a %s protocol listener.", protocol))
	}
	names, certificates := []string{}, []string{}
	unknown := false
	for name := range headers {
		names = append(names, name)
		if slices.Contains(certificateHeaders, name) {
			certificates = append(certificates, name)
		} else if !slices.Contains(httpHeaders, name) {
			unknown = true
		}
	}
	if unknown {
		return invalidOption(pythonList(names), "insert_headers")
	}
	if len(certificates) > 0 && protocol != domain.ProtocolTerminatedHTTPS {
		return invalidOption(pythonList(certificates), protocol+" protocol listener.")
	}
	return nil
}

func pythonList(names []string) string {
	slices.Sort(names)
	return "['" + strings.Join(names, "', '") + "']"
}

func checkAllowedCIDRs(balancer *domain.LoadBalancer, cidrs []string) error {
	if len(cidrs) == 0 {
		return nil
	}
	if len(balancer.VIP.SecurityGroupIDs) > 0 {
		return invalid("Allowed CIDRs are not allowed when using custom VIP Security Groups.")
	}
	addresses := balancer.VIPAddresses()
	for _, cidr := range cidrs {
		if !slices.ContainsFunc(addresses, func(address string) bool {
			return domain.IsIPv6(address) == domain.IsIPv6(cidr)
		}) {
			return invalid("CIDR %s IP version incompatible with all VIPs ['%s'] IP version.",
				cidr, strings.Join(addresses, "', '"))
		}
	}
	return nil
}

func (s *Service) UpdateListener(caller Credentials, id string, update ListenerUpdate) (ListenerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	listener, err := s.listenerFor(caller, id, actionPut)
	if err != nil {
		return ListenerView{}, err
	}
	if err := s.checkListenerUpdate(caller, listener, update); err != nil {
		return ListenerView{}, err
	}
	if update.DefaultPoolID != nil {
		if err := s.checkDefaultPool(listener.LoadBalancerID, *update.DefaultPoolID, listener.Protocol); err != nil {
			return ListenerView{}, err
		}
	}
	if err := s.mutableBalancer(listener.LoadBalancerID); err != nil {
		return ListenerView{}, err
	}
	if err := listenerFits(update.ConnectionLimit, valueOf(update.HSTSMaxAge)); err != nil {
		return ListenerView{}, err
	}
	if err := s.lockBalancer(listener.LoadBalancerID, listener); err != nil {
		return ListenerView{}, err
	}
	update.SettingsUpdate.apply(&listener.Resource)
	set(&listener.DefaultPoolID, update.DefaultPoolID)
	listener.ConnectionLimit = cmp.Or(update.ConnectionLimit, listener.ConnectionLimit)
	set(&listener.InsertHeaders, update.InsertHeaders)
	set(&listener.AllowedCIDRs, update.AllowedCIDRs)
	set(&listener.TimeoutClientData, update.TimeoutClientData)
	set(&listener.TimeoutMemberConnect, update.TimeoutMemberConnect)
	set(&listener.TimeoutMemberData, update.TimeoutMemberData)
	set(&listener.TimeoutTCPInspect, update.TimeoutTCPInspect)
	update.TLS.apply(&listener.TLS)
	set(&listener.DefaultTLSContainerRef, update.DefaultTLSContainerRef)
	set(&listener.SNIContainerRefs, update.SNIContainerRefs)
	set(&listener.ClientCAContainerRef, update.ClientCAContainerRef)
	set(&listener.ClientCRLContainerRef, update.ClientCRLContainerRef)
	if update.ClientAuthentication != nil {
		listener.ClientAuthentication = cmp.Or(*update.ClientAuthentication, domain.ClientAuthNone)
	}
	set(&listener.HSTSMaxAge, update.HSTSMaxAge)
	listener.HSTSIncludeSubdomains = cmp.Or(update.HSTSIncludeSubdomains, listener.HSTSIncludeSubdomains)
	listener.HSTSPreload = cmp.Or(update.HSTSPreload, listener.HSTSPreload)
	listener.UpdatedAt = s.now().UTC()
	s.start(listener.LoadBalancerID, &listener.Resource)
	view := s.viewListener(listener)
	s.settle(listener.LoadBalancerID)
	return view, nil
}

func (s *Service) checkListenerUpdate(
	caller Credentials, listener *domain.Listener, update ListenerUpdate,
) error {
	hasCertificate := given(update.DefaultTLSContainerRef) ||
		update.SNIContainerRefs != nil && len(*update.SNIContainerRefs) > 0
	hasHeaders := update.InsertHeaders != nil && len(*update.InsertHeaders) > 0
	if domain.Datagram(listener.Protocol) && (hasCertificate || hasHeaders) {
		return invalid("%s protocol listener does not support TLS or header insertion.", listener.Protocol)
	}
	if hasCertificate && listener.Protocol != domain.ProtocolTerminatedHTTPS &&
		listener.Protocol != domain.ProtocolPrometheus {
		return invalid("Certificate container references are not allowed on %s protocol listeners.", listener.Protocol)
	}
	hasCA := listener.ClientCAContainerRef != "" || given(update.ClientCAContainerRef)
	if mode := update.ClientAuthentication; mode != nil && *mode != domain.ClientAuthNone && !hasCA {
		return missingClientCA(cmp.Or(*mode, "None"))
	}
	if hasHeaders {
		if err := checkInsertHeaders(*update.InsertHeaders, listener.Protocol); err != nil {
			return err
		}
	}
	if (listener.ClientCRLContainerRef != "" || given(update.ClientCRLContainerRef)) && !hasCA {
		return missingRevocationCA()
	}
	if err := s.newTLSCheck(caller).listenerUpdate(listener, update); err != nil {
		return err
	}
	if update.AllowedCIDRs != nil {
		if err := checkAllowedCIDRs(s.balancers[listener.LoadBalancerID], *update.AllowedCIDRs); err != nil {
			return err
		}
	}
	if err := update.TLS.check(); err != nil {
		return err
	}
	var maxAge *int
	if update.HSTSMaxAge != nil {
		maxAge = *update.HSTSMaxAge
	}
	if (enables(update.HSTSIncludeSubdomains) || enables(update.HSTSPreload)) &&
		listener.HSTSMaxAge == nil && maxAge == nil {
		return invalid("Cannot enable hsts_include_subdomains or hsts_preload if hsts_max_age was not set as well.")
	}
	return checkHSTSProtocol(maxAge, listener.Protocol)
}

func (s *Service) DeleteListener(caller Credentials, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	listener, err := s.listenerFor(caller, id, actionDelete)
	if err != nil {
		return err
	}
	if err := s.lockBalancer(listener.LoadBalancerID); err != nil {
		return err
	}
	listener.ProvisioningStatus = domain.ProvisioningDelete
	s.start(listener.LoadBalancerID, &listener.Resource)
	s.settle(listener.LoadBalancerID)
	return nil
}
