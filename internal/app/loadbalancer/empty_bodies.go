package loadbalancer

import domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"

// EmptyBody is a request whose body lacks the resource it should wrap.
type EmptyBody struct {
	// Resource is the name of the missing wrapper, such as "pool".
	Resource string
	Update   bool
	// Null is set when the wrapper is there without a value.
	Null         bool
	ParentID, ID string
}

// RefuseEmptyBody fails as Octavia does: after the checks that need no
// attribute, at the first attribute that its controller reads.
// https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers
func (s *Service) RefuseEmptyBody(caller Credentials, given EmptyBody) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if given.Update {
		return s.refuseEmptyUpdate(caller, given)
	}
	return s.refuseEmptyCreate(caller, given)
}

func (s *Service) refuseEmptyCreate(caller Credentials, given EmptyBody) error {
	switch given.Resource {
	case "loadbalancer":
		return given.missing("project_id")
	case "listener":
		return given.missing("loadbalancer_id")
	case "pool", "l7policy":
		return given.missing("listener_id")
	case "healthmonitor":
		return given.missing("pool_id")
	case "member", "rule":
		return s.refuseEmptyChild(caller, given)
	}
	return s.refuseEmptyOffering(caller, given, actionPost)
}

// refuseEmptyChild differs for a null: Octavia first stores the project in the
// wrapped value, which Python only allows for the missing one.
func (s *Service) refuseEmptyChild(caller Credentials, given EmptyBody) error {
	if given.Null {
		return given.missing("project_id")
	}
	if given.Resource == "member" {
		if _, err := s.poolFor(caller, given.ParentID, memberPolicy+actionPost); err != nil {
			return err
		}
		return given.missing("address")
	}
	policy, found := s.l7Policies[given.ParentID]
	if !found {
		return notFound(l7PolicyResource, given.ParentID)
	}
	if err := s.policy.authorize(caller, l7RulePolicy+actionPost, policy.ProjectID); err != nil {
		return err
	}
	return refuse(KindInvalid, "Error parsing L7Rule: %s", given.missing("value"))
}

func (s *Service) refuseEmptyUpdate(caller Credentials, given EmptyBody) error {
	var err error
	attribute := "to_dict"
	switch given.Resource {
	case "loadbalancer":
		attribute = "vip_sg_ids"
		_, err = s.balancerFor(caller, given.ID, actionPut)
	case "listener":
		var listener *domain.Listener
		listener, err = s.listenerFor(caller, given.ID, actionPut)
		if err == nil && listener.Protocol != domain.ProtocolPrometheus {
			return invalid("No listener object supplied.")
		}
	case "pool":
		attribute = "tls_versions"
		_, err = s.poolFor(caller, given.ID, poolPolicy+actionPut)
	case "member":
		attribute = "backup"
		_, _, err = s.memberFor(caller, given.ParentID, given.ID, actionPut)
	case "healthmonitor":
		var monitor *domain.HealthMonitor
		monitor, err = s.monitorFor(caller, given.ID, actionPut)
		attribute = "http_method"
		if err == nil && domain.ChecksHTTP(monitor.Type) {
			attribute = "delay"
		}
	case "l7policy":
		_, err = s.l7PolicyFor(caller, given.ID, actionPut)
	case "rule":
		attribute = "invert"
		_, _, err = s.l7RuleFor(caller, given.ParentID, given.ID, actionPut)
	case "members":
		return s.refuseEmptyBatch(caller, given)
	case "quota":
		return s.refuseEmptyQuota(caller, given)
	default:
		return s.refuseEmptyOffering(caller, given, actionPut)
	}
	if err != nil {
		return err
	}
	return given.missing(attribute)
}

// refuseEmptyBatch checks the statuses first, because Octavia locks the load
// balancer before it reads the members.
func (s *Service) refuseEmptyBatch(caller Credentials, given EmptyBody) error {
	for _, action := range []string{actionPost, actionPut} {
		if _, err := s.poolFor(caller, given.ParentID, memberPolicy+action); err != nil {
			return err
		}
	}
	if err := s.mutablePool(s.pools[given.ParentID]); err != nil {
		return err
	}
	return refuse(KindInternal, "'%s' object is not iterable", given.pythonType())
}

func (s *Service) refuseEmptyQuota(caller Credentials, given EmptyBody) error {
	if err := s.policy.authorize(caller, quotaPolicy+actionPut, given.ID); err != nil {
		return err
	}
	if given.Null {
		return given.missing("items")
	}
	return refuse(KindInternal, "'quota'")
}

func (s *Service) refuseEmptyOffering(caller Credentials, given EmptyBody, action string) error {
	policy, attribute := "", "to_dict"
	switch given.Resource {
	case "flavor":
		policy = flavorPolicy
	case "availability_zone":
		policy = zonePolicy
	case "flavorprofile":
		policy, attribute = flavorProfilePolicy, "flavor_data"
	case "availability_zone_profile":
		policy, attribute = zoneProfilePolicy, "availability_zone_data"
	}
	if err := s.allowOffering(caller, policy, action); err != nil {
		return err
	}
	if given.Update && attribute != "to_dict" {
		attribute = "name"
	}
	return given.missing(attribute)
}

func (b EmptyBody) missing(attribute string) error {
	return refuse(KindInternal, "'%s' object has no attribute '%s'", b.pythonType(), attribute)
}

func (b EmptyBody) pythonType() string {
	if b.Null {
		return "NoneType"
	}
	return "UnsetType"
}
