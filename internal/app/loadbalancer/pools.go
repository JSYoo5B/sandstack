package loadbalancer

import (
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

type PoolCreate struct {
	Settings
	LoadBalancerID     string
	ListenerID         string
	Protocol           string
	Algorithm          string
	SessionPersistence *domain.SessionPersistence

	domain.TLS
	TLSEnabled      bool
	TLSContainerRef string
	CAContainerRef  string
	CRLContainerRef string

	// The rest applies to a fully populated load balancer only. Reference is
	// set when the request only names the pool.
	Reference bool
	Members   []MemberCreate
	Monitor   *MonitorCreate
}

type PoolUpdate struct {
	SettingsUpdate
	// Algorithm is empty for a null, which the database refuses.
	Algorithm *string
	// SessionPersistence points to nil to remove the persistence. An empty type
	// keeps the current one.
	SessionPersistence **domain.SessionPersistence

	TLS             TLSUpdate
	TLSEnabled      Field[bool]
	TLSContainerRef *string
	CAContainerRef  *string
	CRLContainerRef *string
}

func (s *Service) ListPools(caller Credentials, projectID string) ([]PoolView, error) {
	scope, err := s.policy.listScope(caller, poolPolicy, projectID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	views := []PoolView{}
	for _, pool := range inOrder(s, s.pools, func(p *domain.Pool) bool { return scope == "" || p.ProjectID == scope }) {
		views = append(views, s.viewPool(pool))
	}
	return views, nil
}

func (s *Service) GetPool(caller Credentials, id string) (PoolView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pool, err := s.poolFor(caller, id, poolPolicy+actionGetOne)
	if err != nil {
		return PoolView{}, err
	}
	return s.viewPool(pool), nil
}

func (s *Service) poolFor(caller Credentials, id, action string) (*domain.Pool, error) {
	pool, found := s.pools[id]
	if !found {
		return nil, notFound(poolResource, id)
	}
	return pool, s.policy.authorize(caller, action, pool.ProjectID)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/pool.py
func (s *Service) CreatePool(caller Credentials, request PoolCreate) (PoolView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var listener *domain.Listener
	if request.ListenerID != "" {
		listener = s.listeners[request.ListenerID]
		if listener == nil || request.LoadBalancerID != "" && request.LoadBalancerID != listener.LoadBalancerID {
			return PoolView{}, notFound(listenerResource, request.ListenerID)
		}
		request.LoadBalancerID = listener.LoadBalancerID
	}
	if request.LoadBalancerID == "" {
		return PoolView{}, invalid("Must provide at least one of: loadbalancer_id, listener_id")
	}
	balancer, found := s.balancers[request.LoadBalancerID]
	if !found {
		return PoolView{}, notFound(balancerResource, request.LoadBalancerID)
	}
	if err := s.policy.authorize(caller, poolPolicy+actionPost, balancer.ProjectID); err != nil {
		return PoolView{}, err
	}
	if listener != nil {
		if listener.Protocol == domain.ProtocolPrometheus {
			return PoolView{}, noChildren()
		}
		if err := checkProtocols(listener.Protocol, request.Protocol); err != nil {
			return PoolView{}, err
		}
	}
	if request.SessionPersistence != nil {
		err := checkSessionPersistence(*request.SessionPersistence, request.Protocol, "UDP and SCTP")
		if err != nil {
			return PoolView{}, err
		}
	}
	if err := s.checkQuota(balancer.ProjectID, poolResource, 1); err != nil {
		return PoolView{}, err
	}
	if listener != nil && listener.DefaultPoolID != "" {
		return PoolView{}, refuse(KindConflict, "This listener already has a default pool")
	}
	if err := s.mutableBalancer(balancer.ID); err != nil {
		return PoolView{}, err
	}
	pool, err := s.addPool(s.newTLSCheck(caller), balancer, request)
	if err != nil {
		return PoolView{}, err
	}
	locked := []*domain.Listener{}
	if listener != nil {
		listener.DefaultPoolID = pool.ID
		locked = append(locked, listener)
	}
	if err := s.lockBalancer(balancer.ID, locked...); err != nil {
		return PoolView{}, err
	}
	s.start(balancer.ID, &pool.Resource)
	view := s.viewPool(pool)
	s.settle(balancer.ID)
	return view, nil
}

func (s *Service) addPool(
	tls *tlsCheck, balancer *domain.LoadBalancer, request PoolCreate,
) (*domain.Pool, error) {
	if request.CRLContainerRef != "" && request.CAContainerRef == "" {
		return nil, invalid("A CA certificate reference is required to specify a revocation list.")
	}
	if err := tls.serverCertificates(request.TLSContainerRef, nil); err != nil {
		return nil, err
	}
	if err := tls.clientCA(request.CAContainerRef, request.CRLContainerRef); err != nil {
		return nil, err
	}
	if err := checkCiphers(request.Ciphers); err != nil {
		return nil, err
	}
	if request.TLSEnabled {
		request.TLS = request.WithDefaults()
		if err := checkTLSVersions(request.Versions); err != nil {
			return nil, err
		}
		if err := checkALPNProtocols(request.ALPNProtocols); err != nil {
			return nil, err
		}
	}
	if err := checkAlgorithm(request.Algorithm); err != nil {
		return nil, err
	}
	untyped := request.SessionPersistence != nil && request.SessionPersistence.Type == ""
	if request.Protocol == "" || request.Algorithm == "" || untyped ||
		persistenceFits(request.SessionPersistence) != nil {
		return nil, missingColumn()
	}
	pool := &domain.Pool{
		Resource:       s.newResource(balancer.ProjectID, request.Settings),
		LoadBalancerID: balancer.ID, Protocol: request.Protocol, Algorithm: request.Algorithm,
		SessionPersistence: request.SessionPersistence, TLS: request.TLS, TLSEnabled: request.TLSEnabled,
		TLSContainerRef: request.TLSContainerRef, CAContainerRef: request.CAContainerRef,
		CRLContainerRef: request.CRLContainerRef,
	}
	s.pools[pool.ID] = pool
	s.children.pools.add(balancer.ID, pool)
	return pool, nil
}

func checkAlgorithm(algorithm string) error {
	if algorithm == domain.AlgorithmSourceIPPort {
		return unsupported("Amphora provider does not support SOURCE_IP_PORT algorithm.")
	}
	return nil
}

const datagramProtocols = "UDP/SCTP"

func checkSessionPersistence(persistence domain.SessionPersistence, protocol, timed string) error {
	hasTiming := persistence.Timeout != nil && *persistence.Timeout != 0 || persistence.Granularity != ""
	if domain.Datagram(protocol) {
		if persistence.Type == domain.PersistenceSourceIP && persistence.CookieName != "" {
			return invalid("session_persistence SOURCE_IP type for UDP and SCTP protocols " +
				"only accepts: type, persistence_timeout, persistence_granularity.")
		}
		if persistence.CookieName != "" {
			return invalid("Cookie names are not supported for %s pools.", datagramProtocols)
		}
		if persistence.Type == domain.PersistenceHTTPCookie || persistence.Type == domain.PersistenceAppCookie {
			return invalid("Session persistence of type %s is not supported for %s protocol pools.",
				persistence.Type, datagramProtocols)
		}
	} else if hasTiming {
		return invalid("persistence_timeout and persistence_granularity is only for %s protocol pools.", timed)
	}
	if persistence.CookieName != "" {
		if persistence.Type != domain.PersistenceAppCookie {
			return invalid(`Field "cookie_name" can only be specified with session persistence of type "APP_COOKIE".`)
		}
		if strings.ContainsFunc(persistence.CookieName, invalidCookieRune) {
			return invalid(`Supplied "cookie_name" is invalid.`)
		}
	} else if persistence.Type == domain.PersistenceAppCookie {
		return invalid(`Field "cookie_name" must be specified when using the "APP_COOKIE" session persistence type.`)
	}
	return nil
}

func invalidCookieRune(character rune) bool {
	return character <= ' ' || character == 0x7f || strings.ContainsRune(`"(),/:;<=>?@[\]{}`, character)
}

func (s *Service) UpdatePool(caller Credentials, id string, update PoolUpdate) (PoolView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pool, err := s.poolFor(caller, id, poolPolicy+actionPut)
	if err != nil {
		return PoolView{}, err
	}
	if err := s.checkPoolUpdate(caller, pool, update); err != nil {
		return PoolView{}, err
	}
	if err := s.mutableBalancer(pool.LoadBalancerID); err != nil {
		return PoolView{}, err
	}
	if update.Algorithm != nil {
		if err := checkAlgorithm(*update.Algorithm); err != nil {
			return PoolView{}, err
		}
	}
	if update.TLSEnabled.null() || update.Algorithm != nil && *update.Algorithm == "" {
		return PoolView{}, missingColumn()
	}
	if update.SessionPersistence != nil {
		if err := persistenceFits(requestedPersistence(pool, *update.SessionPersistence)); err != nil {
			return PoolView{}, err
		}
	}
	if err := s.lockBalancer(pool.LoadBalancerID, s.listenersUsing(id)...); err != nil {
		return PoolView{}, err
	}
	update.SettingsUpdate.apply(&pool.Resource)
	set(&pool.Algorithm, update.Algorithm)
	if update.SessionPersistence != nil {
		pool.SessionPersistence = requestedPersistence(pool, *update.SessionPersistence)
	}
	update.TLS.apply(&pool.TLS)
	set(&pool.TLSEnabled, update.TLSEnabled.Value)
	set(&pool.TLSContainerRef, update.TLSContainerRef)
	set(&pool.CAContainerRef, update.CAContainerRef)
	set(&pool.CRLContainerRef, update.CRLContainerRef)
	pool.ProvisioningStatus, pool.UpdatedAt = domain.ProvisioningUpdate, s.now().UTC()
	s.start(pool.LoadBalancerID, &pool.Resource)
	view := s.viewPool(pool)
	s.settle(pool.LoadBalancerID)
	return view, nil
}

func requestedPersistence(pool *domain.Pool, change *domain.SessionPersistence) *domain.SessionPersistence {
	if change == nil {
		return nil
	}
	requested := *change
	if requested.Type == "" && pool.SessionPersistence != nil {
		requested.Type = pool.SessionPersistence.Type
	}
	return &requested
}

func (s *Service) checkPoolUpdate(caller Credentials, pool *domain.Pool, update PoolUpdate) error {
	if update.SessionPersistence != nil && *update.SessionPersistence != nil {
		requested := requestedPersistence(pool, *update.SessionPersistence)
		if requested.Type == "" {
			return invalid("Invalid session_persistence provided.")
		}
		if err := checkSessionPersistence(*requested, pool.Protocol, "UDP"); err != nil {
			return err
		}
	}
	crl := pool.CRLContainerRef
	set(&crl, update.CRLContainerRef)
	if crl != "" {
		if update.CAContainerRef != nil && *update.CAContainerRef == "" && pool.CAContainerRef != "" {
			return invalid("A CA reference cannot be removed when a certificate revocation list is present.")
		}
		ca := pool.CAContainerRef
		set(&ca, update.CAContainerRef)
		if ca == "" {
			return invalid("A CA reference is required to specify a certificate revocation list.")
		}
	}
	if err := s.newTLSCheck(caller).poolUpdate(pool, update); err != nil {
		return err
	}
	return update.TLS.check()
}

func (s *Service) DeletePool(caller Credentials, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	pool, err := s.poolFor(caller, id, poolPolicy+actionDelete)
	if err != nil {
		return err
	}
	redirecting := inOrder(s, s.l7Policies, func(p *domain.L7Policy) bool { return p.RedirectPoolID == id })
	if len(redirecting) > 0 {
		return refuse(KindConflict, "Pool %s is in use by L7 policy %s", id, redirecting[0].ID)
	}
	if err := s.lockBalancer(pool.LoadBalancerID, s.listenersUsing(id)...); err != nil {
		return err
	}
	pool.ProvisioningStatus = domain.ProvisioningDelete
	s.start(pool.LoadBalancerID, &pool.Resource)
	s.settle(pool.LoadBalancerID)
	return nil
}

// lockPool locks a pool with its load balancer and listeners for a change to
// one of its members or its health monitor.
func (s *Service) lockPool(pool *domain.Pool) error {
	if err := s.mutablePool(pool); err != nil {
		return err
	}
	pool.ProvisioningStatus = domain.ProvisioningUpdate
	return s.lockBalancer(pool.LoadBalancerID, s.listenersUsing(pool.ID)...)
}

func (s *Service) mutablePool(pool *domain.Pool) error {
	if !pool.ProvisioningStatus.Mutable() {
		return immutable(poolResource, pool.ID)
	}
	return s.mutableBalancer(pool.LoadBalancerID)
}
