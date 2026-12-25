package loadbalancer

import (
	"cmp"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// MonitorCreate has no delay or timeout where the request gave null, because
// zero is a valid number for them. The other required options are never empty,
// so MaxRetries and MaxRetriesDown are zero for null.
type MonitorCreate struct {
	Settings
	PoolID         string
	Type           string
	Delay          *int
	Timeout        *int
	MaxRetries     int
	MaxRetriesDown int
	HTTPMethod     string
	URLPath        string
	ExpectedCodes  string
	HTTPVersion    float64
	DomainName     string
}

type MonitorUpdate struct {
	SettingsUpdate
	Delay          Field[int]
	Timeout        Field[int]
	MaxRetries     Field[int]
	MaxRetriesDown *int
	HTTPMethod     *string
	URLPath        *string
	ExpectedCodes  *string
	HTTPVersion    *float64
	DomainName     *string
}

const (
	defaultHTTPMethod    = "GET"
	defaultURLPath       = "/"
	defaultExpectedCodes = "200"
	minUDPConnectDelay   = 3
)

func (s *Service) ListMonitors(caller Credentials, projectID string) ([]domain.HealthMonitor, error) {
	scope, err := s.policy.listScope(caller, monitorPolicy, projectID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	views := []domain.HealthMonitor{}
	for _, monitor := range inOrder(s, s.monitors, func(m *domain.HealthMonitor) bool {
		return scope == "" || m.ProjectID == scope
	}) {
		views = append(views, *monitor)
	}
	return views, nil
}

func (s *Service) GetMonitor(caller Credentials, id string) (domain.HealthMonitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	monitor, err := s.monitorFor(caller, id, actionGetOne)
	if err != nil {
		return domain.HealthMonitor{}, err
	}
	return *monitor, nil
}

func (s *Service) monitorFor(caller Credentials, id, action string) (*domain.HealthMonitor, error) {
	monitor, found := s.monitors[id]
	if !found {
		return nil, notFound(monitorResource, id)
	}
	return monitor, s.policy.authorize(caller, monitorPolicy+action, monitor.ProjectID)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/health_monitor.py
func (s *Service) CreateMonitor(caller Credentials, request MonitorCreate) (domain.HealthMonitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pool, err := s.poolFor(caller, request.PoolID, monitorPolicy+actionPost)
	if err != nil {
		return domain.HealthMonitor{}, err
	}
	if err := checkMonitorProtocol(request.Type, request.Delay, pool.Protocol); err != nil {
		return domain.HealthMonitor{}, err
	}
	if err := s.checkQuota(pool.ProjectID, monitorResource, 1); err != nil {
		return domain.HealthMonitor{}, err
	}
	if err := s.mutablePool(pool); err != nil {
		return domain.HealthMonitor{}, err
	}
	monitor, err := s.addMonitor(pool, request)
	if err != nil {
		return domain.HealthMonitor{}, err
	}
	if err := s.lockPool(pool); err != nil {
		return domain.HealthMonitor{}, err
	}
	s.start(pool.LoadBalancerID, &monitor.Resource)
	view := *monitor
	s.settle(pool.LoadBalancerID)
	return view, nil
}

func checkMonitorProtocol(monitorType string, delay *int, poolProtocol string) error {
	if !domain.Datagram(poolProtocol) {
		if monitorType == domain.MonitorUDPConnect || monitorType == domain.MonitorSCTP {
			return invalid("The %s type is only supported for pools of type %s.", monitorType, datagramProtocols)
		}
		return nil
	}
	switch monitorType {
	case domain.MonitorUDPConnect, domain.MonitorSCTP, domain.MonitorTCP, domain.MonitorHTTP:
	default:
		return invalid("The associated pool protocol is %s, so only a "+
			"UDP-CONNECT/SCTP/TCP/HTTP health monitor is supported.", poolProtocol)
	}
	if monitorType == domain.MonitorUDPConnect && delay != nil && *delay < minUDPConnectDelay {
		return invalid("The request delay value %d should be larger than %d for %s health monitor type.",
			*delay, minUDPConnectDelay, monitorType)
	}
	return nil
}

func (s *Service) addMonitor(pool *domain.Pool, request MonitorCreate) (*domain.HealthMonitor, error) {
	for _, option := range []struct {
		name    string
		missing bool
	}{
		{"type", request.Type == ""}, {"delay", request.Delay == nil},
		{"timeout", request.Timeout == nil}, {"max_retries", request.MaxRetries == 0},
	} {
		if option.missing {
			return nil, invalidOption("None", option.name)
		}
	}
	if domain.ChecksHTTP(request.Type) {
		fillHTTPDefaults(&request)
	} else {
		for _, option := range []struct{ name, value string }{
			{"http_method", request.HTTPMethod}, {"url_path", request.URLPath},
			{"expected_codes", request.ExpectedCodes},
		} {
			if option.value != "" {
				return nil, invalidOption(option.name, "health monitors of type "+request.Type)
			}
		}
	}
	if err := checkMonitorDomain(request.HTTPVersion, request.DomainName); err != nil {
		return nil, err
	}
	// Only the database refuses this null, as it does a second monitor.
	if request.MaxRetriesDown == 0 {
		return nil, missingColumn()
	}
	if monitorFits(request.Delay, request.Timeout, request.URLPath, request.ExpectedCodes) != nil {
		return nil, missingColumn()
	}
	if s.monitorOf(pool.ID) != nil {
		return nil, refuse(KindConflict, "This pool already has a health monitor")
	}
	monitor := &domain.HealthMonitor{
		Resource: s.newResource(pool.ProjectID, request.Settings), PoolID: pool.ID, Type: request.Type,
		Delay: *request.Delay, Timeout: *request.Timeout,
		MaxRetries: request.MaxRetries, MaxRetriesDown: request.MaxRetriesDown,
		HTTPMethod: request.HTTPMethod, URLPath: request.URLPath, ExpectedCodes: request.ExpectedCodes,
		HTTPVersion: request.HTTPVersion, DomainName: request.DomainName,
	}
	s.monitors[monitor.ID] = monitor
	s.children.monitors.add(pool.ID, monitor)
	return monitor, nil
}

func fillHTTPDefaults(request *MonitorCreate) {
	if request.HTTPMethod == "" {
		request.HTTPMethod = defaultHTTPMethod
	}
	if request.URLPath == "" {
		request.URLPath = defaultURLPath
	}
	if request.ExpectedCodes == "" {
		request.ExpectedCodes = defaultExpectedCodes
	}
}

func checkMonitorDomain(version float64, name string) error {
	if name == "" {
		return nil
	}
	if version == 0 {
		return invalid("'http_version' must be specified when 'domain_name' is provided.")
	}
	if version < 1.1 {
		return invalidOption("http_version "+strconv.FormatFloat(version, 'f', 1, 64),
			"health monitors HTTP 1.1 domain name health check")
	}
	return nil
}

// checkMonitorDomainUpdate holds a cleared version or name against the stored
// one, so either can be cleared alone, but a lower version cannot come with a
// cleared name.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/health_monitor.py#L317-L330
func checkMonitorDomainUpdate(monitor *domain.HealthMonitor, update MonitorUpdate) error {
	version, name := monitor.HTTPVersion, monitor.DomainName
	if update.HTTPVersion != nil {
		version = cmp.Or(*update.HTTPVersion, version)
	}
	if update.DomainName != nil {
		name = cmp.Or(*update.DomainName, name)
	}
	if version == 0 && !given(update.DomainName) {
		return nil
	}
	return checkMonitorDomain(version, name)
}

func (s *Service) UpdateMonitor(caller Credentials, id string, update MonitorUpdate) (domain.HealthMonitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	monitor, err := s.monitorFor(caller, id, actionPut)
	if err != nil {
		return domain.HealthMonitor{}, err
	}
	pool := s.pools[monitor.PoolID]
	if !domain.ChecksHTTP(monitor.Type) {
		for _, option := range []struct {
			name  string
			value *string
		}{
			{"http_method", update.HTTPMethod}, {"url_path", update.URLPath},
			{"expected_codes", update.ExpectedCodes},
		} {
			if option.value != nil {
				return domain.HealthMonitor{}, invalidOption(option.name, "health monitors of type "+monitor.Type)
			}
		}
	}
	switch {
	case update.Delay.null():
		return domain.HealthMonitor{}, invalidOption("None", "delay")
	case update.MaxRetries.null():
		return domain.HealthMonitor{}, invalidOption("None", "max_retries")
	case update.Timeout.null():
		return domain.HealthMonitor{}, invalidOption("None", "timeout")
	}
	if err := checkMonitorDomainUpdate(monitor, update); err != nil {
		return domain.HealthMonitor{}, err
	}
	if domain.Datagram(pool.Protocol) {
		if err := checkMonitorProtocol(monitor.Type, update.Delay.Value, pool.Protocol); err != nil {
			return domain.HealthMonitor{}, err
		}
	}
	if err := s.mutableBalancer(pool.LoadBalancerID); err != nil {
		return domain.HealthMonitor{}, err
	}
	if err := monitorFits(
		update.Delay.Value, update.Timeout.Value, valueOf(update.URLPath), valueOf(update.ExpectedCodes),
	); err != nil {
		return domain.HealthMonitor{}, err
	}
	if err := s.lockPool(pool); err != nil {
		return domain.HealthMonitor{}, err
	}
	update.apply(&monitor.Resource)
	set(&monitor.Delay, update.Delay.Value)
	set(&monitor.Timeout, update.Timeout.Value)
	set(&monitor.MaxRetries, update.MaxRetries.Value)
	set(&monitor.MaxRetriesDown, update.MaxRetriesDown)
	set(&monitor.HTTPMethod, update.HTTPMethod)
	set(&monitor.URLPath, update.URLPath)
	set(&monitor.ExpectedCodes, update.ExpectedCodes)
	set(&monitor.HTTPVersion, update.HTTPVersion)
	set(&monitor.DomainName, update.DomainName)
	monitor.ProvisioningStatus, monitor.UpdatedAt = domain.ProvisioningUpdate, s.now().UTC()
	s.start(pool.LoadBalancerID, &monitor.Resource)
	view := *monitor
	s.settle(pool.LoadBalancerID)
	return view, nil
}

func (s *Service) DeleteMonitor(caller Credentials, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	monitor, err := s.monitorFor(caller, id, actionDelete)
	if err != nil {
		return err
	}
	pool := s.pools[monitor.PoolID]
	if err := s.lockPool(pool); err != nil {
		return err
	}
	monitor.ProvisioningStatus = domain.ProvisioningDelete
	s.start(pool.LoadBalancerID, &monitor.Resource)
	s.settle(pool.LoadBalancerID)
	return nil
}
